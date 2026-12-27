package render

import (
	"context"
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

// Phase 1 / Phase 2 の全パラメーターが、正しいキャッシュ段だけを再計算させること。
func TestPreviewCacheInvalidationPhase12(t *testing.T) {
	dir := t.TempDir()
	base := project.New() // Phase1/2 既定値(earlyMix=0.5, audienceDensity=0.8, line-array)
	base.Sources = []project.Source{{ID: "s", Path: makeSource(t, dir), Role: project.RoleMix}}
	base.Venue = project.DefaultVenue()
	base.Venue.Preset = "livehouse"
	live, _ := venue.Get("livehouse")
	base.Venue.Speakers = live.Speakers
	base.Venue.Subs = live.Subs
	base.Reverb = live.Reverb

	runInvalidationCases(t, base, []invalidationCase{
		{"reverb.earlyMix (independent)", func(p *project.Project) { p.Reverb.EarlyMix = 0.9 }, nil},
		{"reverb.mix (independent)", func(p *project.Project) { p.Reverb.Mix = 0.7 }, nil},
		{"spatial.directLevelDb (independent)", func(p *project.Project) { p.Spatial.DirectLevelDb = -3 }, nil},
		{"reverb.earlyOrder", func(p *project.Project) { p.Reverb.EarlyOrder = 1 }, []string{"early"}},
		{"reverb.ceilingHeightM", func(p *project.Project) { p.Reverb.CeilingHeightM = 12 }, []string{"early"}},
		{"reverb.wallMaterial", func(p *project.Project) { p.Reverb.WallMaterial = "wood" }, []string{"early"}},
		{"reverb.audienceDensity", func(p *project.Project) { p.Reverb.AudienceDensity = 0.2 }, []string{"early", "reverb"}},
		{"reverb.decayScale (no early)", func(p *project.Project) { p.Reverb.DecayScale = 0.7 }, []string{"reverb"}},
		{"spatial.hrirSet=kemar", func(p *project.Project) { p.Spatial.HrirSet = spatial.KemarName }, []string{"direct", "early"}},
		{"spatial.paDirectivity=horn", func(p *project.Project) { p.Spatial.PaDirectivity = spatial.DirectivityHorn }, []string{"direct", "early"}},
		{"spatial.paHorizDeg", func(p *project.Project) { p.Spatial.PaHorizDeg = 120 }, []string{"direct", "early"}},
		{"spatial.arrayElements", func(p *project.Project) { p.Spatial.ArrayElements = 4 }, []string{"direct", "early"}},
		{"spatial.arraySplayDeg", func(p *project.Project) { p.Spatial.ArraySplayDeg = 12 }, []string{"direct", "early"}},
		{"speaker.aimYawDeg", func(p *project.Project) { p.Venue.Speakers[0].AimYawDeg = -20 }, []string{"direct", "early"}},
		{"speaker.aimTiltDeg", func(p *project.Project) { p.Venue.Speakers[0].AimTiltDeg = -20 }, []string{"direct", "early"}},
		{"speaker.z", func(p *project.Project) { p.Venue.Speakers[0].Z = 6 }, []string{"direct", "early", "reverb"}}, // 空気吸収補正ON時はFOH距離も変わる
	})
}

// 直音・初期反射・後期残響のゲインが互いに独立していること。
func TestIndependentDirectEarlyLateGains(t *testing.T) {
	arena, _ := venue.Get("arena")
	p := project.New()
	p.Reverb.EarlyMix = 0.6
	p.Reverb.Mix = 0.35
	p.Spatial.DirectLevelDb = 0
	g0 := mixGainsFor(p, arena)

	// 直音だけ変えても初期反射と後期残響は不変
	p1 := p.Clone()
	p1.Spatial.DirectLevelDb = -6
	g1 := mixGainsFor(p1, arena)
	if g1.early != g0.early || g1.reverb != g0.reverb || math.Abs(float64(g1.direct/g0.direct)-0.5) > 0.01 {
		t.Errorf("direct change leaked: g0=%+v g1=%+v", g0, g1)
	}

	// 初期反射だけ変えても直音と後期残響は不変
	p2 := p.Clone()
	p2.Reverb.EarlyMix = 1.2
	g2 := mixGainsFor(p2, arena)
	if g2.direct != g0.direct || g2.reverb != g0.reverb || math.Abs(float64(g2.early/g0.early)-2.0) > 1e-6 {
		t.Errorf("early change leaked: g0=%+v g2=%+v", g0, g2)
	}

	// 後期残響だけ変えても直音と初期反射は不変
	p3 := p.Clone()
	p3.Reverb.Mix = 0.7
	g3 := mixGainsFor(p3, arena)
	if g3.direct != g0.direct || g3.early != g0.early || math.Abs(float64(g3.reverb/g0.reverb)-2.0) > 1e-6 {
		t.Errorf("late reverb change leaked: g0=%+v g3=%+v", g0, g3)
	}
}

// Phase 1 + Phase 2 + KEMAR をすべて有効にした状態で、チャンク不変性とプレビュー/出力一致を確認する。
func TestPhase12EndToEndWithKemar(t *testing.T) {
	dir := t.TempDir()
	p := project.New()
	p.Sources = []project.Source{{ID: "s", Path: makeSource(t, dir), Role: project.RoleMix}}
	p, _ = venue.Apply(p, "livehouse")
	p.Spatial.HrirSet = spatial.KemarName
	p.Spatial.PaDirectivity = spatial.DirectivityLineArray
	p.Reverb.EarlyMix = 0.6

	a, err := (&Engine{chunk: 997}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&Engine{chunk: 65536}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "phase12-kemar chunk", a.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("chunk invariance broken: maxDiff=%g n=%d", maxDiff, n)
	}
	if math.Abs(a.LUFS-p.Output.TargetLufs) > 1.0 {
		t.Errorf("LUFS %.2f vs target %.1f", a.LUFS, p.Output.TargetLufs)
	}

	// キャッシュ付きプレビューとも完全一致
	prev, err := newTestEngine(t).Preview(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "phase12-kemar preview", prev.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("preview differs from render: maxDiff=%g n=%d", maxDiff, n)
	}

	// 先行プレビューの窓も曲全体と一致する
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
		t.Errorf("phase12 preview window residual %.2e > 5e-3", resid)
	}
}

// 旧プロジェクト(Phase1/2 の項目を持たない JSON)は旧音響を維持し、保存・再読込でも明示値を維持する。
func TestOldProjectWithoutPhase12Fields(t *testing.T) {
	oldJSON := []byte(`{
		"version": 1,
		"venue": {"preset": "livehouse", "speakers": [{"id": "L", "x": -3, "y": 0, "z": 2.5}, {"id": "R", "x": 3, "y": 0, "z": 2.5}]},
		"listener": {"x": 0, "y": 6, "z": 1.2, "yawDeg": 0},
		"spatial": {"hrirSet": "synthetic", "distanceRolloff": 1, "airAbsorption": 1, "directLevelDb": 0},
		"reverb": {"mix": 0.35, "preDelayMs": 8, "decayScale": 1, "highDampHz": 7000}
	}`)
	p, err := project.Parse(oldJSON)
	if err != nil {
		t.Fatal(err)
	}
	if p.Reverb.EarlyMix != 0 || p.Reverb.AudienceDensity != 0 || p.Reverb.CeilingHeightM != 0 {
		t.Errorf("old project should preserve legacy reverb acoustics: %+v", p.Reverb)
	}
	if p.Spatial.PaDirectivity != spatial.DirectivityOmni {
		t.Errorf("old project should use omni directivity: %+v", p.Spatial)
	}
	for i, s := range p.Venue.Speakers {
		if s.AimYawDeg != 0 || s.AimTiltDeg != 0 {
			t.Errorf("speaker[%d] inherited aim values: %+v", i, s)
		}
	}
	dir := t.TempDir()
	// 保存・再読込しても旧音響の明示値(0 / omni / aim=0)が維持される
	savedOld := dir + "/old.json"
	if err := project.Save(savedOld, p); err != nil {
		t.Fatal(err)
	}
	reloadedOld, err := project.Load(savedOld)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedOld.Reverb.EarlyMix != 0 || reloadedOld.Reverb.AudienceDensity != 0 || reloadedOld.Reverb.CeilingHeightM != 0 {
		t.Errorf("reloaded old project lost legacy reverb values: %+v", reloadedOld.Reverb)
	}
	if reloadedOld.Spatial.PaDirectivity != spatial.DirectivityOmni {
		t.Errorf("reloaded old project lost omni directivity: %+v", reloadedOld.Spatial)
	}
	for i, s := range reloadedOld.Venue.Speakers {
		if s.AimYawDeg != 0 || s.AimTiltDeg != 0 {
			t.Errorf("reloaded old speaker[%d] inherited aim values: %+v", i, s)
		}
	}

	// 明示した Phase 1/2 の値と aim=0 も保存・再読込で維持される
	explicit := project.New()
	explicit.Reverb.EarlyMix = 0.25
	explicit.Reverb.AudienceDensity = 0.4
	explicit.Reverb.CeilingHeightM = 11
	explicit.Spatial.PaDirectivity = spatial.DirectivityHorn
	explicit.Venue.Speakers[0].AimYawDeg = 0
	explicit.Venue.Speakers[0].AimTiltDeg = 0
	explicit.Venue.Speakers[1].AimYawDeg = 12
	explicit.Venue.Speakers[1].AimTiltDeg = -7
	savedExplicit := dir + "/explicit.json"
	if err := project.Save(savedExplicit, explicit); err != nil {
		t.Fatal(err)
	}
	reloadedExplicit, err := project.Load(savedExplicit)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedExplicit.Reverb.EarlyMix != 0.25 || reloadedExplicit.Reverb.AudienceDensity != 0.4 || reloadedExplicit.Reverb.CeilingHeightM != 11 {
		t.Errorf("reloaded explicit reverb mismatch: %+v", reloadedExplicit.Reverb)
	}
	if reloadedExplicit.Spatial.PaDirectivity != spatial.DirectivityHorn {
		t.Errorf("reloaded explicit directivity mismatch: %+v", reloadedExplicit.Spatial)
	}
	if reloadedExplicit.Venue.Speakers[0].AimYawDeg != 0 || reloadedExplicit.Venue.Speakers[0].AimTiltDeg != 0 ||
		reloadedExplicit.Venue.Speakers[1].AimYawDeg != 12 || reloadedExplicit.Venue.Speakers[1].AimTiltDeg != -7 {
		t.Errorf("reloaded explicit aims mismatch: %+v", reloadedExplicit.Venue.Speakers)
	}

	p.Sources = []project.Source{{ID: "s", Path: makeSource(t, dir), Role: project.RoleMix}}
	if _, err := Render(context.Background(), p, nil); err != nil {
		t.Fatalf("render old project: %v", err)
	}
}
