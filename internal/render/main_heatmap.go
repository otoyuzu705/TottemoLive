package render

import (
	"fmt"
	"math"
	"runtime"
	"sync"

	"gonum.org/v1/gonum/dsp/fourier"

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

	// thirdOctHalfRatio は 1/3 オクターブ帯域の片側比 2^(1/6)。
	thirdOctHalfRatio = 1.122462048309373

	// mainSeatFFTSize は MainSeatLevelFor で FIR の 1/3 オクターブ帯域平均パワーを求める FFT 長。
	// df = 48000 / 8192 = 5.86 Hz (500 Hz 帯域で約 20 ビン)。
	mainSeatFFTSize = 8192
)

// MainHeatmapRequest はメインPA直接音分布の計算条件。
type MainHeatmapRequest struct {
	Hz           float64 `json:"hz"`
	Cols         int     `json:"cols"`
	Rows         int     `json:"rows"`
	SpeakerIndex int     `json:"speakerIndex"` // -1=全台、0以上=その1台だけ
	Signal       string  `json:"signal"`       // "uncorrelated" / "identical"
}

// MainHeatmap は会場の水平面(x=-幅/2..幅/2, y=0..奥行, z=listener.z、行優先)における
// メインPA直接音の1/3オクターブ帯域レベル分布と干渉分布(dB)。
type MainHeatmap struct {
	LevelDb        []float64 `json:"levelDb"`
	InterferenceDb []float64 `json:"interferenceDb"`
	RefDb          float64   `json:"refDb"`
	Cols           int       `json:"cols"`
	Rows           int       `json:"rows"`
	Hz             float64   `json:"hz"`
}

// MainSeatLevel はリスナー位置(x, y, z)で直接計算したメインPA直接音の
// 1/3オクターブ帯域レベル・干渉(dB)と、基準点(fohReference の x, y と高さ listener.z)の基準レベル(dB)。
type MainSeatLevel struct {
	LevelDb        float64 `json:"levelDb"`
	InterferenceDb float64 `json:"interferenceDb"`
	RefDb          float64 `json:"refDb"`
}

type mainHeatmapSpk struct {
	s    project.Speaker
	aim  spatial.SpeakerAim
	comp spatial.AirComp
	ch   int
}

type mainHeatmapContext struct {
	hz          float64
	fLo         float64
	fHi         float64
	bandW       float64
	dir         spatial.DirectivityParams
	model       *spatial.DirectBandModel
	bandFreqs   []float64
	dfQ         float64 // bandFreqs の等間隔ステップ(Hz)
	f0Q         float64 // bandFreqs[0](Hz)
	hasCorrPair bool
	rolloff     float64
	airScale    float64
	lz          float64
	refDb       float64
	sel         []mainHeatmapSpk
	allSpk      []mainHeatmapSpk
	identical   bool
	// monoSingleSpk は会場全体のスピーカーが1台のとき true。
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

func prepareMainHeatmapBase(p project.Project, req MainHeatmapRequest) (venue.Preset, mainHeatmapContext, error) {
	p = p.Clone()
	p.Normalize()

	if !isFinite(req.Hz) || req.Hz < MainHeatmapMinHz || req.Hz > MainHeatmapMaxHz {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: main heatmap frequency out of range (%.0f..%.0f Hz): %v", MainHeatmapMinHz, MainHeatmapMaxHz, req.Hz)
	}
	if req.Signal != MainSignalUncorrelated && req.Signal != MainSignalIdentical {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: unknown main heatmap signal %q", req.Signal)
	}
	pr, ok := venue.Get(p.Venue.Preset)
	if !ok {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: unknown preset %q", p.Venue.Preset)
	}
	nSpk := len(p.Venue.Speakers)
	if req.SpeakerIndex < -1 || req.SpeakerIndex >= nSpk {
		return venue.Preset{}, mainHeatmapContext{}, fmt.Errorf("render: speaker index out of range: %d (speakers=%d)", req.SpeakerIndex, nSpk)
	}
	if nSpk == 0 {
		return pr, mainHeatmapContext{refDb: MainHeatmapMinDb, lz: p.Listener.Z}, nil
	}

	// 1/3 オクターブ帯域 [f*2^(-1/6), f*2^(+1/6)]。
	fLo := req.Hz / thirdOctHalfRatio
	fHi := req.Hz * thirdOctHalfRatio
	bandW := fHi - fLo

	allSpk := make([]mainHeatmapSpk, nSpk)
	for i, s := range p.Venue.Speakers {
		allSpk[i] = mainHeatmapSpk{
			s:    s,
			aim:  spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg},
			comp: airCompFor(p, pr, s),
			ch:   i % 2,
		}
	}

	var sel []mainHeatmapSpk
	if req.SpeakerIndex >= 0 {
		sel = []mainHeatmapSpk{allSpk[req.SpeakerIndex]}
	} else {
		sel = allSpk
	}

	identical := req.Signal == MainSignalIdentical
	hasCorrPair := false
	for i := 0; i < len(sel) && !hasCorrPair; i++ {
		for j := i + 1; j < len(sel); j++ {
			if identical || sel[i].ch == sel[j].ch {
				hasCorrPair = true
				break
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
		rolloff:       p.Spatial.DistanceRolloff,
		airScale:      p.Spatial.AirAbsorption,
		lz:            p.Listener.Z,
		sel:           sel,
		allSpk:        allSpk,
		identical:     identical,
		monoSingleSpk: nSpk == 1,
	}, nil
}

func prepareMainHeatmap(p project.Project, req MainHeatmapRequest) (venue.Preset, mainHeatmapContext, error) {
	pr, ctx, err := prepareMainHeatmapBase(p, req)
	if err != nil || len(ctx.allSpk) == 0 {
		return pr, ctx, err
	}
	model := spatial.NewDirectBandModel(sampleRate, ctx.hz, ctx.dir, 0)
	ws := model.NewWorkspace()
	freqs := model.BandFreqs()
	ctx.model = model
	ctx.bandFreqs = freqs
	if len(freqs) > 0 {
		ctx.f0Q = freqs[0]
		if len(freqs) > 1 {
			ctx.dfQ = freqs[1] - freqs[0]
		}
	}

	// 基準点(fohReference の x, y と高さ listener.z)での全台無相関パワー(Σ g_i²)。
	// 全体が1台のとき再生は (L+R)/2 を送るので 1/2 を掛ける。Signal・SpeakerIndex に依らず同じ基準になる。
	refPt := fohReference(pr)
	refPow := 0.0
	for i := range ctx.allSpk {
		sp := &ctx.allSpk[i]
		_, _, dist := spatial.Direction(refPt[0], refPt[1], ctx.lz, 0, sp.s.X, sp.s.Y, sp.s.Z)
		hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, refPt[0], refPt[1], ctx.lz)
		refPow += model.GainBandPower(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, ws)
	}
	if ctx.monoSingleSpk {
		refPow *= 0.5
	}
	ctx.refDb = powerToDbFloored(refPow, MainHeatmapMinDb)
	return pr, ctx, nil
}

// firBandSpectrum は再生(NewDirectStream)と同じ CombineFIRsWithRolloff で FIR を作り、
// 零位相応答の 1/3 オクターブ帯域 [kLo..kHi] の実数スペクトル(距離減衰 Gain 込み)を dst に書き、
// 帯域平均パワーと距離 dist を返す。
func (ctx *mainHeatmapContext) firBandSpectrum(x, y, z float64, sp *mainHeatmapSpk, fft *fourier.FFT, buf []float64, kLo, kHi int, dst []float64) (pow, dist float64) {
	_, _, dist = spatial.Direction(x, y, z, 0, sp.s.X, sp.s.Y, sp.s.Z)
	hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, x, y, z)
	gd := spatial.Gain(dist, ctx.rolloff)
	filt := spatial.CombineFIRsWithRolloff(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, ctx.dir, sampleRate)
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
func (ctx *mainHeatmapContext) finalizePowers(sumSq, cross float64) (levelDb, interfDb float64) {
	scale := ctx.powerScale()
	sumSq *= scale
	pow := sumSq + cross*scale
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

func normSinc(x float64) float64 {
	if math.Abs(x) < 1e-12 {
		return 1.0
	}
	px := math.Pi * x
	return math.Sin(px) / px
}

func (ctx *mainHeatmapContext) evalPoint(x, y, z float64, taus []float64, resps [][]float64, ws *spatial.DirectBandWorkspace) (levelDb, interfDb float64) {
	nSel := len(ctx.sel)
	if nSel == 0 {
		return MainHeatmapMinDb, 0
	}
	invSR := 1.0 / float64(sampleRate)
	sumSq := 0.0
	useResp := ctx.hasCorrPair
	for i := 0; i < nSel; i++ {
		sp := &ctx.sel[i]
		_, _, dist := spatial.Direction(x, y, z, 0, sp.s.X, sp.s.Y, sp.s.Z)
		hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, x, y, z)
		gd := spatial.Gain(dist, ctx.rolloff)
		var dst []float64
		if useResp {
			dst = resps[i]
		}
		fp := ctx.model.FilterBandResp(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg, ws, dst)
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
		taus[i] = float64(spatial.DelaySamples(dist, sampleRate)) * invSR
	}
	cross := 0.0
	if useResp {
		for i := 0; i < nSel; i++ {
			ti, ci, ri := taus[i], ctx.sel[i].ch, resps[i]
			for j := i + 1; j < nSel; j++ {
				if !ctx.identical && ci != ctx.sel[j].ch {
					continue
				}
				cross += uniformBandCrossPower(ri, resps[j], ctx.f0Q, ctx.dfQ, ti-taus[j])
			}
		}
	}
	return ctx.finalizePowers(sumSq, cross)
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

// MainSeatLevelFor はリスナー位置(p.Listener.X, Y, Z)でメインPA直接音のレベルと干渉を直接計算する。
// 各スピーカーについて再生(NewDirectStream)と同じ CombineFIRsWithRolloff で FIR を作り、
// 1/3 オクターブ帯域内の零位相応答スペクトルからパワーと干渉を求める(FIR を使わない条件の分岐も再生と同じ)。
// req.Cols / req.Rows は使わず検証もしない。
func MainSeatLevelFor(p project.Project, req MainHeatmapRequest) (MainSeatLevel, error) {
	if !isFinite(p.Listener.X) || !isFinite(p.Listener.Y) || !isFinite(p.Listener.Z) {
		return MainSeatLevel{}, fmt.Errorf("render: invalid listener position (%v, %v, %v)", p.Listener.X, p.Listener.Y, p.Listener.Z)
	}
	pr, ctx, err := prepareMainHeatmapBase(p, req)
	if err != nil {
		return MainSeatLevel{}, err
	}
	if len(ctx.sel) == 0 {
		return MainSeatLevel{
			LevelDb:        MainHeatmapMinDb,
			InterferenceDb: 0,
			RefDb:          MainHeatmapMinDb,
		}, nil
	}

	fft := fourier.NewFFT(mainSeatFFTSize)
	buf := make([]float64, mainSeatFFTSize)
	kLo, kHi, f0, df := mainSeatBandBins(sampleRate, mainSeatFFTSize, ctx.hz)
	nBand := kHi - kLo + 1

	refPt := fohReference(pr)
	refPow := 0.0
	for i := range ctx.allSpk {
		pRef, _ := ctx.firBandSpectrum(refPt[0], refPt[1], ctx.lz, &ctx.allSpk[i], fft, buf, kLo, kHi, nil)
		refPow += pRef
	}
	if ctx.monoSingleSpk {
		refPow *= 0.5
	}
	refDb := powerToDbFloored(refPow, MainHeatmapMinDb)

	invSR := 1.0 / float64(sampleRate)
	nSel := len(ctx.sel)
	taus := make([]float64, nSel)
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

// MainHeatmapFor はプロジェクト p を複製・正規化し、メインPA直接音の分布と干渉分布を計算する。
// 再生側(NewDirectStream)と同じ距離減衰・空気吸収・FOH補正・PA指向性・窓関数法FIRの応答・
// 伝搬遅延(整数サンプル)とチャンネル割り当て(speakerFeed)を使う(HRIR は除く)。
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
			RefDb:          MainHeatmapMinDb,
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

	makeWorkerBufs := func() (taus []float64, resps [][]float64, ws *spatial.DirectBandWorkspace) {
		taus = make([]float64, len(ctx.sel))
		if ctx.hasCorrPair {
			nQ := len(ctx.bandFreqs)
			resps = make([][]float64, len(ctx.sel))
			for i := range resps {
				resps[i] = make([]float64, nQ)
			}
		}
		ws = ctx.model.NewWorkspace()
		return taus, resps, ws
	}

	evalRow := func(r int, taus []float64, resps [][]float64, ws *spatial.DirectBandWorkspace) {
		y := ys[r]
		rowOff := r * req.Cols
		for c, x := range xs {
			level[rowOff+c], interf[rowOff+c] = ctx.evalPoint(x, y, ctx.lz, taus, resps, ws)
		}
	}

	if workers == 1 {
		taus, resps, ws := makeWorkerBufs()
		for r := 0; r < req.Rows; r++ {
			evalRow(r, taus, resps, ws)
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			w := w
			go func() {
				defer wg.Done()
				taus, resps, ws := makeWorkerBufs()
				for r := w; r < req.Rows; r += workers {
					evalRow(r, taus, resps, ws)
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
