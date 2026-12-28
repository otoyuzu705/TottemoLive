package render

import (
	"context"
	"math"
	"testing"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

func peakSample(x []float32) (idx int, val float32) {
	var best float32
	for i, v := range x {
		a := v
		if a < 0 {
			a = -a
		}
		if a > best {
			best = a
			idx = i
			val = v
		}
	}
	return idx, val
}

func impulseStereo(n, pos int, l, r float32) [][]float32 {
	out := [][]float32{make([]float32, n), make([]float32, n)}
	out[0][pos] = l
	out[1][pos] = r
	return out
}

func rms(x []float32) float64 {
	var s float64
	for _, v := range x {
		s += float64(v) * float64(v)
	}
	return math.Sqrt(s / float64(max(len(x), 1)))
}

func runDirectTest(t *testing.T, p project.Project, in [][]float32, total int) [][]float32 {
	t.Helper()
	if len(p.Sources) == 0 {
		p.Sources = []project.Source{{ID: "dummy", Path: "dummy.wav", Role: project.RoleMix}}
	}
	pp, err := prepare(p)
	if err != nil {
		t.Fatal(err)
	}
	out, err := directCompute(context.Background(), pp, in, total)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// 1台のフィルについて到達サンプル・ゲイン・入力選択・ミュート・Solo を直接確かめる。
func TestFillDirectArrivalGainInputMuteSolo(t *testing.T) {
	base := baseProject()
	base.Sources = []project.Source{{ID: "dummy", Path: "dummy.wav", Role: project.RoleMix}}
	base.Venue.Preset = "outdoor"
	base.Reverb.Mix = 0
	base.Reverb.EarlyMix = 0
	base.Sub.Enabled = "off"
	base.Spatial.AirAbsorption = 0
	base.Spatial.AirCompensation = 0
	base.Spatial.PaDirectivity = spatial.DirectivityOmni
	base.Venue.Speakers = []project.Speaker{{ID: "L", X: -10, Y: 0, Z: 5}, {ID: "R", X: 10, Y: 0, Z: 5}}
	base.Listener = project.Listener{X: 0, Y: 5, Z: 1.2}
	base.Venue.Fills = []project.Fill{{
		ID: "FF1", Kind: project.FillKindFront,
		X: 0, Y: 0, Z: 1.2,
		Input: project.FillInputMono, GainDb: 0, DelayMs: 25,
		LowCutHz: 120, HorizDeg: 100, VertDeg: 60,
	}}
	base.Venue.Solo = project.SoloFill

	const n = 20000
	const impPos = 200
	in := impulseStereo(n, impPos, 1.0, 0.0) // L のみ

	runDirect := func(p project.Project) [][]float32 {
		t.Helper()
		pp, err := prepare(p)
		if err != nil {
			t.Fatal(err)
		}
		out, err := directCompute(context.Background(), pp, in, n)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. 到達サンプル(伝搬遅延 + delayMs + HRIR のオンセット)
	outMono := runDirect(base)
	p0 := base.Clone()
	p0.Venue.Fills[0].DelayMs = 0
	outZero := runDirect(p0)

	i0, _ := peakSample(outZero[0])
	i1, _ := peakSample(outMono[0])
	wantDiff := fillDelaySamples(25, sampleRate)
	if got := i1 - i0; got != wantDiff {
		t.Errorf("fill delay sample diff = %d, want %d (i0=%d i1=%d)", got, wantDiff, i0, i1)
	}
	_, _, fillDist := spatial.Direction(base.Listener.X, base.Listener.Y, base.Listener.Z, base.Listener.YawDeg, 0, 0, 1.2)
	ref := base.Clone()
	ref.Venue.Solo = project.SoloMain
	ref.Venue.Speakers = []project.Speaker{{ID: "Ref", X: 0, Y: 0, Z: 1.2}}
	outRef := runDirect(ref)
	iRef, _ := peakSample(outRef[0])
	// フィル正面(az=0, el=0)の delay=0 到達時刻は同じ位置のメインと近い(LR4 HP の群遅延ぶんわずかにずれる)
	wantDist := spatial.DelaySamples(fillDist, sampleRate)
	if math.Abs(float64(i0-impPos-(iRef-impPos))) > 10 {
		t.Errorf("fill zero-delay arrival %d vs main ref %d (distDelay=%d)", i0-impPos, iRef-impPos, wantDist)
	}

	// 2. ゲイン(-6 dB)
	pg := base.Clone()
	pg.Venue.Fills[0].GainDb = -6
	outGain := runDirect(pg)
	gainRatio := rms(outGain[0]) / rms(outMono[0])
	if math.Abs(gainRatio-dsp.DbToLin(-6)) > 1e-4 {
		t.Errorf("fill -6dB gain ratio = %.5f, want %.5f", gainRatio, dsp.DbToLin(-6))
	}

	// 3. 入力選択(left / right / mono)
	pL := base.Clone()
	pL.Venue.Fills[0].Input = project.FillInputLeft
	pR := base.Clone()
	pR.Venue.Fills[0].Input = project.FillInputRight
	outL := runDirect(pL)
	outR := runDirect(pR)
	if r := rms(outL[0]) / rms(outMono[0]); math.Abs(r-2.0) > 1e-4 {
		t.Errorf("left input ratio vs mono(L=1,R=0) = %.5f, want 2.0", r)
	}
	if rms(outR[0]) != 0 || rms(outR[1]) != 0 {
		t.Errorf("right input should be silent for L-only impulse: rms=%g/%g", rms(outR[0]), rms(outR[1]))
	}

	// 4. Mute / Solo(Solo はミュートより優先)
	pMuted := base.Clone()
	pMuted.Venue.Solo = project.SoloNone
	pMuted.Venue.MainMuted = true
	pMuted.Venue.Fills[0].Muted = true
	if out := runDirect(pMuted); rms(out[0]) != 0 || rms(out[1]) != 0 {
		t.Errorf("muted main+fill should be silent")
	}

	// Solo="fill" は Fill.Muted=true より優先して鳴らす
	pSoloFill := pMuted.Clone()
	pSoloFill.Venue.Solo = project.SoloFill
	if out := runDirect(pSoloFill); rms(out[0]) == 0 {
		t.Errorf("solo=fill should override fill.muted")
	}

	// Solo="main" は MainMuted=true より優先して鳴らし、フィルは鳴らさない
	pSoloMain := base.Clone()
	pSoloMain.Venue.MainMuted = true
	pSoloMain.Venue.Solo = project.SoloMain
	outMainOnly := runDirect(pSoloMain)
	pMainNoFill := base.Clone()
	pMainNoFill.Venue.Solo = project.SoloNone
	pMainNoFill.Venue.Fills = nil
	outMainNoFill := runDirect(pMainNoFill)
	if maxDiff, n := compareAudio(t, "solo=main", outMainOnly, outMainNoFill); !sameAsLegacy(maxDiff, n) {
		t.Errorf("solo=main mismatch: maxDiff=%g n=%d", maxDiff, n)
	}

	// Solo="sub" は SubMuted=true より優先してサブだけを鳴らす
	pSoloSub := base.Clone()
	pSoloSub.Sub.Enabled = "on"
	pSoloSub.Venue.SubMuted = true
	pSoloSub.Venue.Solo = project.SoloSub
	if out := runDirect(pSoloSub); rms(out[0]) == 0 {
		t.Errorf("solo=sub should override subMuted")
	}
}

// 遅延の提案どおりに、代表席でのフィルと最も早いメインの直接音の到達差が ±1 サンプルになること。
func TestFillDelaySuggestionMatchesRenderedArrival(t *testing.T) {
	arena, _ := venue.Get("arena")
	p := baseProject()
	p.Venue.Preset = "arena"
	p.Venue.Speakers = arena.Speakers
	p.Venue.Subs = arena.Subs
	p.Sub.Enabled = "off"
	p.Reverb.Mix = 0
	p.Reverb.EarlyMix = 0
	p.Spatial.AirAbsorption = 0
	p.Spatial.AirCompensation = 0
	p.Spatial.PaDirectivity = spatial.DirectivityOmni
	p.Venue.Fills = []project.Fill{{
		ID: "FF1", Kind: project.FillKindFront,
		X: -2, Y: 0, Z: 1.4,
		Input: project.FillInputMono, LowCutHz: 20, HorizDeg: 100, VertDeg: 60,
	}}
	pt := venue.DefaultFrontFillRefPoint(arena, p.Venue.Fills[0])
	const offsetMs = 5.0
	sug, err := venue.SuggestFillDelay(p, arena, 0, pt, offsetMs)
	if err != nil {
		t.Fatal(err)
	}
	if sug.Negative || sug.Capped {
		t.Fatalf("unexpected suggestion: %+v", sug)
	}
	p.Venue.Fills[0].DelayMs = sug.DelayMs
	p.Listener = project.Listener{X: pt[0], Y: pt[1], Z: pt[2]}

	in := impulseStereo(8192, 100, 1, 1)

	pm := p.Clone()
	pm.Venue.Solo = project.SoloMain
	dm := runDirectTest(t, pm, in, len(in[0]))
	pf := p.Clone()
	pf.Venue.Solo = project.SoloFill
	df := runDirectTest(t, pf, in, len(in[0]))

	// それぞれのピーク(最も早いメイン、およびフィル)を比較。
	// 両方同じ低域通過を持たないため、最初の立ち上がりではなくピーク(メインは左右で最も近い方)を使う。
	_, _, dL := spatial.Direction(pt[0], pt[1], pt[2], 0, arena.Speakers[0].X, arena.Speakers[0].Y, arena.Speakers[0].Z)
	_, _, dR := spatial.Direction(pt[0], pt[1], pt[2], 0, arena.Speakers[1].X, arena.Speakers[1].Y, arena.Speakers[1].Z)
	_, _, dF := spatial.Direction(pt[0], pt[1], pt[2], 0, p.Venue.Fills[0].X, p.Venue.Fills[0].Y, p.Venue.Fills[0].Z)
	wantMain := spatial.DelaySamples(math.Min(dL, dR), sampleRate)
	wantFill := spatial.DelaySamples(dF, sampleRate) + fillDelaySamples(sug.DelayMs, sampleRate)
	wantOff := int(math.Round(offsetMs * 1e-3 * sampleRate))
	if diff := (wantFill - wantMain) - wantOff; diff < -1 || diff > 1 {
		t.Fatalf("suggested arrival diff = %d samples, want %d ±1", wantFill-wantMain, wantOff)
	}

	// 実際の directCompute 出力の最初の発音時刻(ピークの 20% を超えた位置)も確認する
	firstOnset := func(buf [][]float32) int {
		_, pkL := peakSample(buf[0])
		_, pkR := peakSample(buf[1])
		pk := math.Max(math.Abs(float64(pkL)), math.Abs(float64(pkR)))
		th := pk * 0.2
		for i := range buf[0] {
			if math.Abs(float64(buf[0][i])) >= th || math.Abs(float64(buf[1][i])) >= th {
				return i
			}
		}
		return -1
	}
	om, of := firstOnset(dm), firstOnset(df)
	t.Logf("onset main=%d fill=%d diff=%d want=%d (suggestion delayMs=%.3f)", om, of, of-om, wantOff, sug.DelayMs)
	if math.Abs(float64((of-om)-wantOff)) > 1 {
		t.Errorf("rendered onset diff = %d samples, want %d ±1", of-om, wantOff)
	}
}

// サブを有効のままミュートしても、メインのクロスオーバーは外れない(音色が変わらない)。
// また、残響の励起からミュートされた系統が除かれ、フィルは残響を励起しない。
func TestSubMuteKeepsCrossoverAndReverbExcitation(t *testing.T) {
	in := [][]float32{make([]float32, 8192), make([]float32, 8192)}
	for i := range in[0] {
		low := float32(math.Sin(2 * math.Pi * 50 * float64(i) / sampleRate))
		high := float32(math.Sin(2 * math.Pi * 2000 * float64(i) / sampleRate))
		in[0][i], in[1][i] = low+high, low+high
	}

	pSubOn := baseProject()
	pSubOn.Sub.Enabled = "on"
	pSubOn.Sub.CrossoverHz = 120
	pSubOn.Venue.MainMuted = false
	pSubOn.Venue.SubMuted = true

	pSoloMain := baseProject()
	pSoloMain.Sub.Enabled = "on"
	pSoloMain.Sub.CrossoverHz = 120
	pSoloMain.Venue.Solo = project.SoloMain

	radSubMuted := newRadiatedProcWithMutes(true, true, false, pSubOn.Sub).Process(in)
	radFull := newRadiatedProcWithMutes(true, true, true, pSubOn.Sub).Process(in)
	radMainMuted := newRadiatedProcWithMutes(true, false, true, pSubOn.Sub).Process(in)

	// サブミュート時は 50 Hz が減り、2 kHz はフルと同じ
	p50Muted, p50Full := tonePower(radSubMuted, 50), tonePower(radFull, 50)
	if 10*math.Log10(p50Muted/p50Full) > -15 {
		t.Errorf("sub mute did not remove low band from reverb excitation: %.1f dB", 10*math.Log10(p50Muted/p50Full))
	}
	p2kMuted, p2kFull := tonePower(radSubMuted, 2000), tonePower(radFull, 2000)
	if math.Abs(10*math.Log10(p2kMuted/p2kFull)) > 0.1 {
		t.Errorf("sub mute altered high band: %.2f dB", 10*math.Log10(p2kMuted/p2kFull))
	}

	// メインミュート時は 2 kHz が減り、50 Hz は残る
	p2kMainMuted := tonePower(radMainMuted, 2000)
	p50MainMuted := tonePower(radMainMuted, 50)
	if 10*math.Log10(p2kMainMuted/p2kFull) > -15 {
		t.Errorf("main mute did not remove high band from reverb excitation: %.1f dB", 10*math.Log10(p2kMainMuted/p2kFull))
	}
	if math.Abs(10*math.Log10(p50MainMuted/p50Full)) > 0.5 {
		t.Errorf("main mute altered sub low band: %.2f dB", 10*math.Log10(p50MainMuted/p50Full))
	}

	// directProc でも SubMuted と SoloMain はビット一致(メインのクロスオーバーは同じ)
	d1 := runDirectTest(t, pSubOn, in, len(in[0]))
	d2 := runDirectTest(t, pSoloMain, in, len(in[0]))
	if maxDiff, n := compareAudio(t, "subMute vs soloMain direct", d1, d2); !sameAsLegacy(maxDiff, n) {
		t.Errorf("subMuted differed from soloMain: maxDiff=%g n=%d", maxDiff, n)
	}
	// サブ無効時は 50 Hz がメインにそのまま届くため、SubMuted よりはるかに大きい
	pSubOff := pSubOn.Clone()
	pSubOff.Sub.Enabled = "off"
	dOff := runDirectTest(t, pSubOff, in, len(in[0]))
	if 10*math.Log10(tonePower(d1[0], 50)/tonePower(dOff[0], 50)) > -15 {
		t.Errorf("sub mute should keep main high-pass crossover active")
	}

	// フィルのみ(Solo="fill")では後期残響の励起は無音
	pFill := pSubOn.Clone()
	pFill.Sources = []project.Source{{ID: "dummy", Path: "dummy.wav", Role: project.RoleMix}}
	pFill.Venue.Solo = project.SoloFill
	pFill.Venue.Fills = []project.Fill{{ID: "FF1", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, LowCutHz: 120, HorizDeg: 100, VertDeg: 60}}
	ppFill, err := prepare(pFill)
	if err != nil {
		t.Fatal(err)
	}
	revFill, err := reverbCompute(context.Background(), ppFill, in, [][]float32{{1, 0, 0}, {1, 0, 0}}, len(in[0]))
	if err != nil {
		t.Fatal(err)
	}
	if rms(revFill[0]) != 0 || rms(revFill[1]) != 0 {
		t.Errorf("fill should not excite late reverb: rms=%g/%g", rms(revFill[0]), rms(revFill[1]))
	}
}

func TestFirstArrivalWithFillsAndMutes(t *testing.T) {
	arena, _ := venue.Get("arena")
	p := baseProject()
	p.Venue.Preset = "arena"
	p.Venue.Speakers = arena.Speakers
	p.Venue.Subs = arena.Subs
	p.Listener = project.Listener{X: 0, Y: 5, Z: 1.2}

	// メインのみ
	mainArr := firstArrivalSamples(p)
	// フィルをメインより前に届く位置に置く
	p.Venue.Fills = []project.Fill{{ID: "FF1", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, DelayMs: 0}}
	fillArr := firstArrivalSamples(p)
	if fillArr >= mainArr {
		t.Errorf("closer fill should arrive earlier: fill=%d main=%d", fillArr, mainArr)
	}
	// 遅らせたフィル(delayMs=200)が Solo のとき、delayMs 込みの時刻になる
	p.Venue.Fills[0].DelayMs = 200
	p.Venue.Solo = project.SoloFill
	_, _, dF := spatial.Direction(0, 5, 1.2, 0, 0, 0, 1.4)
	wantFill200 := spatial.DelaySamples(dF, sampleRate) + fillDelaySamples(200, sampleRate)
	if got := firstArrivalSamples(p); got != wantFill200 {
		t.Errorf("solo=fill firstArrival = %d, want %d", got, wantFill200)
	}
	// どれも鳴らないときは 0
	p.Venue.Solo = project.SoloNone
	p.Venue.MainMuted = true
	p.Venue.SubMuted = true
	p.Venue.Fills[0].Muted = true
	if got := firstArrivalSamples(p); got != 0 {
		t.Errorf("all muted firstArrival = %d, want 0", got)
	}
	// サブのみ鳴るときはサブの到着時刻
	p.Venue.SubMuted = false
	if got := firstArrivalSamples(p); got <= 0 {
		t.Errorf("sub-only firstArrival = %d, want > 0", got)
	}
}

// フィルあり(200 ms 遅延含む)でチャンク不変性と窓プレビューの一致を確かめる。
func TestFillChunkInvarianceAndPreviewWindow(t *testing.T) {
	dir := t.TempDir()
	p := testProject(makeSource(t, dir))
	arena, _ := venue.Get("arena")
	p.Venue.Preset = "arena"
	p.Venue.Speakers = arena.Speakers
	p.Venue.Subs = arena.Subs
	p.Venue.Fills = []project.Fill{
		{ID: "FF1", Kind: project.FillKindFront, X: -2, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: -3, DelayMs: 200, LowCutHz: 120, HorizDeg: 100, VertDeg: 60},
		{ID: "FF2", Kind: project.FillKindFront, X: 2, Y: 0, Z: 1.4, Input: project.FillInputRight, GainDb: -6, DelayMs: 12, LowCutHz: 140, HorizDeg: 90, VertDeg: 50},
	}
	p.Listener = project.Listener{X: 0, Y: 5, Z: 1.2}
	p.Reverb.EarlyMix = 0.5

	a, err := (&Engine{chunk: 997}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&Engine{chunk: 65536}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "fill chunk", a.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("fill chunk invariance broken: maxDiff=%g n=%d", maxDiff, n)
	}

	// 窓プレビューが曲全体の同じ範囲と一致(200 ms 遅延のフィルあり)
	e := newTestEngine(t)
	full, err := e.Preview(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, start := range []float64{0, 1.5, 3.2} {
		w, err := e.previewWindow(context.Background(), p, start, 2)
		if err != nil {
			t.Fatal(err)
		}
		off := int(math.Round(w.StartSec * sampleRate))
		var xy, xx, yy float64
		for c := 0; c < 2; c++ {
			for i, v := range w.Audio[c] {
				f := float64(full.Audio[c][off+i])
				xy += float64(v) * f
				xx += float64(v) * float64(v)
				yy += f * f
			}
		}
		if xx == 0 || yy == 0 {
			t.Fatalf("start %v: silent window", start)
		}
		resid := 1 - xy*xy/(xx*yy)
		gainDb := 20 * math.Log10(math.Abs(xy/xx))
		if resid > 5e-3 {
			t.Errorf("start %v: window differs from full (residual %.1e)", start, resid)
		}
		if math.Abs(gainDb) > 2 {
			t.Errorf("start %v: loudness estimate off by %.2f dB", start, gainDb)
		}
	}
}

// どれも鳴らない場合(全ミュート、サブ無効で Solo=sub、フィル空で Solo=fill)にクラッシュ・NaN・無限ループを起こさない。
func TestNothingAudible(t *testing.T) {
	dir := t.TempDir()
	src := makeSource(t, dir)
	cases := []struct {
		name string
		mod  func(*project.Project)
	}{
		{"all muted", func(p *project.Project) {
			p.Venue.MainMuted = true
			p.Venue.SubMuted = true
			p.Venue.Fills = []project.Fill{{ID: "FF1", Kind: project.FillKindFront, Muted: true, LowCutHz: 120, HorizDeg: 100, VertDeg: 60}}
		}},
		{"solo=sub with sub off", func(p *project.Project) {
			p.Sub.Enabled = "off"
			p.Venue.Solo = project.SoloSub
		}},
		{"solo=fill with no fills", func(p *project.Project) {
			p.Venue.Fills = nil
			p.Venue.Solo = project.SoloFill
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := testProject(src)
			p.Reverb.EarlyMix = 0.5
			tc.mod(&p)
			e := newTestEngine(t)
			res, err := e.Preview(context.Background(), p, nil)
			if err != nil {
				t.Fatal(err)
			}
			for c := range res.Audio {
				for i, v := range res.Audio[c] {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
						t.Fatalf("non-finite sample at ch%d[%d]: %v", c, i, v)
					}
					if v != 0 {
						t.Fatalf("expected silence at ch%d[%d], got %v", c, i, v)
					}
				}
			}
			// 2回目(キャッシュ当たり)も正常終了する
			res2, err := e.Preview(context.Background(), p, nil)
			if err != nil {
				t.Fatal(err)
			}
			if res2.Frames != res.Frames {
				t.Fatalf("cached frames %d != %d", res2.Frames, res.Frames)
			}
		})
	}
}

// フィルの各フィールド・ミュート・Solo で必要なキャッシュ段だけが変わる。
func TestPreviewCacheInvalidationFills(t *testing.T) {
	dir := t.TempDir()
	base := testProject(makeSource(t, dir))
	base.Venue.Preset = "livehouse"
	live, _ := venue.Get("livehouse")
	base.Venue.Speakers = live.Speakers
	base.Venue.Subs = live.Subs
	base.Reverb = live.Reverb
	base.Reverb.EarlyMix = 0.5
	base.Venue.Fills = []project.Fill{
		{ID: "FF1", Kind: project.FillKindFront, X: -1.5, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: -6, DelayMs: 10, LowCutHz: 120, HorizDeg: 100, VertDeg: 60},
		{ID: "FF2", Kind: project.FillKindFront, X: 1.5, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: -6, DelayMs: 10, LowCutHz: 120, HorizDeg: 100, VertDeg: 60, Muted: true},
	}

	runInvalidationCases(t, base, []invalidationCase{
		// 鳴るフィルの変更: direct + early のみ
		{"fill.x", func(p *project.Project) { p.Venue.Fills[0].X = -2.0 }, []string{"direct", "early"}},
		{"fill.y", func(p *project.Project) { p.Venue.Fills[0].Y = 0.5 }, []string{"direct", "early"}},
		{"fill.z", func(p *project.Project) { p.Venue.Fills[0].Z = 1.8 }, []string{"direct", "early"}},
		{"fill.aimYawDeg", func(p *project.Project) { p.Venue.Fills[0].AimYawDeg = -15 }, []string{"direct", "early"}},
		{"fill.aimTiltDeg", func(p *project.Project) { p.Venue.Fills[0].AimTiltDeg = -10 }, []string{"direct", "early"}},
		{"fill.input", func(p *project.Project) { p.Venue.Fills[0].Input = project.FillInputLeft }, []string{"direct", "early"}},
		{"fill.gainDb", func(p *project.Project) { p.Venue.Fills[0].GainDb = -3 }, []string{"direct", "early"}},
		{"fill.delayMs", func(p *project.Project) { p.Venue.Fills[0].DelayMs = 20 }, []string{"direct", "early"}},
		{"fill.lowCutHz", func(p *project.Project) { p.Venue.Fills[0].LowCutHz = 180 }, []string{"direct", "early"}},
		{"fill.horizDeg", func(p *project.Project) { p.Venue.Fills[0].HorizDeg = 120 }, []string{"direct", "early"}},
		{"fill.vertDeg", func(p *project.Project) { p.Venue.Fills[0].VertDeg = 80 }, []string{"direct", "early"}},
		{"fill.id (early seed)", func(p *project.Project) { p.Venue.Fills[0].ID = "FF1x" }, []string{"early"}},
		// ミュートされたフィルの変更: どの段も再計算しない
		{"muted fill.x", func(p *project.Project) { p.Venue.Fills[1].X = 2.5 }, nil},
		{"muted fill.gainDb", func(p *project.Project) { p.Venue.Fills[1].GainDb = 0 }, nil},
		{"muted fill.delayMs", func(p *project.Project) { p.Venue.Fills[1].DelayMs = 50 }, nil},
		// ミュート・Solo の切替
		{"mainMuted", func(p *project.Project) { p.Venue.MainMuted = true }, []string{"direct", "early", "reverb"}},
		{"subMuted", func(p *project.Project) { p.Venue.SubMuted = true }, []string{"direct", "reverb"}},
		{"solo=fill", func(p *project.Project) { p.Venue.Solo = project.SoloFill }, []string{"direct", "early", "reverb"}},
	})

	// サブミュート時は sub.levelDb / venue.subs は無視され、sub.crossoverHz は効く
	subMutedBase := base.Clone()
	subMutedBase.Venue.SubMuted = true
	runInvalidationCases(t, subMutedBase, []invalidationCase{
		{"subMuted sub.levelDb", func(p *project.Project) { p.Sub.LevelDb = 6 }, nil},
		{"subMuted venue.subs", func(p *project.Project) { p.Venue.Subs[0].X = -3 }, nil},
		{"subMuted sub.crossoverHz", func(p *project.Project) { p.Sub.CrossoverHz = 140 }, []string{"direct", "early", "reverb"}},
	})

	// Solo=main ではフィル(未ミュートでも)の変更で再計算しない
	soloMainBase := base.Clone()
	soloMainBase.Venue.Solo = project.SoloMain
	runInvalidationCases(t, soloMainBase, []invalidationCase{
		{"solo=main fill.gainDb", func(p *project.Project) { p.Venue.Fills[0].GainDb = 6 }, nil},
		{"solo=main fill.delayMs", func(p *project.Project) { p.Venue.Fills[0].DelayMs = 80 }, nil},
	})
}

// アリーナの前方中央 5 m で既定のフロントフィルを足す前後の 1k / 4k / 8k の直接音レベルを計測する。
func TestMeasureArenaFrontCenter5m(t *testing.T) {
	arena, _ := venue.Get("arena")
	for _, dirMode := range []string{spatial.DirectivityOmni, spatial.DirectivityHorn} {
		t.Run(dirMode, func(t *testing.T) {
			p := baseProject()
			p.Venue.Preset = "arena"
			p.Venue.Speakers = arena.Speakers
			p.Venue.Subs = arena.Subs
			p.Listener = project.Listener{X: 0, Y: 5, Z: 1.2}
			p.Spatial.PaDirectivity = dirMode
			p.Reverb.Mix = 0
			p.Reverb.EarlyMix = 0

			pWith := p.Clone()
			pWith.Venue.Fills = DefaultFrontFills(p, arena)

			for _, hz := range []float64{1000, 4000, 8000} {
				const n = 24000
				in := [][]float32{make([]float32, n), make([]float32, n)}
				for i := range in[0] {
					v := float32(math.Sin(2 * math.Pi * hz * float64(i) / sampleRate))
					in[0][i], in[1][i] = v, v
				}
				d0 := runDirectTest(t, p, in, n)
				d1 := runDirectTest(t, pWith, in, n)
				// 定常区間(後半 16000 サンプル)の左右合計パワーを dB 表示
				pow := func(buf [][]float32) float64 {
					var s float64
					start := n - 16000
					for c := 0; c < 2; c++ {
						for i := start; i < n; i++ {
							s += float64(buf[c][i]) * float64(buf[c][i])
						}
					}
					return s / (2 * 16000)
				}
				b0 := 10 * math.Log10(math.Max(pow(d0), 1e-24))
				b1 := 10 * math.Log10(math.Max(pow(d1), 1e-24))
				t.Logf("dir=%s %.0fHz: before=%.2f dB, after=%.2f dB, diff=%+.2f dB", dirMode, hz, b0, b1, b1-b0)
			}
		})
	}
}
