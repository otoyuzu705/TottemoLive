package project_test

import (
	"encoding/json"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"tottemolive/internal/project"
)

func TestFillOldJSONLeavesEmpty(t *testing.T) {
	old := `{"version":1,"venue":{"preset":"arena","speakers":[{"id":"L","x":-12,"y":0,"z":8}],"subs":[{"id":"SubL","x":-7,"y":1,"z":0.3}]}}`
	p, err := project.Parse([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Venue.Fills) != 0 {
		t.Fatalf("old JSON fills = %+v, want empty", p.Venue.Fills)
	}
	if p.Venue.MainMuted || p.Venue.SubMuted || p.Venue.Solo != project.SoloNone {
		t.Fatalf("old JSON mute/solo = %v/%v/%q, want false/false/\"\"", p.Venue.MainMuted, p.Venue.SubMuted, p.Venue.Solo)
	}

	// 空のときは omitempty でJSONに出ない
	data, err := json.Marshal(p.Venue)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"fills"`, `"mainMuted"`, `"subMuted"`, `"solo"`} {
		if strings.Contains(string(data), key) {
			t.Errorf("empty field %s should be omitted: %s", key, data)
		}
	}
}

func TestFillSaveLoadRoundTripAndClone(t *testing.T) {
	p := project.New()
	p.Venue.MainMuted = true
	p.Venue.SubMuted = false
	p.Venue.Solo = project.SoloFill
	p.Venue.Fills = []project.Fill{
		{
			ID: "FF1", Kind: project.FillKindFront,
			X: -3, Y: 0, Z: 1.4, AimYawDeg: -5, AimTiltDeg: -3,
			Input: project.FillInputLeft, GainDb: -6.5, DelayMs: 12.25,
			LowCutHz: 150, HorizDeg: 110, VertDeg: 55, Muted: true,
		},
		{
			ID: "FF2", Kind: project.FillKindFront,
			X: 3, Y: 0, Z: 1.4, AimYawDeg: 5, AimTiltDeg: -3,
			Input: project.FillInputRight, GainDb: 0, DelayMs: 0,
			LowCutHz: 120, HorizDeg: 100, VertDeg: 60, Muted: false,
		},
	}

	c := p.Clone()
	c.Venue.Fills[0].X = 99
	if p.Venue.Fills[0].X == 99 {
		t.Fatal("Clone shared Fills backing array")
	}

	path := filepath.Join(t.TempDir(), "fill.json")
	if err := project.Save(path, p); err != nil {
		t.Fatal(err)
	}
	q, err := project.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.Venue.Fills, p.Venue.Fills) {
		t.Fatalf("fills round-trip mismatch:\ngot  %+v\nwant %+v", q.Venue.Fills, p.Venue.Fills)
	}
	if q.Venue.MainMuted != true || q.Venue.SubMuted != false || q.Venue.Solo != project.SoloFill {
		t.Fatalf("mute/solo round-trip mismatch: %+v", q.Venue)
	}
}

func TestFillNormalize(t *testing.T) {
	p := project.New()
	p.Venue.Solo = "invalid"
	p.Venue.Fills = []project.Fill{
		{
			ID: "", Kind: "unknown",
			X: math.NaN(), Y: math.Inf(1), Z: math.Inf(-1),
			AimYawDeg: math.NaN(), AimTiltDeg: math.Inf(1),
			Input: "center", GainDb: -99, DelayMs: 500,
			LowCutHz: 0, HorizDeg: 0, VertDeg: 0,
		},
		{
			ID: "F1", Kind: "",
			Input: "", GainDb: math.NaN(), DelayMs: math.Inf(-1),
			LowCutHz: 10, HorizDeg: 5, VertDeg: 999,
		},
		{
			ID: "F1", Kind: project.FillKindFront,
			Input: project.FillInputRight, GainDb: 99, DelayMs: -5,
			LowCutHz: math.NaN(), HorizDeg: math.Inf(1), VertDeg: math.Inf(-1),
		},
		{
			ID: " ", Kind: project.FillKindFront,
			Input: project.FillInputLeft, GainDb: 0, DelayMs: 0,
			LowCutHz: 999, HorizDeg: 180, VertDeg: 20,
		},
	}
	p.Normalize()

	if p.Venue.Solo != project.SoloNone {
		t.Errorf("solo = %q, want empty", p.Venue.Solo)
	}

	side := project.New()
	side.Venue.Solo = project.SoloSide
	side.Venue.Fills = []project.Fill{{ID: "SL", Kind: project.FillKindSide}}
	side.Normalize()
	if side.Venue.Solo != project.SoloSide || side.Venue.Fills[0].Kind != project.FillKindSide {
		t.Errorf("side kind/solo not kept: %q/%q", side.Venue.Fills[0].Kind, side.Venue.Solo)
	}

	// ID重複・空の解消
	seen := map[string]bool{}
	for i, f := range p.Venue.Fills {
		if f.ID == "" || seen[f.ID] {
			t.Errorf("fill[%d] invalid/duplicate ID %q", i, f.ID)
		}
		seen[f.ID] = true
	}

	f0 := p.Venue.Fills[0]
	if f0.Kind != project.FillKindFront || f0.Input != project.FillInputMono {
		t.Errorf("f0 kind/input = %q/%q", f0.Kind, f0.Input)
	}
	if f0.X != 0 || f0.Y != 0 || f0.Z != 0 || f0.AimYawDeg != 0 || f0.AimTiltDeg != 0 {
		t.Errorf("f0 non-finite coords/aim not reset: %+v", f0)
	}
	if f0.GainDb != -40 || f0.DelayMs != project.FillDelayMaxMs {
		t.Errorf("f0 gain/delay clamp = %v/%v, want -40/max", f0.GainDb, f0.DelayMs)
	}
	if f0.LowCutHz != 120 || f0.HorizDeg != 100 || f0.VertDeg != 60 {
		t.Errorf("f0 zero defaults = %v/%v/%v, want 120/100/60", f0.LowCutHz, f0.HorizDeg, f0.VertDeg)
	}

	f1 := p.Venue.Fills[1]
	if f1.GainDb != 0 || f1.DelayMs != 0 || f1.LowCutHz != 20 || f1.HorizDeg != 20 || f1.VertDeg != 180 {
		t.Errorf("f1 clamp/NaN = %+v", f1)
	}

	f2 := p.Venue.Fills[2]
	if f2.GainDb != 12 || f2.DelayMs != 0 || f2.LowCutHz != 120 || f2.HorizDeg != 100 || f2.VertDeg != 60 {
		t.Errorf("f2 clamp/NaN = %+v", f2)
	}

	f3 := p.Venue.Fills[3]
	if f3.GainDb != 0 || f3.DelayMs != 0 || f3.LowCutHz != 500 || f3.HorizDeg != 180 || f3.VertDeg != 20 {
		t.Errorf("f3 valid/clamp = %+v", f3)
	}
}
