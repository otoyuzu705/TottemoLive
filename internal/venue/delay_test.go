package venue

import (
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

func TestDefaultDelayLayout(t *testing.T) {
	for _, pr := range List() {
		ds := DefaultDelayLayout(pr, nil)
		if n := len(ds); n < 2 || n > 4 {
			t.Fatalf("%s: %d delays", pr.ID, n)
		}
		for i, f := range ds {
			m := ds[len(ds)-1-i]
			if math.Abs(f.X+m.X) > 1e-9 || math.Abs(f.DelayMs-m.DelayMs) > 1e-9 {
				t.Errorf("%s: not symmetric: %+v / %+v", pr.ID, f, m)
			}
			if f.Kind != project.FillKindDelay || f.Input != project.FillInputMono || f.Muted || f.Z != pr.Speakers[0].Z || f.AimTiltDeg >= 0 {
				t.Errorf("%s: unexpected delay: %+v", pr.ID, f)
			}
			if f.Y <= pr.DepthM*0.4 || f.Y >= pr.DepthM*0.7 || math.Abs(f.X) > pr.WidthM/2 {
				t.Errorf("%s: outside the middle of the audience: %+v", pr.ID, f)
			}
			if f.DelayMs <= 0 || f.DelayMs >= project.FillDelayMaxMs {
				t.Errorf("%s: delay %v ms", pr.ID, f.DelayMs)
			}
		}
		// ディレイより後ろのどの席でも、メインが先に届き、遅れは二重に聞こえにくい範囲(50 ms 未満)に収まる
		ms := func(x, y, z float64, pt [3]float64) float64 {
			return subDist3([3]float64{x, y, z}, pt) / spatial.SpeedOfSound * 1000
		}
		for _, fx := range []float64{-0.45, -0.2, 0, 0.1, 0.33, 0.45} {
			for _, fy := range []float64{0.6, 0.7, 0.8, 0.9, 1} {
				pt := [3]float64{fx * pr.WidthM, fy * pr.DepthM, 1.2}
				main, delay := math.Inf(1), math.Inf(1)
				for _, s := range pr.Speakers {
					main = math.Min(main, ms(s.X, s.Y, s.Z, pt))
				}
				for _, f := range ds {
					delay = math.Min(delay, ms(f.X, f.Y, f.Z, pt)+f.DelayMs)
				}
				if lag := delay - main; lag < 5 || lag > 50 {
					t.Errorf("%s: seat %v: delay arrives %.1f ms after the main", pr.ID, pt, lag)
				}
			}
		}
	}
}

// メインや置き場所が標準と違っても、有限で範囲内の値になる。
func TestDelayUnusualPlacement(t *testing.T) {
	arena, _ := Get("arena")
	for name, mains := range map[string][]project.Speaker{
		"centre only": {{X: 0, Y: 0, Z: 8}},
		"on floor":    {{X: -12, Y: 0, Z: 0}},
		"deep":        {{X: -12, Y: 60, Z: 8}, {X: 12, Y: 60, Z: 8}},
	} {
		for _, f := range DefaultDelayLayout(arena, mains) {
			for _, v := range []float64{f.X, f.Y, f.Z, f.AimTiltDeg, f.DelayMs} {
				if !isFiniteFloat(v) {
					t.Errorf("%s: non-finite value: %+v", name, f)
				}
			}
			if f.DelayMs < project.FillDelayMinMs || f.DelayMs > project.FillDelayMaxMs {
				t.Errorf("%s: delay out of range: %+v", name, f)
			}
		}
	}
	for _, f := range []project.Fill{{X: 99, Y: 999}, {X: -99, Y: -6}, {Y: arena.DepthM}} {
		for _, pt := range DelayRefPoints(arena, []project.Fill{f}) {
			if math.Abs(pt[0]) > arena.WidthM/2 || pt[1] < 0 || pt[1] > arena.DepthM {
				t.Errorf("seat outside the audience: %+v -> %v", f, pt)
			}
		}
	}
}
