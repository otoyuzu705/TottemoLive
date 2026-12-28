package venue

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

// buildCardioidSubs は frontend/src/lib/subArray.ts の buildSubPreset('cardioid', ...) と同じ寸法計算で配置を作る。
func buildCardioidSubs(widthM, depthM float64) ([]project.Speaker, float64) {
	round1 := func(v float64) float64 { return math.Round(v*10) / 10 }
	clamp := func(v, lo, hi float64) float64 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	safeHalfSpan := func(w, desired float64) float64 {
		margin := math.Min(0.5, w*0.1)
		limit := math.Max(0, w/2-margin)
		return round1(clamp(desired, 0, limit))
	}
	spacing := round1(clamp(depthM*0.08, 0.8, 1.2))
	frontY := 0.0
	rearY := -spacing
	delayMs := clamp(math.Round((math.Max(0, frontY-rearY)/spatial.SpeedOfSound)*1000*100)/100, project.SubDelayMinMs, project.SubDelayMaxMs)
	const z = 0.5
	if widthM < 6 {
		return []project.Speaker{
			{ID: "SUB-F", X: 0, Y: frontY, Z: z, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal, SubGainDb: 0},
			{ID: "SUB-R", X: 0, Y: rearY, Z: z, SubDelayMs: delayMs, SubPolarity: project.SubPolarityInverted, SubGainDb: 0},
		}, delayMs
	}
	half := safeHalfSpan(widthM, math.Min(widthM*0.25, 10))
	return []project.Speaker{
		{ID: "SUB-FL", X: -half, Y: frontY, Z: z, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal, SubGainDb: 0},
		{ID: "SUB-RL", X: -half, Y: rearY, Z: z, SubDelayMs: delayMs, SubPolarity: project.SubPolarityInverted, SubGainDb: 0},
		{ID: "SUB-FR", X: half, Y: frontY, Z: z, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal, SubGainDb: 0},
		{ID: "SUB-RR", X: half, Y: rearY, Z: z, SubDelayMs: delayMs, SubPolarity: project.SubPolarityInverted, SubGainDb: 0},
	}, delayMs
}

func newVenueCardioid(t *testing.T, presetID string) (project.Project, Preset, float64) {
	t.Helper()
	pr, ok := Get(presetID)
	if !ok {
		t.Fatalf("unknown preset %q", presetID)
	}
	p := project.New()
	p, err := Apply(p, presetID)
	if err != nil {
		t.Fatal(err)
	}
	subs, diffMs := buildCardioidSubs(pr.WidthM, pr.DepthM)
	p.Sub.Enabled = "on"
	p.Sub.Model = project.SubModelPhysical
	p.Sub.Alignment = project.SubAlignManual
	p.Sub.CrossoverHz = 90
	p.Spatial.DistanceRolloff = 0.55
	p.Venue.Subs = subs
	p.Normalize()
	return p, pr, diffMs
}

// independentPhaseAndDrop は sub_timing.go の実装とは独立に位相差(度)と等振幅合算時の低下(dB)を求める。
func independentPhaseAndDrop(mains, subs []project.Speaker, ref [3]float64, hz, rolloff float64, sr int) (phaseDeg, dropDb float64) {
	omega := 2 * math.Pi * hz / float64(sr)
	gain := func(d float64) float64 {
		if d < 1e-3 {
			d = 1e-3
		}
		g := math.Pow(10.0/d, rolloff)
		if g > 4.0 {
			return 4.0
		}
		return g
	}
	dist := func(s project.Speaker) float64 {
		return math.Sqrt((s.X-ref[0])*(s.X-ref[0]) + (s.Y-ref[1])*(s.Y-ref[1]) + (s.Z-ref[2])*(s.Z-ref[2]))
	}
	var mRe, mIm float64
	for _, m := range mains {
		d := dist(m)
		g := gain(d)
		samp := math.Round(d / 343.0 * float64(sr))
		mRe += g * math.Cos(-omega*samp)
		mIm += g * math.Sin(-omega*samp)
	}
	var sRe, sIm float64
	for _, s := range subs {
		d := dist(s)
		pol := 1.0
		if s.SubPolarity == project.SubPolarityInverted {
			pol = -1.0
		}
		g := pol * math.Pow(10, s.SubGainDb/20.0) * gain(d)
		samp := math.Round(d/343.0*float64(sr)) + math.Round(s.SubDelayMs*1e-3*float64(sr))
		sRe += g * math.Cos(-omega*samp)
		sIm += g * math.Sin(-omega*samp)
	}
	const twoPi = 2 * math.Pi
	diff := math.Mod(math.Atan2(sIm, sRe)-math.Atan2(mIm, mRe)+math.Pi, twoPi)
	if diff < 0 {
		diff += twoPi
	}
	diff -= math.Pi
	phaseDeg = diff * 180.0 / math.Pi
	drop := -20.0 * math.Log10(math.Max(math.Abs(math.Cos(diff/2)), 1e-12))
	if drop < 0 {
		drop = 0
	}
	if drop > 60 {
		drop = 60
	}
	return phaseDeg, drop
}

func directSubSPLDb(subs []project.Speaker, pos [3]float64, hz, rolloff float64, sr int) float64 {
	omega := 2 * math.Pi * hz / float64(sr)
	var re, im float64
	for _, s := range subs {
		dx, dy, dz := s.X-pos[0], s.Y-pos[1], s.Z-pos[2]
		d := math.Sqrt(dx*dx + dy*dy + dz*dz)
		pol := 1.0
		if s.SubPolarity == project.SubPolarityInverted {
			pol = -1.0
		}
		g := pol * dsp.DbToLin(s.SubGainDb) * spatial.Gain(d, rolloff)
		samp := spatial.DelaySamples(d, sr) + int(math.Round(s.SubDelayMs*1e-3*float64(sr)))
		re += g * math.Cos(-omega*float64(samp))
		im += g * math.Sin(-omega*float64(samp))
	}
	mag := math.Hypot(re, im)
	return 20 * math.Log10(math.Max(mag, 1e-9))
}

func TestAlignSubArrayStandardVenues(t *testing.T) {
	const sr = project.OutputSampleRate
	venues := []string{"club", "livehouse", "hall", "arena", "outdoor", "dome"}
	for _, id := range venues {
		t.Run(id, func(t *testing.T) {
			orig, pr, rearDelayMs := newVenueCardioid(t, id)
			before, err := SubTimingFor(orig)
			if err != nil {
				t.Fatal(err)
			}
			aligned, timing, err := AlignSubArray(orig)
			if err != nil {
				t.Fatal(err)
			}
			if timing.Guarded != "" {
				t.Fatalf("%s unexpectedly guarded: %q", id, timing.Guarded)
			}
			if timing.Capped {
				t.Fatalf("%s unexpectedly capped", id)
			}
			if aligned.Sub.Model != project.SubModelPhysical || aligned.Sub.Alignment != project.SubAlignManual {
				t.Fatalf("%s model/alignment = %s/%s, want physical/manual", id, aligned.Sub.Model, aligned.Sub.Alignment)
			}
			if timing.CommonDelayMs < 0 || timing.CommonDelayMs > project.SubDelayMaxMs {
				t.Fatalf("%s commonDelayMs out of range: %v", id, timing.CommonDelayMs)
			}

			// 1. 前後差がサンプル丸め(±1サンプル)内で保たれ、Drop < 0.4 dB
			wantDiffSamp := int(math.Round(rearDelayMs * 1e-3 * float64(sr)))
			for i := 0; i < len(aligned.Venue.Subs); i += 2 {
				f := aligned.Venue.Subs[i]
				r := aligned.Venue.Subs[i+1]
				if f.SubDelayMs < 0 || f.SubDelayMs > project.SubDelayMaxMs || r.SubDelayMs < 0 || r.SubDelayMs > project.SubDelayMaxMs {
					t.Fatalf("%s delays out of [0,50]: front=%v rear=%v", id, f.SubDelayMs, r.SubDelayMs)
				}
				fSamp := int(math.Round(f.SubDelayMs * 1e-3 * float64(sr)))
				rSamp := int(math.Round(r.SubDelayMs * 1e-3 * float64(sr)))
				if diff := (rSamp - fSamp) - wantDiffSamp; diff < -1 || diff > 1 {
					t.Errorf("%s pair %s/%s sample diff = %d, want %d (±1)", id, f.ID, r.ID, rSamp-fSamp, wantDiffSamp)
				}
			}
			ref := FOHReference(pr)
			_, indDrop := independentPhaseAndDrop(aligned.Venue.Speakers, aligned.Venue.Subs, ref, aligned.Sub.CrossoverHz, aligned.Spatial.DistanceRolloff, sr)
			if indDrop >= 0.4 {
				t.Errorf("%s independent drop = %.4f dB, want < 0.4 dB", id, indDrop)
			}
			if math.Abs(timing.DropDb-indDrop) > 1e-6 {
				t.Errorf("%s timing.DropDb (%.6f) != independent (%.6f)", id, timing.DropDb, indDrop)
			}
			if id == "arena" {
				if before.DropDb < 3.1 || before.DropDb > 3.5 {
					t.Errorf("arena before drop expected ~3.3 dB, got %.3f dB", before.DropDb)
				}
				if math.Abs(before.PhaseDiffDeg) <= 85 {
					t.Errorf("arena before phase expected >85 deg, got %.2f deg", before.PhaseDiffDeg)
				}
				if indDrop >= 0.05 {
					t.Errorf("arena after drop expected <0.05 dB, got %.4f dB", indDrop)
				}
			}
			if id == "dome" {
				if before.DropDb <= 0.4 {
					t.Errorf("dome before drop expected >0.4 dB, got %.3f dB", before.DropDb)
				}
				if indDrop >= 0.05 {
					t.Errorf("dome after drop expected <0.05 dB, got %.4f dB", indDrop)
				}
			}

			// 2. 客席側(前方)とステージ背面側の直接音レベル差が整合の前後で同じ(±0.5 dB)
			frontPos := [3]float64{0, pr.DepthM * 0.5, 1.2}
			backPos := [3]float64{0, -6.0, 1.2}
			for _, hz := range []float64{50, 63, 90} {
				fbBefore := directSubSPLDb(orig.Venue.Subs, frontPos, hz, orig.Spatial.DistanceRolloff, sr) -
					directSubSPLDb(orig.Venue.Subs, backPos, hz, orig.Spatial.DistanceRolloff, sr)
				fbAfter := directSubSPLDb(aligned.Venue.Subs, frontPos, hz, aligned.Spatial.DistanceRolloff, sr) -
					directSubSPLDb(aligned.Venue.Subs, backPos, hz, aligned.Spatial.DistanceRolloff, sr)
				if math.Abs(fbAfter-fbBefore) > 0.5 {
					t.Errorf("%s %.0fHz F/B diff changed: before=%.3f dB after=%.3f dB", id, hz, fbBefore, fbAfter)
				}
			}

			// 3. 基準席以外の席で、共通遅延の前後でサブだけの分布(反射・モード込み)が変わらない(0.05 dB以内)
			const cols, rows = 9, 9
			for _, hz := range []float64{63, 90} {
				hmBefore, err := SubHeatmap(orig, hz, cols, rows)
				if err != nil {
					t.Fatal(err)
				}
				hmAfter, err := SubHeatmap(aligned, hz, cols, rows)
				if err != nil {
					t.Fatal(err)
				}
				maxDiff := 0.0
				for i := range hmBefore {
					if d := math.Abs(hmAfter[i] - hmBefore[i]); d > maxDiff {
						maxDiff = d
					}
				}
				if maxDiff > 0.05 {
					t.Errorf("%s %.0fHz heatmap max diff = %.4f dB, want <= 0.05 dB", id, hz, maxDiff)
				}
			}
		})
	}
}

func TestFOHDiffCollapsesInArena(t *testing.T) {
	p, _, rearDelayMs := newVenueCardioid(t, "arena")
	p.Sub.Alignment = project.SubAlignFOH
	timing, err := SubTimingFor(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(timing.Pairs) == 0 {
		t.Fatal("expected detected cardioid pairs")
	}
	for _, pair := range timing.Pairs {
		if math.Abs(pair.ConfiguredDiffMs-rearDelayMs) > 0.02 {
			t.Errorf("pair %s/%s configuredDiffMs = %.3f, want %.3f", pair.FrontID, pair.RearID, pair.ConfiguredDiffMs, rearDelayMs)
		}
		if pair.FOHDiffMs >= 0.5 {
			t.Errorf("arena pair %s/%s fohDiffMs = %.3f ms, want < 0.5 ms", pair.FrontID, pair.RearID, pair.FOHDiffMs)
		}
		if math.Abs(pair.EffectiveDiffMs-pair.FOHDiffMs) > 1e-6 {
			t.Errorf("in foh mode effectiveDiffMs (%.4f) != fohDiffMs (%.4f)", pair.EffectiveDiffMs, pair.FOHDiffMs)
		}
	}
}

func TestAlignSubArrayRecalcAndIdempotent(t *testing.T) {
	p, _, _ := newVenueCardioid(t, "arena")
	first, t1, err := AlignSubArray(p)
	if err != nil {
		t.Fatal(err)
	}
	if t1.DropDb >= 0.4 {
		t.Fatalf("first align drop = %.3f dB", t1.DropDb)
	}

	// 連続で2回実行しても結果が同じ(冪等)
	second, t2, err := AlignSubArray(first)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Venue.Subs, second.Venue.Subs) {
		t.Errorf("not idempotent: first=%+v second=%+v", first.Venue.Subs, second.Venue.Subs)
	}
	if t1.CommonDelayMs != t2.CommonDelayMs {
		t.Errorf("common delay changed on second align: %v -> %v", t1.CommonDelayMs, t2.CommonDelayMs)
	}

	// クロスオーバーを変えると Drop が悪化し、再計算で 0.4 dB 未満に戻る
	xoChanged := first.Clone()
	xoChanged.Sub.CrossoverHz = 150
	tXO, err := SubTimingFor(xoChanged)
	if err != nil {
		t.Fatal(err)
	}
	if tXO.DropDb <= 0.4 {
		t.Errorf("expected drop to worsen after crossover change to 150 Hz, got %.3f dB", tXO.DropDb)
	}
	xoAligned, tXOAligned, err := AlignSubArray(xoChanged)
	if err != nil {
		t.Fatal(err)
	}
	if tXOAligned.DropDb >= 0.4 {
		t.Errorf("re-aligned drop at 150 Hz = %.3f dB, want < 0.4 dB", tXOAligned.DropDb)
	}
	_ = xoAligned

	// メイン位置を変えると Drop が悪化し、再計算で 0.4 dB 未満に戻る
	mainMoved := first.Clone()
	mainMoved.Venue.Speakers[0].Y = -2
	mainMoved.Venue.Speakers[1].Y = -2
	tMoved, err := SubTimingFor(mainMoved)
	if err != nil {
		t.Fatal(err)
	}
	if tMoved.DropDb <= 0.4 {
		t.Errorf("expected drop to worsen after moving mains, got %.3f dB", tMoved.DropDb)
	}
	_, tMovedAligned, err := AlignSubArray(mainMoved)
	if err != nil {
		t.Fatal(err)
	}
	if tMovedAligned.DropDb >= 0.4 {
		t.Errorf("re-aligned drop after moving mains = %.3f dB, want < 0.4 dB", tMovedAligned.DropDb)
	}
}

func TestAlignSubArrayPortedCasesAndGuards(t *testing.T) {
	const sr = project.OutputSampleRate

	makeBase := func(presetID string, mains, subs []project.Speaker, fc, rolloff float64) project.Project {
		p := project.New()
		p, err := Apply(p, presetID)
		if err != nil {
			t.Fatal(err)
		}
		p.Sub.Enabled = "on"
		p.Sub.Model = project.SubModelPhysical
		p.Sub.Alignment = project.SubAlignManual
		p.Sub.CrossoverHz = fc
		p.Spatial.DistanceRolloff = rolloff
		p.Venue.Speakers = mains
		p.Venue.Subs = subs
		return p
	}

	// 8a. クロスオーバー・メイン位置・距離減衰・サンプル丸めの違いに追随
	mainsNear := []project.Speaker{{ID: "L", X: -6, Y: 2, Z: 3}, {ID: "R", X: 6, Y: 2, Z: 3}}
	mainsFar := []project.Speaker{{ID: "L", X: -12, Y: -6, Z: 12}, {ID: "R", X: 12, Y: -6, Z: 12}}
	arenaSubs, _ := buildCardioidSubs(80, 70)
	arena, _ := Get("arena")
	ref := FOHReference(arena)

	r60, t60, err := AlignSubArray(makeBase("arena", mainsFar, arenaSubs, 60, 0.8))
	if err != nil {
		t.Fatal(err)
	}
	r120, t120, err := AlignSubArray(makeBase("arena", mainsFar, arenaSubs, 120, 0.8))
	if err != nil {
		t.Fatal(err)
	}
	_, tNear, err := AlignSubArray(makeBase("arena", mainsNear, arenaSubs, 90, 0.55))
	if err != nil {
		t.Fatal(err)
	}
	_, tFar, err := AlignSubArray(makeBase("arena", mainsFar, arenaSubs, 90, 0.55))
	if err != nil {
		t.Fatal(err)
	}
	if _, d := independentPhaseAndDrop(r60.Venue.Speakers, r60.Venue.Subs, ref, 60, 0.8, sr); d >= 0.4 {
		t.Errorf("60Hz drop %.4f dB >= 0.4", d)
	}
	if _, d := independentPhaseAndDrop(r120.Venue.Speakers, r120.Venue.Subs, ref, 120, 0.8, sr); d >= 0.4 {
		t.Errorf("120Hz drop %.4f dB >= 0.4", d)
	}
	if tNear.CommonDelayMs == tFar.CommonDelayMs {
		t.Errorf("expected near/far common delays to differ, both %v", tNear.CommonDelayMs)
	}
	if t60.CommonDelayMs == t120.CommonDelayMs {
		t.Errorf("expected 60/120Hz common delays to differ, both %v", t60.CommonDelayMs)
	}

	// 距離減衰係数による重み変化
	asymMains := []project.Speaker{{ID: "M1", X: -2, Y: 0, Z: 1.2}, {ID: "M2", X: -2, Y: -2, Z: 1.2}}
	lhSubs, _ := buildCardioidSubs(12, 14)
	_, tRoll0, err := AlignSubArray(makeBase("livehouse", asymMains, lhSubs, 90, 0))
	if err != nil {
		t.Fatal(err)
	}
	_, tRoll15, err := AlignSubArray(makeBase("livehouse", asymMains, lhSubs, 90, 1.5))
	if err != nil {
		t.Fatal(err)
	}
	if tRoll0.CommonDelayMs == tRoll15.CommonDelayMs {
		t.Errorf("expected rolloff 0 vs 1.5 to change common delay, both %v", tRoll0.CommonDelayMs)
	}

	// 8b. 負の遅延: 15度未満はスキップ(0ms)、15度以上は最小非負周期に折り返し
	livehouse, _ := Get("livehouse")
	lhRef := FOHReference(livehouse)
	nearMain := []project.Speaker{{ID: "M", X: 0, Y: 5, Z: 1.2}}
	smallNegSub := []project.Speaker{{ID: "S", X: 0, Y: 5 - (spatial.SpeedOfSound/90)*(10.0/360.0), Z: 1.2}}
	_, tSkip, err := AlignSubArray(makeBase("livehouse", nearMain, smallNegSub, 90, 0))
	if err != nil {
		t.Fatal(err)
	}
	if tSkip.CommonDelayMs != 0 || tSkip.Capped {
		t.Errorf("small negative phase should skip wrap: common=%v capped=%v", tSkip.CommonDelayMs, tSkip.Capped)
	}

	wrapSub := []project.Speaker{{ID: "S", X: 0, Y: 5 - (spatial.SpeedOfSound/90)*(60.0/360.0), Z: 1.2}}
	pWrap, tWrap, err := AlignSubArray(makeBase("livehouse", nearMain, wrapSub, 90, 0))
	if err != nil {
		t.Fatal(err)
	}
	if tWrap.CommonDelayMs <= 0 || tWrap.CommonDelayMs >= 1000.0/90.0 || tWrap.Capped {
		t.Errorf("unexpected wrapped common delay: %v capped=%v", tWrap.CommonDelayMs, tWrap.Capped)
	}
	if _, d := independentPhaseAndDrop(pWrap.Venue.Speakers, pWrap.Venue.Subs, lhRef, 90, 0, sr); d >= 0.05 {
		t.Errorf("wrapped drop = %.4f dB >= 0.05", d)
	}

	// 8c. 複数周期: 平均到達時間差に近い非負周期を選択
	const distMs = 18.0
	farMain := []project.Speaker{{ID: "M", X: 0, Y: 10 - (spatial.SpeedOfSound*distMs)/1000.0, Z: 1.2}}
	closeSub := []project.Speaker{{ID: "S", X: 0, Y: 10, Z: 1.2}}
	_, tMulti, err := AlignSubArray(makeBase("hall", farMain, closeSub, 90, 0))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(tMulti.CommonDelayMs-distMs) >= 0.1 || tMulti.Capped {
		t.Errorf("multi-period commonDelay = %v ms, want ~%.1f ms (capped=%v)", tMulti.CommonDelayMs, distMs, tMulti.Capped)
	}

	// 8d. 50ms 上限(前後差は崩さない)
	farBehindMains := []project.Speaker{{ID: "L", X: -12, Y: -30, Z: 8}, {ID: "R", X: 12, Y: -30, Z: 8}}
	pCap, tCap, err := AlignSubArray(makeBase("arena", farBehindMains, arenaSubs, 90, 0.55))
	if err != nil {
		t.Fatal(err)
	}
	if !tCap.Capped {
		t.Errorf("expected capped=true for far behind mains")
	}
	for _, s := range pCap.Venue.Subs {
		if s.SubDelayMs < 0 || s.SubDelayMs > project.SubDelayMaxMs {
			t.Errorf("delay out of bounds: %v", s.SubDelayMs)
		}
	}
	if diff := pCap.Venue.Subs[1].SubDelayMs - pCap.Venue.Subs[0].SubDelayMs; math.Abs(diff-3.50) > 1e-6 {
		t.Errorf("capped pair diff changed: %.4f, want 3.50", diff)
	}

	// すでに高い共通遅延を持っていても、共通分を引いて相対差だけから再計算する
	highBase := []project.Speaker{
		{ID: "F", X: 0, Y: 0, Z: 0.5, SubDelayMs: 45, SubPolarity: project.SubPolarityNormal},
		{ID: "R", X: 0, Y: -1.2, Z: 0.5, SubDelayMs: 48.5, SubPolarity: project.SubPolarityInverted},
	}
	pHigh, tHigh, err := AlignSubArray(makeBase("arena", farBehindMains, highBase, 90, 0.55))
	if err != nil {
		t.Fatal(err)
	}
	if !tHigh.Capped {
		t.Errorf("expected capped=true for highBase + farBehindMains")
	}
	if diff := pHigh.Venue.Subs[1].SubDelayMs - pHigh.Venue.Subs[0].SubDelayMs; math.Abs(diff-3.50) > 1e-6 {
		t.Errorf("highBase pair diff changed: %.4f, want 3.50", diff)
	}

	// 相対差自体がほぼ 50 ms に達しているときは余裕が 0 ms
	fullSpan := []project.Speaker{
		{ID: "F", X: 0, Y: 0, Z: 0.5, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal},
		{ID: "R", X: 0, Y: -1.2, Z: 0.5, SubDelayMs: 50, SubPolarity: project.SubPolarityInverted},
	}
	_, tFull, err := AlignSubArray(makeBase("arena", farBehindMains, fullSpan, 90, 0.55))
	if err != nil {
		t.Fatal(err)
	}
	if !tFull.Capped || tFull.CommonDelayMs != 0 {
		t.Errorf("expected capped=true commonDelayMs=0, got capped=%v common=%v", tFull.Capped, tFull.CommonDelayMs)
	}

	// 負の subDelayMs を持つ入力は 0..50 に丸められ、元の引数は書き換わらない
	negInput := makeBase("arena", mainsFar, []project.Speaker{
		{ID: "F", X: 0, Y: 0, Z: 0.5, SubDelayMs: -3.0, SubPolarity: project.SubPolarityNormal},
		{ID: "R", X: 0, Y: -1.2, Z: 0.5, SubDelayMs: 3.5, SubPolarity: project.SubPolarityInverted},
	}, 90, 0.55)
	pNegOut, _, err := AlignSubArray(negInput)
	if err != nil {
		t.Fatal(err)
	}
	if negInput.Venue.Subs[0].SubDelayMs != -3.0 {
		t.Errorf("AlignSubArray mutated caller input: %v", negInput.Venue.Subs[0].SubDelayMs)
	}
	if pNegOut.Venue.Subs[0].SubDelayMs < 0 || pNegOut.Venue.Subs[1].SubDelayMs > 50 {
		t.Errorf("output delays out of range: %+v", pNegOut.Venue.Subs)
	}

	// 8e. ガード: 相殺(サブ/メイン)・メインなし・サブなし + 変更なし & 引数非破壊
	checkGuard := func(name string, in project.Project, wantGuard string) {
		t.Helper()
		in.Sub.Model = project.SubModelClassic
		in.Sub.Alignment = project.SubAlignFOH
		origCopy := in.Clone()
		// in のスライスが nil でも Clone() が空スライスにするため、元の長さを保持したまま比較する
		if in.Venue.Speakers == nil {
			origCopy.Venue.Speakers = nil
		}
		if in.Venue.Subs == nil {
			origCopy.Venue.Subs = nil
		}
		got, timing, err := AlignSubArray(in)
		if err != nil {
			t.Fatalf("%s error: %v", name, err)
		}
		if timing.Guarded != wantGuard {
			t.Errorf("%s guarded = %q, want %q", name, timing.Guarded, wantGuard)
		}
		if got.Sub.Model != origCopy.Sub.Model || got.Sub.Alignment != origCopy.Sub.Alignment {
			t.Errorf("%s guarded changed model/alignment: %+v", name, got.Sub)
		}
		if len(got.Venue.Subs) != len(origCopy.Venue.Subs) || (len(got.Venue.Subs) > 0 && !reflect.DeepEqual(got.Venue.Subs, origCopy.Venue.Subs)) {
			t.Errorf("%s guarded changed subs: %+v vs %+v", name, got.Venue.Subs, origCopy.Venue.Subs)
		}
		if !reflect.DeepEqual(in, origCopy) {
			t.Errorf("%s mutated caller project", name)
		}
		if timing.Units == nil || timing.Pairs == nil {
			t.Errorf("%s returned nil slice in SubTiming", name)
		}
	}

	mains := []project.Speaker{{ID: "L", X: -5, Y: 0, Z: 5}, {ID: "R", X: 5, Y: 0, Z: 5}}
	cancelledSubs := []project.Speaker{
		{ID: "F", X: 0, Y: 0, Z: 0.5, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal},
		{ID: "R", X: 0, Y: 0, Z: 0.5, SubDelayMs: 0, SubPolarity: project.SubPolarityInverted},
	}
	checkGuard("cancelled-subs", makeBase("hall", mains, cancelledSubs, 90, 0.55), SubGuardCancelled)

	halfWave := spatial.SpeedOfSound / (2 * 90.0)
	cancelledMains := []project.Speaker{{ID: "L", X: 0, Y: 0, Z: 1.2}, {ID: "R", X: 0, Y: halfWave, Z: 1.2}}
	checkGuard("cancelled-mains", makeBase("hall", cancelledMains, []project.Speaker{{ID: "F", X: 0, Y: 0, Z: 0.5}}, 90, 0), SubGuardCancelled)
	checkGuard("no-mains", makeBase("hall", nil, arenaSubs, 90, 0.55), SubGuardNoMains)
	checkGuard("no-subs", makeBase("hall", mains, nil, 90, 0.55), SubGuardNoSubs)
}

func TestAlignSubArrayPreservesUnrelatedFieldsAndNonMutation(t *testing.T) {
	p, _, _ := newVenueCardioid(t, "hall")
	p.Sources = []project.Source{{ID: "s1", Path: "/tmp/a.wav", Role: project.RoleMix, GainDb: -2}}
	p.Venue.Subs[0].SubGainDb = -3
	p.Venue.Subs[1].SubGainDb = 2
	p.Venue.Subs[0].SubDelayMs = 4
	p.Venue.Subs[1].SubDelayMs = 7.5
	snapshot := p.Clone()

	out, _, err := AlignSubArray(p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, snapshot) {
		t.Fatalf("input project was mutated")
	}
	if !reflect.DeepEqual(out.Sources, snapshot.Sources) {
		t.Errorf("sources changed")
	}
	for i := range out.Venue.Subs {
		a, b := out.Venue.Subs[i], snapshot.Venue.Subs[i]
		if a.ID != b.ID || a.X != b.X || a.Y != b.Y || a.Z != b.Z || a.SubPolarity != b.SubPolarity || a.SubGainDb != b.SubGainDb {
			t.Errorf("sub[%d] unrelated field changed: got %+v, want %+v", i, a, b)
		}
	}
	// out のスライスを変更しても p に影響しない
	out.Venue.Subs[0].X = 999
	if p.Venue.Subs[0].X == 999 {
		t.Errorf("out shares subs slice with input")
	}
}

func TestManualDelayRoundTripNotRewritten(t *testing.T) {
	p, _, _ := newVenueCardioid(t, "arena")
	p.Venue.Subs[0].SubDelayMs = 2.25
	p.Venue.Subs[1].SubDelayMs = 5.75
	p.Sub.Alignment = project.SubAlignManual

	path := filepath.Join(t.TempDir(), "manual.json")
	if err := project.Save(path, p); err != nil {
		t.Fatal(err)
	}
	loaded, err := project.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Sub.Alignment != project.SubAlignManual {
		t.Errorf("alignment changed on load: %q", loaded.Sub.Alignment)
	}
	if loaded.Venue.Subs[0].SubDelayMs != 2.25 || loaded.Venue.Subs[1].SubDelayMs != 5.75 {
		t.Errorf("subDelayMs changed on load: %+v", loaded.Venue.Subs)
	}
}

func TestSubTimingMatchesSubModelParamsAndEdgeCases(t *testing.T) {
	const sr = project.OutputSampleRate
	modes := []struct {
		name      string
		model     string
		alignment string
	}{
		{"classic", project.SubModelClassic, project.SubAlignFOH},
		{"physical-foh", project.SubModelPhysical, project.SubAlignFOH},
		{"physical-manual", project.SubModelPhysical, project.SubAlignManual},
	}

	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			p, pr, _ := newVenueCardioid(t, "arena")
			p.Sub.Model = m.model
			p.Sub.Alignment = m.alignment
			p.Venue.Subs[0].SubDelayMs = 1.5
			p.Venue.Subs[1].SubDelayMs = 5.0
			params := SubModelParamsFor(pr, p, sr)

			timing, err := SubTimingFor(p)
			if err != nil {
				t.Fatal(err)
			}
			if len(timing.Units) != len(params.Subs) {
				t.Fatalf("units len %d != params len %d", len(timing.Units), len(params.Subs))
			}
			for i, u := range timing.Units {
				wantEffMs := float64(params.Subs[i].ExtraDelaySamp) * 1000.0 / float64(sr)
				if math.Abs(u.EffectiveMs-wantEffMs) > 1e-9 {
					t.Errorf("unit[%d] effectiveMs = %.9f, want %.9f", i, u.EffectiveMs, wantEffMs)
				}
				if m.model == project.SubModelClassic {
					if u.ConfiguredMs != 0 || u.Inverted {
						t.Errorf("classic unit[%d] should report active values only: %+v", i, u)
					}
					if len(timing.Pairs) != 0 {
						t.Errorf("classic should have no active inverted pairs, got %d", len(timing.Pairs))
					}
				}
			}
		})
	}

	// サブ off でも計算できる & 未知の会場はエラー
	pOff, _, _ := newVenueCardioid(t, "club")
	pOff.Sub.Enabled = "off"
	if tOff, err := SubTimingFor(pOff); err != nil || len(tOff.Units) == 0 {
		t.Fatalf("SubTimingFor with sub=off failed: timing=%+v err=%v", tOff, err)
	}
	pBad := pOff.Clone()
	pBad.Venue.Preset = "nonexistent"
	if _, err := SubTimingFor(pBad); err == nil {
		t.Errorf("expected error for unknown preset in SubTimingFor")
	}
	if _, _, err := AlignSubArray(pBad); err == nil {
		t.Errorf("expected error for unknown preset in AlignSubArray")
	}

	// 前後ペア検出: x差 > 0.5m は対象外、同じ前列台を複数の後列が共有可能
	pPair, _, _ := newVenueCardioid(t, "hall")
	pPair.Venue.Subs = []project.Speaker{
		{ID: "F1", X: 0, Y: 0, Z: 0.5, SubPolarity: project.SubPolarityNormal, SubDelayMs: 0},
		{ID: "R1", X: -0.4, Y: -1.0, Z: 0.5, SubPolarity: project.SubPolarityInverted, SubDelayMs: 3.0},
		{ID: "R2", X: 0.4, Y: -1.2, Z: 0.5, SubPolarity: project.SubPolarityInverted, SubDelayMs: 3.5},
		{ID: "R_FAR", X: 0.6, Y: -1.0, Z: 0.5, SubPolarity: project.SubPolarityInverted, SubDelayMs: 3.0},
	}
	tPair, err := SubTimingFor(pPair)
	if err != nil {
		t.Fatal(err)
	}
	if len(tPair.Pairs) != 2 {
		t.Fatalf("expected 2 pairs, got %d: %+v", len(tPair.Pairs), tPair.Pairs)
	}
	if tPair.Pairs[0].FrontID != "F1" || tPair.Pairs[0].RearID != "R1" ||
		tPair.Pairs[1].FrontID != "F1" || tPair.Pairs[1].RearID != "R2" {
		t.Errorf("unexpected pairs: %+v", tPair.Pairs)
	}
}

func TestSubTimingCurrentCancelledSeparatedFromGuarded(t *testing.T) {
	// 1. アリーナのカーディオイド配置で全台 subDelayMs=0、alignment=foh、90 Hz のとき:
	//    - 再計算は前後差(位置差 1.2 m)を保つため相殺しない -> Guarded == ""
	//    - 現在の設定は auto FOH 遅延で前後が同時到達・逆相となり相殺する -> CurrentCancelled == true, PhaseDiffDeg/DropDb == 0
	//    - AlignSubArray は成功して Drop < 0.4 dB
	p, _, _ := newVenueCardioid(t, "arena")
	p.Sub.Alignment = project.SubAlignFOH
	p.Sub.CrossoverHz = 90
	for i := range p.Venue.Subs {
		p.Venue.Subs[i].SubDelayMs = 0
	}

	timing, err := SubTimingFor(p)
	if err != nil {
		t.Fatal(err)
	}
	if timing.Guarded != "" {
		t.Fatalf("guarded = %q, want empty", timing.Guarded)
	}
	if !timing.CurrentCancelled {
		t.Fatalf("currentCancelled = false, want true")
	}
	if timing.PhaseDiffDeg != 0 || timing.DropDb != 0 {
		t.Errorf("cancelled current values should be 0: phase=%v drop=%v", timing.PhaseDiffDeg, timing.DropDb)
	}

	aligned, alignedTiming, err := AlignSubArray(p)
	if err != nil {
		t.Fatal(err)
	}
	if alignedTiming.Guarded != "" {
		t.Fatalf("AlignSubArray guarded = %q, want empty", alignedTiming.Guarded)
	}
	if alignedTiming.CurrentCancelled {
		t.Fatalf("AlignSubArray currentCancelled = true, want false")
	}
	if alignedTiming.DropDb >= 0.4 {
		t.Errorf("AlignSubArray dropDb = %.4f dB, want < 0.4 dB", alignedTiming.DropDb)
	}
	if aligned.Sub.Alignment != project.SubAlignManual {
		t.Errorf("aligned alignment = %q, want manual", aligned.Sub.Alignment)
	}

	// 2. メインなし / サブなし では CurrentCancelled == false
	pNoMains := p.Clone()
	pNoMains.Venue.Speakers = nil
	tNoMains, err := SubTimingFor(pNoMains)
	if err != nil {
		t.Fatal(err)
	}
	if tNoMains.Guarded != SubGuardNoMains || tNoMains.CurrentCancelled {
		t.Errorf("no-mains: guarded=%q currentCancelled=%v, want %q/false", tNoMains.Guarded, tNoMains.CurrentCancelled, SubGuardNoMains)
	}

	pNoSubs := p.Clone()
	pNoSubs.Venue.Subs = nil
	tNoSubs, err := SubTimingFor(pNoSubs)
	if err != nil {
		t.Fatal(err)
	}
	if tNoSubs.Guarded != SubGuardNoSubs || tNoSubs.CurrentCancelled {
		t.Errorf("no-subs: guarded=%q currentCancelled=%v, want %q/false", tNoSubs.Guarded, tNoSubs.CurrentCancelled, SubGuardNoSubs)
	}

	// 3. Guarded(cancelled) でも現在の設定が打ち消し合わないなら現在値を計算する(例: classic では極性反転が無効)
	pClassicCancelled := p.Clone()
	pClassicCancelled.Sub.Model = project.SubModelClassic
	pClassicCancelled.Venue.Subs = []project.Speaker{
		{ID: "F", X: 0, Y: 0, Z: 0.5, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal},
		{ID: "R", X: 0, Y: 0, Z: 0.5, SubDelayMs: 0, SubPolarity: project.SubPolarityInverted},
	}
	tClassic, err := SubTimingFor(pClassicCancelled)
	if err != nil {
		t.Fatal(err)
	}
	if tClassic.Guarded != SubGuardCancelled {
		t.Errorf("classic guarded = %q, want %q", tClassic.Guarded, SubGuardCancelled)
	}
	if tClassic.CurrentCancelled {
		t.Errorf("classic currentCancelled = true, want false (polarity ignored in classic)")
	}
}

// directMainPlusSubLevelDb は 90 Hz の直接音のみについて、メインとサブの合成音圧レベル(dB)を返す。
// 振幅・位相の扱いは実際の再生経路(internal/render/direct.go, internal/dsp/filters.go)に合わせる:
//   - 左右同一の単位正弦波 bus[0] = bus[1] = x を入力と仮定する
//   - メイン: speakerFeed は 2 本以上のとき bus[i%2] = x (1 本のときは (L+R)/2 = x)。
//     LR4 ハイパス(2次 Butterworth 2段)の fc での伝達関数は H_HP4(fc) = (j/√2)^2 = -0.5
//   - サブ: mono = bus[0] + bus[1] = 2x。
//     LR4 ローパス(2次 Butterworth 2段)の fc での伝達関数は H_LP4(fc) = (-j/√2)^2 = -0.5。
//     さらに direct.go の subG = DbToLin(p.Sub.LevelDb) / len(subs) で台数割りするため、
//     1台あたりのクロスオーバー後ゲインは 2 * (-0.5) * DbToLin(p.Sub.LevelDb) / len(subs) = -DbToLin(p.Sub.LevelDb) / len(subs)
//     (p.Sub.LevelDb は project.New() の既定値 3 dB をそのまま使う)
//   - HRIR・空気吸収・指向性・反射・定在波は含めない(直接音のみ)
func directMainPlusSubLevelDb(p project.Project, pos [3]float64, hz float64, sr int) float64 {
	omega := 2 * math.Pi * hz / float64(sr)
	rolloff := p.Spatial.DistanceRolloff
	var re, im float64

	// メイン: LR4 HP at fc -> -0.5
	const mainXover = -0.5
	for _, m := range p.Venue.Speakers {
		dx, dy, dz := m.X-pos[0], m.Y-pos[1], m.Z-pos[2]
		d := math.Sqrt(dx*dx + dy*dy + dz*dz)
		g := mainXover * spatial.Gain(d, rolloff)
		samp := spatial.DelaySamples(d, sr)
		re += g * math.Cos(-omega*float64(samp))
		im += g * math.Sin(-omega*float64(samp))
	}

	// サブ: mono(2x) * LR4 LP(-0.5) * DbToLin(LevelDb)/len(subs) -> -DbToLin(LevelDb)/len(subs)
	if len(p.Venue.Subs) > 0 {
		subXover := -dsp.DbToLin(p.Sub.LevelDb) / float64(len(p.Venue.Subs))
		for _, s := range p.Venue.Subs {
			dx, dy, dz := s.X-pos[0], s.Y-pos[1], s.Z-pos[2]
			d := math.Sqrt(dx*dx + dy*dy + dz*dz)
			pol := 1.0
			if s.SubPolarity == project.SubPolarityInverted {
				pol = -1.0
			}
			g := subXover * pol * dsp.DbToLin(s.SubGainDb) * spatial.Gain(d, rolloff)
			samp := spatial.DelaySamples(d, sr) + int(math.Round(s.SubDelayMs*1e-3*float64(sr)))
			re += g * math.Cos(-omega*float64(samp))
			im += g * math.Sin(-omega*float64(samp))
		}
	}

	mag := math.Hypot(re, im)
	return 20 * math.Log10(math.Max(mag, 1e-9))
}

func TestAlignSubArrayCombinedMainPlusSubSeats(t *testing.T) {
	const sr = project.OutputSampleRate
	const hz = 90.0
	venues := []string{"club", "livehouse", "hall", "arena", "outdoor", "dome"}
	for _, id := range venues {
		orig, pr, _ := newVenueCardioid(t, id)
		aligned, timing, err := AlignSubArray(orig)
		if err != nil {
			t.Fatal(err)
		}
		if timing.Guarded != "" {
			t.Fatalf("%s unexpectedly guarded: %q", id, timing.Guarded)
		}

		seats := []struct {
			name string
			pos  [3]float64
		}{
			{"前方", [3]float64{0, pr.DepthM * 0.15, 1.2}},
			{"中央", [3]float64{0, pr.DepthM * 0.50, 1.2}},
			{"右端寄り", [3]float64{pr.WidthM * 0.35, pr.DepthM * 0.50, 1.2}},
			{"後方", [3]float64{0, pr.DepthM * 0.90, 1.2}},
		}
		for _, seat := range seats {
			beforeDb := directMainPlusSubLevelDb(orig, seat.pos, hz, sr)
			afterDb := directMainPlusSubLevelDb(aligned, seat.pos, hz, sr)
			diff := afterDb - beforeDb
			t.Logf("%s %s %.2f %.2f %+.2f", id, seat.name, beforeDb, afterDb, diff)
			// 中央(FOH基準点)では適用後が適用前より 0.1 dB を超えて下がらないことだけを検証する。
			// 他の席は基準点合わせの結果として悪化しうるため、閾値で縛らず記録にとどめる。
			if seat.name == "中央" && diff < -0.1 {
				t.Errorf("%s 中央: 適用後が適用前より %.2f dB 下がった (許容 -0.1 dB)", id, diff)
			}
		}
	}
}
