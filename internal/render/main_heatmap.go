package render

import (
	"fmt"
	"math"
	"runtime"
	"sync"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

const (
	// MainHeatmap の入力・出力範囲と信号種別。
	MainHeatmapMinHz = 200.0
	MainHeatmapMaxHz = 16000.0
	MainHeatmapMinDb = -60.0

	MainSignalUncorrelated = "uncorrelated"
	MainSignalIdentical    = "identical"

	// MainTargetAll / MainTargetMain / MainTargetFill は分布・座席レベルの計算対象。
	// 空文字(既定)は既存互換: SpeakerIndex=-1 なら鳴っているメイン+フィル全台、0以上ならそのメイン1台。
	// "main" / "fill" はミュート・Solo に依らずその系統だけを対象にする。
	MainTargetAll  = ""
	MainTargetMain = "main"
	MainTargetFill = "fill"
	// MainTargetFront / MainTargetSide / MainTargetDelay は補助のうち1種類(フロントフィル / サイドアレイ / ディレイスピーカー)だけを対象にする。
	MainTargetFront = "front"
	MainTargetSide  = "side"
	MainTargetDelay = "delay"

	// thirdOctHalfRatio は 1/3 オクターブ帯域の片側比 2^(1/6)。
	thirdOctHalfRatio = 1.122462048309373

	// mainSeatFFTSize は MainSeatLevelFor で FIR の 1/3 オクターブ帯域平均パワーを求める FFT 長。
	// df = 48000 / 8192 = 5.86 Hz (500 Hz 帯域で約 20 ビン)。
	// フィルを含むときは低域(200..500 Hz)の LR4 位相・長遅延の干渉を精確に取るため 32768 を使う(df = 1.46 Hz)。
	mainSeatFFTSize     = 8192
	mainSeatFillFFTSize = 32768
)

type mainSeatFFTWork struct {
	fft *fourier.FFT
	buf []float64
}

var (
	mainSeatFFTPool = sync.Pool{New: func() any {
		return &mainSeatFFTWork{fft: fourier.NewFFT(mainSeatFFTSize), buf: make([]float64, mainSeatFFTSize)}
	}}
	fillSeatFFTPool = sync.Pool{New: func() any {
		return &mainSeatFFTWork{fft: fourier.NewFFT(mainSeatFillFFTSize), buf: make([]float64, mainSeatFillFFTSize)}
	}}
)

// MainHeatmapRequest はメインPA・フィル直接音分布の計算条件。
type MainHeatmapRequest struct {
	Hz           float64 `json:"hz"`
	Cols         int     `json:"cols"`
	Rows         int     `json:"rows"`
	SpeakerIndex int     `json:"speakerIndex"`        // -1=全台、0以上=そのメイン1台だけ(既存の意味を維持)
	Target       string  `json:"target,omitempty"`    // ""(既定=全台) / "main" / "fill"(補助全部) / "front" / "side" / "delay"
	FillIndex    *int    `json:"fillIndex,omitempty"` // nil でなく 0 以上なら、そのフィル1台だけ
	Signal       string  `json:"signal"`              // "uncorrelated" / "identical"
}

// MainHeatmap は会場の水平面(x=-幅/2..幅/2, y=0..奥行, z=listener.z、行優先)における
// 直接音の1/3オクターブ帯域レベル分布と干渉分布(dB)。
type MainHeatmap struct {
	LevelDb        []float64 `json:"levelDb"`
	InterferenceDb []float64 `json:"interferenceDb"`
	RefDb          float64   `json:"refDb"`
	Cols           int       `json:"cols"`
	Rows           int       `json:"rows"`
	Hz             float64   `json:"hz"`
}

// MainSeatLevel はリスナー位置(x, y, z)で直接計算した直接音の
// 1/3オクターブ帯域レベル・干渉(dB)と、基準点(fohReference の x, y と高さ listener.z)の
// メイン全台基準レベル(dB)。
type MainSeatLevel struct {
	LevelDb        float64 `json:"levelDb"`
	InterferenceDb float64 `json:"interferenceDb"`
	RefDb          float64 `json:"refDb"`
}

type mainHeatmapSpk struct {
	s              project.Speaker
	aim            spatial.SpeakerAim
	comp           spatial.AirComp
	ch             int // メイン用(レガシー経路で使用)
	isFill         bool
	wL, wR         float64 // L/R 成分への入力振幅係数(mono は 0.5, 0.5)
	wSelf          float64 // 無相関パワー和における自己重み
	dir            spatial.DirectivityParams
	dirIdx         int // fillModels の添字
	hp             *dsp.LR4
	hpResp         []complex128
	linGain        float64
	extraDelaySamp int
}

type fillDirKey struct {
	horizDeg float64
	vertDeg  float64
}

type mainHeatmapContext struct {
	hz           float64
	fLo          float64
	fHi          float64
	bandW        float64
	dir          spatial.DirectivityParams
	model        *spatial.DirectBandModel
	fillModels   []*spatial.DirectBandModel
	bandFreqs    []float64
	dfQ          float64 // bandFreqs の等間隔ステップ(Hz)
	f0Q          float64 // bandFreqs[0](Hz)
	hasCorrPair  bool
	hasFillInSel bool
	rolloff      float64
	airScale     float64
	lz           float64
	refDb        float64
	sel          []mainHeatmapSpk
	allSpk       []mainHeatmapSpk
	identical    bool
	// monoSingleSpk は会場全体のメインスピーカーが1台のとき true。
	// 再生(speakerFeed)が (L+R)/2 を送るため、左右別々の音ではパワーが 1/2 になる(同じ音はそのまま)。
	monoSingleSpk bool
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func (ctx *mainHeatmapContext) powerScale() float64 {
	if ctx.monoSingleSpk && !ctx.identical {
		return 0.5
	}
	return 1.0
}

func (ctx *mainHeatmapContext) crossWeight(a, b *mainHeatmapSpk) float64 {
	if ctx.identical {
		return (a.wL + a.wR) * (b.wL + b.wR)
	}
	return a.wL*b.wL + a.wR*b.wR
}

func mainSpeakerWeights(idx, nMain int) (wL, wR float64) {
	if nMain == 1 {
		return 0.5, 0.5
	}
	if idx%2 == 0 {
		return 1, 0
	}
	return 0, 1
}

func fillInputWeights(input string) (wL, wR float64) {
	switch input {
	case project.FillInputLeft:
		return 1, 0
	case project.FillInputRight:
		return 0, 1
	default: // "mono"
		return 0.5, 0.5
	}
}

func selfPowerWeight(wL, wR float64, identical bool) float64 {
	if identical {
		w := wL + wR
		return w * w
	}
	return wL*wL + wR*wR
}

func makeMainHeatmapFillSpk(f project.Fill, identical bool) mainHeatmapSpk {
	wL, wR := fillInputWeights(f.Input)
	return mainHeatmapSpk{
		s:              fillAsSpeaker(f),
		aim:            spatial.SpeakerAim{YawDeg: f.AimYawDeg, TiltDeg: f.AimTiltDeg},
		comp:           spatial.AirComp{},
		ch:             -1,
		isFill:         true,
		wL:             wL,
		wR:             wR,
		wSelf:          selfPowerWeight(wL, wR, identical),
		dir:            fillDirectivity(f),
		hp:             dsp.NewLR4HighPass(sampleRate, f.LowCutHz),
		linGain:        float64(float32(dsp.DbToLin(f.GainDb))),
		extraDelaySamp: fillDelaySamples(f.DelayMs, sampleRate),
	}
}

func prepareMainHeatmapBase(p project.Project, req MainHeatmapRequest) (venue.Preset, mainHeatmapContext, error) {
	p = p.Clone()
	p.Normalize()
	pr, ok := venue.Get(p.Venue.Preset)
	if !ok {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: unknown preset %q", p.Venue.Preset)
	}
	return prepareMainHeatmapBaseWithPreset(p, pr, req)
}

func prepareMainHeatmapBaseWithPreset(p project.Project, pr venue.Preset, req MainHeatmapRequest) (venue.Preset, mainHeatmapContext, error) {
	if !isFinite(req.Hz) || req.Hz < MainHeatmapMinHz || req.Hz > MainHeatmapMaxHz {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: main heatmap frequency out of range (%.0f..%.0f Hz): %v", MainHeatmapMinHz, MainHeatmapMaxHz, req.Hz)
	}
	if req.Signal != MainSignalUncorrelated && req.Signal != MainSignalIdentical {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: unknown main heatmap signal %q", req.Signal)
	}
	switch req.Target {
	case MainTargetAll, MainTargetMain, MainTargetFill, MainTargetFront, MainTargetSide, MainTargetDelay:
	default:
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: unknown main heatmap target %q", req.Target)
	}

	nSpk := len(p.Venue.Speakers)
	nFill := len(p.Venue.Fills)
	identical := req.Signal == MainSignalIdentical

	// 全メイン(基準点 RefDb 計算用。ミュート・Solo に依らない)。
	allSpk := make([]mainHeatmapSpk, nSpk)
	for i, s := range p.Venue.Speakers {
		wL, wR := mainSpeakerWeights(i, nSpk)
		allSpk[i] = mainHeatmapSpk{
			s:     s,
			aim:   spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg},
			comp:  airCompFor(p, pr, s),
			ch:    i % 2,
			wL:    wL,
			wR:    wR,
			wSelf: selfPowerWeight(wL, wR, identical),
		}
	}

	var sel []mainHeatmapSpk
	hasFillInSel := false
	fillIdx := -1
	if req.FillIndex != nil {
		fillIdx = *req.FillIndex
		if fillIdx < -1 || fillIdx >= nFill {
			return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: fill index out of range: %d (fills=%d)", fillIdx, nFill)
		}
	}

	switch req.Target {
	case MainTargetAll:
		if fillIdx >= 0 {
			if req.SpeakerIndex >= 0 {
				return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: cannot specify both speakerIndex=%d and fillIndex=%d", req.SpeakerIndex, fillIdx)
			}
			sel = []mainHeatmapSpk{makeMainHeatmapFillSpk(p.Venue.Fills[fillIdx], identical)}
			hasFillInSel = true
		} else {
			if req.SpeakerIndex < -1 || req.SpeakerIndex >= nSpk {
				return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: speaker index out of range: %d (speakers=%d)", req.SpeakerIndex, nSpk)
			}
			if req.SpeakerIndex >= 0 {
				sel = []mainHeatmapSpk{allSpk[req.SpeakerIndex]}
			} else {
				if mainAudible(p) {
					sel = append(sel, allSpk...)
				}
				for _, f := range p.Venue.Fills {
					if fillAudible(p.Venue, f) {
						sel = append(sel, makeMainHeatmapFillSpk(f, identical))
						hasFillInSel = true
					}
				}
			}
		}
	case MainTargetMain:
		if fillIdx >= 0 {
			return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: fillIndex=%d cannot be used with target=%q", fillIdx, req.Target)
		}
		if req.SpeakerIndex < -1 || req.SpeakerIndex >= nSpk {
			return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: speaker index out of range: %d (speakers=%d)", req.SpeakerIndex, nSpk)
		}
		if req.SpeakerIndex >= 0 {
			sel = []mainHeatmapSpk{allSpk[req.SpeakerIndex]}
		} else {
			sel = allSpk
		}
	case MainTargetFill, MainTargetFront, MainTargetSide, MainTargetDelay:
		if req.SpeakerIndex >= 0 {
			return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: speakerIndex=%d cannot be used with target=%q", req.SpeakerIndex, req.Target)
		}
		if req.SpeakerIndex < -1 {
			return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: speaker index out of range: %d (speakers=%d)", req.SpeakerIndex, nSpk)
		}
		if fillIdx >= 0 {
			sel = []mainHeatmapSpk{makeMainHeatmapFillSpk(p.Venue.Fills[fillIdx], identical)}
			hasFillInSel = true
		} else {
			for _, f := range p.Venue.Fills {
				if req.Target != MainTargetFill && f.Kind != req.Target {
					continue
				}
				sel = append(sel, makeMainHeatmapFillSpk(f, identical))
				hasFillInSel = true
			}
		}
	}

	// サブ有効時(サブミュート時も同じ)、メインとフィルを一緒に足す経路では再生と同様にメインへ LR4 高域通過を掛ける。
	// allSpk(0 dB 基準)およびフィルを含まない経路は変更しない(従来とビット一致)。
	if hasFillInSel && subsActive(p) {
		for i := range sel {
			if !sel[i].isFill {
				sel[i].hp = dsp.NewLR4HighPass(sampleRate, p.Sub.CrossoverHz)
			}
		}
	}

	// 1/3 オクターブ帯域 [f*2^(-1/6), f*2^(+1/6)]。
	fLo := req.Hz / thirdOctHalfRatio
	fHi := req.Hz * thirdOctHalfRatio
	bandW := fHi - fLo

	hasCorrPair := false
	if hasFillInSel {
		for i := 0; i < len(sel) && !hasCorrPair; i++ {
			for j := i + 1; j < len(sel); j++ {
				if identical || sel[i].wL*sel[j].wL+sel[i].wR*sel[j].wR != 0 {
					hasCorrPair = true
					break
				}
			}
		}
	} else {
		for i := 0; i < len(sel) && !hasCorrPair; i++ {
			for j := i + 1; j < len(sel); j++ {
				if identical || sel[i].ch == sel[j].ch {
					hasCorrPair = true
					break
				}
			}
		}
	}

	return pr, mainHeatmapContext{
		hz:            req.Hz,
		fLo:           fLo,
		fHi:           fHi,
		bandW:         bandW,
		dir:           paDirectivityFor(p.Spatial),
		hasCorrPair:   hasCorrPair,
		hasFillInSel:  hasFillInSel,
		rolloff:       p.Spatial.DistanceRolloff,
		airScale:      p.Spatial.AirAbsorption,
		lz:            p.Listener.Z,
		refDb:         MainHeatmapMinDb,
		sel:           sel,
		allSpk:        allSpk,
		identical:     identical,
		monoSingleSpk: nSpk == 1,
	}, nil
}

func prepareMainHeatmap(p project.Project, req MainHeatmapRequest) (venue.Preset, mainHeatmapContext, error) {
	p = p.Clone()
	p.Normalize()
	pr, ok := venue.Get(p.Venue.Preset)
	if !ok {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: unknown preset %q", p.Venue.Preset)
	}
	return prepareMainHeatmapWithPreset(p, pr, req)
}

func prepareMainHeatmapWithPreset(p project.Project, pr venue.Preset, req MainHeatmapRequest) (venue.Preset, mainHeatmapContext, error) {
	pr, ctx, err := prepareMainHeatmapBaseWithPreset(p, pr, req)
	if err != nil {
		return pr, ctx, err
	}
	if len(ctx.allSpk) == 0 && len(ctx.sel) == 0 {
		return pr, ctx, nil
	}

	hasMainNeed := len(ctx.allSpk) > 0
	if !hasMainNeed {
		for i := range ctx.sel {
			if !ctx.sel[i].isFill {
				hasMainNeed = true
				break
			}
		}
	}
	if hasMainNeed {
		model := spatial.NewDirectBandModel(sampleRate, ctx.hz, ctx.dir, 0)
		ctx.model = model
		ctx.bandFreqs = model.BandFreqs()
	}

	if ctx.hasFillInSel {
		dirIdxMap := make(map[fillDirKey]int)
		for i := range ctx.sel {
			sp := &ctx.sel[i]
			if !sp.isFill {
				continue
			}
			key := fillDirKey{horizDeg: sp.dir.HorizDeg, vertDeg: sp.dir.VertDeg}
			idx, ok := dirIdxMap[key]
			if !ok {
				fm := spatial.NewDirectBandModel(sampleRate, ctx.hz, sp.dir, 0)
				idx = len(ctx.fillModels)
				ctx.fillModels = append(ctx.fillModels, fm)
				dirIdxMap[key] = idx
				if len(ctx.bandFreqs) == 0 {
					ctx.bandFreqs = fm.BandFreqs()
				}
			}
			sp.dirIdx = idx
			resp := make([]complex128, len(ctx.bandFreqs))
			for q, fq := range ctx.bandFreqs {
				resp[q] = sp.hp.FreqResp(sampleRate, fq)
			}
			sp.hpResp = resp
		}
		for i := range ctx.sel {
			sp := &ctx.sel[i]
			if sp.isFill || sp.hp == nil {
				continue
			}
			resp := make([]complex128, len(ctx.bandFreqs))
			for q, fq := range ctx.bandFreqs {
				resp[q] = sp.hp.FreqResp(sampleRate, fq)
			}
			sp.hpResp = resp
		}
	}

	if len(ctx.bandFreqs) > 0 {
		ctx.f0Q = ctx.bandFreqs[0]
		if len(ctx.bandFreqs) > 1 {
			ctx.dfQ = ctx.bandFreqs[1] - ctx.bandFreqs[0]
		}
	}

	// 基準点(fohReference の x, y と高さ listener.z)でのメイン全台無相関パワー(Σ g_i²)。
	// 全体が1台のとき再生は (L+R)/2 を送るので 1/2 を掛ける。Signal・SpeakerIndex・Target・ミュート・フィルに依らない。
	if len(ctx.allSpk) > 0 {
		ws := ctx.model.NewWorkspace()
		refPt := fohReference(pr)
		refPow := 0.0
		for i := range ctx.allSpk {
			sp := &ctx.allSpk[i]
			_, _, dist := spatial.Direction(refPt[0], refPt[1], ctx.lz, 0, sp.s.X, sp.s.Y, sp.s.Z)
			hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, refPt[0], refPt[1], ctx.lz)
			refPow += ctx.model.GainBandPower(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, ws)
		}
		if ctx.monoSingleSpk {
			refPow *= 0.5
		}
		ctx.refDb = powerToDbFloored(refPow, MainHeatmapMinDb)
	} else {
		ctx.refDb = MainHeatmapMinDb
	}
	return pr, ctx, nil
}

// firBandSpectrum は再生(NewDirectStream)と同じ CombineFIRsWithRolloff で FIR を作り、
// 零位相応答の 1/3 オクターブ帯域 [kLo..kHi] の実数スペクトル(距離減衰 Gain 込み)を dst に書き、
// 帯域平均パワーと距離 dist を返す。
func (ctx *mainHeatmapContext) firBandSpectrum(x, y, z float64, sp *mainHeatmapSpk, fft *fourier.FFT, buf []float64, kLo, kHi int, dst []float64) (pow, dist float64) {
	_, _, dist = spatial.Direction(x, y, z, 0, sp.s.X, sp.s.Y, sp.s.Z)
	hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, x, y, z)
	gd := spatial.Gain(dist, ctx.rolloff)
	dir := ctx.dir
	if sp.isFill {
		dir = sp.dir
		gd *= sp.linGain
	}
	filt := spatial.CombineFIRsWithRolloff(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, dir, sampleRate)
	nBand := kHi - kLo + 1
	if filt == nil {
		if dst != nil {
			for i := 0; i < nBand; i++ {
				dst[i] = gd
			}
		}
		return gd * gd, dist
	}
	nFFT := len(buf)
	clear(buf)
	c := (len(filt) - 1) / 2
	for i := c; i < len(filt); i++ {
		buf[i-c] = float64(filt[i])
	}
	for i := 0; i < c; i++ {
		buf[nFFT-c+i] = float64(filt[i])
	}
	spec := fft.Coefficients(nil, buf)
	sum := 0.0
	for i := 0; i < nBand; i++ {
		v := real(spec[kLo+i]) * gd
		if dst != nil {
			dst[i] = v
		}
		sum += v * v
	}
	return sum / float64(nBand), dist
}

// finalizePowers は無相関パワー和 sumSq と相関交差項 cross からレベルと干渉(dB)を返す。
// フィルを含まない既存経路用(従来とビット一致)。
func (ctx *mainHeatmapContext) finalizePowers(sumSq, cross float64) (levelDb, interfDb float64) {
	scale := ctx.powerScale()
	sumSq *= scale
	pow := sumSq + cross*scale
	return ctx.finalizeScaledPowers(sumSq, pow)
}

func (ctx *mainHeatmapContext) finalizeScaledPowers(sumSq, pow float64) (levelDb, interfDb float64) {
	if math.IsNaN(pow) || math.IsInf(pow, 0) || pow < 0 {
		pow = 0
	}
	levelDb = powerToDbFloored(pow, MainHeatmapMinDb)
	if len(ctx.sel) <= 1 || math.IsNaN(sumSq) || math.IsInf(sumSq, 0) || sumSq <= 0 {
		interfDb = 0
	} else if pow <= 0 {
		interfDb = MainHeatmapMinDb
	} else {
		db := 10 * math.Log10(pow/sumSq)
		if math.IsNaN(db) || math.IsInf(db, 0) {
			interfDb = 0
		} else if db < MainHeatmapMinDb {
			interfDb = MainHeatmapMinDb
		} else if db == 0 {
			interfDb = 0
		} else {
			interfDb = db
		}
	}
	return levelDb, interfDb
}

// uniformBandCrossPower は等間隔周波数 f_q = f0 + q*df の零位相応答 ra, rb について
// 2 * avg_q( ra[q] * rb[q] * sinc(df * dt) * cos(2π f_q dt) ) を複素回転の漸化式で求める。
// サブ区間幅 df の sinc 因子により、遅延差 dt が大きくてもエイリアシングせず、
// ra, rb が一定のときは厳密に 2 * ra * rb * sinc(n*df*dt) * cos(2π fm dt) に一致する。
func uniformBandCrossPower(ra, rb []float64, f0, df, dt float64) float64 {
	n := len(ra)
	if n == 0 {
		return 0
	}
	if dt == 0 {
		sum := 0.0
		for q := 0; q < n; q++ {
			sum += ra[q] * rb[q]
		}
		return 2 * sum / float64(n)
	}
	twoPiDt := 2 * math.Pi * dt
	ds, dc := math.Sincos(twoPiDt * df)
	ps, pc := math.Sincos(twoPiDt * f0)
	sum := 0.0
	for q := 0; q < n; q++ {
		sum += ra[q] * rb[q] * pc
		npc := pc*dc - ps*ds
		ps = ps*dc + pc*ds
		pc = npc
	}
	return 2 * normSinc(df*dt) * sum / float64(n)
}

// uniformBandCrossPowerComplex は複素応答 ca, cb(LR4 高域通過の位相を含む)について
// 2 * avg_q( Re( ca[q] * conj(cb[q]) * e^{-j 2π f_q dt} ) ) * sinc(df * dt) を求める。
func uniformBandCrossPowerComplex(ca, cb []complex128, f0, df, dt float64) float64 {
	n := len(ca)
	if n == 0 {
		return 0
	}
	if dt == 0 {
		sum := 0.0
		for q := 0; q < n; q++ {
			ar, ai := real(ca[q]), imag(ca[q])
			br, bi := real(cb[q]), imag(cb[q])
			sum += ar*br + ai*bi
		}
		return 2 * sum / float64(n)
	}
	twoPiDt := 2 * math.Pi * dt
	ds, dc := math.Sincos(twoPiDt * df)
	ps, pc := math.Sincos(twoPiDt * f0)
	sum := 0.0
	for q := 0; q < n; q++ {
		ar, ai := real(ca[q]), imag(ca[q])
		br, bi := real(cb[q]), imag(cb[q])
		// Re((ar+j ai)(br-j bi)(pc-j ps)) = (ar*br+ai*bi)*pc + (ai*br-ar*bi)*ps
		u := ar*br + ai*bi
		v := ai*br - ar*bi
		sum += u*pc + v*ps
		npc := pc*dc - ps*ds
		ps = ps*dc + pc*ds
		pc = npc
	}
	return 2 * normSinc(df*dt) * sum / float64(n)
}

func normSinc(x float64) float64 {
	if math.Abs(x) < 1e-12 {
		return 1.0
	}
	px := math.Pi * x
	return math.Sin(px) / px
}

type mainHeatmapWorkerBufs struct {
	taus    []float64
	resps   [][]float64
	cResps  [][]complex128
	dstReal []float64
	ws      *spatial.DirectBandWorkspace
	fillWS  []*spatial.DirectBandWorkspace
}

func (ctx *mainHeatmapContext) newWorkerBufs() mainHeatmapWorkerBufs {
	b := mainHeatmapWorkerBufs{
		taus: make([]float64, len(ctx.sel)),
	}
	if ctx.model != nil {
		b.ws = ctx.model.NewWorkspace()
	}
	if ctx.hasFillInSel {
		b.dstReal = make([]float64, len(ctx.bandFreqs))
		if len(ctx.fillModels) > 0 {
			b.fillWS = make([]*spatial.DirectBandWorkspace, len(ctx.fillModels))
			for i, fm := range ctx.fillModels {
				b.fillWS[i] = fm.NewWorkspace()
			}
		}
		if ctx.hasCorrPair {
			nQ := len(ctx.bandFreqs)
			b.cResps = make([][]complex128, len(ctx.sel))
			for i := range b.cResps {
				b.cResps[i] = make([]complex128, nQ)
			}
		}
	} else if ctx.hasCorrPair {
		nQ := len(ctx.bandFreqs)
		b.resps = make([][]float64, len(ctx.sel))
		for i := range b.resps {
			b.resps[i] = make([]float64, nQ)
		}
	}
	return b
}

func (ctx *mainHeatmapContext) evalPointPowers(x, y, z float64, b *mainHeatmapWorkerBufs) (pow, sumSq float64) {
	nSel := len(ctx.sel)
	if nSel == 0 {
		return 0, 0
	}
	invSR := 1.0 / float64(sampleRate)
	useResp := ctx.hasCorrPair
	if !ctx.hasFillInSel {
		for i := 0; i < nSel; i++ {
			sp := &ctx.sel[i]
			_, _, dist := spatial.Direction(x, y, z, 0, sp.s.X, sp.s.Y, sp.s.Z)
			hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, x, y, z)
			gd := spatial.Gain(dist, ctx.rolloff)
			var dst []float64
			if useResp {
				dst = b.resps[i]
			}
			fp := ctx.model.FilterBandResp(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, b.ws, dst)
			if useResp {
				for q := range dst {
					dst[q] *= gd
				}
			}
			p := gd * gd * fp
			if p < 0 || math.IsNaN(p) || math.IsInf(p, 0) {
				p = 0
			}
			sumSq += p
			dSamp := max(spatial.DelaySamples(dist, sampleRate), spatial.DirectFilterGroupDelay(dist, ctx.airScale, ctx.dir))
			b.taus[i] = float64(dSamp) * invSR
		}
		cross := 0.0
		if useResp {
			for i := 0; i < nSel; i++ {
				ti, ci, ri := b.taus[i], ctx.sel[i].ch, b.resps[i]
				for j := i + 1; j < nSel; j++ {
					if !ctx.identical && ci != ctx.sel[j].ch {
						continue
					}
					cross += uniformBandCrossPower(ri, b.resps[j], ctx.f0Q, ctx.dfQ, ti-b.taus[j])
				}
			}
		}
		scale := ctx.powerScale()
		sumSq *= scale
		return sumSq + cross*scale, sumSq
	}

	// フィルを含む経路: 入力重み(mono は L/R 各 1/2)・LR4 複素応答・整数サンプル遅延を反映。
	for i := 0; i < nSel; i++ {
		sp := &ctx.sel[i]
		_, _, dist := spatial.Direction(x, y, z, 0, sp.s.X, sp.s.Y, sp.s.Z)
		hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, x, y, z)
		gd := spatial.Gain(dist, ctx.rolloff)
		var p float64
		if sp.isFill {
			gd *= sp.linGain
			fm := ctx.fillModels[sp.dirIdx]
			fm.FilterBandResp(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, b.fillWS[sp.dirIdx], b.dstReal)
			nQ := len(b.dstReal)
			for q := 0; q < nQ; q++ {
				cv := complex(b.dstReal[q]*gd, 0) * sp.hpResp[q]
				if useResp {
					b.cResps[i][q] = cv
				}
				re, im := real(cv), imag(cv)
				p += re*re + im*im
			}
			if nQ > 0 {
				p /= float64(nQ)
			}
			dSamp := max(spatial.DelaySamples(dist, sampleRate), spatial.DirectFilterGroupDelay(dist, ctx.airScale, sp.dir))
			b.taus[i] = float64(dSamp+sp.extraDelaySamp) * invSR
		} else {
			var dst []float64
			if sp.hp != nil || useResp {
				dst = b.dstReal
			}
			fp := ctx.model.FilterBandResp(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, b.ws, dst)
			if sp.hp != nil {
				nQ := len(b.dstReal)
				for q := 0; q < nQ; q++ {
					cv := complex(b.dstReal[q]*gd, 0) * sp.hpResp[q]
					if useResp {
						b.cResps[i][q] = cv
					}
					re, im := real(cv), imag(cv)
					p += re*re + im*im
				}
				if nQ > 0 {
					p /= float64(nQ)
				}
			} else {
				if useResp {
					cr := b.cResps[i]
					for q, v := range dst {
						cr[q] = complex(v*gd, 0)
					}
				}
				p = gd * gd * fp
			}
			dSamp := max(spatial.DelaySamples(dist, sampleRate), spatial.DirectFilterGroupDelay(dist, ctx.airScale, ctx.dir))
			b.taus[i] = float64(dSamp) * invSR
		}
		if p < 0 || math.IsNaN(p) || math.IsInf(p, 0) {
			p = 0
		}
		sumSq += sp.wSelf * p
	}
	cross := 0.0
	if useResp {
		for i := 0; i < nSel; i++ {
			ti, ci := b.taus[i], b.cResps[i]
			for j := i + 1; j < nSel; j++ {
				cw := ctx.crossWeight(&ctx.sel[i], &ctx.sel[j])
				if cw == 0 {
					continue
				}
				cross += cw * uniformBandCrossPowerComplex(ci, b.cResps[j], ctx.f0Q, ctx.dfQ, ti-b.taus[j])
			}
		}
	}
	return sumSq + cross, sumSq
}

func (ctx *mainHeatmapContext) evalPoint(x, y, z float64, b *mainHeatmapWorkerBufs) (levelDb, interfDb float64) {
	if len(ctx.sel) == 0 {
		return MainHeatmapMinDb, 0
	}
	pow, sumSq := ctx.evalPointPowers(x, y, z, b)
	return ctx.finalizeScaledPowers(sumSq, pow)
}

func mainSeatBandBins(sr, nFFT int, hz float64) (kLo, kHi int, f0, df float64) {
	fLo := hz / thirdOctHalfRatio
	fHi := hz * thirdOctHalfRatio
	df = float64(sr) / float64(nFFT)
	kLo = int(math.Ceil(fLo / df))
	kHi = int(math.Floor(fHi / df))
	half := nFFT / 2
	if kLo < 1 {
		kLo = 1
	}
	if kHi > half {
		kHi = half
	}
	if kHi < kLo {
		k := int(math.Round(hz / df))
		if k < 0 {
			k = 0
		}
		if k > half {
			k = half
		}
		kLo, kHi = k, k
	}
	return kLo, kHi, float64(kLo) * df, df
}

// MainSeatLevelFor はリスナー位置(p.Listener.X, Y, Z)で直接音のレベルと干渉を直接計算する。
// 各スピーカー・フィルについて再生(NewDirectStream)と同じ CombineFIRsWithRolloff で FIR を作り、
// 1/3 オクターブ帯域内の応答スペクトル(フィルは LR4 高域通過の複素応答・ゲイン・整数サンプル遅延を含む)から
// パワーと干渉を求める(FIR を使わない条件の分岐も再生と同じ)。
// req.Cols / req.Rows は使わず検証もしない。
func MainSeatLevelFor(p project.Project, req MainHeatmapRequest) (MainSeatLevel, error) {
	if !isFinite(p.Listener.X) || !isFinite(p.Listener.Y) || !isFinite(p.Listener.Z) {
		return MainSeatLevel{}, fmt.Errorf("render: invalid listener position (%v, %v, %v)", p.Listener.X, p.Listener.Y, p.Listener.Z)
	}
	pr, ctx, err := prepareMainHeatmapBase(p, req)
	if err != nil {
		return MainSeatLevel{}, err
	}

	w8 := mainSeatFFTPool.Get().(*mainSeatFFTWork)
	defer mainSeatFFTPool.Put(w8)
	fft, buf := w8.fft, w8.buf
	kLo, kHi, f0, df := mainSeatBandBins(sampleRate, mainSeatFFTSize, ctx.hz)
	nBand := kHi - kLo + 1

	refDb := MainHeatmapMinDb
	if len(ctx.allSpk) > 0 {
		refPt := fohReference(pr)
		refPow := 0.0
		for i := range ctx.allSpk {
			pRef, _ := ctx.firBandSpectrum(refPt[0], refPt[1], ctx.lz, &ctx.allSpk[i], fft, buf, kLo, kHi, nil)
			refPow += pRef
		}
		if ctx.monoSingleSpk {
			refPow *= 0.5
		}
		refDb = powerToDbFloored(refPow, MainHeatmapMinDb)
	}

	if len(ctx.sel) == 0 {
		return MainSeatLevel{
			LevelDb:        MainHeatmapMinDb,
			InterferenceDb: 0,
			RefDb:          refDb,
		}, nil
	}

	if ctx.hasFillInSel {
		w32 := fillSeatFFTPool.Get().(*mainSeatFFTWork)
		defer fillSeatFFTPool.Put(w32)
		fft, buf = w32.fft, w32.buf
		kLo, kHi, f0, df = mainSeatBandBins(sampleRate, mainSeatFillFFTSize, ctx.hz)
		nBand = kHi - kLo + 1
	}

	invSR := 1.0 / float64(sampleRate)
	nSel := len(ctx.sel)
	taus := make([]float64, nSel)

	if !ctx.hasFillInSel {
		var resps [][]float64
		if ctx.hasCorrPair {
			resps = make([][]float64, nSel)
			for i := range resps {
				resps[i] = make([]float64, nBand)
			}
		}
		sumSq := 0.0
		for i := 0; i < nSel; i++ {
			var dst []float64
			if ctx.hasCorrPair {
				dst = resps[i]
			}
			pSpk, dist := ctx.firBandSpectrum(p.Listener.X, p.Listener.Y, ctx.lz, &ctx.sel[i], fft, buf, kLo, kHi, dst)
			if pSpk < 0 || math.IsNaN(pSpk) || math.IsInf(pSpk, 0) {
				pSpk = 0
			}
			sumSq += pSpk
			taus[i] = float64(spatial.DelaySamples(dist, sampleRate)) * invSR
		}
		cross := 0.0
		if ctx.hasCorrPair {
			for i := 0; i < nSel; i++ {
				ti, ci, ri := taus[i], ctx.sel[i].ch, resps[i]
				for j := i + 1; j < nSel; j++ {
					if !ctx.identical && ci != ctx.sel[j].ch {
						continue
					}
					cross += uniformBandCrossPower(ri, resps[j], f0, df, ti-taus[j])
				}
			}
		}
		lv, itf := ctx.finalizePowers(sumSq, cross)
		return MainSeatLevel{
			LevelDb:        lv,
			InterferenceDb: itf,
			RefDb:          refDb,
		}, nil
	}

	// フィルを含む経路。
	dstReal := make([]float64, nBand)
	var cResps [][]complex128
	if ctx.hasCorrPair {
		cResps = make([][]complex128, nSel)
		for i := range cResps {
			cResps[i] = make([]complex128, nBand)
		}
	}
	sumSq := 0.0
	for i := 0; i < nSel; i++ {
		sp := &ctx.sel[i]
		var dst []float64
		if sp.isFill || sp.hp != nil || ctx.hasCorrPair {
			dst = dstReal
		}
		pSpk, dist := ctx.firBandSpectrum(p.Listener.X, p.Listener.Y, ctx.lz, sp, fft, buf, kLo, kHi, dst)
		if sp.isFill || sp.hp != nil {
			p := 0.0
			for q := 0; q < nBand; q++ {
				cv := complex(dstReal[q], 0) * sp.hp.FreqResp(sampleRate, f0+float64(q)*df)
				if ctx.hasCorrPair {
					cResps[i][q] = cv
				}
				re, im := real(cv), imag(cv)
				p += re*re + im*im
			}
			pSpk = p / float64(nBand)
			dir := ctx.dir
			if sp.isFill {
				dir = sp.dir
			}
			dSamp := max(spatial.DelaySamples(dist, sampleRate), spatial.DirectFilterGroupDelay(dist, ctx.airScale, dir))
			taus[i] = float64(dSamp+sp.extraDelaySamp) * invSR
		} else {
			if ctx.hasCorrPair {
				cr := cResps[i]
				for q := 0; q < nBand; q++ {
					cr[q] = complex(dstReal[q], 0)
				}
			}
			dSamp := max(spatial.DelaySamples(dist, sampleRate), spatial.DirectFilterGroupDelay(dist, ctx.airScale, ctx.dir))
			taus[i] = float64(dSamp) * invSR
		}
		if pSpk < 0 || math.IsNaN(pSpk) || math.IsInf(pSpk, 0) {
			pSpk = 0
		}
		sumSq += sp.wSelf * pSpk
	}
	cross := 0.0
	if ctx.hasCorrPair {
		for i := 0; i < nSel; i++ {
			ti, ci := taus[i], cResps[i]
			for j := i + 1; j < nSel; j++ {
				cw := ctx.crossWeight(&ctx.sel[i], &ctx.sel[j])
				if cw == 0 {
					continue
				}
				cross += cw * uniformBandCrossPowerComplex(ci, cResps[j], f0, df, ti-taus[j])
			}
		}
	}
	lv, itf := ctx.finalizeScaledPowers(sumSq, sumSq+cross)
	return MainSeatLevel{
		LevelDb:        lv,
		InterferenceDb: itf,
		RefDb:          refDb,
	}, nil
}

func powerToDbFloored(p, floorDb float64) float64 {
	if math.IsNaN(p) || math.IsInf(p, 0) || p <= 0 {
		return floorDb
	}
	db := 10 * math.Log10(p)
	if math.IsNaN(db) || math.IsInf(db, 0) || db < floorDb {
		return floorDb
	}
	if db == 0 {
		return 0 // -0 を防ぐ
	}
	return db
}

// MainHeatmapFor はプロジェクト p を複製・正規化し、メインPA・フィル直接音の分布と干渉分布を計算する。
// 再生側(NewDirectStream)と同じ距離減衰・空気吸収・FOH補正・PA指向性・窓関数法FIRの応答・
// 伝搬遅延(整数サンプル)とチャンネル割り当て(speakerFeed)、フィルの入力重み・LR4高域通過・ゲイン・遅延を使う(HRIR は除く)。
func MainHeatmapFor(p project.Project, req MainHeatmapRequest) (MainHeatmap, error) {
	return mainHeatmapForWithWorkers(p, req, runtime.GOMAXPROCS(0))
}

func mainHeatmapForWithWorkers(p project.Project, req MainHeatmapRequest, workers int) (MainHeatmap, error) {
	if req.Cols < 1 || req.Rows < 1 {
		return MainHeatmap{}, fmt.Errorf("render: main heatmap grid must be positive (%dx%d)", req.Cols, req.Rows)
	}
	if req.Cols > spatial.SubHeatmapMaxDim || req.Rows > spatial.SubHeatmapMaxDim || int64(req.Cols)*int64(req.Rows) > spatial.SubHeatmapMaxCells {
		return MainHeatmap{}, fmt.Errorf("render: main heatmap grid too large (%dx%d)", req.Cols, req.Rows)
	}
	pr, ctx, err := prepareMainHeatmap(p, req)
	if err != nil {
		return MainHeatmap{}, err
	}

	total := req.Cols * req.Rows
	level := make([]float64, total)
	interf := make([]float64, total)

	if len(ctx.sel) == 0 {
		for i := range level {
			level[i] = MainHeatmapMinDb
		}
		return MainHeatmap{
			LevelDb:        level,
			InterferenceDb: interf,
			RefDb:          ctx.refDb,
			Cols:           req.Cols,
			Rows:           req.Rows,
			Hz:             req.Hz,
		}, nil
	}

	// X / Y 座標配列(SubHeatmap と同じく両端を含む)。
	xs := make([]float64, req.Cols)
	if req.Cols == 1 {
		xs[0] = 0
	} else {
		halfW := pr.WidthM / 2
		stepX := pr.WidthM / float64(req.Cols-1)
		for c := 0; c < req.Cols; c++ {
			xs[c] = -halfW + stepX*float64(c)
		}
	}
	ys := make([]float64, req.Rows)
	if req.Rows == 1 {
		ys[0] = pr.DepthM / 2
	} else {
		stepY := pr.DepthM / float64(req.Rows-1)
		for r := 0; r < req.Rows; r++ {
			ys[r] = stepY * float64(r)
		}
	}

	if workers < 1 {
		workers = 1
	}
	if workers > req.Rows {
		workers = req.Rows
	}

	evalRow := func(r int, b *mainHeatmapWorkerBufs) {
		y := ys[r]
		rowOff := r * req.Cols
		for c, x := range xs {
			level[rowOff+c], interf[rowOff+c] = ctx.evalPoint(x, y, ctx.lz, b)
		}
	}

	if workers == 1 {
		b := ctx.newWorkerBufs()
		for r := 0; r < req.Rows; r++ {
			evalRow(r, &b)
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			w := w
			go func() {
				defer wg.Done()
				b := ctx.newWorkerBufs()
				for r := w; r < req.Rows; r += workers {
					evalRow(r, &b)
				}
			}()
		}
		wg.Wait()
	}

	return MainHeatmap{
		LevelDb:        level,
		InterferenceDb: interf,
		RefDb:          ctx.refDb,
		Cols:           req.Cols,
		Rows:           req.Rows,
		Hz:             req.Hz,
	}, nil
}
