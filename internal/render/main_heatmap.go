package render

import (
	"fmt"
	"math"
	"runtime"
	"sync"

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
	bandW     float64
	twoPiFm   float64
	model     spatial.DirectGainModel
	rolloff   float64
	airScale  float64
	lz        float64
	refDb     float64
	sel       []mainHeatmapSpk
	identical bool
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func prepareMainHeatmap(p project.Project, req MainHeatmapRequest) (venue.Preset, mainHeatmapContext, error) {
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

	// 1/3 オクターブ帯域 [f*2^(-1/6), f*2^(+1/6)] の算術中心 fm と帯域幅 B。
	fLo := req.Hz / thirdOctHalfRatio
	fHi := req.Hz * thirdOctHalfRatio
	fm := 0.5 * (fLo + fHi)
	bandW := fHi - fLo
	twoPiFm := 2 * math.Pi * fm

	allSpk := make([]mainHeatmapSpk, nSpk)
	for i, s := range p.Venue.Speakers {
		allSpk[i] = mainHeatmapSpk{
			s:    s,
			aim:  spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg},
			comp: airCompFor(p, pr, s),
			ch:   i % 2,
		}
	}

	dir := paDirectivityFor(p.Spatial)
	model := spatial.NewDirectGainModel(req.Hz, dir)
	rolloff := p.Spatial.DistanceRolloff
	airScale := p.Spatial.AirAbsorption
	lz := p.Listener.Z

	// 基準点(fohReference の x, y と高さ listener.z)での全台無相関パワー(Σg_i²)。
	// Signal・SpeakerIndex に依らず同じ基準になる。
	refPt := fohReference(pr)
	refPow := 0.0
	for i := range allSpk {
		sp := &allSpk[i]
		_, _, dist := spatial.Direction(refPt[0], refPt[1], lz, 0, sp.s.X, sp.s.Y, sp.s.Z)
		hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, refPt[0], refPt[1], lz)
		g := model.GainAt(dist, rolloff, airScale, sp.comp, hDeg, vDeg)
		refPow += g * g
	}
	refDb := powerToDbFloored(refPow, MainHeatmapMinDb)

	// 対象スピーカーの選択(1台または全台)。
	var sel []mainHeatmapSpk
	if req.SpeakerIndex >= 0 {
		sel = []mainHeatmapSpk{allSpk[req.SpeakerIndex]}
	} else {
		sel = allSpk
	}

	return pr, mainHeatmapContext{
		bandW:     bandW,
		twoPiFm:   twoPiFm,
		model:     model,
		rolloff:   rolloff,
		airScale:  airScale,
		lz:        lz,
		refDb:     refDb,
		sel:       sel,
		identical: req.Signal == MainSignalIdentical,
	}, nil
}

func (ctx *mainHeatmapContext) evalPoint(x, y, z float64, gs, taus []float64) (levelDb, interfDb float64) {
	nSel := len(ctx.sel)
	if nSel == 0 {
		return MainHeatmapMinDb, 0
	}
	invSR := 1.0 / float64(sampleRate)
	sumSq := 0.0
	for i := 0; i < nSel; i++ {
		sp := &ctx.sel[i]
		_, _, dist := spatial.Direction(x, y, z, 0, sp.s.X, sp.s.Y, sp.s.Z)
		hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, sp.aim, x, y, z)
		g := ctx.model.GainAt(dist, ctx.rolloff, ctx.airScale, sp.comp, hDeg, vDeg)
		gs[i] = g
		taus[i] = float64(spatial.DelaySamples(dist, sampleRate)) * invSR
		sumSq += g * g
	}
	cross := 0.0
	if nSel > 1 {
		for i := 0; i < nSel; i++ {
			gi, ti, ci := gs[i], taus[i], ctx.sel[i].ch
			for j := i + 1; j < nSel; j++ {
				if !ctx.identical && ci != ctx.sel[j].ch {
					continue
				}
				dt := ti - taus[j]
				cross += 2 * gi * gs[j] * normSinc(ctx.bandW*dt) * math.Cos(ctx.twoPiFm*dt)
			}
		}
	}
	pow := sumSq + cross
	if math.IsNaN(pow) || math.IsInf(pow, 0) || pow < 0 {
		pow = 0
	}
	levelDb = powerToDbFloored(pow, MainHeatmapMinDb)
	if nSel <= 1 || math.IsNaN(sumSq) || math.IsInf(sumSq, 0) || sumSq <= 0 {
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

// MainSeatLevelFor はリスナー位置(p.Listener.X, Y, Z)でメインPA直接音のレベルと干渉を直接計算する。
// req.Cols / req.Rows は使わず検証もしない。
func MainSeatLevelFor(p project.Project, req MainHeatmapRequest) (MainSeatLevel, error) {
	if !isFinite(p.Listener.X) || !isFinite(p.Listener.Y) || !isFinite(p.Listener.Z) {
		return MainSeatLevel{}, fmt.Errorf("render: invalid listener position (%v, %v, %v)", p.Listener.X, p.Listener.Y, p.Listener.Z)
	}
	_, ctx, err := prepareMainHeatmap(p, req)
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
	gs := make([]float64, len(ctx.sel))
	taus := make([]float64, len(ctx.sel))
	lv, itf := ctx.evalPoint(p.Listener.X, p.Listener.Y, ctx.lz, gs, taus)
	return MainSeatLevel{
		LevelDb:        lv,
		InterferenceDb: itf,
		RefDb:          ctx.refDb,
	}, nil
}

func normSinc(x float64) float64 {
	if math.Abs(x) < 1e-12 {
		return 1.0
	}
	px := math.Pi * x
	return math.Sin(px) / px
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
// 再生側(NewDirectStream)と同じ距離減衰・空気吸収・FOH補正・PA指向性・伝搬遅延(整数サンプル)と
// チャンネル割り当て(speakerFeed の i%2)を使う(HRIR は除く)。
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

	evalRow := func(r int, gs, taus []float64) {
		y := ys[r]
		rowOff := r * req.Cols
		for c, x := range xs {
			level[rowOff+c], interf[rowOff+c] = ctx.evalPoint(x, y, ctx.lz, gs, taus)
		}
	}

	if workers == 1 {
		gs := make([]float64, len(ctx.sel))
		taus := make([]float64, len(ctx.sel))
		for r := 0; r < req.Rows; r++ {
			evalRow(r, gs, taus)
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			w := w
			go func() {
				defer wg.Done()
				gs := make([]float64, len(ctx.sel))
				taus := make([]float64, len(ctx.sel))
				for r := w; r < req.Rows; r += workers {
					evalRow(r, gs, taus)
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
