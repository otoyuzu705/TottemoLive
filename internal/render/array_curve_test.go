package render

import (
	"context"
	"math"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/params"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

func TestArrayCurveParamsAndLegacy(t *testing.T) {
	specs := params.ListParams()
	splayIdx, curveIdx := -1, -1
	for i, s := range specs {
		if s.Path == "spatial.arraySplayDeg" {
			splayIdx = i
			if s.Max != 60 || s.Default != 4 {
				t.Fatalf("arraySplayDeg unexpected spec: %+v", s)
			}
		}
		if s.Path == "spatial.arrayCurve" {
			curveIdx = i
			if s.Label != "ラインアレイ下段への集中" || s.Min != 1 || s.Max != 4 || s.Step != 0.1 || s.Default != 1 || !s.Advanced {
				t.Fatalf("arrayCurve unexpected spec: %+v", s)
			}
		}
	}
	if splayIdx < 0 || curveIdx != splayIdx+1 {
		t.Fatalf("arrayCurve must follow arraySplayDeg: splayIdx=%d curveIdx=%d", splayIdx, curveIdx)
	}

	// NaN / Inf / 範囲外丸め
	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{`{"version":1,"spatial":{"paDirectivity":"line-array-detailed","arrayCurve":0}}`, 1},
		{`{"version":1,"spatial":{"paDirectivity":"line-array-detailed","arrayCurve":-5}}`, 1},
		{`{"version":1,"spatial":{"paDirectivity":"line-array-detailed","arrayCurve":9}}`, 4},
		{`{"version":1,"spatial":{"paDirectivity":"line-array-detailed"}}`, 1},
	} {
		p, err := project.Parse([]byte(tc.raw))
		if err != nil {
			t.Fatalf("parse %s: %v", tc.raw, err)
		}
		if p.Spatial.ArrayCurve != tc.want {
			t.Fatalf("parse %s: got ArrayCurve=%v want %v", tc.raw, p.Spatial.ArrayCurve, tc.want)
		}
	}
	pBad := project.New()
	pBad.Spatial.ArrayCurve = math.NaN()
	pBad.Normalize()
	if pBad.Spatial.ArrayCurve != 1 {
		t.Fatalf("NaN ArrayCurve normalized to %v, want 1", pBad.Spatial.ArrayCurve)
	}
	pBad.Spatial.ArrayCurve = math.Inf(1)
	pBad.Normalize()
	if pBad.Spatial.ArrayCurve != 4 {
		t.Fatalf("+Inf ArrayCurve normalized to %v, want 4", pBad.Spatial.ArrayCurve)
	}
	pBad.Spatial.ArrayCurve = math.Inf(-1)
	pBad.Normalize()
	if pBad.Spatial.ArrayCurve != 1 {
		t.Fatalf("-Inf ArrayCurve normalized to %v, want 1", pBad.Spatial.ArrayCurve)
	}

	// 旧プリセット(arrayCurve なし)適用で 1 になる
	dir := t.TempDir()
	store := &project.PresetStore{UserDir: dir}
	if err := store.Save("old", project.ExtractSoundPreset(project.New())); err != nil {
		t.Fatal(err)
	}
	sp, err := store.Load("old")
	if err != nil {
		t.Fatal(err)
	}
	if sp.Spatial.ArrayCurve != 1 {
		t.Fatalf("loaded preset ArrayCurve=%v, want 1", sp.Spatial.ArrayCurve)
	}
}

func TestArrayCurveCacheKeyIsolation(t *testing.T) {
	dir := t.TempDir()
	base := project.New()
	base.Sources = []project.Source{{ID: "s", Path: makeSource(t, dir), Role: project.RoleMix}}
	base, _ = venue.Apply(base, "livehouse")

	// omni / horn / line-array では arrayCurve を変えてもキャッシュ無効化しない
	for _, mode := range []string{spatial.DirectivityOmni, spatial.DirectivityHorn, spatial.DirectivityLineArray} {
		bm := base.Clone()
		bm.Spatial.PaDirectivity = mode
		runInvalidationCases(t, bm, []invalidationCase{
			{mode + " arrayCurve ignored", func(p *project.Project) { p.Spatial.ArrayCurve = 2.5 }, nil},
		})
	}
	// line-array-detailed では direct と early が再計算される
	bd := base.Clone()
	bd.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	runInvalidationCases(t, bd, []invalidationCase{
		{"detailed arrayCurve invalidates", func(p *project.Project) { p.Spatial.ArrayCurve = 2.5 }, []string{"direct", "early"}},
	})
}

func TestArrayCurveRenderBitIdentityMissingVs1(t *testing.T) {
	dir := t.TempDir()
	src := makeSource(t, dir)
	p1 := project.New()
	p1.Sources = []project.Source{{ID: "s", Path: src, Role: project.RoleMix}}
	p1, _ = venue.Apply(p1, "livehouse")
	p1.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p1.Spatial.ArraySplayDeg = 18
	p1.Spatial.ArrayCurve = 1.0

	p0 := p1.Clone()
	p0.Spatial.ArrayCurve = 0 // 旧プロジェクトの未設定相当(directivity.go 側でも 1 扱い)

	a, err := (&Engine{chunk: 65536}).renderMem(context.Background(), p0, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&Engine{chunk: 65536}).renderMem(context.Background(), p1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "arrayCurve 0 vs 1", a.Audio, b.Audio); maxDiff != 0 || n != 0 {
		t.Fatalf("render not bit-identical: maxDiff=%g n=%d", maxDiff, n)
	}
}

func TestMainHeatmapMatchesPlaybackJCurve(t *testing.T) {
	p := project.New()
	p, _ = venue.Apply(p, "arena")
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 8
	p.Spatial.ArrayLengthM = 2.4
	p.Spatial.ArraySplayDeg = 35
	p.Spatial.ArrayCurve = 2.5
	for i := range p.Venue.Speakers {
		p.Venue.Speakers[i].AimTiltDeg = -20
	}
	pr, _ := venue.Get("arena")

	req := MainHeatmapRequest{
		Hz:           4000,
		Cols:         21,
		Rows:         19,
		SpeakerIndex: -1,
		Signal:       MainSignalUncorrelated,
	}
	hm, err := MainHeatmapFor(p, req)
	if err != nil {
		t.Fatal(err)
	}
	const nFFT = 16384
	fft := fourier.NewFFT(nFFT)
	buf := make([]float64, nFFT)

	testPts := [][2]float64{{0, 5}, {0, 19}, {0, 35}, {0, 65}, {-28, 35}, {28, 35}}
	for _, hz := range []float64{1000, 2000, 4000, 8000} {
		req.Hz = hz
		hm, err = MainHeatmapFor(p, req)
		if err != nil {
			t.Fatal(err)
		}
		for _, pt := range testPts {
			pc := p.Clone()
			pc.Listener.X, pc.Listener.Y = pt[0], pt[1]
			seat, err := MainSeatLevelFor(pc, req)
			if err != nil {
				t.Fatal(err)
			}
			uncPow, _ := renderDirectImpulsePowersAt(p, pr, pt[0], pt[1], hz, fft, buf)
			gotDb := powerToDbFloored(uncPow, MainHeatmapMinDb)
			if diff := math.Abs(seat.LevelDb - gotDb); diff > 0.5 {
				t.Errorf("J-curve hz=%.0f pt=(%.1f,%.1f): seat=%.3f playback=%.3f diff=%.3f dB > 0.5",
					hz, pt[0], pt[1], seat.LevelDb, gotDb, diff)
			}
		}
	}
	_ = hm
}

func TestSuggestArrayBehaviorAndDeterminism(t *testing.T) {
	p := project.New()
	p, _ = venue.Apply(p, "arena")
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArraySplayDeg = 4
	p.Spatial.ArrayCurve = 1.0
	origCopy := p.Clone()

	// 並列度 1 と 8 で完全に一致すること
	s1, err := suggestArrayWithWorkers(context.Background(), p, 1)
	if err != nil {
		t.Fatal(err)
	}
	s8, err := suggestArrayWithWorkers(context.Background(), p, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, origCopy) {
		t.Fatal("SuggestArray mutated input project")
	}
	if s1.TiltDeg != s8.TiltDeg || s1.SplayDeg != s8.SplayDeg || s1.Curve != s8.Curve ||
		s1.Before.SpreadDb != s8.Before.SpreadDb || s1.After.SpreadDb != s8.After.SpreadDb {
		t.Fatalf("non-deterministic SuggestArray: s1=%+v s8=%+v", s1, s8)
	}
	if s1.After.SpreadDb > s1.Before.SpreadDb {
		t.Fatalf("suggestion worsened spread: before=%.3f after=%.3f", s1.Before.SpreadDb, s1.After.SpreadDb)
	}
	if !s1.NoChangeNeeded && s1.After.SpreadDb >= s1.Before.SpreadDb {
		t.Fatalf("expected NoChangeNeeded when spread does not improve: before=%.3f after=%.3f", s1.Before.SpreadDb, s1.After.SpreadDb)
	}
	if s1.ChangedMode {
		t.Fatalf("expected ChangedMode=false for line-array-detailed")
	}
	assertCenterMeanZero(t, "s1.Before", s1.Before)

	// 再提案では改善 < 0.1 dB となり NoChangeNeeded になる
	again, err := SuggestArray(context.Background(), s1.Project)
	if err != nil {
		t.Fatal(err)
	}
	if !again.NoChangeNeeded {
		t.Fatalf("expected NoChangeNeeded on already suggested project: improvement=%.3f", again.ImprovementDb)
	}

	// キャンセル確認
	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SuggestArray(ctxCancel, p); err == nil {
		t.Fatal("expected error for canceled context")
	}

	// 不正入力: スピーカー0台 / 素子数1
	pNoSpk := p.Clone()
	pNoSpk.Venue.Speakers = nil
	if _, err := SuggestArray(context.Background(), pNoSpk); err == nil {
		t.Fatal("expected error for 0 speakers")
	}
	pOne := p.Clone()
	pOne.Spatial.ArrayElements = 1
	if _, err := SuggestArray(context.Background(), pOne); err == nil {
		t.Fatal("expected error for arrayElements=1")
	}

	// horn(狭角・標準傾き)から提案した場合は悪化しない保証を外し、詳細ラインアレイ最良案を返す
	pHorn := p.Clone()
	pHorn.Spatial.PaDirectivity = spatial.DirectivityHorn
	pHorn.Spatial.PaVertDeg = 20
	sHorn, err := SuggestArray(context.Background(), pHorn)
	if err != nil {
		t.Fatal(err)
	}
	if !sHorn.ChangedMode || sHorn.NoChangeNeeded || sHorn.Project.Spatial.PaDirectivity != spatial.DirectivityLineArrayDetailed {
		t.Fatalf("expected mode switch with NoChangeNeeded=false from horn: changed=%v noChange=%v mode=%s before=%.2f after=%.2f",
			sHorn.ChangedMode, sHorn.NoChangeNeeded, sHorn.Project.Spatial.PaDirectivity, sHorn.Before.SpreadDb, sHorn.After.SpreadDb)
	}
	assertCenterMeanZero(t, "sHorn.Before", sHorn.Before)
	assertArrayAnglesWithinLimits(t, "arena/horn", pHorn, sHorn)

	// omni から提案した場合は悪化しない保証を外し、詳細ラインアレイの中での最良案を返す(NoChangeNeeded=false)
	pOmni := p.Clone()
	pOmni.Spatial.PaDirectivity = spatial.DirectivityOmni
	sOmni, err := SuggestArray(context.Background(), pOmni)
	if err != nil {
		t.Fatal(err)
	}
	if !sOmni.ChangedMode || sOmni.NoChangeNeeded || sOmni.Project.Spatial.PaDirectivity != spatial.DirectivityLineArrayDetailed {
		t.Fatalf("expected mode switch with NoChangeNeeded=false from omni: changed=%v noChange=%v mode=%s before=%.2f after=%.2f",
			sOmni.ChangedMode, sOmni.NoChangeNeeded, sOmni.Project.Spatial.PaDirectivity, sOmni.Before.SpreadDb, sOmni.After.SpreadDb)
	}
	assertCenterMeanZero(t, "sOmni.Before", sOmni.Before)
	assertArrayAnglesWithinLimits(t, "arena/omni", pOmni, sOmni)
	if sOmni.TiltDeg != s1.TiltDeg || sOmni.SplayDeg != s1.SplayDeg || sOmni.Curve != s1.Curve {
		t.Fatalf("expected omni best detailed array (%+.0f°/splay=%.0f°/γ=%.1f) to match detailed search (%+.0f°/splay=%.0f°/γ=%.1f)",
			sOmni.TiltDeg, sOmni.SplayDeg, sOmni.Curve, s1.TiltDeg, s1.SplayDeg, s1.Curve)
	}
	t.Logf("OMNI arena -> tilt=%+.0f° splay=%.0f° curve=%.1f spread %.2f -> %.2f dB (Δ=%+.2f) changedMode=%v noChange=%v",
		sOmni.TiltDeg, sOmni.SplayDeg, sOmni.Curve, sOmni.Before.SpreadDb, sOmni.After.SpreadDb,
		sOmni.After.SpreadDb-sOmni.Before.SpreadDb, sOmni.ChangedMode, sOmni.NoChangeNeeded)

	// 既に詳細ラインアレイで現在の設定が制限外にあっても、提案は悪化しない保証を保つ
	pOut := p.Clone()
	pOut.Spatial.ArraySplayDeg = 42
	pOut.Spatial.ArrayCurve = 1.1
	for i := range pOut.Venue.Speakers {
		pOut.Venue.Speakers[i].AimTiltDeg = -25
	}
	sOut, err := SuggestArray(context.Background(), pOut)
	if err != nil {
		t.Fatal(err)
	}
	if sOut.After.SpreadDb > sOut.Before.SpreadDb {
		t.Fatalf("out-of-bounds detailed suggestion worsened spread: before=%.3f after=%.3f", sOut.Before.SpreadDb, sOut.After.SpreadDb)
	}
	if !sOut.NoChangeNeeded && sOut.After.SpreadDb >= sOut.Before.SpreadDb {
		t.Fatalf("out-of-bounds detailed suggestion must be NoChangeNeeded when spread does not improve: before=%.3f after=%.3f", sOut.Before.SpreadDb, sOut.After.SpreadDb)
	}
}

func TestBetterArrayCandOrdering(t *testing.T) {
	// 3 dB 以内の案は、SpreadDb が大きくても超える案より必ず優先される
	feasibleHighSpread := arrayCandResult{splay: 10, curve: 1.0, tilt: -5, spread: 9.0, centerBandSpread: 3.0}
	infeasibleLowSpread := arrayCandResult{splay: 10, curve: 1.0, tilt: -5, spread: 1.0, centerBandSpread: 3.01}
	if !betterArrayCand(feasibleHighSpread, infeasibleLowSpread) {
		t.Fatal("feasible candidate (<= 3.0 dB) must beat infeasible candidate (> 3.0 dB)")
	}
	if betterArrayCand(infeasibleLowSpread, feasibleHighSpread) {
		t.Fatal("infeasible candidate (> 3.0 dB) must not beat feasible candidate (<= 3.0 dB)")
	}

	// 3 dB 以内同士は SpreadDb 最小を優先
	f1 := arrayCandResult{splay: 10, curve: 1.0, tilt: -5, spread: 2.4, centerBandSpread: 2.9}
	f2 := arrayCandResult{splay: 10, curve: 1.0, tilt: -5, spread: 2.5, centerBandSpread: 0.5}
	if !betterArrayCand(f1, f2) {
		t.Fatal("within feasible candidates, smaller spread must win")
	}

	// 3 dB 超同士は SpreadDb + (centerBandSpread - 3) 最小を優先
	p1 := arrayCandResult{splay: 10, curve: 1.0, tilt: -5, spread: 2.0, centerBandSpread: 4.5} // score = 3.5
	p2 := arrayCandResult{splay: 10, curve: 1.0, tilt: -5, spread: 3.0, centerBandSpread: 3.6} // score = 3.6
	if !betterArrayCand(p1, p2) {
		t.Fatal("within infeasible candidates, smaller spread+(cbs-3) must win")
	}

	// 上限到達だけ Clamped=true になる(下限 0° / 1.0 は Clamped=false)
	p := project.New()
	p, _ = venue.Apply(p, "club")
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	res, err := SuggestArray(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	wantClamped := res.SplayDeg >= arraySuggestMaxSplayDeg || res.Curve >= arraySuggestMaxCurve
	if res.Clamped != wantClamped {
		t.Fatalf("Clamped=%v want %v (splay=%.0f curve=%.1f)", res.Clamped, wantClamped, res.SplayDeg, res.Curve)
	}
}

func bandCenterFor(cov ArrayCoverage, hz float64) (float64, bool) {
	for _, b := range cov.Bands {
		if math.Abs(b.Hz-hz) < 1 {
			return b.CenterDb, true
		}
	}
	return 0, false
}

func assertCenterMeanZero(t *testing.T, label string, cov ArrayCoverage) {
	t.Helper()
	if len(cov.Bands) == 0 {
		t.Fatalf("%s: empty Bands", label)
	}
	sum := 0.0
	for _, b := range cov.Bands {
		sum += b.CenterDb
	}
	mean := sum / float64(len(cov.Bands))
	if math.Abs(mean) > 1e-9 {
		t.Fatalf("%s: mean CenterDb=%.12f, want 0", label, mean)
	}
}

func assertArrayAnglesWithinLimits(t *testing.T, label string, p project.Project, res ArraySuggestion) {
	t.Helper()
	pr, ok := venue.Get(p.Venue.Preset)
	if !ok {
		t.Fatalf("%s: unknown preset %q", label, p.Venue.Preset)
	}
	avgY, avgZ := 0.0, 0.0
	for _, s := range p.Venue.Speakers {
		avgY += s.Y
		avgZ += s.Z
	}
	avgY /= float64(len(p.Venue.Speakers))
	avgZ /= float64(len(p.Venue.Speakers))
	vRearDeg := 0.0
	if pr.DepthM > avgY && avgZ > p.Listener.Z {
		vRearDeg = math.Atan2(p.Listener.Z-avgZ, pr.DepthM-avgY) * 180 / math.Pi
	}
	vFrontDeg := -50.0
	if frontY := 0.10 * pr.DepthM; frontY > avgY && avgZ > p.Listener.Z {
		vFrontDeg = math.Atan2(p.Listener.Z-avgZ, frontY-avgY) * 180 / math.Pi
	}
	topDeg := res.TiltDeg + res.SplayDeg*0.5
	botDeg := res.TiltDeg - res.SplayDeg*0.5
	if topDeg > vRearDeg+2.0+1e-9 {
		t.Errorf("%s: top %.1f° exceeds rear+2° (%.1f°)", label, topDeg, vRearDeg+2.0)
	}
	if res.TiltDeg > vRearDeg+1e-9 {
		t.Errorf("%s: tilt %.1f° exceeds rear (%.1f°)", label, res.TiltDeg, vRearDeg)
	}
	if botDeg < vFrontDeg-2.0-1e-9 {
		t.Errorf("%s: bottom %.1f° is below front10%%-2° (%.1f°)", label, botDeg, vFrontDeg-2.0)
	}
}

func TestSuggestArrayAllVenuesTiming(t *testing.T) {
	for _, id := range []string{"club", "livehouse", "hall", "arena", "outdoor", "dome"} {
		p := project.New()
		p, _ = venue.Apply(p, id)
		p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
		p.Spatial.ArrayElements = 8
		p.Spatial.ArrayLengthM = 2.4
		p.Spatial.ArraySplayDeg = 4
		p.Spatial.ArrayCurve = 1.0
		t0 := time.Now()
		res, err := SuggestArray(context.Background(), p)
		elapsed := time.Since(t0)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		assertCenterMeanZero(t, id+".Before", res.Before)
		assertArrayAnglesWithinLimits(t, id, p, res)
		if !res.NoChangeNeeded && res.After.SpreadDb >= res.Before.SpreadDb {
			t.Errorf("%s: detailed line array suggestion did not improve SpreadDb: before=%.3f after=%.3f noChange=%v",
				id, res.Before.SpreadDb, res.After.SpreadDb, res.NoChangeNeeded)
		}
		wantClamped := res.SplayDeg >= arraySuggestMaxSplayDeg ||
			res.Curve >= arraySuggestMaxCurve
		if res.Clamped != wantClamped {
			t.Errorf("%s: Clamped=%v want %v (splay=%.0f curve=%.1f)", id, res.Clamped, wantClamped, res.SplayDeg, res.Curve)
		}
		// CenterBandSpreadDb が中央の 1k/2k/4k/8k の最大−最小と一致することを確認
		for label, cov := range map[string]ArrayCoverage{"Before": res.Before, "After": res.After} {
			cMin, cMax := math.Inf(1), math.Inf(-1)
			for _, b := range cov.Bands {
				if b.CenterDb < cMin {
					cMin = b.CenterDb
				}
				if b.CenterDb > cMax {
					cMax = b.CenterDb
				}
			}
			if diff := math.Abs((cMax - cMin) - cov.CenterBandSpreadDb); diff > 1e-9 {
				t.Errorf("%s.%s: CenterBandSpreadDb=%.6f != max-min(bands)=%.6f", id, label, cov.CenterBandSpreadDb, cMax-cMin)
			}
		}
		c1B, _ := bandCenterFor(res.Before, 1000)
		c8B, _ := bandCenterFor(res.Before, 8000)
		c1A, _ := bandCenterFor(res.After, 1000)
		c8A, _ := bandCenterFor(res.After, 8000)
		t.Logf("SUGGEST %-10s time=%4dms tilt=%+4.0f° splay=%2.0f° curve=%.1f top=%+5.1f° bot=%+5.1f° spread %.2f -> %.2f dB (Δ=%+.2f) cbs %.2f -> %.2f dB center1k %+.1f->%+.1f center8k %+.1f->%+.1f noChange=%v clamped=%v",
			id, elapsed.Milliseconds(), res.TiltDeg, res.SplayDeg, res.Curve,
			res.TiltDeg+res.SplayDeg*0.5, res.TiltDeg-res.SplayDeg*0.5,
			res.Before.SpreadDb, res.After.SpreadDb, res.After.SpreadDb-res.Before.SpreadDb,
			res.Before.CenterBandSpreadDb, res.After.CenterBandSpreadDb,
			c1B, c1A, c8B, c8A,
			res.NoChangeNeeded, res.Clamped)
		if res.After.CenterBandSpreadDb > arraySuggestMaxCenterBandSpreadDb {
			t.Errorf("%s: center band spread=%.2f dB > %.1f dB", id, res.After.CenterBandSpreadDb, arraySuggestMaxCenterBandSpreadDb)
		}
	}
}

func TestSuggestArrayExhaustiveComparison(t *testing.T) {
	if os.Getenv("TOTTEMOLIVE_LONG_TESTS") == "" {
		t.Skip("set TOTTEMOLIVE_LONG_TESTS=1 to run fine-grid exhaustive comparison")
	}
	for _, id := range []string{"club", "livehouse", "hall", "arena", "outdoor", "dome"} {
		p := project.New()
		p, _ = venue.Apply(p, id)
		p.Normalize()
		p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
		p.Spatial.ArrayElements = 8
		p.Spatial.ArrayLengthM = 2.4
		p.Spatial.ArraySplayDeg = 4
		p.Spatial.ArrayCurve = 1.0
		pr, _ := venue.Get(id)
		env := newArrayEvalEnv(p, pr)
		baseDir := paDirectivityFor(p.Spatial)
		baseDir.Mode = spatial.DirectivityLineArrayDetailed

		avgY, avgZ := 0.0, 0.0
		for _, s := range p.Venue.Speakers {
			avgY += s.Y
			avgZ += s.Z
		}
		avgY /= float64(len(p.Venue.Speakers))
		avgZ /= float64(len(p.Venue.Speakers))
		vRearDeg := 0.0
		if pr.DepthM > avgY && avgZ > p.Listener.Z {
			vRearDeg = math.Atan2(p.Listener.Z-avgZ, pr.DepthM-avgY) * 180 / math.Pi
		}
		vFrontDeg := -50.0
		if frontY := 0.10 * pr.DepthM; frontY > avgY && avgZ > p.Listener.Z {
			vFrontDeg = math.Atan2(p.Listener.Z-avgZ, frontY-avgY) * 180 / math.Pi
		}
		topLimitDeg := vRearDeg + 2.0
		bottomLimitDeg := vFrontDeg - 2.0
		tiltRange := func(splayDeg float64) (int, int, bool) {
			hi := math.Min(arraySuggestMaxTiltDeg, vRearDeg)
			if topLim := topLimitDeg - splayDeg*0.5; topLim < hi {
				hi = topLim
			}
			lo := math.Max(arraySuggestMinTiltDeg, bottomLimitDeg+splayDeg*0.5)
			tHi := int(math.Floor(hi))
			tLo := int(math.Ceil(lo))
			if tLo > tHi {
				return 0, 0, false
			}
			return tLo, tHi, true
		}

		keys := make([]arrayCandKey, 0, 61*31)
		evalCount := 0
		for sp := 0; sp <= 60; sp++ {
			tLo, tHi, ok := tiltRange(float64(sp))
			if !ok {
				continue
			}
			for cv := 10; cv <= 40; cv++ {
				keys = append(keys, arrayCandKey{splay: sp, curve: cv})
				evalCount += tHi - tLo + 1
			}
		}

		t0 := time.Now()
		allRes, err := evalArrayPairBatch(context.Background(), &env, baseDir, keys, func(k arrayCandKey) []float64 {
			tLo, tHi, ok := tiltRange(float64(k.splay))
			if !ok {
				return nil
			}
			out := make([]float64, 0, tHi-tLo+1)
			for t := tLo; t <= tHi; t++ {
				out = append(out, float64(t))
			}
			return out
		}, runtime.GOMAXPROCS(0))
		if err != nil {
			t.Fatalf("%s exhaustive: %v", id, err)
		}
		// 別途 feasible 件数と最小 centerBandSpread を集計
		best := arrayCandResult{spread: math.Inf(1)}
		feasiblePairs := 0
		minCBS := math.Inf(1)
		minCBSCand := arrayCandResult{}
		for _, r := range allRes {
			if betterArrayCand(r, best) {
				best = r
			}
			if r.centerBandSpread <= arraySuggestMaxCenterBandSpreadDb {
				feasiblePairs++
			}
			if r.centerBandSpread < minCBS {
				minCBS = r.centerBandSpread
				minCBSCand = r
			}
		}
		elapsed := time.Since(t0)

		sug, err := SuggestArray(context.Background(), p)
		if err != nil {
			t.Fatalf("%s suggest: %v", id, err)
		}
		sugCand := arrayCandResult{
			splay:            sug.SplayDeg,
			curve:            sug.Curve,
			tilt:             sug.TiltDeg,
			spread:           sug.After.SpreadDb,
			centerBandSpread: sug.After.CenterBandSpreadDb,
		}
		t.Logf("EXHAUST %-10s time=%5dms pairs=%d evals=%d feasiblePairs=%d minCBS=%.3f (at tilt=%+.0f° splay=%.0f° curve=%.1f spread=%.3f) | best: tilt=%+.0f° splay=%.0f° curve=%.1f spread=%.3f cbs=%.3f score=%.3f | search: tilt=%+.0f° splay=%.0f° curve=%.1f spread=%.3f cbs=%.3f score=%.3f noChange=%v | diff: dSpread=%+.3f dCBS=%+.3f dScore=%+.3f",
			id, elapsed.Milliseconds(), len(keys), evalCount, feasiblePairs,
			minCBS, minCBSCand.tilt, minCBSCand.splay, minCBSCand.curve, minCBSCand.spread,
			best.tilt, best.splay, best.curve, best.spread, best.centerBandSpread, arrayCandScore(best),
			sugCand.tilt, sugCand.splay, sugCand.curve, sugCand.spread, sugCand.centerBandSpread, arrayCandScore(sugCand), sug.NoChangeNeeded,
			sugCand.spread-best.spread, sugCand.centerBandSpread-best.centerBandSpread, arrayCandScore(sugCand)-arrayCandScore(best))
	}
}

// TestRecordArrayCurveComparison はアリーナ・ドーム・野外で
// (1) 標準の詳細ラインアレイ(S=4, 傾き標準)
// (2) 提案の傾き・開き角の円弧(γ=1)
// (3) 提案のJカーブ
// の3つを左右別々の音・耳の高さ1.2m・1k/2k/4k/8k Hz で記録する。
func TestRecordArrayCurveComparison(t *testing.T) {
	bands := []float64{1000, 2000, 4000, 8000}
	for _, id := range []string{"arena", "dome", "outdoor"} {
		pr, _ := venue.Get(id)
		base := project.New()
		base, _ = venue.Apply(base, id)
		base.Listener = project.Listener{X: 0, Y: pr.DepthM * 0.5, Z: 1.2}
		base.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
		base.Spatial.ArrayElements = 8
		base.Spatial.ArrayLengthM = 2.4
		base.Spatial.ArraySplayDeg = 4
		base.Spatial.ArrayCurve = 1.0

		sug, err := SuggestArray(context.Background(), base)
		if err != nil {
			t.Fatal(err)
		}

		// (2) 提案の傾き・開き角の円弧(γ=1)
		arcProj := sug.Project.Clone()
		arcProj.Spatial.ArrayCurve = 1.0

		// (3) 提案のJカーブ
		jProj := sug.Project.Clone()

		// アリーナ: 5, 19, 35, 65 m / (±28, 35) / (0.5, 29)。ドーム・野外は同じ割合
		pts := []struct {
			label string
			x, y  float64
		}{
			{"F", 0, 5.0 / 70.0 * pr.DepthM},
			{"M1", 0, 19.0 / 70.0 * pr.DepthM},
			{"C", 0, 35.0 / 70.0 * pr.DepthM},
			{"R", 0, 65.0 / 70.0 * pr.DepthM},
			{"SL", -0.35 * pr.WidthM, 35.0 / 70.0 * pr.DepthM},
			{"SR", 0.35 * pr.WidthM, 35.0 / 70.0 * pr.DepthM},
			{"O", 0.5, 29.0 / 70.0 * pr.DepthM},
		}

		cases := []struct {
			name string
			p    project.Project
		}{
			{"(1)std-S4", base},
			{"(2)arc-g1", arcProj},
			{"(3)jcurve", jProj},
		}

		t.Logf("=== RECORD %s (W=%.0f D=%.0f) suggested tilt=%+.0f° splay=%.0f° curve=%.1f ===",
			id, pr.WidthM, pr.DepthM, sug.TiltDeg, sug.SplayDeg, sug.Curve)
		for _, tc := range cases {
			env := newArrayEvalEnv(tc.p, pr)
			bm := newArrayBandModels(paDirectivityFor(tc.p.Spatial))
			for bi, hz := range bands {
				absVals := make([]float64, len(pts))
				for pi, pt := range pts {
					absVals[pi] = env.evalPointBandDb(arrayEvalPoint{x: pt.x, y: pt.y}, bm.models, bm.ws, bi, nil)
				}
				cAbs := absVals[2] // C
				t.Logf("  %-9s %4.0fHz ABS: F=%+5.1f M1=%+5.1f C=%+5.1f R=%+5.1f SL=%+5.1f SR=%+5.1f O=%+5.1f | REL(C): F=%+5.1f M1=%+5.1f R=%+5.1f SL=%+5.1f SR=%+5.1f O=%+5.1f",
					tc.name, hz,
					absVals[0], absVals[1], absVals[2], absVals[3], absVals[4], absVals[5], absVals[6],
					absVals[0]-cAbs, absVals[1]-cAbs, absVals[3]-cAbs, absVals[4]-cAbs, absVals[5]-cAbs, absVals[6]-cAbs)
			}
		}
	}
}
