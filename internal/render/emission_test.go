package render

import (
	"context"
	"math"
	"math/cmplx"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

func emissionProject(t *testing.T) project.Project {
	t.Helper()
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	p.Spatial.SetPASetup(project.OmniPASetup())
	p.Sources = []project.Source{{ID: "s", Path: "dummy.wav", Role: project.RoleMix}}
	return p
}

func firGainDb(h []float32, f float64) float64 {
	var s complex128
	for i, v := range h {
		s += complex(float64(v), 0) * cmplx.Rect(1, -2*math.Pi*f*float64(i)/sampleRate)
	}
	return 20 * math.Log10(cmplx.Abs(s))
}

// 無指向で補助が無いとき、または反映0のときは、残響の計算もキーも指向性に依らない。
func TestLateEmissionInactiveKeepsReverb(t *testing.T) {
	t.Parallel()
	base := emissionProject(t)
	base.Reverb.PaCoupling = 0
	prep := func(p project.Project) *prepared {
		pp, err := prepare(p)
		if err != nil {
			t.Fatal(err)
		}
		return pp
	}
	want := reverbKeyFor(prep(base), "pa")
	omni := base.Clone()
	omni.Reverb.PaCoupling = 1
	arr := base.Clone()
	arr.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	arr.Venue.Fills = DefaultSideArrays(arr, prep(arr).pr)
	for name, p := range map[string]project.Project{"omni": omni, "coupling 0": arr} {
		if lateEmissionFor(p).Active || reverbKeyFor(prep(p), "pa") != want {
			t.Errorf("%s: late reverb should not depend on directivity", name)
		}
	}
	arr.Reverb.PaCoupling, arr.Reverb.FillCoupling = 1, 1
	k := reverbKeyFor(prep(arr), "pa")
	if k == want {
		t.Error("directivity must change the reverb key")
	}
	for name, mut := range map[string]func(*project.Project){
		"splay":         func(p *project.Project) { p.Spatial.ArraySplayDeg = 30 },
		"coupling":      func(p *project.Project) { p.Reverb.PaCoupling = 0.5 },
		"fill coupling": func(p *project.Project) { p.Reverb.FillCoupling = 0.5 },
		"fill gain":     func(p *project.Project) { p.Venue.Fills[0].GainDb -= 3 },
		"fill mute":     func(p *project.Project) { p.Venue.Fills[0].Muted = true },
		"fill cut":      func(p *project.Project) { p.Venue.Fills[0].LowCutHz = 300 },
		"fill beam":     func(p *project.Project) { p.Venue.Fills[0].HorizDeg = 120 },
	} {
		q := arr.Clone()
		mut(&q)
		if reverbKeyFor(prep(q), "pa") == k {
			t.Errorf("%s must change the reverb key", name)
		}
	}
	// 座席と補助の位置では変わらない
	q := arr.Clone()
	q.Listener.Y, q.Venue.Fills[0].X = 50, -25
	if reverbKeyFor(prep(q), "pa") != k {
		t.Error("listener and fill position must not change the reverb key")
	}
}

func TestLateEmissionFIR(t *testing.T) {
	t.Parallel()
	p := emissionProject(t)
	pr, _ := venue.Get("arena")
	gain := func(p project.Project, f float64) float64 {
		return firGainDb(lateEmissionFIR(lateEmissionFor(p), pr, spatial.AirComp{}, 0), f)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityHorn
	// 会場の Q に近いホーンでは、ほとんど変わらない
	for _, f := range []float64{40, 250, 1000, 4000} {
		if g := gain(p, f); g > 0.1 || g < -1.5 {
			t.Errorf("horn %g Hz: %.2f dB", f, g)
		}
	}
	// 狭いアレイでは中高域だけ減り、サブの帯域は変わらない。反映の割合で効き方が変わる
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	full := gain(p, 1000)
	want := 10 * math.Log10(pr.Q*spatial.NewEmission(paDirectivityFor(p.Spatial)).PowerAt(1000))
	if math.Abs(full-want) > 0.3 || full > -4 {
		t.Errorf("array 1 kHz: %.2f dB, want %.2f", full, want)
	}
	if g := gain(p, 40); math.Abs(g) > 0.3 {
		t.Errorf("array 40 Hz: %.2f dB, want 0", g)
	}
	half := p.Clone()
	half.Reverb.PaCoupling = 0.5
	if g := gain(half, 1000); g <= full || g >= 0 {
		t.Errorf("half coupling: %.2f dB, full %.2f dB", g, full)
	}
	// 補助は、反映するときだけ、1台ぶんのエネルギーが足される
	withFill := p.Clone()
	withFill.Venue.Fills = []project.Fill{{ID: "a", Kind: project.FillKindSide, LowCutHz: 120, HorizDeg: 90, VertDeg: 60}}
	withFill.Normalize()
	if g := gain(withFill, 1000); g != full {
		t.Errorf("fills must not change the reverb by default: %.2f dB, want %.2f", g, full)
	}
	withFill.Reverb.FillCoupling = 1
	fillEm := math.Min(1, pr.Q*spatial.NewEmission(fillDirectivity(withFill.Venue.Fills[0])).PowerAt(1000))
	wantFill := 10 * math.Log10(math.Pow(10, want/10)+fillEm/float64(len(p.Venue.Speakers)))
	if g := gain(withFill, 1000); math.Abs(g-wantFill) > 0.3 {
		t.Errorf("with fill: %.2f dB, want %.2f", g, wantFill)
	}
}

// 補助を反映すると、補助だけを鳴らしても残響が出る。レベルは音量に従う。
func TestLateEmissionFillOnly(t *testing.T) {
	t.Parallel()
	p := emissionProject(t)
	p.Venue.Solo = project.SoloFill
	p.Reverb.FillCoupling = 1
	in := [][]float32{make([]float32, 4096), make([]float32, 4096)}
	in[0][0], in[1][0] = 1, 1
	energy := func(gainDb float64) float64 {
		p.Venue.Fills = []project.Fill{{ID: "a", Kind: project.FillKindFront, GainDb: gainDb, LowCutHz: 120, HorizDeg: 100, VertDeg: 60}}
		pp, err := prepare(p)
		if err != nil {
			t.Fatal(err)
		}
		ir, err := reverbIR(context.Background(), pp)
		if err != nil {
			t.Fatal(err)
		}
		out, err := reverbCompute(context.Background(), pp, in, ir, 48000)
		if err != nil {
			t.Fatal(err)
		}
		r := rms(out[0])
		return r * r
	}
	e0, e6 := energy(0), energy(-6)
	// クロスオーバー付近は補助の音量に依らない(1-w の分)ので、わずかに緩める
	if db := 10 * math.Log10(e0/e6); e0 == 0 || math.Abs(db-6) > 0.5 {
		t.Errorf("fill-only reverb: %g / %g (%.2f dB, want 6)", e0, e6, db)
	}
}

// アリーナの既定のPAは、標準配置の詳細ラインアレイに対する角度の提案と一致する。
func TestArenaDefaultPAMatchesSuggestion(t *testing.T) {
	t.Parallel()
	p := emissionProject(t)
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	for i := range p.Venue.Speakers {
		p.Venue.Speakers[i].AimTiltDeg = -10
	}
	s, err := SuggestArray(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get("arena")
	if s.TiltDeg != pr.Speakers[0].AimTiltDeg || s.SplayDeg != pr.PA.ArraySplayDeg || s.Curve != pr.PA.ArrayCurve {
		t.Errorf("suggestion tilt %v splay %v curve %v, default tilt %v %+v", s.TiltDeg, s.SplayDeg, s.Curve, pr.Speakers[0].AimTiltDeg, pr.PA)
	}
}
