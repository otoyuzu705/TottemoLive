package venue

import (
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

func TestApplyResetsFillsMuteSolo(t *testing.T) {
	p := project.New()
	arena, _ := Get("arena")
	p.Venue.Fills = DefaultFrontFillLayout(arena, p.Venue.Speakers)
	p.Venue.MainMuted = true
	p.Venue.SubMuted = true
	p.Venue.Solo = project.SoloFill
	origLen := len(p.Venue.Fills)

	q, err := Apply(p, "hall")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Venue.Fills) != 0 || q.Venue.MainMuted || q.Venue.SubMuted || q.Venue.Solo != project.SoloNone {
		t.Fatalf("Apply did not reset fills/mutes/solo: fills=%d mainMuted=%v subMuted=%v solo=%q",
			len(q.Venue.Fills), q.Venue.MainMuted, q.Venue.SubMuted, q.Venue.Solo)
	}
	if len(p.Venue.Fills) != origLen || !p.Venue.MainMuted || !p.Venue.SubMuted || p.Venue.Solo != project.SoloFill {
		t.Fatal("Apply modified input project")
	}
}

func TestSuggestFillDelay(t *testing.T) {
	arena, _ := Get("arena")
	p := project.New()
	p.Venue.Fills = []project.Fill{
		{ID: "FF1", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4},
		{ID: "FF2", Kind: project.FillKindFront, X: 0, Y: 50, Z: 1.4},
		{ID: "FF3", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4},
	}

	// 代表席の既定値(5 m と客席奥行きの 15% の小さいほう)
	pt := DefaultFrontFillRefPoint(arena, p.Venue.Fills[0])
	if pt != ([3]float64{0, math.Min(5.0, arena.DepthM*0.15), 1.2}) {
		t.Fatalf("default ref point = %v", pt)
	}
	club, _ := Get("club")
	ptClub := DefaultFrontFillRefPoint(club, p.Venue.Fills[0])
	if ptClub != ([3]float64{0, club.DepthM * 0.15, 1.2}) {
		t.Fatalf("club default ref point = %v, want %v", ptClub, [3]float64{0, club.DepthM * 0.15, 1.2})
	}

	// 通常ケース(メインの方が遠いので正の遅延)
	sug, err := SuggestFillDelay(p, arena, 0, pt, 5.0)
	if err != nil {
		t.Fatal(err)
	}
	mainDist := math.Sqrt(12*12 + pt[1]*pt[1] + (8-pt[2])*(8-pt[2]))
	fillDist := math.Sqrt(pt[1]*pt[1] + (1.4-pt[2])*(1.4-pt[2]))
	want := (mainDist-fillDist)/spatial.SpeedOfSound*1000.0 + 5.0
	if math.Abs(sug.DelayMs-want) > 1e-9 || sug.Negative || sug.Capped || sug.ShortfallMs != 0 {
		t.Fatalf("normal suggestion = %+v, want %v", sug, want)
	}

	// リスナー位置に依らない
	p2 := p.Clone()
	p2.Listener = project.Listener{X: 25, Y: 60, Z: 2.0, YawDeg: 45}
	sug2, err := SuggestFillDelay(p2, arena, 0, pt, 5.0)
	if err != nil || sug2 != sug {
		t.Fatalf("suggestion depended on listener: %+v vs %+v (err=%v)", sug2, sug, err)
	}

	// 負になるケース(フィルの方がメインより十分遠い)
	negPt := [3]float64{0, 5, 1.2}
	neg, err := SuggestFillDelay(p, arena, 1, negPt, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !neg.Negative || neg.DelayMs != 0 || neg.ShortfallMs <= 0 || neg.Capped {
		t.Fatalf("negative suggestion = %+v", neg)
	}
	if math.Abs(neg.ShortfallMs-(-neg.RawDelayMs)) > 1e-12 {
		t.Errorf("shortfall %v != -raw %v", neg.ShortfallMs, -neg.RawDelayMs)
	}

	// 上限超過ケース
	capSug, err := SuggestFillDelay(p, arena, 2, pt, project.FillDelayMaxMs+50)
	if err != nil {
		t.Fatal(err)
	}
	if !capSug.Capped || capSug.DelayMs != project.FillDelayMaxMs || capSug.Negative {
		t.Fatalf("capped suggestion = %+v", capSug)
	}

	// エラーケース
	if _, err := SuggestFillDelay(p, arena, -1, pt, 5); err == nil {
		t.Error("expected error for negative index")
	}
	if _, err := SuggestFillDelay(p, arena, 99, pt, 5); err == nil {
		t.Error("expected error for out-of-range index")
	}
	noMain := p.Clone()
	noMain.Venue.Speakers = nil
	if _, err := SuggestFillDelay(noMain, arena, 0, pt, 5); err == nil {
		t.Error("expected error when no mains")
	}
}

func TestDefaultFrontFillLayout(t *testing.T) {
	for _, pr := range List() {
		fills := DefaultFrontFillLayout(pr, pr.Speakers)
		n := len(fills)
		if n < 2 || n > 6 {
			t.Fatalf("%s: count=%d out of [2,6]", pr.ID, n)
		}
		// 標準プリセットは変更されていない
		pr2, _ := Get(pr.ID)
		if len(pr2.Speakers) != len(pr.Speakers) {
			t.Fatalf("%s: preset changed", pr.ID)
		}
		// 左右対称・等間隔・前端・耳より少し上・前方向き
		spacing := fills[1].X - fills[0].X
		if spacing <= 0 {
			t.Fatalf("%s: non-increasing x: %+v", pr.ID, fills)
		}
		tmp := project.Project{Venue: project.Venue{Preset: pr.ID, Speakers: pr.Speakers, Fills: fills}}
		for i, f := range fills {
			if f.Kind != project.FillKindFront || f.Input != project.FillInputMono || f.Muted {
				t.Errorf("%s[%d]: unexpected kind/input/muted: %+v", pr.ID, i, f)
			}
			if f.Y != 0 || f.Z <= 1.2 || f.AimYawDeg != 0 {
				t.Errorf("%s[%d]: unexpected pose: y=%v z=%v yaw=%v", pr.ID, i, f.Y, f.Z, f.AimYawDeg)
			}
			if sym := fills[n-1-i].X; math.Abs(f.X+sym) > 1e-9 {
				t.Errorf("%s[%d]: not symmetric: %v vs %v", pr.ID, i, f.X, sym)
			}
			if i > 0 {
				if d := f.X - fills[i-1].X; math.Abs(d-spacing) > 1e-9 {
					t.Errorf("%s[%d]: uneven spacing %v vs %v", pr.ID, i, d, spacing)
				}
			}
			sug, err := SuggestFillDelay(tmp, pr, i, DefaultFrontFillRefPoint(pr, f), 5.0)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(f.DelayMs-sug.DelayMs) > 1e-9 {
				t.Errorf("%s[%d]: delay=%v, want suggested %v", pr.ID, i, f.DelayMs, sug.DelayMs)
			}
		}
	}
}

// 前方 5 m(中央・フィル正面・フィル間)で、既定フロントフィルが最も早いメインより早く届かないことを確かめる。
func TestDefaultFrontFillNotEarlierAtFront5m(t *testing.T) {
	earliestArrivalMs := func(x, y, z float64, mains []project.Speaker, fills []project.Fill) (mainMs, fillMs float64) {
		mainMs = math.Inf(1)
		for _, s := range mains {
			d := subDist3([3]float64{s.X, s.Y, s.Z}, [3]float64{x, y, z})
			ms := d / spatial.SpeedOfSound * 1000.0
			if ms < mainMs {
				mainMs = ms
			}
		}
		fillMs = math.Inf(1)
		for _, f := range fills {
			d := subDist3([3]float64{f.X, f.Y, f.Z}, [3]float64{x, y, z})
			ms := d/spatial.SpeedOfSound*1000.0 + f.DelayMs
			if ms < fillMs {
				fillMs = ms
			}
		}
		return mainMs, fillMs
	}

	for _, pr := range List() {
		if pr.DepthM < 5.0 {
			continue
		}
		fills := DefaultFrontFillLayout(pr, pr.Speakers)
		pts := [][2]float64{{0, 5}}
		for _, f := range fills {
			pts = append(pts, [2]float64{f.X, 5})
		}
		for i := 0; i+1 < len(fills); i++ {
			pts = append(pts, [2]float64{(fills[i].X + fills[i+1].X) * 0.5, 5})
		}
		for _, pt := range pts {
			mMs, fMs := earliestArrivalMs(pt[0], pt[1], defaultFrontFillRefHeightM, pr.Speakers, fills)
			if fMs < mMs-1e-9 {
				t.Errorf("%s at (%.2f, %.1f): fill arrives %.3f ms earlier than main (main=%.3f fill=%.3f)",
					pr.ID, pt[0], pt[1], mMs-fMs, mMs, fMs)
			}
		}
		mC, fC := earliestArrivalMs(0, pr.DepthM*0.5, defaultFrontFillRefHeightM, pr.Speakers, fills)
		mR, fR := earliestArrivalMs(0, pr.DepthM*0.9, defaultFrontFillRefHeightM, pr.Speakers, fills)
		t.Logf("%s: delay0=%.2f ms, center dt=%+.2f ms, rear dt=%+.2f ms", pr.ID, fills[0].DelayMs, fC-mC, fR-mR)
	}
}
