package venue

import (
	"math"
	"testing"

	"tottemolive/internal/project"
)

// 標準のカーディオイドの遅延は、標準のメインに対する共通遅延の計算と一致する。
func TestPresetCardioidMatchesAlign(t *testing.T) {
	for _, id := range []string{"hall", "arena", "outdoor", "dome"} {
		p, err := Apply(project.New(), id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Sub.Model != project.SubModelPhysical || p.Sub.Alignment != project.SubAlignManual || len(p.Venue.Subs) != 4 {
			t.Fatalf("%s: %+v, %d subs", id, p.Sub, len(p.Venue.Subs))
		}
		a, timing, err := AlignSubArray(p)
		if err != nil || timing.Guarded != "" {
			t.Fatalf("%s: %v %q", id, err, timing.Guarded)
		}
		for i := range a.Venue.Subs {
			if got, want := p.Venue.Subs[i].SubDelayMs, a.Venue.Subs[i].SubDelayMs; math.Abs(got-want) > 1e-9 {
				t.Errorf("%s %s: delay %v, AlignSubArray gives %v", id, a.Venue.Subs[i].ID, got, want)
			}
		}
	}
	// 小さい会場へ切り替えると、左右1台ずつ・従来の計算に戻る
	for _, id := range []string{"club", "livehouse"} {
		p, err := Apply(project.New(), id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Sub.Model != project.SubModelClassic || p.Sub.Alignment != project.SubAlignFOH || len(p.Venue.Subs) != 2 {
			t.Errorf("%s: %+v, %d subs", id, p.Sub, len(p.Venue.Subs))
		}
	}
}
