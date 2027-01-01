package render

import (
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

func sideProject(t *testing.T, id, mode string) (project.Project, venue.Preset) {
	t.Helper()
	pr, _ := venue.Get(id)
	p, err := venue.Apply(project.New(), id)
	if err != nil {
		t.Fatal(err)
	}
	p.Spatial.PaDirectivity = mode
	return p, pr
}

func seatRelDb(t *testing.T, p project.Project, hz, x, y float64, target string) float64 {
	t.Helper()
	p.Listener = project.Listener{X: x, Y: y, Z: 1.2}
	v, err := MainSeatLevelFor(p, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Target: target, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	return v.LevelDb - v.RefDb
}

// 広い会場で指向性のあるメインに足すと、左右端が上がり、客席中央は変わらない。
func TestSideArrayImprovesEdges(t *testing.T) {
	for _, id := range []string{"arena", "dome"} {
		p, pr := sideProject(t, id, spatial.DirectivityHorn)
		with := p.Clone()
		with.Venue.Fills = DefaultSideArrays(p, pr)
		ex, cy := 0.85*pr.WidthM/2, pr.DepthM*0.5
		for _, hz := range []float64{1000, 4000} {
			for _, sign := range []float64{-1, 1} {
				d := seatRelDb(t, with, hz, sign*ex, 0.35*pr.DepthM, MainTargetAll) - seatRelDb(t, p, hz, sign*ex, 0.35*pr.DepthM, MainTargetAll)
				if d < 4 {
					t.Errorf("%s %.0f Hz edge %+.0f: change %+.2f dB, want >= 4", id, hz, sign*ex, d)
				}
			}
			if d := seatRelDb(t, with, hz, 0, cy, MainTargetAll) - seatRelDb(t, p, hz, 0, cy, MainTargetAll); math.Abs(d) > 0.5 {
				t.Errorf("%s %.0f Hz centre: change %+.2f dB, want within 0.5", id, hz, d)
			}
		}
	}
}

// 種類ごとの音量提案は、ほかの種類の補助に左右されない。
func TestSuggestFillGainForKindIndependent(t *testing.T) {
	p, pr := sideProject(t, "arena", spatial.DirectivityHorn)
	front, side := DefaultFrontFills(p, pr), DefaultSideArrays(p, pr)
	get := func(kind string, fills ...project.Fill) FillGainSuggestion {
		q := p.Clone()
		q.Venue.Fills = fills
		s, err := SuggestFillGainFor(q, pr, kind, -3)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	both := append(append([]project.Fill{}, front...), side...)
	if a, b := get(project.FillKindFront, front...), get(project.FillKindFront, both...); a.GainDb != b.GainDb || a.GainDb != front[0].GainDb {
		t.Errorf("front gain %v / %v / default %v", a.GainDb, b.GainDb, front[0].GainDb)
	}
	if a, b := get(project.FillKindSide, side...), get(project.FillKindSide, both...); a.GainDb != b.GainDb || a.GainDb != side[0].GainDb {
		t.Errorf("side gain %v / %v / default %v", a.GainDb, b.GainDb, side[0].GainDb)
	}
	p.Venue.Fills = front
	if _, err := SuggestFillGainFor(p, pr, project.FillKindSide, -3); err == nil {
		t.Error("expected error without side arrays")
	}
	if _, err := SuggestFillGainFor(p, pr, "x", -3); err == nil {
		t.Error("expected error for unknown kind")
	}
}

// 単独再生・ミュートと、分布の対象が種類ごとに分かれる。
func TestSideArraySoloAndTargets(t *testing.T) {
	p, pr := sideProject(t, "arena", spatial.DirectivityHorn)
	front, side := DefaultFrontFills(p, pr), DefaultSideArrays(p, pr)
	p.Venue.Fills = append(append([]project.Fill{}, front...), side...)
	count := func(solo string) (nf, ns int) {
		v := p.Venue
		v.Solo = solo
		for _, f := range audibleFills(v) {
			if f.Kind == project.FillKindSide {
				ns++
			} else {
				nf++
			}
		}
		return
	}
	for _, c := range []struct {
		solo   string
		nf, ns int
	}{{project.SoloNone, len(front), 2}, {project.SoloFill, len(front), 0}, {project.SoloSide, 0, 2}, {project.SoloMain, 0, 0}} {
		if nf, ns := count(c.solo); nf != c.nf || ns != c.ns {
			t.Errorf("solo %q: front %d side %d, want %d %d", c.solo, nf, ns, c.nf, c.ns)
		}
	}
	for target, fills := range map[string][]project.Fill{MainTargetFront: front, MainTargetSide: side} {
		only := p.Clone()
		only.Venue.Fills = fills
		if a, b := seatRelDb(t, p, 2000, 20, 20, target), seatRelDb(t, only, 2000, 20, 20, MainTargetFill); a != b {
			t.Errorf("target %q = %v, want %v", target, a, b)
		}
	}
	// 再生側: サイドの単独再生は、サイドだけを置いたときと同じ音になる
	in := impulseStereo(4800, 0, 1, 1)
	soloSide, onlySide := p.Clone(), p.Clone()
	soloSide.Venue.Solo = project.SoloSide
	onlySide.Venue.Solo = project.SoloSide
	onlySide.Venue.Fills = side
	a, b := runDirectTest(t, soloSide, in, 24000), runDirectTest(t, onlySide, in, 24000)
	if rms(a[0]) == 0 {
		t.Fatal("solo side is silent")
	}
	for c := range a {
		for i := range a[c] {
			if a[c][i] != b[c][i] {
				t.Fatalf("ch%d[%d]: %v != %v", c, i, a[c][i], b[c][i])
			}
		}
	}
}
