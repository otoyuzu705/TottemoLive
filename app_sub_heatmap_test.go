package main

import (
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

// App.SubHeatmap は音源・ffmpeg不要で動作し、無効時・不正値/巨大入力を安全に処理する。
func TestAppSubHeatmapNoSourceAndSafety(t *testing.T) {
	a := newAppAt(t.TempDir(), t.TempDir())
	p := a.NewProject()
	p, err := a.ApplyVenue(p, "club")
	if err != nil {
		t.Fatal(err)
	}
	// 音源なし・classic / physical
	p.Sources = nil
	hm, err := a.SubHeatmap(p, 60, 9, 11)
	if err != nil {
		t.Fatalf("SubHeatmap failed without sources: %v", err)
	}
	if len(hm) != 99 {
		t.Fatalf("got len %d, want 99", len(hm))
	}
	for i, v := range hm {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -60 || v > 24 {
			t.Errorf("hm[%d] out of range: %v", i, v)
		}
	}

	// サブ無効時は全面 -60 dB
	p.Sub.Enabled = "off"
	hmOff, err := a.SubHeatmap(p, 60, 4, 3)
	if err != nil || len(hmOff) != 12 {
		t.Fatalf("disabled SubHeatmap: %v len=%d", err, len(hmOff))
	}
	for _, v := range hmOff {
		if v != -60 {
			t.Errorf("disabled value = %v, want -60", v)
		}
	}

	// 不正値・巨大入力
	if _, err := a.SubHeatmap(p, 60, 0, 5); err == nil {
		t.Error("cols=0 should fail")
	}
	if _, err := a.SubHeatmap(p, 60, 2000, 2000); err == nil {
		t.Error("huge grid should fail")
	}
	if _, err := a.SubHeatmap(p, math.NaN(), 4, 4); err == nil {
		t.Error("NaN hz should fail")
	}

	// カーディオイド配置: 前列 y 大・後列 y 小・後列極性反転+距離/343s遅延・manual
	p.Sub.Enabled = "on"
	p.Sub.Model = project.SubModelPhysical
	p.Sub.Alignment = project.SubAlignManual
	p.Sub.ReflectionMix = 0
	p.Sub.ModeMix = 0
	p.Listener.Z = 0.3
	p.Venue.Subs = []project.Speaker{
		{ID: "Front", X: 0, Y: 2, Z: 0.3, SubDelayMs: 0, SubPolarity: project.SubPolarityNormal, SubGainDb: 0},
		{ID: "Rear", X: 0, Y: 1, Z: 0.3, SubDelayMs: 1.0 / spatial.SpeedOfSound * 1000.0, SubPolarity: project.SubPolarityInverted, SubGainDb: 0},
	}
	hmCard, err := a.SubHeatmap(p, 80, 5, 11) // row 0: y=0 (behind), row 10: y=10 (front)
	if err != nil {
		t.Fatal(err)
	}
	back := hmCard[0*5+2]
	front := hmCard[10*5+2]
	t.Logf("App.SubHeatmap cardioid 80Hz: front(y=10)=%.1f dB, back(y=0)=%.1f dB", front, back)
	if front-back < 3 {
		t.Errorf("expected front > back in cardioid heatmap: front=%.1f back=%.1f", front, back)
	}
}
