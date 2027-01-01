package render

import (
	"fmt"
	"math"
	"sort"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

const (
	// DefaultFrontFillTargetRelDb は DefaultFrontFills・音量提案で使うフィルの目標レベル差(dB、基準メイン比)。
	DefaultFrontFillTargetRelDb = -3.0
	// defaultFrontFillFallbackGainDb はメインが空などで音量提案できないときの予備ゲイン(dB)。
	defaultFrontFillFallbackGainDb = -6.0
)

// fillGainBandsHz は SuggestFillGain で平均する 1〜4 kHz の 1/3 オクターブ中心周波数。
var fillGainBandsHz = []float64{1000, 1250, 1600, 2000, 2500, 3150, 4000}

// FillGainSuggestion はフィルの共通ゲイン提案の結果。
type FillGainSuggestion struct {
	GainDb                 float64      `json:"gainDb"`                 // 提案する共通 gainDb (-40..12)
	RawGainDb              float64      `json:"rawGainDb"`              // クランプ前のゲイン(dB)
	Capped                 bool         `json:"capped"`                 // 範囲外で丸めたか
	TargetRelDb            float64      `json:"targetRelDb"`            // 指定された目標レベル差(dB)
	MainDb                 float64      `json:"mainDb"`                 // 代表席・1〜4kHz平均のメイン合計(dB)
	CenterMainDb           float64      `json:"centerMainDb"`           // 客席中央・1〜4kHz平均のメイン全台合計(dB)
	FillZeroDb             float64      `json:"fillZeroDb"`             // gainDb=0 時のフィル合計(dB)
	FillMinusMainDb        float64      `json:"fillMinusMainDb"`        // 代表席でのフィルとメインの差(dB、提案ゲイン適用後)
	CurrentFillMinusMainDb float64      `json:"currentFillMinusMainDb"` // 代表席での現在の各フィル音量(個別ミュート除外)での合計とメインの差(dB)
	HasCurrentFillDb       bool         `json:"hasCurrentFillDb"`       // 個別ミュートされていないフィルが1台以上あるか
	Points                 [][3]float64 `json:"points"`                 // 計算に使った代表席
	BandsHz                []float64    `json:"bandsHz"`                // 計算に使った 1/3 オクターブ中心周波数
}

// DefaultSideArrayTargetRelDb は DefaultSideArrays・音量提案で使うサイドアレイの目標レベル差(dB、基準メイン比)。
const DefaultSideArrayTargetRelDb = -3.0

// DefaultDelayTargetRelDb は DefaultDelaySpeakers・音量提案で使うディレイスピーカーの目標レベル差(dB、基準メイン比)。
// 後方が客席中央より大きくならず、音がステージから来る感覚を保てるように、ほかの補助より控えめにする。
const DefaultDelayTargetRelDb = -6.0

// fillGainRefPointsFor は種類ごとの音量提案の代表席を返す。
func fillGainRefPointsFor(pr venue.Preset, kind string, fills []project.Fill) [][3]float64 {
	switch kind {
	case project.FillKindSide:
		return venue.SideArrayRefPoints(pr, fills)
	case project.FillKindDelay:
		return venue.DelayRefPoints(pr, fills)
	}
	return fillGainRefPoints(pr, fills)
}

// fillGainRefPoints は代表席(各フィルの正面と隣接フィル間の中央線、奥行きは 5 m と前方 15% の小さいほう、高さ 1.2 m)を返す。
func fillGainRefPoints(pr venue.Preset, fills []project.Fill) [][3]float64 {
	if len(fills) == 0 {
		return nil
	}
	xs := make([]float64, len(fills))
	for i, f := range fills {
		xs[i] = f.X
	}
	sort.Float64s(xs)
	uniq := xs[:0]
	for _, x := range xs {
		if len(uniq) == 0 || x-uniq[len(uniq)-1] > 1e-6 {
			uniq = append(uniq, x)
		}
	}
	pts := make([][3]float64, 0, len(uniq)*2-1)
	for i, x := range uniq {
		pts = append(pts, venue.DefaultFrontFillRefPoint(pr, project.Fill{X: x}))
		if i+1 < len(uniq) {
			mid := (x + uniq[i+1]) * 0.5
			pts = append(pts, venue.DefaultFrontFillRefPoint(pr, project.Fill{X: mid}))
		}
	}
	return pts
}

// SuggestFillGain は全フロントフィルに共通のゲイン(dB)を提案する(SuggestFillGainFor の front)。
func SuggestFillGain(p project.Project, pr venue.Preset, targetRelDb float64) (FillGainSuggestion, error) {
	return SuggestFillGainFor(p, pr, project.FillKindFront, targetRelDb)
}

// SuggestFillGainFor は種類 kind の補助スピーカー全台に共通のゲイン(dB)を提案する。ほかの種類の補助は計算に入れない。
// 代表席は、front ではフィル間の中央線と各フィルの正面(奥行きは 5 m と客席の前方 15% の小さいほう)、
// side では客席の左右端寄り(venue.SideArrayRefPoints)、delay では各スピーカーの後ろ側の席(venue.DelayRefPoints)。耳の高さはどれも 1.2 m。代表席で、
// 1〜4 kHz の 1/3 オクターブ帯域の平均パワーについて、フィルの合計が
// 「代表席でのメインの合計 + targetRelDb」と「客席中央でのメイン全台の合計 + targetRelDb」の大きいほうに
// なるように決める(計算は main_heatmap.go と同じ spatial.DirectBandModel / uncorrelated 規則、
// LR4・遅延・入力重み込み)。範囲外(-40..12 dB)は丸めて Capped=true を返す。
// 結果はリスナー位置(p.Listener)やミュート・Solo に依らない。
func SuggestFillGainFor(p project.Project, pr venue.Preset, kind string, targetRelDb float64) (FillGainSuggestion, error) {
	p = p.Clone()
	p.Normalize()
	if kind != project.FillKindFront && kind != project.FillKindSide && kind != project.FillKindDelay {
		return FillGainSuggestion{}, fmt.Errorf("render: unknown fill kind %q", kind)
	}
	p.Venue.Fills = project.FillsOfKind(p.Venue.Fills, kind)
	if !isFinite(targetRelDb) {
		return FillGainSuggestion{}, fmt.Errorf("render: invalid targetRelDb %v", targetRelDb)
	}
	if len(p.Venue.Speakers) == 0 {
		return FillGainSuggestion{}, fmt.Errorf("render: no main speakers for fill gain suggestion")
	}
	if len(p.Venue.Fills) == 0 {
		return FillGainSuggestion{}, fmt.Errorf("render: no fills for fill gain suggestion")
	}

	pts := fillGainRefPointsFor(pr, kind, p.Venue.Fills)
	centerPt := [3]float64{0, pr.DepthM * 0.5, 1.2}
	pZero := p.Clone()
	for i := range pZero.Venue.Fills {
		pZero.Venue.Fills[i].GainDb = 0
	}
	var unmutedFills []project.Fill
	for _, f := range p.Venue.Fills {
		if !f.Muted {
			unmutedFills = append(unmutedFills, f)
		}
	}
	var pCur project.Project
	if len(unmutedFills) > 0 {
		pCur = p.Clone()
		pCur.Venue.Fills = unmutedFills
	}

	sumMain, sumFill0, sumFillCur, sumCenterMain := 0.0, 0.0, 0.0, 0.0
	for _, hz := range fillGainBandsHz {
		_, mainCtx, err := prepareMainHeatmapWithPreset(p, pr, MainHeatmapRequest{
			Hz:           hz,
			SpeakerIndex: -1,
			Target:       MainTargetMain,
			Signal:       MainSignalUncorrelated,
		})
		if err != nil {
			return FillGainSuggestion{}, err
		}
		_, fillCtx, err := prepareMainHeatmapWithPreset(pZero, pr, MainHeatmapRequest{
			Hz:           hz,
			SpeakerIndex: -1,
			Target:       MainTargetFill,
			Signal:       MainSignalUncorrelated,
		})
		if err != nil {
			return FillGainSuggestion{}, err
		}
		mainBufs := mainCtx.newWorkerBufs()
		fillBufs := fillCtx.newWorkerBufs()
		for _, pt := range pts {
			pm, _ := mainCtx.evalPointPowers(pt[0], pt[1], pt[2], &mainBufs)
			pf, _ := fillCtx.evalPointPowers(pt[0], pt[1], pt[2], &fillBufs)
			if isFinite(pm) && pm > 0 {
				sumMain += pm
			}
			if isFinite(pf) && pf > 0 {
				sumFill0 += pf
			}
		}
		if len(unmutedFills) > 0 {
			_, curCtx, err := prepareMainHeatmapWithPreset(pCur, pr, MainHeatmapRequest{
				Hz:           hz,
				SpeakerIndex: -1,
				Target:       MainTargetFill,
				Signal:       MainSignalUncorrelated,
			})
			if err != nil {
				return FillGainSuggestion{}, err
			}
			curBufs := curCtx.newWorkerBufs()
			for _, pt := range pts {
				pf, _ := curCtx.evalPointPowers(pt[0], pt[1], pt[2], &curBufs)
				if isFinite(pf) && pf > 0 {
					sumFillCur += pf
				}
			}
		}
		pc, _ := mainCtx.evalPointPowers(centerPt[0], centerPt[1], centerPt[2], &mainBufs)
		if isFinite(pc) && pc > 0 {
			sumCenterMain += pc
		}
	}

	denom := float64(len(pts) * len(fillGainBandsHz))
	meanMain := sumMain / denom
	meanFill0 := sumFill0 / denom
	meanCenterMain := sumCenterMain / float64(len(fillGainBandsHz))
	if meanMain <= 0 || !isFinite(meanMain) {
		return FillGainSuggestion{}, fmt.Errorf("render: main power is zero at fill reference points")
	}
	if meanFill0 <= 0 || !isFinite(meanFill0) {
		return FillGainSuggestion{}, fmt.Errorf("render: fill power is zero at fill reference points")
	}

	mainDb := 10 * math.Log10(meanMain)
	centerMainDb := mainDb
	if meanCenterMain > 0 && isFinite(meanCenterMain) {
		centerMainDb = 10 * math.Log10(meanCenterMain)
	}
	targetMainDb := math.Max(mainDb, centerMainDb)
	fillZeroDb := 10 * math.Log10(meanFill0)
	rawDb := (targetMainDb + targetRelDb) - fillZeroDb
	out := FillGainSuggestion{
		RawGainDb:    rawDb,
		TargetRelDb:  targetRelDb,
		MainDb:       mainDb,
		CenterMainDb: centerMainDb,
		FillZeroDb:   fillZeroDb,
		Points:       pts,
		BandsHz:      append([]float64(nil), fillGainBandsHz...),
	}
	if len(unmutedFills) > 0 {
		meanFillCur := sumFillCur / denom
		if meanFillCur > 0 && isFinite(meanFillCur) {
			out.CurrentFillMinusMainDb = 10*math.Log10(meanFillCur) - mainDb
			out.HasCurrentFillDb = true
		}
	}
	switch {
	case rawDb < project.FillGainMinDb:
		out.GainDb = project.FillGainMinDb
		out.Capped = true
	case rawDb > project.FillGainMaxDb:
		out.GainDb = project.FillGainMaxDb
		out.Capped = true
	default:
		out.GainDb = rawDb
	}
	out.FillMinusMainDb = (fillZeroDb + out.GainDb) - mainDb
	return out, nil
}

// DefaultFrontFills は現在のプロジェクト p(PA 指向性・距離減衰・空気吸収・スピーカー位置)と
// 会場プリセット pr に対するフロントフィルの初期配置を返す。
// 配置と遅延は venue.DefaultFrontFillLayout と同じ(offsetMs=5 ms)で、
// 全フィル共通のゲインには SuggestFillGain(targetRelDb=-3) の提案値を入れる。
// 標準の会場プリセットおよび引数の p は変更しない。
func DefaultFrontFills(p project.Project, pr venue.Preset) []project.Fill {
	tmp := p.Clone()
	tmp.Normalize()
	if len(tmp.Venue.Speakers) == 0 {
		tmp.Venue.Speakers = append([]project.Speaker(nil), pr.Speakers...)
	}
	fills := venue.DefaultFrontFillLayout(pr, tmp.Venue.Speakers)
	tmp.Venue.Fills = fills
	if sug, err := SuggestFillGain(tmp, pr, DefaultFrontFillTargetRelDb); err == nil {
		for i := range fills {
			fills[i].GainDb = sug.GainDb
		}
	} else {
		for i := range fills {
			fills[i].GainDb = defaultFrontFillFallbackGainDb
		}
	}
	return fills
}

// DefaultSideArrays は現在のプロジェクト p と会場プリセット pr に対するサイドアレイの初期配置を返す。
// 配置と遅延は venue.DefaultSideArrayLayout、全台共通のゲインは SuggestFillGainFor(side, -3) の提案値。
// 標準の会場プリセットおよび引数の p は変更しない。
func DefaultSideArrays(p project.Project, pr venue.Preset) []project.Fill {
	tmp := p.Clone()
	tmp.Normalize()
	if len(tmp.Venue.Speakers) == 0 {
		tmp.Venue.Speakers = append([]project.Speaker(nil), pr.Speakers...)
	}
	sides := venue.DefaultSideArrayLayout(pr, tmp.Venue.Speakers)
	tmp.Venue.Fills = sides
	gain := defaultFrontFillFallbackGainDb
	if sug, err := SuggestFillGainFor(tmp, pr, project.FillKindSide, DefaultSideArrayTargetRelDb); err == nil {
		gain = sug.GainDb
	}
	for i := range sides {
		sides[i].GainDb = gain
	}
	return sides
}

// DefaultDelaySpeakers は現在のプロジェクト p と会場プリセット pr に対するディレイスピーカーの初期配置を返す。
// 配置と遅延は venue.DefaultDelayLayout、全台共通のゲインは SuggestFillGainFor(delay, -6) の提案値。
// 標準の会場プリセットおよび引数の p は変更しない。
func DefaultDelaySpeakers(p project.Project, pr venue.Preset) []project.Fill {
	tmp := p.Clone()
	tmp.Normalize()
	if len(tmp.Venue.Speakers) == 0 {
		tmp.Venue.Speakers = append([]project.Speaker(nil), pr.Speakers...)
	}
	delays := venue.DefaultDelayLayout(pr, tmp.Venue.Speakers)
	tmp.Venue.Fills = delays
	gain := defaultFrontFillFallbackGainDb
	if sug, err := SuggestFillGainFor(tmp, pr, project.FillKindDelay, DefaultDelayTargetRelDb); err == nil {
		gain = sug.GainDb
	}
	for i := range delays {
		delays[i].GainDb = gain
	}
	return delays
}

// mainAudible はメインPAが現在のミュート/Solo設定で鳴るかを返す。
func mainAudible(p project.Project) bool {
	if len(p.Venue.Speakers) == 0 {
		return false
	}
	if p.Venue.Solo != project.SoloNone {
		return p.Venue.Solo == project.SoloMain
	}
	return !p.Venue.MainMuted
}

// subAudible はサブウーファーが現在の有効/ミュート/Solo設定で鳴るかを返す。
// サブのクロスオーバー(メイン側の高域通過)の適用有無は subsActive(p) で別に判定し、
// ミュートでメインの音色が変わらないようにする。
func subAudible(p project.Project) bool {
	if !subsActive(p) {
		return false
	}
	if p.Venue.Solo != project.SoloNone {
		return p.Venue.Solo == project.SoloSub
	}
	return !p.Venue.SubMuted
}

// fillAudible はフィル f が現在のミュート/Solo設定で鳴るかを返す。
// 自分の種類の Solo(front は "fill"、side は "side"、delay は "delay")のときはミュートより優先し、他の系統の Solo のときは鳴らない。
func fillAudible(v project.Venue, f project.Fill) bool {
	if v.Solo != project.SoloNone {
		switch f.Kind {
		case project.FillKindSide:
			return v.Solo == project.SoloSide
		case project.FillKindDelay:
			return v.Solo == project.SoloDelay
		}
		return v.Solo == project.SoloFill
	}
	return !f.Muted
}

// audibleFills は鳴るフィルの一覧(元の順序を保持)を返す。
func audibleFills(v project.Venue) []project.Fill {
	var out []project.Fill
	for _, f := range v.Fills {
		if fillAudible(v, f) {
			out = append(out, f)
		}
	}
	return out
}

func fillAsSpeaker(f project.Fill) project.Speaker {
	return project.Speaker{
		ID:         f.ID,
		X:          f.X,
		Y:          f.Y,
		Z:          f.Z,
		AimYawDeg:  f.AimYawDeg,
		AimTiltDeg: f.AimTiltDeg,
	}
}

// fillDelaySamples は delayMs を整数サンプル数(四捨五入、0以上)に変換する。
func fillDelaySamples(delayMs float64, sr int) int {
	if delayMs <= 0 || math.IsNaN(delayMs) || math.IsInf(delayMs, 0) {
		return 0
	}
	return int(math.Round(delayMs * 1e-3 * float64(sr)))
}

func fillDirectivity(f project.Fill) spatial.DirectivityParams {
	return spatial.DirectivityParams{
		Mode:     spatial.DirectivityHorn,
		HorizDeg: f.HorizDeg,
		VertDeg:  f.VertDeg,
	}
}

// fillDirectParams はフィル1台ぶんの直接音パラメーターを返す。
// 空気吸収の補正(AirComp)はメイン基準のためフィルには掛けない。
func fillDirectParams(p project.Project, f project.Fill) spatial.DirectParams {
	aim := spatial.SpeakerAim{YawDeg: f.AimYawDeg, TiltDeg: f.AimTiltDeg}
	hDeg, vDeg := spatial.SpeakerLocalAngles(f.X, f.Y, f.Z, aim, p.Listener.X, p.Listener.Y, p.Listener.Z)
	return spatial.DirectParams{
		Rolloff:       p.Spatial.DistanceRolloff,
		AirAbsorption: p.Spatial.AirAbsorption,
		AirComp:       spatial.AirComp{},
		Directivity:   fillDirectivity(f),
		HorizAngleDeg: hDeg,
		VertAngleDeg:  vDeg,
	}
}

// earlyFillOptsFor はフィル f の初期反射オプションを返す(空気吸収補正は掛けない)。
func earlyFillOptsFor(pp *prepared, f project.Fill) venue.EarlyOptions {
	p := pp.p
	return venue.EarlyOptions{
		Rolloff:       p.Spatial.DistanceRolloff,
		AirAbsorption: p.Spatial.AirAbsorption,
		AirComp:       spatial.AirComp{},
		Directivity:   fillDirectivity(f),
	}
}

// fillPrep はフィル1台ぶんの前処理(入力選択 → LR4高域通過 → gainDb → 整数サンプル遅延)を行う。
// 状態(LR4 と遅延済みフラグ)を持つため、区切り方に依らずビット一致する。
type fillPrep struct {
	input   string
	hp      *dsp.LR4
	gain    float32
	pad     int
	started bool
	buf     []float32
}

func newFillPrep(f project.Fill) *fillPrep {
	return &fillPrep{
		input: f.Input,
		hp:    dsp.NewLR4HighPass(sampleRate, f.LowCutHz),
		gain:  float32(dsp.DbToLin(f.GainDb)),
		pad:   fillDelaySamples(f.DelayMs, sampleRate),
	}
}

// process はバスの続きから前処理済みのモノラル信号を返す(戻り値は次の呼び出しまで有効)。
// バスは process の間だけ読む。
func (fp *fillPrep) process(bus [][]float32) []float32 {
	n := len(bus[0])
	if n == 0 {
		return nil
	}
	lead := 0
	if !fp.started {
		lead = fp.pad
		fp.started = true
	}
	total := lead + n
	if cap(fp.buf) < total {
		fp.buf = make([]float32, total)
	}
	out := fp.buf[:total]
	if lead > 0 {
		clear(out[:lead])
	}
	x := out[lead:]
	switch fp.input {
	case project.FillInputLeft:
		copy(x, bus[0])
	case project.FillInputRight:
		copy(x, bus[1])
	default: // "mono"
		for i := range x {
			x[i] = (bus[0][i] + bus[1][i]) / 2
		}
	}
	fp.hp.Process(x)
	for i := range x {
		x[i] *= fp.gain
	}
	return out
}

// maxFillDelaySamples は鳴るフィルのうち最大の delayMs(サンプル数)を返す。
func maxFillDelaySamples(p project.Project) int {
	maxD := 0
	for _, f := range p.Venue.Fills {
		if !fillAudible(p.Venue, f) {
			continue
		}
		if d := fillDelaySamples(f.DelayMs, sampleRate); d > maxD {
			maxD = d
		}
	}
	return maxD
}

// fillDirectTail は鳴るフィルが持ちうる直接音の最大尾長(伝搬遅延 + delayMs + 指向性/空気吸収FIR + HRIR)。
// 鳴るフィルが無いときは 0 を返し、既存プロジェクトの outLen を変えない。
func fillDirectTail(pp *prepared) int {
	p := pp.p
	const maxCombinedFiltTaps = 321 // spatial の dirTaps
	maxLen := 0
	for _, f := range p.Venue.Fills {
		if !fillAudible(p.Venue, f) {
			continue
		}
		az, el, dist := spatial.Direction(p.Listener.X, p.Listener.Y, p.Listener.Z, p.Listener.YawDeg, f.X, f.Y, f.Z)
		h := pp.set.Lookup(az, el)
		n := spatial.DelaySamples(dist, sampleRate) + fillDelaySamples(f.DelayMs, sampleRate) + len(h.L) + maxCombinedFiltTaps
		if n > maxLen {
			maxLen = n
		}
	}
	return maxLen
}

// tailTiming はレンダリングと先行プレビューで共通に使う開始遅延と尾長を計算する。
func tailTiming(pp *prepared, irLen int) (revDelay, tailLen, earlyTail, fillTail, subTail int) {
	p := pp.p
	revDelay = firstArrivalSamplesWithPreset(p, pp.pr)
	tailLen = revDelay + irLen
	if earlyActive(p) {
		earlyTail = earlyMaxTail(pp)
		if earlyTail > tailLen {
			tailLen = earlyTail
		}
	}
	fillTail = fillDirectTail(pp)
	if fillTail > tailLen {
		tailLen = fillTail
	}
	if subAudible(p) && subPhysicalActive(p) {
		subTail = subPhysicalTail(pp)
		if subTail > tailLen {
			tailLen = subTail
		}
	}
	return revDelay, tailLen, earlyTail, fillTail, subTail
}
