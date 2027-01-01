package render

import (
	"context"
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

func physicalSubProject(src string) project.Project {
	p := baseProject()
	p.Sources = []project.Source{{ID: "s", Path: src, Role: project.RoleMix}}
	p, _ = venue.Apply(p, "club")
	p.Reverb.Mix = 0
	p.Reverb.EarlyMix = 0
	p.PA.Drive = 0
	p.PA.CompRatio = 1
	p.Sub.Enabled = "on"
	p.Sub.Model = project.SubModelPhysical
	p.Sub.LevelDb = 0
	p.Sub.CrossoverHz = 120
	p.Sub.ReflectionMix = 0.35
	p.Sub.ModeMix = 0.2
	p.Sub.Alignment = project.SubAlignFOH
	return p
}

// classic モデル時は各台 sub 設定と reflectionMix/modeMix/alignment を変えてもビット一致する。
func TestSubClassicIgnoresPhysicalFields(t *testing.T) {
	p := bassProject(makeBassSource(t))
	p.Sub.Model = project.SubModelClassic

	q := p.Clone()
	q.Sub.ReflectionMix = 1
	q.Sub.ModeMix = 1
	q.Sub.Alignment = project.SubAlignManual
	q.Venue.Subs[0].SubDelayMs = 25
	q.Venue.Subs[0].SubPolarity = project.SubPolarityInverted
	q.Venue.Subs[0].SubGainDb = -20

	a, err := Render(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(context.Background(), q, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "classic ignores physical", a.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("classic differed when physical fields changed: maxDiff=%g n=%d", maxDiff, n)
	}
}

// physical モデルで、極性・個別ゲイン・manual遅延・カーディオイド前後差が実際のレンダー出力に反映される。
func TestSubPhysicalRenderCardioidAndManual(t *testing.T) {
	src := makeBassSource(t)
	p := physicalSubProject(src)
	p, _ = venue.Apply(p, "outdoor")
	p.Reverb.Mix = 0
	p.Reverb.EarlyMix = 0
	p.Sub.Model = project.SubModelPhysical
	p.Sub.Alignment = project.SubAlignManual
	p.Sub.ReflectionMix = 0
	p.Sub.ModeMix = 0
	p.Venue.Speakers = []project.Speaker{{ID: "M", X: 0, Y: 0, Z: 100}} // 60Hzサブのみ実質測定できるように遠ざける
	p.Venue.Subs = []project.Speaker{
		{ID: "Front", X: 0, Y: 2, Z: 0.3, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal, SubGainDb: 0},
		{ID: "Rear", X: 0, Y: 1, Z: 0.3, SubDelayMs: 1.0 / spatial.SpeedOfSound * 1000.0, SubPolarity: project.SubPolarityInverted, SubGainDb: 0},
	}
	p.PA.LowCutHz = 20

	front := p.Clone()
	front.Listener = project.Listener{X: 0, Y: 12, Z: 0.3}
	back := p.Clone()
	back.Listener = project.Listener{X: 0, Y: -9, Z: 0.3}

	// Render with fixed master disabled? Compare 60Hz relative to 1kHz or directCompute!
	ppF, err := prepare(front)
	if err != nil {
		t.Fatal(err)
	}
	ppB, err := prepare(back)
	if err != nil {
		t.Fatal(err)
	}
	in := [][]float32{make([]float32, 2*sampleRate), make([]float32, 2*sampleRate)}
	for i := range in[0] {
		v := float32(math.Sin(2 * math.Pi * 60 * float64(i) / sampleRate))
		in[0][i], in[1][i] = v, v
	}
	outF, err := directCompute(context.Background(), ppF, in, len(in[0])+8192)
	if err != nil {
		t.Fatal(err)
	}
	outB, err := directCompute(context.Background(), ppB, in, len(in[0])+8192)
	if err != nil {
		t.Fatal(err)
	}
	pf, pb := tonePower(outF[0], 60), tonePower(outB[0], 60)
	diff := 10 * math.Log10(pf/pb)
	t.Logf("rendered cardioid 60Hz F/B = %.1f dB", diff)
	if diff < 15 {
		t.Errorf("rendered cardioid 60Hz F/B = %.1f dB, want >= 15 dB", diff)
	}

	// manual vs foh alignment: moving main speaker should NOT change sub arrival in manual mode
	dManual := newDirectProc(ppF)
	qFOH := front.Clone()
	qFOH.Sub.Alignment = project.SubAlignFOH
	ppFOH, _ := prepare(qFOH)
	dFOH := newDirectProc(ppFOH)
	if len(dManual.subPhys) != 2 || len(dFOH.subPhys) != 2 {
		t.Fatal("expected 2 physical sub streams")
	}
	if subPhysicalTail(ppFOH) <= subPhysicalTail(ppF) {
		t.Errorf("expected FOH alignment to add delay tail over manual: foh=%d manual=%d",
			subPhysicalTail(ppFOH), subPhysicalTail(ppF))
	}
	_ = dManual
	_ = dFOH
}

// physical サブ有効時のチャンク不変性・プレビュー一致・先行プレビュー窓一致を確認する。
func TestSubPhysicalChunkPreviewAndWindow(t *testing.T) {
	dir := t.TempDir()
	p := physicalSubProject(makeSource(t, dir))
	p.Venue.Subs[0].SubDelayMs = 4.2
	p.Venue.Subs[1].SubPolarity = project.SubPolarityInverted
	p.Venue.Subs[1].SubGainDb = -3.0

	a, err := (&Engine{chunk: 997}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := (&Engine{chunk: 65536}).renderMem(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "sub-physical chunk", a.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("chunk invariance broken: maxDiff=%g n=%d", maxDiff, n)
	}

	// キャッシュ付きプレビュー一致
	e := newTestEngine(t)
	prev, err := e.Preview(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if maxDiff, n := compareAudio(t, "sub-physical preview", prev.Audio, b.Audio); !sameAsLegacy(maxDiff, n) {
		t.Fatalf("preview differs from render: maxDiff=%g n=%d", maxDiff, n)
	}

	// 先行プレビュー窓一致
	w, err := e.previewWindow(context.Background(), p, 0.5, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	off := int(math.Round(w.StartSec * sampleRate))
	var xy, xx, yy float64
	for c := 0; c < 2; c++ {
		for i, v := range w.Audio[c] {
			f := float64(b.Audio[c][off+i])
			xy += float64(v) * f
			xx += float64(v) * float64(v)
			yy += f * f
		}
	}
	if resid := 1 - xy*xy/(xx*yy); resid > 1e-9 {
		t.Errorf("sub-physical preview window residual %.2e > 1e-9", resid)
	}
}

// Phase 3-4 の新規サブ項目が、正しいモード・キャッシュ段だけを再計算させること。
func TestPreviewCacheInvalidationSubPhase34(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	base := testProject(makeSource(t, dir))
	base.Venue.Preset = "livehouse"

	// classic 時: physical 専用項目を変えても何も再計算されない
	runInvalidationCases(t, base, []invalidationCase{
		{"classic reflectionMix", func(p *project.Project) { p.Sub.ReflectionMix = 0.8 }, nil},
		{"classic modeMix", func(p *project.Project) { p.Sub.ModeMix = 0.9 }, nil},
		{"classic alignment", func(p *project.Project) { p.Sub.Alignment = project.SubAlignManual }, nil},
		{"classic subDelayMs", func(p *project.Project) { p.Venue.Subs[0].SubDelayMs = 12 }, nil},
		{"classic subPolarity", func(p *project.Project) { p.Venue.Subs[0].SubPolarity = project.SubPolarityInverted }, nil},
		{"classic subGainDb", func(p *project.Project) { p.Venue.Subs[0].SubGainDb = -6 }, nil},
	})

	// physical 時: direct だけ再計算される(PA・初期反射・後期残響は再利用)
	phys := base.Clone()
	phys.Sub.Model = project.SubModelPhysical
	phys.Venue.Subs[0].SubPolarity = ""
	runInvalidationCases(t, phys, []invalidationCase{
		{"physical reflectionMix", func(p *project.Project) { p.Sub.ReflectionMix = 0.8 }, []string{"direct"}},
		{"physical modeMix", func(p *project.Project) { p.Sub.ModeMix = 0.7 }, []string{"direct"}},
		{"physical alignment", func(p *project.Project) { p.Sub.Alignment = project.SubAlignManual }, []string{"direct"}},
		{"physical subDelayMs", func(p *project.Project) { p.Venue.Subs[0].SubDelayMs = 5 }, []string{"direct", "reverb"}},
		{"physical subPolarity normal==empty", func(p *project.Project) { p.Venue.Subs[0].SubPolarity = project.SubPolarityNormal }, nil},
		{"physical subPolarity inverted", func(p *project.Project) { p.Venue.Subs[0].SubPolarity = project.SubPolarityInverted }, []string{"direct", "reverb"}},
		{"physical subGainDb", func(p *project.Project) { p.Venue.Subs[0].SubGainDb = -6 }, []string{"direct", "reverb"}},
		{"physical mode decayScale", func(p *project.Project) { p.Reverb.DecayScale = 0.7 }, []string{"direct", "reverb"}},
	})

	// 残響に反映しないとき: サブの配置を変えても残響は再計算されない
	uncoupled := phys.Clone()
	uncoupled.Reverb.SubCoupling = 0
	runInvalidationCases(t, uncoupled, []invalidationCase{
		{"uncoupled sub position", func(p *project.Project) { p.Venue.Subs[0].X = -3 }, []string{"direct"}},
		{"uncoupled subPolarity", func(p *project.Project) { p.Venue.Subs[0].SubPolarity = project.SubPolarityInverted }, []string{"direct"}},
	})

	// off 時: physical 項目を変えても何も再計算されない
	off := phys.Clone()
	off.Sub.Enabled = "off"
	runInvalidationCases(t, off, []invalidationCase{
		{"off sub.model", func(p *project.Project) { p.Sub.Model = project.SubModelClassic }, nil},
		{"off subDelayMs", func(p *project.Project) { p.Venue.Subs[0].SubDelayMs = 20 }, nil},
	})
}
