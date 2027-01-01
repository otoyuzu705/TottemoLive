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
