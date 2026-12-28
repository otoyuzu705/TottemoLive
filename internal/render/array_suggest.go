package render

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sort"
	"sync"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

const (
	arraySuggestMinTiltDeg            = -60.0
	arraySuggestMaxTiltDeg            = 0.0
	arraySuggestMinSplayDeg           = 0.0
	arraySuggestMaxSplayDeg           = 60.0
	arraySuggestMinCurve              = 1.0
	arraySuggestMaxCurve              = 4.0
	arraySuggestMaxCenterBandSpreadDb = 3.0
	arraySuggestMaxCenterDropDb       = 6.0
	arraySuggestAngleMarginDeg        = 0.5
	arraySuggestNoChangeDb            = 0.1
	arraySuggestCoarseTopCount        = 3
)

var (
	arraySuggestBandsHz      = []float64{1000, 2000, 4000, 8000}
	arraySuggestDepthFracs   = []float64{0.10, 0.15, 0.25, 0.35, 0.50, 0.65, 0.80, 0.95}
	arraySuggestWidthFactors = []float64{-0.35, 0, 0.35}
)

// ArrayBandCoverage は1帯域における客席中央比の前後左右レベル(dB)。
type ArrayBandCoverage struct {
	Hz       float64 `json:"hz"`
	FrontDb  float64 `json:"frontDb"`
	CenterDb float64 `json:"centerDb"`
	RearDb   float64 `json:"rearDb"`
	SideDb   float64 `json:"sideDb"`
}

// ArrayCoverage は客席全体のばらつき指標(SpreadDb)・中央の帯域差(CenterBandSpreadDb)と帯域別の客席中央比レベル。
type ArrayCoverage struct {
	SpreadDb           float64             `json:"spreadDb"`
	CenterBandSpreadDb float64             `json:"centerBandSpreadDb"`
	Bands              []ArrayBandCoverage `json:"bands"`
}

// ArraySuggestion はメインラインアレイの傾き・開き角・下段への集中の提案結果。
type ArraySuggestion struct {
	Project        project.Project `json:"project"`
	TiltDeg        float64         `json:"tiltDeg"`
	SplayDeg       float64         `json:"splayDeg"`
	Curve          float64         `json:"curve"`
	Before         ArrayCoverage   `json:"before"`
	After          ArrayCoverage   `json:"after"`
	ChangedMode    bool            `json:"changedMode"`
	NoChangeNeeded bool            `json:"noChangeNeeded"`
	Unavailable    bool            `json:"unavailable"`
	ImprovementDb  float64         `json:"improvementDb"`
	Clamped        bool            `json:"clamped"`
}

type arrayEvalSpk struct {
	s    project.Speaker
	comp spatial.AirComp
}

type arrayEvalPoint struct {
	x, y float64
}

type arrayEvalEnv struct {
	pr            venue.Preset
	lz            float64
	rolloff       float64
	airScale      float64
	monoSingleSpk bool
	spks          []arrayEvalSpk
	points        []arrayEvalPoint
	// 基準化なしでも高速評価できるよう、スピーカー × 点 の位置差と距離・空気吸収用情報を前計算する。
	flatD []float64 // len = len(spks) * len(points)
	dx    []float64
	dy    []float64
	dz    []float64
	// 帯域ごとの客席要約点(客席中央比)
	frontPt     arrayEvalPoint
	centerPt    arrayEvalPoint
	centerPtIdx int
	rearPt      arrayEvalPoint
	sideLPt     arrayEvalPoint
	sideRPt     arrayEvalPoint
}

func newArrayEvalEnv(p project.Project, pr venue.Preset) arrayEvalEnv {
	nSpk := len(p.Venue.Speakers)
	spks := make([]arrayEvalSpk, nSpk)
	for i, s := range p.Venue.Speakers {
		spks[i] = arrayEvalSpk{s: s, comp: airCompFor(p, pr, s)}
	}
	centerPt := arrayEvalPoint{x: 0, y: 0.50 * pr.DepthM}
	centerPtIdx := -1
	points := make([]arrayEvalPoint, 0, len(arraySuggestWidthFactors)*len(arraySuggestDepthFracs))
	for _, yf := range arraySuggestDepthFracs {
		y := yf * pr.DepthM
		for _, xf := range arraySuggestWidthFactors {
			pt := arrayEvalPoint{x: xf * pr.WidthM, y: y}
			if xf == 0 && yf == 0.50 {
				centerPtIdx = len(points)
			}
			points = append(points, pt)
		}
	}
	nPt := len(points)
	flatD := make([]float64, nSpk*nPt)
	dx := make([]float64, nSpk*nPt)
	dy := make([]float64, nSpk*nPt)
	dz := make([]float64, nSpk*nPt)
	lz := p.Listener.Z
	for si, sp := range spks {
		for pi, pt := range points {
			idx := si*nPt + pi
			_, _, dist := spatial.Direction(pt.x, pt.y, lz, 0, sp.s.X, sp.s.Y, sp.s.Z)
			flatD[idx] = dist
			dx[idx] = pt.x - sp.s.X
			dy[idx] = pt.y - sp.s.Y
			dz[idx] = lz - sp.s.Z
		}
	}
	return arrayEvalEnv{
		pr:            pr,
		lz:            lz,
		rolloff:       p.Spatial.DistanceRolloff,
		airScale:      p.Spatial.AirAbsorption,
		monoSingleSpk: nSpk == 1,
		spks:          spks,
		points:        points,
		flatD:         flatD,
		dx:            dx,
		dy:            dy,
		dz:            dz,
		frontPt:       arrayEvalPoint{x: 0, y: 0.10 * pr.DepthM},
		centerPt:      centerPt,
		centerPtIdx:   centerPtIdx,
		rearPt:        arrayEvalPoint{x: 0, y: 0.95 * pr.DepthM},
		sideLPt:       arrayEvalPoint{x: -0.35 * pr.WidthM, y: 0.50 * pr.DepthM},
		sideRPt:       arrayEvalPoint{x: 0.35 * pr.WidthM, y: 0.50 * pr.DepthM},
	}
}

type arrayBandModels struct {
	models []*spatial.DirectBandModel
	ws     []*spatial.DirectBandWorkspace
}

func newArrayBandModels(dir spatial.DirectivityParams) arrayBandModels {
	n := len(arraySuggestBandsHz)
	models := make([]*spatial.DirectBandModel, n)
	ws := make([]*spatial.DirectBandWorkspace, n)
	for i, hz := range arraySuggestBandsHz {
		m := spatial.NewDirectBandModel(sampleRate, hz, dir, 0)
		models[i] = m
		ws[i] = m.NewWorkspace()
	}
	return arrayBandModels{models: models, ws: ws}
}

func (e *arrayEvalEnv) evalPointBandDb(pt arrayEvalPoint, models []*spatial.DirectBandModel, ws []*spatial.DirectBandWorkspace, bandIdx int, tiltOverride *float64) float64 {
	m := models[bandIdx]
	w := ws[bandIdx]
	pow := 0.0
	for i := range e.spks {
		sp := &e.spks[i]
		tilt := sp.s.AimTiltDeg
		if tiltOverride != nil {
			tilt = *tiltOverride
		}
		_, _, dist := spatial.Direction(pt.x, pt.y, e.lz, 0, sp.s.X, sp.s.Y, sp.s.Z)
		aim := spatial.SpeakerAim{YawDeg: sp.s.AimYawDeg, TiltDeg: tilt}
		hDeg, vDeg := spatial.SpeakerLocalAngles(sp.s.X, sp.s.Y, sp.s.Z, aim, pt.x, pt.y, e.lz)
		pow += m.GainBandPower(dist, e.rolloff, e.airScale, sp.comp, hDeg, vDeg, w)
	}
	if e.monoSingleSpk {
		pow *= 0.5
	}
	return powerToDbFloored(pow, MainHeatmapMinDb)
}

// evalCoverage は現在のプロジェクト(tiltOverride が非 nil なら全台にその傾きを適用)の
// 客席ばらつき SpreadDb と帯域別レベル(Front/Rear/Side は中央比、CenterDb は refCenterMean 比)を返す。
// refCenterMean が nil のときは自身の全帯域平均を 0 dB 基準とし、その値を第2戻り値で返す。
func (e *arrayEvalEnv) evalCoverage(dir spatial.DirectivityParams, tiltOverride *float64, refCenterMean *float64) (ArrayCoverage, float64) {
	bm := newArrayBandModels(dir)
	spread, centerBandSpread, _ := e.evalMetrics(bm.models, bm.ws, tiltOverride)
	nBand := len(arraySuggestBandsHz)
	centerRaw := make([]float64, nBand)
	frontRaw := make([]float64, nBand)
	rearRaw := make([]float64, nBand)
	sideRaw := make([]float64, nBand)
	centerSum := 0.0
	for bi := range arraySuggestBandsHz {
		center := e.evalPointBandDb(e.centerPt, bm.models, bm.ws, bi, tiltOverride)
		front := e.evalPointBandDb(e.frontPt, bm.models, bm.ws, bi, tiltOverride)
		rear := e.evalPointBandDb(e.rearPt, bm.models, bm.ws, bi, tiltOverride)
		sideL := e.evalPointBandDb(e.sideLPt, bm.models, bm.ws, bi, tiltOverride)
		sideR := e.evalPointBandDb(e.sideRPt, bm.models, bm.ws, bi, tiltOverride)
		centerRaw[bi] = center
		frontRaw[bi] = front
		rearRaw[bi] = rear
		sideRaw[bi] = 0.5 * (sideL + sideR)
		centerSum += center
	}
	centerMean := centerSum / float64(nBand)
	ref := centerMean
	if refCenterMean != nil {
		ref = *refCenterMean
	}
	bands := make([]ArrayBandCoverage, nBand)
	for bi, hz := range arraySuggestBandsHz {
		c := centerRaw[bi]
		bands[bi] = ArrayBandCoverage{
			Hz:       hz,
			FrontDb:  frontRaw[bi] - c,
			CenterDb: c - ref,
			RearDb:   rearRaw[bi] - c,
			SideDb:   sideRaw[bi] - c,
		}
	}
	return ArrayCoverage{SpreadDb: spread, CenterBandSpreadDb: centerBandSpread, Bands: bands}, centerMean
}

// evalMetrics は 1k/2k/4k/8k Hz × 客席24点の dB から全帯域・全点の総平均を引いた残差の RMS (spread)、
// 中央の席の 1k/2k/4k/8k の最大−最小 (centerBandSpread)、中央の席の平均レベル (centerMean) を返す。
// 場所の差と音色(帯域間の傾き)の差の両方を評価する。総平均を引くため、詳細ラインアレイの
// 開き角の違いによる絶対レベル差(γ=1 基準化由来)は比較しない。
func (e *arrayEvalEnv) evalMetrics(models []*spatial.DirectBandModel, ws []*spatial.DirectBandWorkspace, tiltOverride *float64) (spread, centerBandSpread, centerMean float64) {
	nSpk := len(e.spks)
	nPt := len(e.points)
	nTotal := len(arraySuggestBandsHz) * nPt
	dbBuf := make([]float64, nTotal)

	sumDb := 0.0
	cSum := 0.0
	cMin := math.Inf(1)
	cMax := math.Inf(-1)
	for bi := range arraySuggestBandsHz {
		m := models[bi]
		w := ws[bi]
		base := bi * nPt
		for pi := 0; pi < nPt; pi++ {
			pow := 0.0
			for si := 0; si < nSpk; si++ {
				sp := &e.spks[si]
				tilt := sp.s.AimTiltDeg
				if tiltOverride != nil {
					tilt = *tiltOverride
				}
				idx := si*nPt + pi
				aim := spatial.SpeakerAim{YawDeg: sp.s.AimYawDeg, TiltDeg: tilt}
				hDeg, vDeg := localAnglesFromDiff(e.dx[idx], e.dy[idx], e.dz[idx], aim)
				pow += m.GainBandPower(e.flatD[idx], e.rolloff, e.airScale, sp.comp, hDeg, vDeg, w)
			}
			if e.monoSingleSpk {
				pow *= 0.5
			}
			db := powerToDbFloored(pow, MainHeatmapMinDb)
			dbBuf[base+pi] = db
			sumDb += db
			if pi == e.centerPtIdx {
				cSum += db
				if db < cMin {
					cMin = db
				}
				if db > cMax {
					cMax = db
				}
			}
		}
	}
	grandMean := sumDb / float64(nTotal)
	sumSq := 0.0
	for _, db := range dbBuf {
		d := db - grandMean
		sumSq += d * d
	}
	if e.centerPtIdx < 0 {
		return math.Sqrt(sumSq / float64(nTotal)), 0, 0
	}
	return math.Sqrt(sumSq / float64(nTotal)), cMax - cMin, cSum / float64(len(arraySuggestBandsHz))
}

func localAnglesFromDiff(dx, dy, dz float64, aim spatial.SpeakerAim) (hDeg, vDeg float64) {
	yaw := aim.YawDeg * math.Pi / 180
	tilt := aim.TiltDeg * math.Pi / 180
	cy, sy := math.Cos(yaw), math.Sin(yaw)
	ct, st := math.Cos(tilt), math.Sin(tilt)
	lf := dx*(-sy*ct) + dy*(cy*ct) + dz*st
	lr := dx*(-cy) + dy*(-sy)
	lu := dx*(sy*st) + dy*(-cy*st) + dz*ct
	hDeg = math.Atan2(lr, lf) * 180 / math.Pi
	vDeg = math.Atan2(lu, math.Hypot(lf, lr)) * 180 / math.Pi
	return
}

type arrayCandKey struct {
	splay int // 1° 刻み
	curve int // 0.1 刻みの10倍 (10..40)
}

type arrayCandResult struct {
	splay            float64
	curve            float64
	tilt             float64
	spread           float64
	centerBandSpread float64
	centerMean       float64
}

func arrayCandTier(levelOk, angleOk, cbsOk bool) int {
	if !levelOk || !angleOk {
		return 2
	}
	if !cbsOk {
		return 1
	}
	return 0
}

func arrayCandScore(c arrayCandResult) float64 {
	if c.centerBandSpread <= arraySuggestMaxCenterBandSpreadDb {
		return c.spread
	}
	return c.spread + (c.centerBandSpread - arraySuggestMaxCenterBandSpreadDb)
}

func betterArrayCand(a, b arrayCandResult) bool {
	aInf := math.IsInf(a.spread, 1)
	bInf := math.IsInf(b.spread, 1)
	if aInf != bInf {
		return !aInf
	}
	if aInf {
		return false
	}
	aOk := a.centerBandSpread <= arraySuggestMaxCenterBandSpreadDb
	bOk := b.centerBandSpread <= arraySuggestMaxCenterBandSpreadDb
	if aOk != bOk {
		return aOk
	}
	aScore := arrayCandScore(a)
	bScore := arrayCandScore(b)
	if aScore != bScore {
		return aScore < bScore
	}
	if a.centerBandSpread != b.centerBandSpread {
		return a.centerBandSpread < b.centerBandSpread
	}
	if a.spread != b.spread {
		return a.spread < b.spread
	}
	if a.curve != b.curve {
		return a.curve < b.curve
	}
	if a.splay != b.splay {
		return a.splay < b.splay
	}
	return a.tilt < b.tilt
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func sortedCandKeys(m map[arrayCandKey][2]int) []arrayCandKey {
	keys := make([]arrayCandKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].splay != keys[j].splay {
			return keys[i].splay < keys[j].splay
		}
		return keys[i].curve < keys[j].curve
	})
	return keys
}

func roundInt(v float64) int {
	return int(math.Round(v))
}

func evalArrayPairBatch(ctx context.Context, env *arrayEvalEnv, baseDir spatial.DirectivityParams, keys []arrayCandKey, tiltsFor func(arrayCandKey) []float64, minCenterMean float64, workers int) ([]arrayCandResult, error) {
	if workers < 1 {
		workers = 1
	}
	if workers > len(keys) {
		workers = len(keys)
	}
	results := make([]arrayCandResult, len(keys))
	ctxCancel, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
		nextIdx  int
		idxMu    sync.Mutex
	)
	setErr := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			cancel()
		})
	}
	next := func() (int, bool) {
		idxMu.Lock()
		defer idxMu.Unlock()
		if nextIdx >= len(keys) {
			return 0, false
		}
		i := nextIdx
		nextIdx++
		return i, true
	}

	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				if err := ctxCancel.Err(); err != nil {
					setErr(err)
					return
				}
				i, ok := next()
				if !ok {
					return
				}
				k := keys[i]
				splay := float64(k.splay)
				curve := float64(k.curve) / 10.0
				dir := baseDir
				dir.Mode = spatial.DirectivityLineArrayDetailed
				dir.ArraySplayDeg = splay
				dir.ArrayCurve = curve
				bm := newArrayBandModels(dir)

				tilts := tiltsFor(k)
				best := arrayCandResult{spread: math.Inf(1)}
				for _, tilt := range tilts {
					if err := ctxCancel.Err(); err != nil {
						setErr(err)
						return
					}
					t := tilt
					sp, cbs, cm := env.evalMetrics(bm.models, bm.ws, &t)
					if cm < minCenterMean {
						continue
					}
					cand := arrayCandResult{splay: splay, curve: curve, tilt: t, spread: sp, centerBandSpread: cbs, centerMean: cm}
					if betterArrayCand(cand, best) {
						best = cand
					}
				}
				results[i] = best
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

// SuggestArray は全メインスピーカーの傾き(全台共通)・開き角・下段への集中を提案する。
// 元のプロジェクト p は変更しない。並列度(workers)に依らず決定的な結果を返す。
func SuggestArray(ctx context.Context, p project.Project) (ArraySuggestion, error) {
	return suggestArrayWithWorkers(ctx, p, runtime.GOMAXPROCS(0))
}

func suggestArrayWithWorkers(ctx context.Context, p project.Project, workers int) (ArraySuggestion, error) {
	if err := ctx.Err(); err != nil {
		return ArraySuggestion{}, err
	}
	orig := p.Clone()
	orig.Normalize()

	pr, ok := venue.Get(orig.Venue.Preset)
	if !ok {
		return ArraySuggestion{}, fmt.Errorf("render: unknown preset %q", orig.Venue.Preset)
	}
	if len(orig.Venue.Speakers) == 0 {
		return ArraySuggestion{}, fmt.Errorf("render: no main speakers to suggest array angles")
	}
	if orig.Spatial.ArrayElements <= 1 {
		return ArraySuggestion{}, fmt.Errorf("render: arrayElements must be at least 2 (got %d)", orig.Spatial.ArrayElements)
	}

	env := newArrayEvalEnv(orig, pr)
	beforeDir := paDirectivityFor(orig.Spatial)
	before, beforeCenterMean := env.evalCoverage(beforeDir, nil, nil)
	changedMode := orig.Spatial.PaDirectivity != spatial.DirectivityLineArrayDetailed

	// 同じ配置・同じ距離減衰と空気吸収で無指向にした場合の客席中央 1〜8 kHz 平均レベル
	omniDir := beforeDir
	omniDir.Mode = spatial.DirectivityOmni
	omniBM := newArrayBandModels(omniDir)
	_, _, omniCenterMean := env.evalMetrics(omniBM.models, omniBM.ws, nil)
	minCenterMean := omniCenterMean - arraySuggestMaxCenterDropDb

	// 現在の平均傾き・開き角・集中(丸め済み)を候補として計算(制限内なら格子に含める)
	avgTilt, avgY, avgZ := 0.0, 0.0, 0.0
	for _, s := range orig.Venue.Speakers {
		avgTilt += s.AimTiltDeg
		avgY += s.Y
		avgZ += s.Z
	}
	invSpk := 1.0 / float64(len(orig.Venue.Speakers))
	avgTilt *= invSpk
	avgY *= invSpk
	avgZ *= invSpk

	noChangeResult := func() ArraySuggestion {
		return ArraySuggestion{
			Project:        orig,
			TiltDeg:        avgTilt,
			SplayDeg:       orig.Spatial.ArraySplayDeg,
			Curve:          orig.Spatial.ArrayCurve,
			Before:         before,
			After:          before,
			ChangedMode:    false,
			NoChangeNeeded: true,
			Unavailable:    false,
			ImprovementDb:  0,
			Clamped:        false,
		}
	}
	noImprovementResult := func() ArraySuggestion {
		return ArraySuggestion{
			Project:        orig,
			TiltDeg:        avgTilt,
			SplayDeg:       orig.Spatial.ArraySplayDeg,
			Curve:          orig.Spatial.ArrayCurve,
			Before:         before,
			After:          before,
			ChangedMode:    false,
			NoChangeNeeded: false,
			Unavailable:    false,
			ImprovementDb:  0,
			Clamped:        false,
		}
	}
	unavailableResult := func() ArraySuggestion {
		return ArraySuggestion{
			Project:        orig,
			TiltDeg:        avgTilt,
			SplayDeg:       orig.Spatial.ArraySplayDeg,
			Curve:          orig.Spatial.ArrayCurve,
			Before:         before,
			After:          before,
			ChangedMode:    false,
			NoChangeNeeded: false,
			Unavailable:    true,
			ImprovementDb:  0,
			Clamped:        false,
		}
	}

	// 耳の高さがスピーカー以上の場合は提案不可とする
	if orig.Listener.Z >= avgZ {
		return unavailableResult(), nil
	}

	curTilt := clampF(math.Round(avgTilt), arraySuggestMinTiltDeg, arraySuggestMaxTiltDeg)
	curSplay := int(clampF(math.Round(orig.Spatial.ArraySplayDeg), arraySuggestMinSplayDeg, arraySuggestMaxSplayDeg))
	curCurve := int(clampF(math.Round(orig.Spatial.ArrayCurve*10), 10, 40))

	// 客席を外れて天井・後方へ飛び越える解や、前列より手前を向く解を防ぐため、
	// 上端 <= 最後列 + 2°(かつ軸 <= 最後列)、下端 >= 奥行き10% - 2° の範囲だけで格子を作る。
	vRearDeg := 0.0
	if pr.DepthM > avgY && avgZ > orig.Listener.Z {
		vRearDeg = math.Atan2(orig.Listener.Z-avgZ, pr.DepthM-avgY) * 180 / math.Pi
	}
	vFrontDeg := -50.0
	if frontY := 0.10 * pr.DepthM; frontY > avgY && avgZ > orig.Listener.Z {
		vFrontDeg = math.Atan2(orig.Listener.Z-avgZ, frontY-avgY) * 180 / math.Pi
	}
	topLimitDeg := vRearDeg + 2.0
	bottomLimitDeg := vFrontDeg - 2.0
	maxTiltForSplay := func(splayDeg float64) float64 {
		hi := math.Min(arraySuggestMaxTiltDeg, vRearDeg)
		topLim := topLimitDeg - splayDeg*0.5
		if topLim < hi {
			hi = topLim
		}
		return hi
	}
	minTiltForSplay := func(splayDeg float64) float64 {
		return math.Max(arraySuggestMinTiltDeg, bottomLimitDeg+splayDeg*0.5)
	}
	tiltRangeForSplay := func(splayDeg float64) (int, int, bool) {
		tHi := int(math.Floor(maxTiltForSplay(splayDeg)))
		tLo := int(math.Ceil(minTiltForSplay(splayDeg)))
		if tLo > tHi {
			return 0, 0, false
		}
		return tLo, tHi, true
	}
	withinAngleLimits := func(tiltDeg, splayDeg, margin float64) bool {
		if splayDeg < arraySuggestMinSplayDeg-margin || splayDeg > arraySuggestMaxSplayDeg+margin {
			return false
		}
		if tiltDeg < arraySuggestMinTiltDeg-margin || tiltDeg > arraySuggestMaxTiltDeg+margin {
			return false
		}
		if tiltDeg > vRearDeg+margin {
			return false
		}
		if tiltDeg+splayDeg*0.5 > topLimitDeg+margin {
			return false
		}
		if tiltDeg-splayDeg*0.5 < bottomLimitDeg-margin {
			return false
		}
		return true
	}

	baseDir := beforeDir
	baseDir.Mode = spatial.DirectivityLineArrayDetailed

	// 1) 粗い格子探索(splay 6° 刻み, curve 0.5 刻み, tilt 3° 刻み)
	coarseSplays := []int{0, 6, 12, 18, 24, 30, 36, 42, 48, 54, 60}
	coarseCurves := []int{10, 15, 20, 25, 30, 35, 40}

	coarseKeys := make([]arrayCandKey, 0, len(coarseSplays)*len(coarseCurves)+1)
	seenCoarse := make(map[arrayCandKey]bool, len(coarseSplays)*len(coarseCurves)+1)
	for _, sp := range coarseSplays {
		if _, _, ok := tiltRangeForSplay(float64(sp)); !ok {
			continue
		}
		for _, cv := range coarseCurves {
			k := arrayCandKey{splay: sp, curve: cv}
			seenCoarse[k] = true
			coarseKeys = append(coarseKeys, k)
		}
	}
	curKey := arrayCandKey{splay: curSplay, curve: curCurve}
	if !seenCoarse[curKey] {
		if _, _, ok := tiltRangeForSplay(float64(curKey.splay)); ok {
			coarseKeys = append(coarseKeys, curKey)
		}
	}
	// 上下端の角度制限を満たす候補が無い場合は提案不可として元の設定を返す
	if len(coarseKeys) == 0 {
		return unavailableResult(), nil
	}

	coarseRes, err := evalArrayPairBatch(ctx, &env, baseDir, coarseKeys, func(k arrayCandKey) []float64 {
		tLo, tHi, ok := tiltRangeForSplay(float64(k.splay))
		if !ok {
			return nil
		}
		out := make([]float64, 0, (tHi-tLo)/3+3)
		for t := tLo; t <= tHi; t += 3 {
			out = append(out, float64(t))
		}
		if len(out) == 0 || out[len(out)-1] != float64(tHi) {
			out = append(out, float64(tHi))
		}
		if k == curKey && curTilt >= float64(tLo) && curTilt <= float64(tHi) {
			out = append(out, curTilt)
		}
		return out
	}, minCenterMean, workers)
	if err != nil {
		return ArraySuggestion{}, err
	}

	// 上位候補(決定的な並び順)を中探索の種にする
	ranked := append([]arrayCandResult(nil), coarseRes...)
	sort.Slice(ranked, func(i, j int) bool { return betterArrayCand(ranked[i], ranked[j]) })
	if len(ranked) == 0 || math.IsInf(ranked[0].spread, 1) {
		return unavailableResult(), nil
	}
	topK := min(arraySuggestCoarseTopCount, len(ranked))

	// 2) 中探索(上位候補の周りを splay 2° / curve 0.2 / tilt 2° 刻み)
	medTiltBounds := make(map[arrayCandKey][2]int)
	addBox := func(dst map[arrayCandKey][2]int, spCenter, cvCenter, tiltCenter, spHalf, spStep, cvHalf, cvStep, tiltHalf int) {
		spLo := max(int(arraySuggestMinSplayDeg), spCenter-spHalf)
		spHi := min(int(arraySuggestMaxSplayDeg), spCenter+spHalf)
		cvLo := max(10, cvCenter-cvHalf)
		cvHi := min(40, cvCenter+cvHalf)
		for sp := spLo; sp <= spHi; sp += spStep {
			tLimLo, tLimHi, ok := tiltRangeForSplay(float64(sp))
			if !ok {
				continue
			}
			tLo := max(tLimLo, tiltCenter-tiltHalf)
			tHi := min(tLimHi, tiltCenter+tiltHalf)
			if tLo > tHi {
				continue
			}
			for cv := cvLo; cv <= cvHi; cv += cvStep {
				k := arrayCandKey{splay: sp, curve: cv}
				if b, exists := dst[k]; exists {
					if tLo < b[0] {
						b[0] = tLo
					}
					if tHi > b[1] {
						b[1] = tHi
					}
					dst[k] = b
				} else {
					dst[k] = [2]int{tLo, tHi}
				}
			}
		}
	}
	for i := 0; i < topK; i++ {
		r := ranked[i]
		if math.IsInf(r.spread, 1) {
			continue
		}
		addBox(medTiltBounds, roundInt(r.splay), roundInt(r.curve*10), roundInt(r.tilt), 4, 2, 4, 2, 4)
	}
	medKeys := sortedCandKeys(medTiltBounds)
	medRes, err := evalArrayPairBatch(ctx, &env, baseDir, medKeys, func(k arrayCandKey) []float64 {
		b := medTiltBounds[k]
		out := make([]float64, 0, (b[1]-b[0])/2+2)
		for t := b[0]; t <= b[1]; t += 2 {
			out = append(out, float64(t))
		}
		if len(out) == 0 || out[len(out)-1] != float64(b[1]) {
			out = append(out, float64(b[1]))
		}
		return out
	}, minCenterMean, workers)
	if err != nil {
		return ArraySuggestion{}, err
	}

	medRanked := append([]arrayCandResult(nil), medRes...)
	sort.Slice(medRanked, func(i, j int) bool { return betterArrayCand(medRanked[i], medRanked[j]) })

	// 3) 細探索(最良1件の周りを splay 1° / curve 0.1 / tilt 1° 刻み)
	fineTiltBounds := make(map[arrayCandKey][2]int)
	fineTop := min(1, len(medRanked))
	for i := 0; i < fineTop; i++ {
		r := medRanked[i]
		if math.IsInf(r.spread, 1) {
			continue
		}
		addBox(fineTiltBounds, roundInt(r.splay), roundInt(r.curve*10), roundInt(r.tilt), 2, 1, 2, 1, 2)
	}
	// 現在の設定が上下端の制限内なら細探索候補に含める
	if _, ok := fineTiltBounds[curKey]; !ok {
		if tLimLo, tLimHi, ok := tiltRangeForSplay(float64(curKey.splay)); ok && curTilt >= float64(tLimLo) && curTilt <= float64(tLimHi) {
			fineTiltBounds[curKey] = [2]int{roundInt(curTilt), roundInt(curTilt)}
		}
	}
	fineKeys := sortedCandKeys(fineTiltBounds)

	fineRes, err := evalArrayPairBatch(ctx, &env, baseDir, fineKeys, func(k arrayCandKey) []float64 {
		b := fineTiltBounds[k]
		out := make([]float64, 0, b[1]-b[0]+1)
		for t := b[0]; t <= b[1]; t++ {
			out = append(out, float64(t))
		}
		return out
	}, minCenterMean, workers)
	if err != nil {
		return ArraySuggestion{}, err
	}

	best := arrayCandResult{spread: math.Inf(1)}
	for _, r := range fineRes {
		if betterArrayCand(r, best) {
			best = r
		}
	}
	for _, r := range medRes {
		if betterArrayCand(r, best) {
			best = r
		}
	}
	for _, r := range coarseRes {
		if betterArrayCand(r, best) {
			best = r
		}
	}
	if math.IsInf(best.spread, 1) {
		return unavailableResult(), nil
	}

	// 最終丸め(1°, 1°, 0.1)と After の再計算
	finalTilt := clampF(math.Round(best.tilt), arraySuggestMinTiltDeg, arraySuggestMaxTiltDeg)
	finalSplay := clampF(math.Round(best.splay), arraySuggestMinSplayDeg, arraySuggestMaxSplayDeg)
	finalCurve := clampF(math.Round(best.curve*10)/10.0, arraySuggestMinCurve, arraySuggestMaxCurve)

	afterDir := baseDir
	afterDir.ArraySplayDeg = finalSplay
	afterDir.ArrayCurve = finalCurve
	after, afterCenterMean := env.evalCoverage(afterDir, &finalTilt, &beforeCenterMean)

	if afterCenterMean < minCenterMean-1e-9 {
		return unavailableResult(), nil
	}

	improvement := before.SpreadDb - after.SpreadDb
	// 詳細ラインアレイのときは現在と提案を同じ区分(レベル・角度制限・帯域差3 dB以内)で比べる。
	// 現在が満たさない条件を提案が満たすならばらつきが増えても提案し、
	// 同じ区分ならば SpreadDb が 0.1 dB 以上良くなるときだけ提案する。
	// 「十分です」(NoChangeNeeded=true)は現在がすべての条件を満たすときだけ返す。
	if !changedMode {
		curLevelOk := beforeCenterMean >= minCenterMean
		curAngleOk := true
		for _, s := range orig.Venue.Speakers {
			if !withinAngleLimits(s.AimTiltDeg, orig.Spatial.ArraySplayDeg, arraySuggestAngleMarginDeg) {
				curAngleOk = false
				break
			}
		}
		curCbsOk := before.CenterBandSpreadDb <= arraySuggestMaxCenterBandSpreadDb
		curTier := arrayCandTier(curLevelOk, curAngleOk, curCbsOk)

		propLevelOk := afterCenterMean >= minCenterMean-1e-9
		propAngleOk := withinAngleLimits(finalTilt, finalSplay, 0)
		propCbsOk := after.CenterBandSpreadDb <= arraySuggestMaxCenterBandSpreadDb
		propTier := arrayCandTier(propLevelOk, propAngleOk, propCbsOk)

		if propTier > curTier {
			return noImprovementResult(), nil
		}
		if propTier == curTier && improvement < arraySuggestNoChangeDb {
			if curTier == 0 {
				return noChangeResult(), nil
			}
			return noImprovementResult(), nil
		}
	}

	out := orig.Clone()
	out.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	out.Spatial.ArraySplayDeg = finalSplay
	out.Spatial.ArrayCurve = finalCurve
	for i := range out.Venue.Speakers {
		out.Venue.Speakers[i].AimTiltDeg = finalTilt
	}
	out.Normalize()

	// 上限側のみ到達判定する(集中 1 は普通の円弧、開き角 0 は直線で範囲の不足ではない)
	clamped := finalSplay >= arraySuggestMaxSplayDeg ||
		finalCurve >= arraySuggestMaxCurve

	return ArraySuggestion{
		Project:        out,
		TiltDeg:        finalTilt,
		SplayDeg:       finalSplay,
		Curve:          finalCurve,
		Before:         before,
		After:          after,
		ChangedMode:    changedMode,
		NoChangeNeeded: false,
		Unavailable:    false,
		ImprovementDb:  improvement,
		Clamped:        clamped,
	}, nil
}
