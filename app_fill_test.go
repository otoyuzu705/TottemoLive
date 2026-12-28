package main

import (
	"context"
	"math"
	"testing"

	"tottemolive/internal/render"
	"tottemolive/internal/spatial"
)

func TestAppFillMethodsAndSuggestArrayMainsOnly(t *testing.T) {
	a := newAppAt(t.TempDir(), t.TempDir())
	p := a.NewProject()
	p.Sources = nil

	// 1. AddDefaultFrontFills(音源なし・元の Project を変更しない)
	pWith, err := a.AddDefaultFrontFills(p)
	if err != nil {
		t.Fatalf("AddDefaultFrontFills failed: %v", err)
	}
	if len(p.Venue.Fills) != 0 {
		t.Fatalf("AddDefaultFrontFills mutated input project")
	}
	if len(pWith.Venue.Fills) == 0 {
		t.Fatalf("AddDefaultFrontFills returned no fills")
	}

	// 2. SuggestFillDelay
	dSug, err := a.SuggestFillDelay(pWith, 0)
	if err != nil {
		t.Fatalf("SuggestFillDelay failed: %v", err)
	}
	if math.Abs(dSug.DelayMs-pWith.Venue.Fills[0].DelayMs) > 1e-6 {
		t.Errorf("SuggestFillDelay=%v != default fill delay=%v", dSug.DelayMs, pWith.Venue.Fills[0].DelayMs)
	}
	if _, err := a.SuggestFillDelay(pWith, -1); err == nil {
		t.Error("expected error for negative fill index")
	}
	if _, err := a.SuggestFillDelay(pWith, 99); err == nil {
		t.Error("expected error for out-of-range fill index")
	}

	// 3. SuggestFillGain
	gSug, err := a.SuggestFillGain(pWith)
	if err != nil {
		t.Fatalf("SuggestFillGain failed: %v", err)
	}
	if math.Abs(gSug.GainDb-pWith.Venue.Fills[0].GainDb) > 1e-6 {
		t.Errorf("SuggestFillGain=%v != default fill gain=%v", gSug.GainDb, pWith.Venue.Fills[0].GainDb)
	}
	if want := (gSug.FillZeroDb + gSug.GainDb) - gSug.MainDb; math.Abs(gSug.FillMinusMainDb-want) > 1e-9 {
		t.Errorf("FillMinusMainDb=%v != %v", gSug.FillMinusMainDb, want)
	}
	if _, err := a.SuggestFillGain(p); err == nil {
		t.Error("expected error for SuggestFillGain with no fills")
	}

	// 不明プリセット
	bad := pWith.Clone()
	bad.Venue.Preset = "unknown-venue"
	if _, err := a.AddDefaultFrontFills(bad); err == nil {
		t.Error("expected error for unknown preset in AddDefaultFrontFills")
	}
	if _, err := a.SuggestFillDelay(bad, 0); err == nil {
		t.Error("expected error for unknown preset in SuggestFillDelay")
	}
	if _, err := a.SuggestFillGain(bad); err == nil {
		t.Error("expected error for unknown preset in SuggestFillGain")
	}

	// 4. 角度提案はフィルがあってもメインだけで計算する
	base := p.Clone()
	base.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	withFills := pWith.Clone()
	withFills.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	sBase, err := render.SuggestArray(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	sFill, err := render.SuggestArray(context.Background(), withFills)
	if err != nil {
		t.Fatal(err)
	}
	if sBase.TiltDeg != sFill.TiltDeg || sBase.SplayDeg != sFill.SplayDeg || sBase.Curve != sFill.Curve ||
		sBase.Before.SpreadDb != sFill.Before.SpreadDb || sBase.After.SpreadDb != sFill.After.SpreadDb {
		t.Errorf("SuggestArray changed with fills: base=(tilt=%v splay=%v curve=%v before=%v after=%v) fill=(tilt=%v splay=%v curve=%v before=%v after=%v)",
			sBase.TiltDeg, sBase.SplayDeg, sBase.Curve, sBase.Before.SpreadDb, sBase.After.SpreadDb,
			sFill.TiltDeg, sFill.SplayDeg, sFill.Curve, sFill.Before.SpreadDb, sFill.After.SpreadDb)
	}
}
