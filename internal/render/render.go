// Package render は音源のデコードから書き出しまでの処理グラフを組み立てて実行する。
//
// 楽曲系統: 音源ごとに(ゲイン → PA質感)を並列に処理 → 合流 →
// 仮想スピーカー(距離減衰・遅延・空気吸収)→ 直接音(HRIR)+ 会場残響(会場IR)。
// 2本をそれぞれのレベルで足し、マスター(ラウドネス → トゥルーピークリミッタ)で仕上げる。
//
// PAより後ろの段(距離・遅延・フィルタ・畳み込み)は線形なので、PAの出力を合流してから処理しても
// 音源ごとに処理して足すのと結果は同じ。非線形なPA質感(コンプ・歪み)だけを音源ごとに並列で回す。
//
// 処理は曲を一定の大きさ(既定65536フレーム)のチャンクに区切って流す。各段は状態を持つ処理器(フィルタ・コンプ・
// 畳み込み・リミッタなど)で、曲全体を一度に処理した場合と、チャンクの大きさに依らずビット単位で同じ結果になる。
// 曲の長さに依らず、メモリはほぼ一定。段の出力(PA・直接音・残響)は、プレビューのキャッシュ用に一時ファイルへ置く。
//
// 書き出しとプレビューは同じ処理(曲全体)を通る。違いは段ごとのキャッシュ(Engine)を使うかどうかだけ。
package render

import (
	"context"
	"errors"
	"fmt"
	"math"

	"tottemolive/internal/analysis"
	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

// 進捗通知の段階名(Wailsの render:progress の stage と一致)。
const (
	StageDecode  = "decode"
	StageProcess = "process"
	StageEncode  = "encode"
)

const sampleRate = project.OutputSampleRate

// Progress は進捗の通知。ratio は段階内の 0〜1。nil可。複数のgoroutineから呼ばれるので並行呼び出しに耐えること。
type Progress func(stage string, ratio float64)

func (p Progress) report(stage string, ratio float64) {
	if p != nil {
		p(stage, math.Min(math.Max(ratio, 0), 1))
	}
}

// Result はレンダリング結果。音声そのものは Sink に流れる(Audio を持つのは、メモリに集める Render / Original /
// Preview だけ。テストと短い素材用)。
type Result struct {
	Audio      [][]float32 // ステレオ、float32。Sink に流す API では nil
	Frames     int         // 出力のフレーム数
	SampleRate int
	LUFS       float64 // 出力の統合ラウドネス
	// PA は、PA出力(サブ分割の前のバス)の帯域レベルの時系列。プレビュー用のエンジンだけが作る(書き出しでは nil)。
	PA *PASpectrum
}

// PASpectrum はスペクトラム表示で「PAから出た音」を耳に届く音に重ねるためのデータ。
type PASpectrum struct {
	Series *analysis.Series
	// OffsetDb は、PA出力の全体の大きさを、耳に届く出力(マスター後)の全体の大きさにそろえるための値(dB)。
	// 距離減衰・ミックス・ラウドネス調整による全体の音量の違いを除いて、音色(帯域ごとの差)だけを比べられる。
	OffsetDb float64
}

// prepared は検証済みのプロジェクトと、そこから決まる会場・HRIR。
type prepared struct {
	p   project.Project
	pr  venue.Preset
	set spatial.Set
}

func prepare(p project.Project) (*prepared, error) {
	p = p.Clone()
	p.Normalize()
	if len(p.Sources) == 0 {
		return nil, errors.New("render: 音源がありません")
	}
	if len(p.Venue.Speakers) == 0 {
		return nil, errors.New("render: スピーカーがありません")
	}
	pr, ok := venue.Get(p.Venue.Preset)
	if !ok {
		return nil, fmt.Errorf("render: 不明な会場 %q", p.Venue.Preset)
	}
	set, err := spatial.LoadSet(p.Spatial.HrirSet, sampleRate, spatial.SetOptions{HeadShadow: p.Spatial.HeadShadow})
	if err != nil {
		return nil, err
	}
	return &prepared{p: p, pr: pr, set: set}, nil
}

// maxAlignDb は、PA入力のレベル合わせで掛けるゲインの絶対値の上限(dB)。極端に小さい・大きい音源で破綻しないように。
const maxAlignDb = 40

// alignDbFor は、音源ゲイン後の合計の統合ラウドネス lufs を pa.inputLufs にそろえるゲイン(dB)。測れなければ 0。
func alignDbFor(p project.Project, lufs float64) float64 {
	if math.IsInf(lufs, 0) || math.IsNaN(lufs) {
		return 0
	}
	return math.Min(math.Max(p.PA.InputLufs-lufs, -maxAlignDb), maxAlignDb)
}

// paSpectrumOut はPA出力の帯域レベルの時系列と、PA出力(モノ)の2乗平均。
type paSpectrumOut struct {
	series     *analysis.Series
	meanSquare float64
}

// levelOffsetFromMS は、PA出力の2乗平均 paMS を、マスター後の出力(曲の長さぶん、左右平均)の2乗平均 finalMS にそろえる dB。
func levelOffsetFromMS(paMS, finalMS float64) float64 {
	if paMS <= 0 || finalMS <= 0 {
		return 0
	}
	return 10 * math.Log10(finalMS/paMS)
}

// --- 段のキャッシュキー: 「その段が読むパラメーターの値 + 上流の段のキー」 ---

// sourceKeys は各音源のキャッシュキー(ファイルの同一性: パス・サイズ・更新時刻)。ゲインはPA段が読む。
func sourceKeys(sources []project.Source) []string {
	keys := make([]string, len(sources))
	for i, s := range sources {
		keys[i] = hashKey(fileIdentity(s.Path))
	}
	return keys
}

// inputLevelKey は、PA入力のレベル合わせの測定のキー。読むもの: 音源のファイルとゲインだけ。
func inputLevelKey(p project.Project, keys []string) string {
	parts := make([]any, 0, 2*len(keys))
	for i, k := range keys {
		parts = append(parts, k, p.Sources[i].GainDb)
	}
	return hashKey(parts...)
}

// inputLevelStage は、PAの前にレベルをそろえるゲイン(dB)を求める。PAのコンプ(スレッショルド -18 dBFS など)と歪みは
// 入力の絶対レベルで効くので、曲のマスターの音量が違うと同じ設定でも効き方が変わり、『別の曲にそのまま適用できる』
// 音作りプリセットにならない。そこで、音源ゲイン後の合計(バス)の統合ラウドネスを pa.inputLufs にそろえる。
// 全音源に共通のゲインなので、ボーカルと伴奏などの音量バランスは変わらない。音源のゲインは、その上の微調整になる。
//
// 読むもの: 音源のファイルとゲインだけ(測定したラウドネスはキャッシュし、pa.inputLufs の変更ではデコードし直さない)。
// 測定は音源を流しながら行う(曲全体をメモリに持たない)ので、PA段のデコードとは別に、もう一度デコードする。
func (e *Engine) inputLevelStage(ctx context.Context, p project.Project, keys []string, dp *decodeProgress) (float64, error) {
	if p.PA.AutoLevel != "on" {
		return 0, nil
	}
	lufs, err := memo(e.cache, "inputLevel", inputLevelKey(p, keys), func() (float64, error) {
		return e.measureInputLevel(ctx, p, dp)
	})
	if err != nil {
		return 0, err
	}
	return alignDbFor(p, lufs), nil
}

// paKeyFor はPA段のキー。読むもの: 音源のゲイン、レベル合わせのゲイン、pa.* の全項目(autoLevel・inputLufs を含む)、
// 上流のデコード結果(音源のファイル)。
func paKeyFor(p project.Project, keys []string, alignDb float64) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = hashKey(k, p.Sources[i].GainDb, alignDb, paKeyParams(p.PA))
	}
	return hashKey(parts)
}

// paKeyParams は、PA段のキーに入れる pa.*。プレゼンスの量が0なら、周波数とQは音に効かない(フィルタを通さない)ので入れない。
func paKeyParams(pa project.PA) project.PA {
	if pa.PresenceDb == 0 {
		pa.PresenceHz, pa.PresenceQ = 0, 0
	}
	return pa
}

// paSpectrumKeyFor は、PA出力の帯域レベルのキー。読むもの: PAの出力だけ。座席・会場・残響・ミックス・マスターには依らない。
func paSpectrumKeyFor(paKey string) string { return hashKey(paKey, "bands") }

// paDirectivityFor は Project.Spatial から PA 指向性設定を作る。
func paDirectivityFor(s project.Spatial) spatial.DirectivityParams {
	return spatial.DirectivityParams{
		Mode:          s.PaDirectivity,
		HorizDeg:      s.PaHorizDeg,
		VertDeg:       s.PaVertDeg,
		ArrayElements: s.ArrayElements,
		ArrayLengthM:  s.ArrayLengthM,
		ArraySplayDeg: s.ArraySplayDeg,
		ArrayCurve:    s.ArrayCurve,
	}
}

// paDirectivityKey はキャッシュキーに入れる指向性設定。omni のときは無効なので他の値を無視する。
func paDirectivityKey(s project.Spatial) spatial.DirectivityParams {
	d := paDirectivityFor(s)
	if !d.Active() {
		return spatial.DirectivityParams{Mode: spatial.DirectivityOmni}
	}
	if d.Mode != spatial.DirectivityLineArray && d.Mode != spatial.DirectivityLineArrayDetailed {
		d.ArrayElements, d.ArrayLengthM, d.ArraySplayDeg = 0, 0, 0
	}
	if d.Mode != spatial.DirectivityLineArrayDetailed {
		d.ArrayCurve = 0
	}
	return d
}

type directFillKey struct {
	X, Y, Z    float64
	AimYawDeg  float64
	AimTiltDeg float64
	Input      string
	GainDb     float64
	DelayMs    float64
	LowCutHz   float64
	HorizDeg   float64
	VertDeg    float64
}

type earlyFillKey struct {
	ID         string
	X, Y, Z    float64
	AimYawDeg  float64
	AimTiltDeg float64
	Input      string
	GainDb     float64
	DelayMs    float64
	LowCutHz   float64
	HorizDeg   float64
	VertDeg    float64
}

// directKeyFor は直接音のキー。
// 読むもの: リスナー、鳴っている系統(メイン・サブ・フィル)の設定と位置(向き含む)、sub.*(メインが鳴るときは
// サブがミュートでもクロスオーバーを含む)、spatial.hrirSet / headShadow(kemar では使わないので固定) /
// distanceRolloff / airAbsorption / airCompensation(メインのみ) / paDirectivity(メインのみ)、PAの出力。
// 鳴らないフィルの変更はキーに含めない。
// physical サブ有効時は各台 sub 設定と室寸法・材質・観客密度・(モード有効時)decayScale も含む。
// (spatial.directLevelDb はミックス段が読む)
func directKeyFor(pp *prepared, paKey string) string {
	p := pp.p
	mainOn := mainAudible(p)
	subOn := subsActive(p)
	subSoundOn := subAudible(p)
	fills := audibleFills(p.Venue)
	if !mainOn && !subSoundOn && len(fills) == 0 {
		return hashKey(paKey, "direct-silent")
	}
	var mains []project.Speaker
	mainXover := 0.0
	var mainAirComp [2]float64
	var mainDir spatial.DirectivityParams
	if mainOn {
		mains = p.Venue.Speakers
		if subOn {
			mainXover = p.Sub.CrossoverHz
		}
		mainAirComp = airCompKey(p)
		mainDir = paDirectivityKey(p.Spatial)
	}
	var sub project.Sub
	var subs []project.Speaker
	var subRoom any
	var subAlignMains [][3]float64
	if subSoundOn {
		if !mainOn && (!subPhysicalActive(p) || p.Sub.Alignment != project.SubAlignManual) {
			subAlignMains = make([][3]float64, len(p.Venue.Speakers))
			for i, s := range p.Venue.Speakers {
				subAlignMains[i] = [3]float64{s.X, s.Y, s.Z}
			}
		}
		if subPhysicalActive(p) {
			sub = p.Sub
			subs = make([]project.Speaker, len(p.Venue.Subs))
			copy(subs, p.Venue.Subs)
			for i := range subs {
				if subs[i].SubPolarity == "" {
					subs[i].SubPolarity = project.SubPolarityNormal
				}
			}
			decay := 0.0
			if p.Sub.ModeMix > 0 && !venue.IsOutdoorRoom(pp.pr, p.Reverb) {
				decay = p.Reverb.DecayScale
			}
			subRoom = struct {
				CeilingHeightM  float64
				WallMaterial    string
				AudienceDensity float64
				DecayScale      float64
			}{p.Reverb.CeilingHeightM, p.Reverb.WallMaterial, p.Reverb.AudienceDensity, decay}
		} else {
			sub = project.Sub{
				Enabled:     p.Sub.Enabled,
				LevelDb:     p.Sub.LevelDb,
				CrossoverHz: p.Sub.CrossoverHz,
				Model:       project.SubModelClassic,
			}
			subs = make([]project.Speaker, len(p.Venue.Subs))
			copy(subs, p.Venue.Subs)
			for i := range subs {
				subs[i].SubDelayMs = 0
				subs[i].SubPolarity = ""
				subs[i].SubGainDb = 0
			}
		}
	}
	var fillKeys []directFillKey
	if len(fills) > 0 {
		fillKeys = make([]directFillKey, len(fills))
		for i, f := range fills {
			fillKeys[i] = directFillKey{
				X: f.X, Y: f.Y, Z: f.Z,
				AimYawDeg: f.AimYawDeg, AimTiltDeg: f.AimTiltDeg,
				Input: f.Input, GainDb: f.GainDb, DelayMs: f.DelayMs,
				LowCutHz: f.LowCutHz, HorizDeg: f.HorizDeg, VertDeg: f.VertDeg,
			}
		}
	}
	hrirSet, headShadow, airAbs := "", 0.0, 0.0
	if mainOn || len(fills) > 0 {
		hrirSet = p.Spatial.HrirSet
		headShadow = headShadowKey(p)
		airAbs = p.Spatial.AirAbsorption
	}
	return hashKey(paKey, p.Venue.Preset, p.Listener,
		mainOn, mains, mainXover, mainAirComp, mainDir,
		subSoundOn, subs, sub, subRoom, subAlignMains,
		fillKeys,
		hrirSet, headShadow, p.Spatial.DistanceRolloff, airAbs)
}

// earlyKeyFor は初期反射段のキー。
// 読むもの: PAの出力、会場、リスナー、鳴っているメイン(位置・向き・サブクロスオーバー・空気吸収補正・PA指向性)、
// 鳴っているフィル(IDは散乱シードに使用するため含む)、HRIR、headShadow(kemar では使わないので固定)、
// 距離減衰、空気吸収、初期反射の次数・天井高・材質・観客密度。
// (reverb.earlyMix / reverb.mix / spatial.directLevelDb / 後期残響の設定はここに入らない)
func earlyKeyFor(pp *prepared, paKey string) string {
	p := pp.p
	mainOn := mainAudible(p)
	fills := audibleFills(p.Venue)
	if !mainOn && len(fills) == 0 {
		return hashKey(paKey, "early-silent")
	}
	var mains []project.Speaker
	subXover := 0.0
	var mainAirComp [2]float64
	var mainDir spatial.DirectivityParams
	if mainOn {
		mains = p.Venue.Speakers
		if subsActive(p) {
			subXover = p.Sub.CrossoverHz
		}
		mainAirComp = airCompKey(p)
		mainDir = paDirectivityKey(p.Spatial)
	}
	var fillKeys []earlyFillKey
	if len(fills) > 0 {
		fillKeys = make([]earlyFillKey, len(fills))
		for i, f := range fills {
			fillKeys[i] = earlyFillKey{
				ID: f.ID,
				X:  f.X, Y: f.Y, Z: f.Z,
				AimYawDeg: f.AimYawDeg, AimTiltDeg: f.AimTiltDeg,
				Input: f.Input, GainDb: f.GainDb, DelayMs: f.DelayMs,
				LowCutHz: f.LowCutHz, HorizDeg: f.HorizDeg, VertDeg: f.VertDeg,
			}
		}
	}
	return hashKey(paKey, p.Venue.Preset, p.Listener,
		mainOn, mains, subXover, mainAirComp, mainDir,
		fillKeys,
		p.Spatial.HrirSet, headShadowKey(p), p.Spatial.DistanceRolloff, p.Spatial.AirAbsorption,
		p.Reverb.EarlyOrder, p.Reverb.CeilingHeightM, p.Reverb.WallMaterial, p.Reverb.AudienceDensity)
}

// headShadowKey は、直接音のキーに入れる頭の影の強さ。実測の kemar には適用しないので固定値を返す。
func headShadowKey(p project.Project) float64 {
	if p.Spatial.HrirSet == spatial.KemarName {
		return 0
	}
	return p.Spatial.HeadShadow
}

// airCompKey は、直接音のキーに入れる空気吸収の補正の設定。補正が無効(割合0または吸収なし)なら空
// (上限は音に効かないので、無効のときに動かしても再計算しない)。スピーカー・会場の位置は別にキーへ入っている。
func airCompKey(p project.Project) [2]float64 {
	if p.Spatial.AirCompensation <= 0 || p.Spatial.AirAbsorption <= 0 {
		return [2]float64{}
	}
	return [2]float64{p.Spatial.AirCompensation, p.Spatial.AirCompensationMaxDb}
}

// airCompFor は、スピーカー s の空気吸収の補正EQ。補正が無効(割合0・吸収なし)なら空(キーにも効かない)。
func airCompFor(p project.Project, pr venue.Preset, s project.Speaker) spatial.AirComp {
	if p.Spatial.AirCompensation <= 0 || p.Spatial.AirAbsorption <= 0 {
		return spatial.AirComp{}
	}
	ref := fohReference(pr)
	d := math.Sqrt((s.X-ref[0])*(s.X-ref[0]) + (s.Y-ref[1])*(s.Y-ref[1]) + (s.Z-ref[2])*(s.Z-ref[2]))
	return spatial.AirComp{RefDistM: d, Amount: p.Spatial.AirCompensation, MaxBoostDb: p.Spatial.AirCompensationMaxDb}
}

// radiatedAirComp は、残響を励起する音(放射された音)に掛ける補正EQ。メインの基準点までの距離の平均で決める。
// 無効(割合0・吸収なし・スピーカーなし)なら空。座席には依らない。
func radiatedAirComp(p project.Project, pr venue.Preset) spatial.AirComp {
	if len(p.Venue.Speakers) == 0 {
		return spatial.AirComp{}
	}
	sum := 0.0
	for _, s := range p.Venue.Speakers {
		sum += airCompFor(p, pr, s).RefDistM
	}
	c := airCompFor(p, pr, p.Venue.Speakers[0])
	c.RefDistM = sum / float64(len(p.Venue.Speakers))
	return c
}

// reverbIR は会場IRに、空気吸収の補正EQ(有効なとき)を畳み込んだもの。長さは venue.BuildIR と同じ
// (線形位相FIRの群遅延ぶん前を捨て、末尾の同じ長さを捨てる)。無効なら BuildIR の結果そのもの。
// 残響の入力(放射された音)にFIRを掛けるのと同じ結果になる。
// PAの指向性・補助を反映するとき(lateEmissionFor)は、その分も含めた1本のFIRに置き換える。
// 観客密度 audienceDensity > 0 のときは、残響時間と高域ダンプ周波数を観客吸音に応じて補正する。
func reverbIR(ctx context.Context, pp *prepared) ([][]float32, error) {
	r := pp.p.Reverb
	if r.AudienceDensity > 0 {
		r.DecayScale *= venue.AudienceRTScale(r.AudienceDensity)
		r.HighDampHz *= venue.AudienceHighDampScale(r.AudienceDensity)
	}
	ir := venue.BuildIR(pp.pr, r, sampleRate)
	comp, air := radiatedAirComp(pp.p, pp.pr), pp.p.Spatial.AirAbsorption
	fir, delay := spatial.AirCompFIR(comp, air, sampleRate), spatial.AirGroupDelay
	if e := lateEmissionFor(pp.p); e.Active {
		fir, delay = lateEmissionFIR(e, pp.pr, comp, air), spatial.EmissionGroupDelay
	}
	apply := func(fir []float32, delay int) error {
		for c := range ir {
			y, err := dsp.Convolve(ctx, ir[c], fir)
			if err != nil {
				return err
			}
			ir[c] = y[delay : delay+len(ir[c])]
		}
		return nil
	}
	if fir != nil {
		if err := apply(fir, delay); err != nil {
			return nil, err
		}
	}
	if e := lateSubEmissionFor(pp.p, pp.pr); e.Active {
		if err := apply(lateSubEmissionFIR(e), spatial.SubEmissionGroupDelay); err != nil {
			return nil, err
		}
	}
	return ir, nil
}

// reverbKeyFor は残響のキー。スピーカーから放射された音(radiatedProc)を会場IR(左右)で畳み込む。
// PAの指向性と鳴っているフィルは、reverb.paCoupling / fillCoupling で反映するときだけ、反映する値(lateEmission)をキーに入れる。
// サブの位置・極性・遅延・個別ゲインも、reverb.subCoupling で反映するときだけ入れる(lateSubEmission)。
// 残響は距離減衰を掛ける前の信号で駆動する(拡散音場のレベルは距離に依らないため)。
// 読むもの: 会場、reverb.preDelayMs / decayScale / highDampHz / low*(低域の残響) / high*(高域の残響) / buildUpMs・lowBuildUpMs(立ち上がり) /
// audienceDensity(観客吸音)、メイン・サブの鳴動有無、sub.*(有効有無・クロスオーバーはメインが鳴るならミュート時も保持、レベルはサブが鳴るときだけ)、
// 空気吸収の補正が有効なときだけ、補正EQ(メインの位置・会場で決まる)と spatial.airAbsorption、PAの出力。
// (reverb.mix / reverb.earlyMix はミックス段。reverb.ceilingHeightM / wallMaterial は初期反射と臨界距離)
func reverbKeyFor(pp *prepared, paKey string) string {
	p := pp.p
	mainOn := mainAudible(p)
	subOn := subsActive(p)
	subSoundOn := subAudible(p)
	emission := lateEmissionFor(p)
	if !mainOn && !subSoundOn && !emission.Active {
		return hashKey(paKey, "reverb-silent")
	}
	r := p.Reverb
	var sub struct {
		Active      bool
		MainOn      bool
		SubSoundOn  bool
		CrossoverHz float64
		LevelDb     float64
	}
	sub.Active = subOn
	sub.MainOn = mainOn
	sub.SubSoundOn = subSoundOn
	if subOn {
		sub.CrossoverHz = p.Sub.CrossoverHz
	}
	if subSoundOn {
		sub.LevelDb = p.Sub.LevelDb
	}
	// 空気吸収の補正(残響の励起に掛かる)は、有効なときだけキーに入れる(無効なら、スピーカー位置と吸収の倍率で再計算しない)
	comp, air := radiatedAirComp(p, pp.pr), 0.0
	if comp != (spatial.AirComp{}) {
		air = p.Spatial.AirAbsorption
	}
	return hashKey(paKey, p.Venue.Preset, r.PreDelayMs, r.DecayScale, r.HighDampHz,
		r.LowCoherence, r.LowDecayScale, r.LowLevelDb, r.LowCrossoverHz, r.HighDecayScale, r.HighDecayHz,
		r.BuildUpMs, r.LowBuildUpMs, r.AudienceDensity, sub, comp, air, emission, lateSubEmissionFor(p, pp.pr))
}

// fohReference は、サブの時間合わせと空気吸収の補正の基準点(現場のFOH: 客席の中央、奥行きの半分、耳の高さ)。
func fohReference(pr venue.Preset) [3]float64 {
	return venue.FOHReference(pr)
}

// subAlignDelays は、サブごとの追加の遅延(サンプル)。座席には依らず、会場とスピーカー・サブの位置で決まる。
func subAlignDelays(p project.Project, pr venue.Preset) []int {
	return venue.SubAlignDelays(p, pr, sampleRate)
}

// subsActive はサブウーファー経路が有効か(有効にしてあり、サブが1台以上ある)。
func subsActive(p project.Project) bool {
	return p.Sub.Enabled == "on" && len(p.Venue.Subs) > 0
}

// subPhysicalActive は物理サブモデルが有効か。
func subPhysicalActive(p project.Project) bool {
	return subsActive(p) && p.Sub.Model == project.SubModelPhysical
}

// subPhysicalTail は物理サブモデルによる最大尾長(サンプル数)。
func subPhysicalTail(pp *prepared) int {
	return venue.SubPhysicalTailSamples(pp.pr, pp.p, sampleRate)
}

// mixGains は、ミックスの3本(直接音・初期反射・後期残響)のゲイン(線形)。
// 3つは互いに独立に調整できる。
type mixGains struct{ direct, early, reverb float32 }

// mixGainsFor は、直接音・初期反射・後期残響のゲインを決める。
//
// 直接音: spatial.directLevelDb だけ(距離による大きさは、スピーカーごとの距離減衰で既に掛かっている)。
// 初期反射: reverb.earlyMix だけ(鏡像音源の物理振幅に対する倍率。直接音・後期残響とは独立)。
// 後期残響: 会場の物理的な値(臨界距離での直接音のエネルギー和)を基準にし、reverb.mix で補正する。
func mixGainsFor(p project.Project, pr venue.Preset) mixGains {
	dc := venue.CriticalDistanceFor(pr, p.Reverb)
	reverb := math.Sqrt(float64(len(p.Venue.Speakers))) * spatial.Gain(dc, p.Spatial.DistanceRolloff) * p.Reverb.Mix / venue.NominalMix
	return mixGains{
		direct: float32(dsp.DbToLin(p.Spatial.DirectLevelDb)),
		early:  float32(p.Reverb.EarlyMix),
		reverb: float32(reverb),
	}
}

// firstArrivalSamples は、リスナーに最初に届く直接音の伝搬遅延(サンプル)。
// 鳴っている系統のうち最も早いもの(フィルは delayMs 込み)を返す。
// 既存の標準動作(メインが鳴る場合はメイン・フィルだけ、サブのみの場合はサブも含める)を保ち、
// どれも鳴らないときは 0 を返す。
func firstArrivalSamples(p project.Project) int {
	pr, _ := venue.Get(p.Venue.Preset)
	return firstArrivalSamplesWithPreset(p, pr)
}

func firstArrivalSamplesWithPreset(p project.Project, pr venue.Preset) int {
	first := -1
	consider := func(n int) {
		if first < 0 || n < first {
			first = n
		}
	}
	mainOn := mainAudible(p)
	if mainOn {
		for _, s := range p.Venue.Speakers {
			_, _, d := spatial.Direction(p.Listener.X, p.Listener.Y, p.Listener.Z, p.Listener.YawDeg, s.X, s.Y, s.Z)
			consider(spatial.DelaySamples(d, sampleRate))
		}
	}
	// メインが鳴っていないときだけサブを到着時刻の候補に含める(フィル追加や既定状態でサブとの前後が入れ替わり残響がずれるのを防ぐ)
	if !mainOn && subAudible(p) {
		if subPhysicalActive(p) {
			params := venue.SubModelParamsFor(pr, p, sampleRate)
			for _, u := range params.Subs {
				_, _, d := spatial.Direction(p.Listener.X, p.Listener.Y, p.Listener.Z, p.Listener.YawDeg, u.X, u.Y, u.Z)
				consider(spatial.DelaySamples(d, sampleRate) + max(u.ExtraDelaySamp, 0))
			}
		} else {
			extra := subAlignDelays(p, pr)
			for i, s := range p.Venue.Subs {
				_, _, d := spatial.Direction(p.Listener.X, p.Listener.Y, p.Listener.Z, p.Listener.YawDeg, s.X, s.Y, s.Z)
				consider(spatial.DelaySamples(d, sampleRate) + max(extra[i], 0))
			}
		}
	}
	for _, f := range p.Venue.Fills {
		if !fillAudible(p.Venue, f) {
			continue
		}
		_, _, d := spatial.Direction(p.Listener.X, p.Listener.Y, p.Listener.Z, p.Listener.YawDeg, f.X, f.Y, f.Z)
		consider(spatial.DelaySamples(d, sampleRate) + fillDelaySamples(f.DelayMs, sampleRate))
	}
	return max(first, 0)
}

// master はラウドネスを目標値に合わせ、トゥルーピークリミッタで仕上げる(buf 全体をその場で)。
// 先行プレビューの窓が曲全体のときに使う。曲全体の書き出し・プレビューは masterPass(流し処理)。
func master(buf [][]float32, sr int, o project.Output) {
	lufs := dsp.IntegratedLUFS(buf, sr)
	if !math.IsInf(lufs, 0) && !math.IsNaN(lufs) {
		g := float32(dsp.DbToLin(o.TargetLufs - lufs))
		for _, ch := range buf {
			for i := range ch {
				ch[i] *= g
			}
		}
	}
	dsp.TruePeakLimit(buf, sr, o.CeilingDbTp)
}
