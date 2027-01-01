package render

import (
	"context"
	"math"
	"testing"

	"tottemolive/internal/params"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

func TestParamsLineArrayDetailedLastOption(t *testing.T) {
	spec, ok := params.Find("spatial.paDirectivity")
	if !ok {
		t.Fatal("spatial.paDirectivity not found")
	}
	want := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	if len(spec.Options) != len(want) {
		t.Fatalf("options=%v, want %v", spec.Options, want)
	}
	for i := range want {
		if spec.Options[i] != want[i] {
			t.Fatalf("options[%d]=%q, want %q (all=%v)", i, spec.Options[i], want[i], spec.Options)
		}
	}
	if spec.Default != 3 || spec.DefaultValue() != spatial.DirectivityLineArrayDetailed {
		t.Fatalf("default changed: idx=%v val=%v", spec.Default, spec.DefaultValue())
	}
}

func TestSaveLoadLineArrayDetailedAndLegacy(t *testing.T) {
	dir := t.TempDir()
	p := project.New()
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 12
	p.Spatial.ArrayLengthM = 3.6
	p.Spatial.ArraySplayDeg = 8
	path := dir + "/detailed.json"
	if err := project.Save(path, p); err != nil {
		t.Fatal(err)
	}
	loaded, err := project.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Spatial.PaDirectivity != spatial.DirectivityLineArrayDetailed ||
		loaded.Spatial.ArrayElements != 12 ||
		loaded.Spatial.ArrayLengthM != 3.6 ||
		loaded.Spatial.ArraySplayDeg != 8 {
		t.Fatalf("round-trip mismatch: %+v", loaded.Spatial)
	}

	// プリセット保存・読込・適用でも保持
	store := &project.PresetStore{UserDir: dir + "/presets"}
	if err := store.Save("det", project.ExtractSoundPreset(p)); err != nil {
		t.Fatal(err)
	}
	sp, err := store.Load("det")
	if err != nil {
		t.Fatal(err)
	}
	applied := project.New().ApplySoundPreset(sp)
	if applied.Spatial.PaDirectivity != spatial.DirectivityLineArrayDetailed ||
		applied.Spatial.ArrayElements != 12 ||
		applied.Spatial.ArrayLengthM != 3.6 ||
		applied.Spatial.ArraySplayDeg != 8 {
		t.Fatalf("preset round-trip mismatch: %+v", applied.Spatial)
	}

	// 旧データ互換(Phase 1/2 項目なし -> omni)
	oldJSON := []byte(`{
		"version": 1,
		"spatial": {"hrirSet": "synthetic", "distanceRolloff": 1, "airAbsorption": 1, "directLevelDb": 0},
		"reverb": {"mix": 0.35, "preDelayMs": 8, "decayScale": 1, "highDampHz": 7000}
	}`)
	oldP, err := project.Parse(oldJSON)
	if err != nil {
		t.Fatal(err)
	}
	if oldP.Spatial.PaDirectivity != spatial.DirectivityOmni || oldP.Reverb.EarlyMix != 0 {
		t.Fatalf("legacy project behavior changed: %+v %+v", oldP.Spatial, oldP.Reverb)
	}
}

func TestPreviewCacheInvalidationLineArrayDetailed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	base := project.New()
	base.Sources = []project.Source{{ID: "s", Path: makeSource(t, dir), Role: project.RoleMix}}
	live, _ := venue.Get("livehouse")
	base.Venue.Preset = "livehouse"
	base.Venue.Speakers = live.Speakers
	base.Venue.Subs = live.Subs
	base.Reverb = live.Reverb
	base.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed

	runInvalidationCases(t, base, []invalidationCase{
		{"paDirectivity detailed->line-array", func(p *project.Project) { p.Spatial.PaDirectivity = spatial.DirectivityLineArray }, []string{"direct", "early", "reverb"}},
		{"paDirectivity detailed->horn", func(p *project.Project) { p.Spatial.PaDirectivity = spatial.DirectivityHorn }, []string{"direct", "early", "reverb"}},
		{"arrayElements", func(p *project.Project) { p.Spatial.ArrayElements = 4 }, []string{"direct", "early", "reverb"}},
		{"arrayLengthM", func(p *project.Project) { p.Spatial.ArrayLengthM = 4.0 }, []string{"direct", "early", "reverb"}},
		{"arraySplayDeg", func(p *project.Project) { p.Spatial.ArraySplayDeg = 16 }, []string{"direct", "early", "reverb"}},
		{"paHorizDeg", func(p *project.Project) { p.Spatial.PaHorizDeg = 120 }, []string{"direct", "early", "reverb"}},
		{"paVertDeg", func(p *project.Project) { p.Spatial.PaVertDeg = 40 }, []string{"direct", "early", "reverb"}},
		{"distanceRolloff", func(p *project.Project) { p.Spatial.DistanceRolloff = 1.0 }, []string{"direct", "early"}},
		{"speaker.aimYawDeg", func(p *project.Project) { p.Venue.Speakers[0].AimYawDeg = -20 }, []string{"direct", "early"}},
		{"speaker.aimTiltDeg", func(p *project.Project) { p.Venue.Speakers[0].AimTiltDeg = -20 }, []string{"direct", "early"}},
		{"earlyMix (independent)", func(p *project.Project) { p.Reverb.EarlyMix = 0.8 }, nil},
		{"directLevelDb (independent)", func(p *project.Project) { p.Spatial.DirectLevelDb = -3 }, nil},
	})
}

func TestLineArrayDetailedRenderAndPreview(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := project.New()
	p.Sources = []project.Source{{ID: "s", Path: makeSource(t, dir), Role: project.RoleMix}}
	p, _ = venue.Apply(p, "livehouse")
	p.Spatial.HrirSet = spatial.KemarName
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 8
	p.Spatial.ArrayLengthM = 2.4
	p.Spatial.ArraySplayDeg = 6
	p.Reverb.EarlyMix = 0.6

	a, err := (&Engine{chunk: 997}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&Engine{chunk: 65536}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "detailed chunk", a.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("chunk invariance broken: maxDiff=%g n=%d", maxDiff, n)
	}
	if math.Abs(a.LUFS-p.Output.TargetLufs) > 1.0 {
		t.Errorf("LUFS %.2f vs target %.1f", a.LUFS, p.Output.TargetLufs)
	}
	for c := range b.Audio {
		for i, v := range b.Audio[c] {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("NaN/Inf in render output ch=%d i=%d", c, i)
			}
		}
	}

	prev, err := newTestEngine(t).Preview(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "detailed preview", prev.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("preview differs from render: maxDiff=%g n=%d", maxDiff, n)
	}

	w, err := newTestEngine(t).previewWindow(context.Background(), p, 1.0, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	off := int(math.Round(w.StartSec * 48000))
	var xy, xx, yy float64
	for c := 0; c < 2; c++ {
		for i, v := range w.Audio[c] {
			f := float64(b.Audio[c][off+i])
			xy += float64(v) * f
			xx += float64(v) * float64(v)
			yy += f * f
		}
	}
	if resid := 1 - xy*xy/(xx*yy); resid > 5e-3 {
		t.Errorf("detailed preview window residual %.2e > 5e-3", resid)
	}

	// 会場別 late/direct 比の参考ログ
	energy := func(buf [][]float32) float64 {
		var sum float64
		for _, ch := range buf {
			for _, v := range ch {
				sum += float64(v) * float64(v)
			}
		}
		return sum
	}
	noise := [][]float32{make([]float32, sampleRate), make([]float32, sampleRate)}
	x := uint64(42)
	next := func() float32 {
		x = x*6364136223846793005 + 1442695040888963407
		return float32(int32(x>>32)) / float32(1<<31) * 0.25
	}
	for i := range noise[0] {
		noise[0][i] = next()
		noise[1][i] = next()
	}
	for _, id := range []string{"livehouse", "hall", "arena"} {
		pr, _ := venue.Get(id)
		pv, _ := venue.Apply(project.New(), id)
		pv.Sources = []project.Source{{ID: "s", Path: "synth:1", Role: project.RoleMix}}
		pv.Sub.Enabled = "off"
		pv.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
		pv.Listener = project.Listener{X: 0, Y: pr.DepthM / 2, Z: 1.2}
		pp, err := prepare(pv)
		if err != nil {
			t.Fatal(err)
		}
		ir, err := reverbIR(context.Background(), pp)
		if err != nil {
			t.Fatal(err)
		}
		total := len(noise[0]) + firstArrivalSamples(pp.p) + len(ir[0])
		direct, err := directCompute(context.Background(), pp, noise, total)
		if err != nil {
			t.Fatal(err)
		}
		early, err := earlyCompute(context.Background(), pp, noise, total)
		if err != nil {
			t.Fatal(err)
		}
		late, err := reverbCompute(context.Background(), pp, noise, ir, total)
		if err != nil {
			t.Fatal(err)
		}
		g := mixGainsFor(pp.p, pp.pr)
		eD := energy(direct) * float64(g.direct*g.direct)
		eE := energy(early) * float64(g.early*g.early)
		eL := energy(late) * float64(g.reverb*g.reverb)
		t.Logf("%-10s detailed: early/direct=%+.1f dB, late/direct=%+.1f dB",
			id, 10*math.Log10(eE/eD), 10*math.Log10(eL/eD))
	}
}
