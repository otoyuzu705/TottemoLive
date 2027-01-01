package render

import (
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

// アリーナの既定に足すと後方が上がり、客席中央より前は変わらず、後方が中央より大きくならない。
func TestDelayImprovesRear(t *testing.T) {
	p, pr := sideProject(t, "arena", spatial.DirectivityLineArrayDetailed)
	with := p.Clone()
	with.Venue.Fills = DefaultDelaySpeakers(p, pr)
	for _, hz := range []float64{1000, 4000, 8000} {
		for _, x := range []float64{0, 24} {
			before, after := seatRelDb(t, p, hz, x, 0.9*pr.DepthM, MainTargetAll), seatRelDb(t, with, hz, x, 0.9*pr.DepthM, MainTargetAll)
			if after-before < 2 || after > 1 {
				t.Errorf("%.0f Hz rear x=%v: %.2f -> %.2f dB", hz, x, before, after)
			}
			for _, y := range []float64{10, 19, 35} {
				if d := seatRelDb(t, with, hz, x, y, MainTargetAll) - seatRelDb(t, p, hz, x, y, MainTargetAll); math.Abs(d) > 0.5 {
					t.Errorf("%.0f Hz x=%v y=%v: change %+.2f dB", hz, x, y, d)
				}
			}
		}
	}
}

// 音量提案・単独再生・分布の対象が、ほかの種類の補助と分かれる。
func TestDelayIsSeparateFromOtherFills(t *testing.T) {
	p, pr := sideProject(t, "arena", spatial.DirectivityHorn)
	front, side, delay := DefaultFrontFills(p, pr), DefaultSideArrays(p, pr), DefaultDelaySpeakers(p, pr)
	p.Venue.Fills = append(append(append([]project.Fill{}, front...), side...), delay...)
	s, err := SuggestFillGainFor(p, pr, project.FillKindDelay, DefaultDelayTargetRelDb)
	if err != nil || s.GainDb != delay[0].GainDb {
		t.Errorf("gain %v (err %v), default %v", s.GainDb, err, delay[0].GainDb)
	}
	for solo, want := range map[string]int{project.SoloNone: len(p.Venue.Fills), project.SoloFill: len(front), project.SoloSide: len(side), project.SoloDelay: len(delay), project.SoloMain: 0} {
		v := p.Venue
		v.Solo = solo
		got := audibleFills(v)
		if len(got) != want {
			t.Errorf("solo %q: %d fills, want %d", solo, len(got), want)
		}
		if solo == project.SoloDelay {
			for _, f := range got {
				if f.Kind != project.FillKindDelay {
					t.Errorf("solo delay plays %+v", f)
				}
			}
		}
	}
	only := p.Clone()
	only.Venue.Fills = delay
	if a, b := seatRelDb(t, p, 2000, 20, 60, MainTargetDelay), seatRelDb(t, only, 2000, 20, 60, MainTargetFill); a != b {
		t.Errorf("target delay = %v, want %v", a, b)
	}
	// 保存で種類と単独再生が失われない
	p.Venue.Solo = project.SoloDelay
	p.Normalize()
	if p.Venue.Solo != project.SoloDelay || len(project.FillsOfKind(p.Venue.Fills, project.FillKindDelay)) != len(delay) {
		t.Errorf("normalize lost the delay kind: %+v", p.Venue)
	}
}

// 長い遅延(野外フェスで 200 ms 超)でも、音は到達時刻から始まり、尾が切れない。
func TestDelayArrivalAndTail(t *testing.T) {
	p, pr := sideProject(t, "outdoor", spatial.DirectivityOmni)
	p.Listener = project.Listener{X: 0, Y: 110, Z: 1.2}
	p.Venue.Fills = DefaultDelaySpeakers(p, pr)
	p.Venue.Solo = project.SoloDelay
	if p.Venue.Fills[0].DelayMs <= 200 {
		t.Fatalf("expected a delay over 200 ms, got %v", p.Venue.Fills[0].DelayMs)
	}
	minArr := math.MaxInt
	for _, f := range p.Venue.Fills {
		d := math.Sqrt(f.X*f.X + (f.Y-110)*(f.Y-110) + (f.Z-1.2)*(f.Z-1.2))
		minArr = min(minArr, spatial.DelaySamples(d, sampleRate)+fillDelaySamples(f.DelayMs, sampleRate))
	}
	out := runDirectTest(t, p, impulseStereo(4800, 0, 1, 1), 96000)
	peak, at, tail := 0.0, 0, 0.0
	for i, v := range out[0] {
		if a := math.Abs(float64(v)); a > peak {
			peak, at = a, i
		}
		if i > minArr+12000 {
			tail = math.Max(tail, math.Abs(float64(v)))
		}
	}
	if peak == 0 || at < minArr-200 || at > minArr+4800 {
		t.Errorf("peak %v at %d, expected shortly after %d", peak, at, minArr)
	}
	if tail > peak*0.01 {
		t.Errorf("unexpected late energy %v (peak %v)", tail, peak)
	}
	p.Sources = []project.Source{{ID: "dummy", Path: "dummy.wav", Role: project.RoleMix}}
	pp, err := prepare(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := fillDirectTail(pp); got < minArr {
		t.Errorf("fillDirectTail = %d, want >= %d", got, minArr)
	}
}
