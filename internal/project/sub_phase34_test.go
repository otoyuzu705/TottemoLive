package project_test

import (
	"encoding/json"
	"math"
	"path/filepath"
	"testing"

	"tottemolive/internal/params"
	"tottemolive/internal/project"
)

func TestSubPhase34DefaultsAndParams(t *testing.T) {
	p := project.New()
	if p.Sub.Model != project.SubModelPhysical {
		t.Errorf("sub.model default = %q, want %q", p.Sub.Model, project.SubModelPhysical)
	}
	if p.Sub.ReflectionMix != 0.35 {
		t.Errorf("sub.reflectionMix default = %v, want 0.35", p.Sub.ReflectionMix)
	}
	if p.Sub.ModeMix != 0.2 {
		t.Errorf("sub.modeMix default = %v, want 0.2", p.Sub.ModeMix)
	}
	if p.Sub.Alignment != project.SubAlignManual {
		t.Errorf("sub.alignment default = %q, want %q", p.Sub.Alignment, project.SubAlignManual)
	}

	// Verify all 4 new Sub fields are registered in internal/params
	want := []string{"sub.model", "sub.reflectionMix", "sub.modeMix", "sub.alignment"}
	for _, path := range want {
		if _, ok := params.Find(path); !ok {
			t.Errorf("params missing %q", path)
		}
	}
}

func TestSubPhase34ClampAndLegacyParse(t *testing.T) {
	p := project.New()
	p.Sub.Model = "invalid"
	p.Sub.ReflectionMix = 2.5
	p.Sub.ModeMix = -0.3
	p.Sub.Alignment = "bad"
	p.Venue.Subs[0].SubDelayMs = 99
	p.Venue.Subs[0].SubPolarity = "weird"
	p.Venue.Subs[0].SubGainDb = -40
	p.Venue.Subs[1].SubDelayMs = math.NaN()
	p.Venue.Subs[1].SubGainDb = 20
	p.Normalize()

	if p.Sub.Model != project.SubModelPhysical || p.Sub.Alignment != project.SubAlignManual {
		t.Errorf("invalid enums not reset: %+v", p.Sub)
	}
	if p.Sub.ReflectionMix != 1 || p.Sub.ModeMix != 0 {
		t.Errorf("sub mix clamp failed: %+v", p.Sub)
	}
	if p.Venue.Subs[0].SubDelayMs != 50 || p.Venue.Subs[0].SubPolarity != project.SubPolarityNormal || p.Venue.Subs[0].SubGainDb != -24 {
		t.Errorf("sub[0] clamp failed: %+v", p.Venue.Subs[0])
	}
	if p.Venue.Subs[1].SubDelayMs != 0 || p.Venue.Subs[1].SubGainDb != 12 {
		t.Errorf("sub[1] clamp failed: %+v", p.Venue.Subs[1])
	}

	// Old JSON without Phase 3-4 Sub fields loads as classic with defaults
	oldJSON := []byte(`{
		"version": 1,
		"sub": {"enabled": "on", "levelDb": 3, "crossoverHz": 90},
		"venue": {"preset": "arena", "subs": [{"id": "S1", "x": 0, "y": 1, "z": 0.3}]}
	}`)
	old, err := project.Parse(oldJSON)
	if err != nil {
		t.Fatal(err)
	}
	if old.Sub.Model != project.SubModelClassic || old.Sub.ReflectionMix != 0.35 || old.Sub.ModeMix != 0.2 || old.Sub.Alignment != project.SubAlignFOH {
		t.Errorf("old JSON sub defaults wrong: %+v", old.Sub)
	}
	if len(old.Venue.Subs) != 1 || old.Venue.Subs[0].SubDelayMs != 0 || old.Venue.Subs[0].SubPolarity != "" || old.Venue.Subs[0].SubGainDb != 0 {
		t.Errorf("old JSON sub speaker fields wrong: %+v", old.Venue.Subs)
	}

	// Save / Load round-trip preserves explicit physical values
	p2 := project.New()
	p2.Sub.Model = project.SubModelPhysical
	p2.Sub.ReflectionMix = 0.6
	p2.Sub.ModeMix = 0.45
	p2.Sub.Alignment = project.SubAlignManual
	p2.Venue.Subs[0].SubDelayMs = 2.9
	p2.Venue.Subs[0].SubPolarity = project.SubPolarityInverted
	p2.Venue.Subs[0].SubGainDb = -3.5
	path := filepath.Join(t.TempDir(), "sub.json")
	if err := project.Save(path, p2); err != nil {
		t.Fatal(err)
	}
	loaded, err := project.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Sub != p2.Sub {
		t.Errorf("sub round-trip mismatch: got %+v want %+v", loaded.Sub, p2.Sub)
	}
	if loaded.Venue.Subs[0] != p2.Venue.Subs[0] || loaded.Venue.Subs[1] != p2.Venue.Subs[1] {
		t.Errorf("subs round-trip mismatch: %+v", loaded.Venue.Subs)
	}

	// SoundPreset preserves new Sub fields
	sp := project.ExtractSoundPreset(p2)
	b, _ := json.Marshal(sp)
	var sp2 project.SoundPreset
	if err := json.Unmarshal(b, &sp2); err != nil {
		t.Fatal(err)
	}
	if sp2.Sub != p2.Sub {
		t.Errorf("sound preset sub mismatch: %+v vs %+v", sp2.Sub, p2.Sub)
	}
}
