package venue

import (
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

func TestDefaultSideArrayLayout(t *testing.T) {
	for _, pr := range List() {
		sides := DefaultSideArrayLayout(pr, nil)
		if len(sides) != 2 || sides[0].ID != "SL" || sides[1].ID != "SR" {
			t.Fatalf("%s: sides = %+v", pr.ID, sides)
		}
		l, r := sides[0], sides[1]
		if l.X != -r.X || l.Y != r.Y || l.Z != r.Z || l.AimYawDeg != -r.AimYawDeg || l.AimTiltDeg != r.AimTiltDeg || math.Abs(l.DelayMs-r.DelayMs) > 1e-9 {
			t.Errorf("%s: not symmetric: %+v / %+v", pr.ID, l, r)
		}
		outer := pr.Speakers[1]
		if r.X <= outer.X || r.X > pr.WidthM/2 || r.Z != outer.Z {
			t.Errorf("%s: SR not just outside the main: %+v (main %+v)", pr.ID, r, outer)
		}
		if r.Kind != project.FillKindSide || r.Input != project.FillInputMono || r.Muted {
			t.Errorf("%s: unexpected kind/input/mute: %+v", pr.ID, r)
		}
		// 狙いの席(端寄り・奥行き 35%)がほぼ正面に来る = 外側・下向き
		aim := spatial.SpeakerAim{YawDeg: r.AimYawDeg, TiltDeg: r.AimTiltDeg}
		h, v := spatial.SpeakerLocalAngles(r.X, r.Y, r.Z, aim, sideArrayEdgeFrac*pr.WidthM/2, sideArrayAimDepthFrac*pr.DepthM, 1.2)
		if math.Abs(h) > 1 || math.Abs(v) > 1 {
			t.Errorf("%s: aim seat is off axis by %.2f / %.2f deg", pr.ID, h, v)
		}
		// 境目の席ではメインと同時に届く
		pt := SideArrayBoundaryPoint(pr, pr.Speakers, r)
		if pt[0] < -pr.WidthM/2 || pt[0] > pr.WidthM/2 || pt[1] < 0 || pt[1] > pr.DepthM {
			t.Errorf("%s: boundary seat outside the audience: %v", pr.ID, pt)
		}
		dm := subDist3([3]float64{outer.X, outer.Y, outer.Z}, pt) / spatial.SpeedOfSound * 1000
		ds := subDist3([3]float64{r.X, r.Y, r.Z}, pt)/spatial.SpeedOfSound*1000 + r.DelayMs
		if math.Abs(dm-ds) > 0.01 {
			t.Errorf("%s: arrival at boundary differs: main %.3f ms side %.3f ms", pr.ID, dm, ds)
		}
		if p2, _ := Get(pr.ID); len(p2.Speakers) != 2 || len(DefaultSideArrayLayout(pr, pr.Speakers)) != 2 {
			t.Errorf("%s: preset changed", pr.ID)
		}
	}
}

func TestSideArrayRefPoints(t *testing.T) {
	arena, _ := Get("arena")
	sides := DefaultSideArrayLayout(arena, nil)
	if pts := SideArrayRefPoints(arena, sides); len(pts) != 6 || pts[0][0] != -34 || pts[3][0] != 34 {
		t.Errorf("both sides: %v", pts)
	}
	// 片側だけなら、その側の席だけで決める。中央に置いたものは向きで決める
	if pts := SideArrayRefPoints(arena, sides[1:]); len(pts) != 3 || pts[0][0] != 34 {
		t.Errorf("right only: %v", pts)
	}
	if pts := SideArrayRefPoints(arena, []project.Fill{{Kind: project.FillKindSide, AimYawDeg: 30}}); len(pts) != 3 || pts[0][0] != -34 {
		t.Errorf("centre aimed to -x: %v", pts)
	}
	// メインが無くても落ちない
	_ = SideArrayBoundaryPoint(arena, nil, sides[0])
}

// メインが標準の左右対称2台でなくても、有限で範囲内の配置と遅延になる。
func TestDefaultSideArrayLayoutUnusualMains(t *testing.T) {
	arena, _ := Get("arena")
	sp := func(x, y float64) project.Speaker { return project.Speaker{X: x, Y: y, Z: 8} }
	for name, mains := range map[string][]project.Speaker{
		"centre only":  {sp(0, 0)},
		"right only":   {sp(12, 0)},
		"asymmetric":   {sp(-8, 0), sp(15, 2)},
		"two per side": {sp(-16, 0), sp(-10, 0), sp(10, 0), sp(16, 0)},
		"at the edge":  {sp(-40, 0), sp(40, 0)},
		"deep":         {sp(-12, 60), sp(12, 60)},
	} {
		sides := DefaultSideArrayLayout(arena, mains)
		if len(sides) != 2 || sides[0].X >= 0 || sides[1].X <= 0 {
			t.Fatalf("%s: %+v", name, sides)
		}
		for _, f := range sides {
			for _, v := range []float64{f.X, f.Y, f.Z, f.AimYawDeg, f.AimTiltDeg, f.DelayMs} {
				if !isFiniteFloat(v) {
					t.Errorf("%s: non-finite value: %+v", name, f)
				}
			}
			if math.Abs(f.X) > arena.WidthM/2 || f.DelayMs < project.FillDelayMinMs || f.DelayMs > project.FillDelayMaxMs {
				t.Errorf("%s: out of range: %+v", name, f)
			}
		}
	}
	// 片側に2台あるときは外側のメインを基準にする
	if s := DefaultSideArrayLayout(arena, []project.Speaker{sp(-16, 0), sp(-10, 0), sp(10, 0), sp(16, 0)}); s[1].X != 20 {
		t.Errorf("SR x = %v, want 20", s[1].X)
	}
}
