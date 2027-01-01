package project_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"tottemolive/internal/project"
)

func TestApplySoundPresetPreservesSubModelAndAlignment(t *testing.T) {
	shippedDir := filepath.Join("..", "..", "assets", "presets")
	s := &project.PresetStore{
		UserDir: filepath.Join(t.TempDir(), "presets"),
		Shipped: os.DirFS(shippedDir),
	}

	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 6 {
		t.Fatalf("shipped presets count = %d, want 6", len(list))
	}

	// カーディオイド構成(physical / manual)に全出荷プリセットを適用しても、
	// sub.model・sub.alignment とサブ配置(極性・遅延)は保持される。
	cardioid := project.New()
	cardioid.Sub.Model = project.SubModelPhysical
	cardioid.Sub.Alignment = project.SubAlignManual
	cardioid.Reverb.CeilingHeightM = 12.0
	cardioid.Reverb.WallMaterial = "wood"
	cardioid.Reverb.AudienceDensity = 0.75
	cardioid.Venue.Subs = []project.Speaker{
		{ID: "SubLF", X: -2, Y: 1.5, Z: 0.3},
		{ID: "SubLR", X: -2, Y: 0.5, Z: 0.3, SubDelayMs: 2.9, SubPolarity: project.SubPolarityInverted},
		{ID: "SubRF", X: 2, Y: 1.5, Z: 0.3},
		{ID: "SubRR", X: 2, Y: 0.5, Z: 0.3, SubDelayMs: 2.9, SubPolarity: project.SubPolarityInverted},
	}
	wantSubs := append([]project.Speaker(nil), cardioid.Venue.Subs...)

	for _, info := range list {
		if !info.ReadOnly {
			t.Errorf("expected shipped preset %q to be read-only", info.Name)
		}
		sp, err := s.Load(info.Name)
		if err != nil {
			t.Fatalf("load %q: %v", info.Name, err)
		}
		if sp.Sub.Model != project.SubModelPhysical || sp.Sub.Alignment != project.SubAlignManual {
			t.Errorf("shipped preset %q unexpected sub defaults: %+v", info.Name, sp.Sub)
		}

		got := cardioid.ApplySoundPreset(sp)
		if got.Sub.Model != project.SubModelPhysical {
			t.Errorf("preset %q overwrote sub.model: got %q, want %q", info.Name, got.Sub.Model, project.SubModelPhysical)
		}
		if got.Sub.Alignment != project.SubAlignManual {
			t.Errorf("preset %q overwrote sub.alignment: got %q, want %q", info.Name, got.Sub.Alignment, project.SubAlignManual)
		}
		if !reflect.DeepEqual(got.Venue.Subs, wantSubs) {
			t.Errorf("preset %q modified venue.subs: got %+v, want %+v", info.Name, got.Venue.Subs, wantSubs)
		}
		if got.Reverb.CeilingHeightM != 12.0 || got.Reverb.WallMaterial != "wood" || got.Reverb.AudienceDensity != 0.75 {
			t.Errorf("preset %q overwrote room attributes: %+v", info.Name, got.Reverb)
		}
		if got.PA.LowCutHz != sp.PA.LowCutHz || got.Reverb.Mix != sp.Reverb.Mix {
			t.Errorf("preset %q sound fields not applied: pa=%+v reverb=%+v", info.Name, got.PA, got.Reverb)
		}
	}

	// 逆方向: physical / manual で保存した自作プリセットを classic / foh のプロジェクトに適用しても、
	// 適用先の sub.model・sub.alignment が保持され、他の音作り項目は反映される。
	custom := project.ExtractSoundPreset(project.New())
	custom.PA.Drive = 0.8
	custom.Sub.Model = project.SubModelPhysical
	custom.Sub.Alignment = project.SubAlignManual
	custom.Sub.LevelDb = 6
	custom.Sub.CrossoverHz = 110
	custom.Sub.ReflectionMix = 0.7
	custom.Sub.ModeMix = 0.5
	if err := s.Save("カーディオイド自作", custom); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Load("カーディオイド自作")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Sub.Model != project.SubModelPhysical || loaded.Sub.Alignment != project.SubAlignManual {
		t.Fatalf("custom preset did not preserve saved sub model/alignment on load: %+v", loaded.Sub)
	}

	normal := project.New()
	normal.Sub.Model = project.SubModelClassic
	normal.Sub.Alignment = project.SubAlignFOH
	applied := normal.ApplySoundPreset(loaded)
	if applied.Sub.Model != project.SubModelClassic {
		t.Errorf("custom preset overwrote sub.model: got %q, want %q", applied.Sub.Model, project.SubModelClassic)
	}
	if applied.Sub.Alignment != project.SubAlignFOH {
		t.Errorf("custom preset overwrote sub.alignment: got %q, want %q", applied.Sub.Alignment, project.SubAlignFOH)
	}
	if applied.PA.Drive != 0.8 || applied.Sub.LevelDb != 6 || applied.Sub.CrossoverHz != 110 ||
		applied.Sub.ReflectionMix != 0.7 || applied.Sub.ModeMix != 0.5 {
		t.Errorf("custom preset sound fields not applied: pa=%+v sub=%+v", applied.PA, applied.Sub)
	}
}
