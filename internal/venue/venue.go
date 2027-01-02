// Package venue は会場プリセット(部屋の寸法・スピーカー既定位置・残響の既定値)と、
// 会場IRの生成を持つ。
//
// 会場IRは実測IR(OpenAIRなど)の同梱が素材ごとのライセンス確認待ちのため、
// 当面はプリセットごとの残響時間から合成する(指数減衰する無相関の左右ノイズ)。
package venue

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"sync"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
)

// Preset は会場1つぶんの定義。
type Preset struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	WidthM          float64           `json:"widthM"`  // 客席側の横幅(x は ±WidthM/2)
	DepthM          float64           `json:"depthM"`  // ステージ中央から客席最後方までの距離(y は 0〜DepthM)
	HeightM         float64           `json:"heightM"` // 天井高(m)。野外など天井がない会場は 0
	WallMaterial    string            `json:"wallMaterial"`
	AudienceDensity float64           `json:"audienceDensity"`
	Speakers        []project.Speaker `json:"speakers"`
	Subs            []project.Speaker `json:"subs"`
	PA              project.PASetup   `json:"pa"`       // メインPAの種類と開き方の既定値
	SubSetup        project.SubSetup  `json:"subSetup"` // サブの音響モデルと時間合わせ(Subs の極性・遅延と組)
	Reverb          project.Reverb    `json:"reverb"`   // 残響パラメーターの既定値
	RT60Sec         float64           `json:"rt60Sec"`  // 会場IRの残響時間(decayScale=1)
	// VolumeM3 は会場の容積(m³)、Q はPAの指向係数(無指向で1。ホーンやラインアレイで約10)。
	// 臨界距離(直接音と残響が同じ大きさになる距離)を決める。
	VolumeM3 float64 `json:"volumeM3"`
	Q        float64 `json:"q"`
}

var presets = []Preset{
	{ID: "club", Name: "クラブ", WidthM: 8, DepthM: 10, HeightM: 3.5,
		WallMaterial: "concrete", AudienceDensity: 0.7,
		Speakers: aimedSpeakers(2, 2, 5, -5),
		Subs:     subs(1.2),
		SubSetup: project.ClassicSubSetup(),
		PA:       project.OmniPASetup(),
		Reverb:   reverbWithRoom(5, 9000, 1, 0, 0.8, 0.25, 3.5, "concrete", 0.7),
		RT60Sec:  0.35,
		VolumeM3: 280, Q: 10},
	{ID: "livehouse", Name: "ライブハウス", WidthM: 12, DepthM: 14, HeightM: 5.0,
		WallMaterial: "curtain", AudienceDensity: 0.8,
		Speakers: aimedSpeakers(3, 2.5, 5, -5),
		Subs:     subs(2),
		SubSetup: project.ClassicSubSetup(),
		PA:       project.OmniPASetup(),
		Reverb:   reverbWithRoom(8, 7000, 1, 0, 0.75, 0.25, 5.0, "curtain", 0.8),
		RT60Sec:  0.5,
		VolumeM3: 840, Q: 10},
	{ID: "hall", Name: "ホール", WidthM: 30, DepthM: 40, HeightM: 12.0,
		WallMaterial: "wood", AudienceDensity: 0.7,
		Speakers: aimedSpeakers(7, 6, 5, -28),
		Subs:     project.CardioidSubs(7.5, 0.42),
		SubSetup: project.CardioidSubSetup(),
		PA:       lineArrayPA(42, 1.8),
		Reverb:   reverbWithRoom(25, 6500, 1, 0, 0.65, 0.25, 12.0, "wood", 0.7),
		RT60Sec:  1.8,
		VolumeM3: 14400, Q: 10},
	{ID: "arena", Name: "アリーナ", WidthM: 80, DepthM: 70, HeightM: 25.0,
		WallMaterial: "concrete", AudienceDensity: 0.8,
		Speakers: aimedSpeakers(12, 8, 5, -27),
		Subs:     project.CardioidSubs(10, 2.89),
		SubSetup: project.CardioidSubSetup(),
		PA:       lineArrayPA(38, 1.5),
		Reverb:   arenaReverb(),
		RT60Sec:  2.8,
		VolumeM3: 140000, Q: 10},
	{ID: "outdoor", Name: "野外フェス", WidthM: 100, DepthM: 120, HeightM: 0,
		WallMaterial: "outdoor", AudienceDensity: 0.6,
		Speakers: aimedSpeakers(10, 6, 5, -5),
		Subs:     project.CardioidSubs(10, 0),
		SubSetup: project.CardioidSubSetup(),
		PA:       project.OmniPASetup(),
		Reverb:   reverbWithRoom(90, 7000, 1.0, 0, 0.8, 0.3, 0, "outdoor", 0.6),
		RT60Sec:  0.7,
		VolumeM3: 1000000, Q: 10},
	{ID: "dome", Name: "ドーム", WidthM: 120, DepthM: 100, HeightM: 50.0,
		WallMaterial: "membrane", AudienceDensity: 0.8,
		Speakers: aimedSpeakers(18, 14, 5, -31),
		Subs:     project.CardioidSubs(10, 10),
		SubSetup: project.CardioidSubSetup(),
		PA:       lineArrayPA(44, 2),
		Reverb:   reverbWithRoom(70, 5500, 1, 0, 0.55, 0.25, 50.0, "membrane", 0.8),
		RT60Sec:  3.8,
		VolumeM3: 600000, Q: 10},
}

// subs はステージ前の床の左右(中心から ±x m)に置く2発のサブウーファー。
func subs(x float64) []project.Speaker {
	return []project.Speaker{{ID: "SubL", X: -x, Y: 1, Z: 0.3}, {ID: "SubR", X: x, Y: 1, Z: 0.3}}
}

// NominalMix は reverb.mix の基準値。この値のとき、残響のレベルは会場の物理的な値(臨界距離で直接音と同じ大きさ)になる。
// 会場ごとの残響の多さの違いは、容積・残響時間・指向係数から決まる臨界距離で表すので、
// 会場プリセットの既定値はすべてこの値にする。reverb.mix は、その上の補正(0で無し、1で約+9 dB)になる。
const NominalMix = 0.35

// CriticalDistanceM は臨界距離(m): 直接音と残響の大きさが等しくなる、スピーカーからの距離。
// 0.057·√(Q·V / RT60)(Sabineの式から。V は容積、RT60 は残響時間、Q は指向係数)。
// decayScale で残響を長くすると臨界距離は短くなる(残響が相対的に増える)。
func CriticalDistanceM(pr Preset, decayScale float64) float64 {
	return 0.057 * math.Sqrt(pr.Q*pr.VolumeM3/(pr.RT60Sec*math.Max(decayScale, 0.05)))
}

// EffectiveVolumeM3 は現在の天井高を反映した実効容積(m³)。野外または天井高0以下ならプリセットの容積を使う。
func EffectiveVolumeM3(pr Preset, r project.Reverb) float64 {
	if r.CeilingHeightM > 0 && r.WallMaterial != "outdoor" && pr.WallMaterial != "outdoor" {
		return pr.WidthM * pr.DepthM * r.CeilingHeightM
	}
	return pr.VolumeM3
}

// CriticalDistanceFor は天井高と観客密度による実効容積・残響時間を反映した臨界距離(m)。
func CriticalDistanceFor(pr Preset, r project.Reverb) float64 {
	vol := EffectiveVolumeM3(pr, r)
	rt := pr.RT60Sec * math.Max(r.DecayScale, 0.05) * AudienceRTScale(r.AudienceDensity)
	return 0.057 * math.Sqrt(pr.Q*vol/math.Max(rt, 0.05))
}

func reverbWithRoom(preDelayMs, highDampHz, lowDecayScale, lowLevelDb, highDecayScale, earlyMix, ceilingH float64, wallMat string, density float64) project.Reverb {
	return project.Reverb{
		Mix: NominalMix, PreDelayMs: preDelayMs, DecayScale: 1, HighDampHz: highDampHz,
		LowCoherence: 1, LowDecayScale: lowDecayScale, LowLevelDb: lowLevelDb, LowCrossoverHz: 250,
		HighDecayScale: highDecayScale, HighDecayHz: 4000,
		EarlyMix: earlyMix, EarlyOrder: 2, CeilingHeightM: ceilingH, WallMaterial: wallMat, AudienceDensity: density,
		PaCoupling: 1, SubCoupling: 1,
	}
}

// arenaReverb はアリーナの残響。新規プロジェクトの既定の会場なので、聴いて決めた値(残響量を基準値より少し控えめに、
// プリディレイを短く、高域ダンプを高く、立ち上がりを付け、初期反射と低域の残響を抑える)にしている。新規プロジェクトの残響(params の表の既定値)と一致させる。
func arenaReverb() project.Reverb {
	r := reverbWithRoom(25, 9700, 1, 0, 0.6, 0.25, 25.0, "concrete", 0.8)
	r.Mix = 0.31
	r.BuildUpMs, r.LowBuildUpMs = 20, 25
	return r
}

// lineArrayPA は詳細ラインアレイのメインPA。開き角と下段への集中は、標準配置に角度の提案(render.SuggestArray)を
// 適用した値で、スピーカーの傾き(Speakers の AimTiltDeg)と組になる。アリーナの値は新規プロジェクトの既定値(params の表)と一致させる。
func lineArrayPA(splayDeg, curve float64) project.PASetup {
	a := project.OmniPASetup()
	a.PaDirectivity, a.ArraySplayDeg, a.ArrayCurve = "line-array-detailed", splayDeg, curve
	return a
}

func aimedSpeakers(x, z, toeInDeg, tiltDeg float64) []project.Speaker {
	return []project.Speaker{
		{ID: "L", X: -x, Y: 0, Z: z, AimYawDeg: -toeInDeg, AimTiltDeg: tiltDeg},
		{ID: "R", X: x, Y: 0, Z: z, AimYawDeg: toeInDeg, AimTiltDeg: tiltDeg},
	}
}

// List は会場プリセット一覧(コピー)を返す。
func List() []Preset {
	out := make([]Preset, len(presets))
	for i, p := range presets {
		p.Speakers = append([]project.Speaker(nil), p.Speakers...)
		p.Subs = append([]project.Speaker(nil), p.Subs...)
		out[i] = p
	}
	return out
}

func Get(id string) (Preset, bool) {
	for _, p := range List() {
		if p.ID == id {
			return p, true
		}
	}
	return Preset{}, false
}

// Apply は会場を切り替える。venue.speakers・venue.subs・reverb.* とPAの種類・開き方(PASetup)をプリセットの値で上書きし、
// sub.alignment を foh に戻し、会場依存の fills・ミュート・Solo を空・解除に戻し、
// リスナー位置を部屋の範囲内に収めたプロジェクトを返す。
func Apply(p project.Project, id string) (project.Project, error) {
	pr, ok := Get(id)
	if !ok {
		return p, fmt.Errorf("venue: unknown preset %q", id)
	}
	p = p.Clone()
	p.Venue.Preset = id
	p.Venue.Speakers = pr.Speakers
	p.Venue.Subs = pr.Subs
	p.Venue.Fills = nil
	p.Venue.MainMuted = false
	p.Venue.SubMuted = false
	p.Venue.Solo = project.SoloNone
	p.Reverb = pr.Reverb
	p.Spatial.SetPASetup(pr.PA)
	p.Sub.SetSubSetup(pr.SubSetup)
	p.Listener.X = math.Min(math.Max(p.Listener.X, -pr.WidthM/2), pr.WidthM/2)
	p.Listener.Y = math.Min(math.Max(p.Listener.Y, 0), pr.DepthM)
	return p, nil
}

// 会場IRの形を決める定数。
const (
	ln1000       = 6.907755278982137 // ln(10^3): 60dB 減衰
	irTailMargin = 1.1               // 減衰が -66dB に達するまで生成
	irFadeInMs   = 3.0               // 立ち上がりのクリックを避ける
)

// MaxDistanceM は、この会場の中でスピーカーとリスナーが離れうる最大の距離(m)の上限。
// 客席の端からステージの反対側の端まで(横幅の全体 × 奥行き + ステージ分)と、スピーカーの高さを見込む。
// 伝搬遅延で出力が伸びる長さの上限(各段の出力長の固定)に使う。
func MaxDistanceM(pr Preset) float64 {
	const stageDepthM, maxHeightM = 6, 30
	return math.Sqrt(pr.WidthM*pr.WidthM + (pr.DepthM+stageDepthM)*(pr.DepthM+stageDepthM) + maxHeightM*maxHeightM)
}

// IRSeconds は BuildIR が作る会場IRの長さ(秒、プリディレイを含む)。
// 低域の残響が中高域より長いとき(lowDecayScale > 1)は、そちらに合わせる。
func IRSeconds(pr Preset, r project.Reverb) float64 {
	return pr.RT60Sec*r.DecayScale*math.Max(1, r.LowDecayScale)*irTailMargin + r.PreDelayMs*1e-3
}

// highDecayStages は、高域の残響が中域から highDecayScale 倍まで短くなる過程の段数(1オクターブを分けた数)。
const highDecayStages = 3

// 高域の残響時間の節点は、highHz から1オクターブを highDecayStages 等分した highDecayStages+1 点
// (highHz·2^(k/highDecayStages))。節点 k の残響時間は 中域の highScale^(k/highDecayStages) 倍
// (k=0 が1倍、最後が highScale 倍)。

// highDecayPos は周波数 f(Hz)の、節点の並びの上での位置(0〜highDecayStages)。
// f が最初の節点(highHz)以下なら 0、最後の節点(highHz の2倍)以上なら highDecayStages。
func highDecayPos(f, highHz float64) float64 {
	u := 0.0
	if f > 0 {
		u = math.Log2(f/highHz) * highDecayStages
	}
	return math.Min(math.Max(u, 0), highDecayStages)
}

// nodeWeight は位置 u での節点 k の重み(0〜1)。隣の節点まで直線で下がる三角形で、どの u でも全節点の合計は1。
func nodeWeight(u float64, k int) float64 { return math.Max(0, 1-math.Abs(u-float64(k))) }

// irFFTLen は、長さ n の雑音を周波数領域で分けるときのFFT長(n 以上の2のべき乗)。
// gonum の FFT は大きな素因数を含む長さで極端に遅くなるので、2のべき乗にそろえる。
func irFFTLen(n int) int {
	N := 1
	for N < n {
		N <<= 1
	}
	return N
}

// splitByNodes は x(長さ N = 2のべき乗)を周波数領域でゼロ位相の重み(nodeWeight)ごとの成分に分け、
// 各成分の先頭 n サンプルを返す。pos[b] は bin b の highDecayPos。最後の成分は x から他の成分を引いて作る
// (成分の和は x と一致する)。循環畳み込みになるが、x は定常な雑音なので端の影響はない。
func splitByNodes(x []float32, pos []float64, n int) [][]float32 {
	N := len(x)
	fft := fourier.NewFFT(N) // ゴルーチンごとに作る(gonum のFFTはゴルーチン安全でない)
	buf := make([]float64, N)
	for i, v := range x {
		buf[i] = float64(v)
	}
	X := fft.Coefficients(nil, buf)
	rest := append([]float64(nil), buf[:n]...)
	Y := make([]complex128, len(X))
	out := make([][]float32, highDecayStages+1)
	for k := 0; k < highDecayStages; k++ { // 最後の節点は引き算で作る
		for b := range X {
			Y[b] = X[b] * complex(nodeWeight(pos[b], k), 0)
		}
		fft.Sequence(buf, Y) // buf を出力に使い回す(正規化されていないので N で割る)
		band := make([]float32, n)
		for i := range band {
			v := buf[i] / float64(N)
			band[i] = float32(v)
			rest[i] -= v
		}
		out[k] = band
	}
	last := make([]float32, n)
	for i, v := range rest {
		last[i] = float32(v)
	}
	out[highDecayStages] = last
	return out
}

// IRの正規化に使う中域の範囲(Hz)。高域ダンプ(2 kHz以上)と低域の残響(境界250 Hz以下)の影響を受けにくい帯域。
const (
	normBandLoHz = 600
	normBandHiHz = 1400
)

// midBandEnergy は、左右のIRの中域(normBandLoHz〜normBandHiHz)のエネルギーの合計。
func midBandEnergy(ir [][]float32, fs float64) float64 {
	total := 0.0
	for _, ch := range ir {
		x := append([]float32(nil), ch...)
		dsp.LR4HighPass(x, fs, normBandLoHz)
		dsp.LR4LowPass(x, fs, normBandHiHz)
		for _, v := range x {
			total += float64(v) * float64(v)
		}
	}
	return total
}

// normBandTarget は、チャンネルあたりのエネルギー1の白色IRが、中域に持つエネルギー(帯域幅 / ナイキスト周波数)。
func normBandTarget(fs float64) float64 {
	return (normBandHiHz - normBandLoHz) / (fs / 2)
}

// buildUpEnvelope は、残響の立ち上がりの振幅の包絡(長さ ms のぶん。0 から 1 へ sin² で上がる)。
// 実際の会場の残響は、まばらな初期反射から密な拡散音へ育つので、直達音の直後から最大のレベルでは始まらない。
// 合成IRは先頭から密なノイズなので、立ち上がりを付けないと、アタックの直後に残響の塊がかぶさり
// (特に長く大きい低域)、音の頭が濁る。0 以下なら nil(包絡なし)。
func buildUpEnvelope(ms float64, sr int) []float32 {
	m := int(ms * 1e-3 * float64(sr))
	if m <= 0 {
		return nil
	}
	w := make([]float32, m)
	for i := range w {
		s := math.Sin(math.Pi / 2 * float64(i) / float64(m))
		w[i] = float32(s * s)
	}
	return w
}

// BuildIR は会場IR(左右)を作る。r.DecayScale で残響の長さ、r.HighDampHz で高域ダンプ、
// r.PreDelayMs でプリディレイを決める。
//
// 低域(r.LowCrossoverHz 以下)は中高域と別に作る:
//   - 左右の相関 r.LowCoherence: 自然な拡散音場は、耳の間隔が波長より小さい低域では左右の残響が
//     ほぼ同じ信号になる(500 Hz 以下で相関が高い)。独立なノイズだけだと低域まで左右バラバラになり、
//     低音の余韻が軽く広がって重さが出ない。右耳の低域を「左と同じ成分 + 独立な成分」で作り、
//     相関を LowCoherence にする(1 で左右同じ)
//   - 残響の長さ r.LowDecayScale: 実際の会場は低域ほど長く残る
//   - レベル r.LowLevelDb
//
// 立ち上がり(r.BuildUpMs は中高域、r.LowBuildUpMs は低域)を付けると、プリディレイの後の頭がその時間をかけて
// 0 から積み上がる(buildUpEnvelope)。正規化は立ち上がりを掛ける前のIRで決めるので、尾のレベルは変わらない。
//
// 中域のエネルギー密度をそろえる(上のIR正規化の説明を参照)ので、残響の長さ・高域ダンプ・低域の残響を変えても、
// 残響の中域のレベルは変わらない。
func BuildIR(pr Preset, r project.Reverb, sr int) [][]float32 {
	rtMain := pr.RT60Sec * r.DecayScale
	rtLow := rtMain * r.LowDecayScale
	n := int(math.Max(rtMain, rtLow) * irTailMargin * float64(sr))
	pre := int(r.PreDelayMs * 1e-3 * float64(sr))
	fade := max(int(irFadeInMs*1e-3*float64(sr)), 1)
	fs := float64(sr)

	h := fnv.New64a()
	h.Write([]byte(pr.ID))
	seed := int64(h.Sum64())
	// 左右それぞれの独立な白色ノイズを、低域(LR4)と中高域に分け、中高域は周波数領域のゼロ位相の重み
	// (対数周波数で隣の節点まで直線で下がる三角形。どの周波数でも重みの合計は1)で節点ごとの成分に分ける。
	// 節点は HighDecayHz から1オクターブを3等分した4点で、節点 k の成分に残響時間 HighDecayScale^(k/3) 倍の減衰を
	// 掛けて足す。減衰が掛かる前の和は元の中高域そのもの(振幅も位相も平坦)で、周波数ごとの残響時間は節点の間で
	// 滑らかにつながる。LR4 を多段に分けて足すと、上の境界の位相が下の帯域に掛からず、境界付近で打ち消し合って
	// 穴が空く(v1.3.1 までの不具合)。
	N := irFFTLen(n)
	pos := make([]float64, N/2+1) // bin ごとの節点の位置(左右で共有)
	for b := range pos {
		pos[b] = highDecayPos(float64(b)*fs/float64(N), r.HighDecayHz)
	}
	var low [2][]float32
	var bands [2][][]float32 // [チャンネル][節点][サンプル]。節点0が中域、最後が highHz の2倍より上
	var wg sync.WaitGroup
	for c := 0; c < 2; c++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed + int64(c)*7919))
			noise := make([]float32, N) // 先頭 n は従来と同じ乱数列(低域の成分は従来とサンプル単位で同じ)
			for i := range noise {
				noise[i] = float32(rng.Float64()*2 - 1)
			}
			low[c] = append([]float32(nil), noise[:n]...)
			dsp.LR4LowPass(low[c], fs, r.LowCrossoverHz)
			dsp.LR4HighPass(noise, fs, r.LowCrossoverHz)
			bands[c] = splitByNodes(noise, pos, n)
		}()
	}
	wg.Wait()
	// 節点ごとの残響時間(中域を1として、段階的に highScale へ)
	highScale := math.Min(math.Max(r.HighDecayScale, 0.05), 1)
	bandRT := make([]float64, highDecayStages+1)
	for j := range bandRT {
		bandRT[j] = rtMain * math.Pow(highScale, float64(j)/highDecayStages)
	}
	// 右の低域 = c × 左の低域 + √(1-c²) × 右の独立な低域(どちらも同じ強さなので、相関は c になる)
	c := math.Min(math.Max(r.LowCoherence, 0), 1)
	for i := range low[1] {
		low[1][i] = float32(c*float64(low[0][i]) + math.Sqrt(1-c*c)*float64(low[1][i]))
	}

	gLow := dsp.DbToLin(r.LowLevelDb)
	// 中高域と低域は別々の配列に作る(立ち上がりの長さが違うので、正規化を決めてから別々に掛けて足す)
	var mainIR, lowIR [2][]float32
	for ch := range mainIR {
		ir := make([]float32, pre+n)
		for j, band := range bands[ch] { // 中高域: 帯域ごとの残響時間の減衰
			k := -ln1000 / (bandRT[j] * fs)
			for i := 0; i < n; i++ {
				env := math.Exp(k * float64(i))
				if i < fade {
					env *= float64(i) / float64(fade)
				}
				ir[pre+i] += float32(float64(band[i]) * env)
			}
		}
		lo := make([]float32, pre+n)
		kLow := -ln1000 / (rtLow * fs) // 低域
		for i := 0; i < n; i++ {
			env := math.Exp(kLow * float64(i))
			if i < fade {
				env *= float64(i) / float64(fade)
			}
			lo[pre+i] = float32(gLow * float64(low[ch][i]) * env)
		}
		dsp.LowPass(fs, r.HighDampHz).Process(ir)
		dsp.LowPass(fs, r.HighDampHz).Process(lo)
		mainIR[ch], lowIR[ch] = ir, lo
	}
	out := make([][]float32, 2)
	for ch := range out {
		out[ch] = make([]float32, pre+n)
		for i := range out[ch] {
			out[ch][i] = mainIR[ch][i] + lowIR[ch][i]
		}
	}
	// 中域(normBandLoHz〜normBandHiHz)のエネルギー密度が、エネルギー1の白色IRと同じになるようにそろえる。
	// 全体のエネルギーでそろえると、高域ダンプで高域を削るほど中域が持ち上がり、低域のレベルを上げるほど
	// 中域が下がってしまう(つまみが直感どおりに効かない)。中域を基準にすれば、高域ダンプ・低域の残響
	// ・残響の長さは、残響の中域のレベルを変えずに、それぞれの帯域だけを変える。
	// 正規化は立ち上がりを掛ける前のIRで決める(立ち上がりは頭を削るだけで、尾のレベルを持ち上げない)
	g := float32(1)
	if e := midBandEnergy(out, fs) / float64(len(out)); e > 0 {
		g = float32(math.Sqrt(normBandTarget(fs) / e))
	}
	bu, buLow := buildUpEnvelope(r.BuildUpMs, sr), buildUpEnvelope(r.LowBuildUpMs, sr)
	for ch := range out {
		for i := range out[ch] {
			wm, wl := float32(1), float32(1)
			if j := i - pre; j >= 0 && j < len(bu) {
				wm = bu[j]
			}
			if j := i - pre; j >= 0 && j < len(buLow) {
				wl = buLow[j]
			}
			if wm == 1 && wl == 1 {
				out[ch][i] *= g
			} else {
				out[ch][i] = (mainIR[ch][i]*wm + lowIR[ch][i]*wl) * g
			}
		}
	}
	return out
}
