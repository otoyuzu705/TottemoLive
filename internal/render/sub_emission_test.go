package render

import (
	"context"
	"math"
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/venue"
)

func TestLateSubEmission(t *testing.T) {
	t.Parallel()
	p := emissionProject(t)
	p.Venue.Subs = classicVenue().Subs
	p.Sub.SetSubSetup(project.ClassicSubSetup())
	pr, _ := venue.Get("arena")
	gain := func(p project.Project, f float64) float64 {
		return firGainDb(lateSubEmissionFIR(lateSubEmissionFor(p, pr)), f)
	}
	sub := func(x, y float64) project.Speaker { return project.Speaker{X: x, Y: y, Z: 0.3} }
	with := func(subs ...project.Speaker) project.Project {
		q := p.Clone()
		q.Venue.Subs = subs
		q.Sub.Model = project.SubModelPhysical
		return q
	}
	check := func(name string, got, lo, hi float64) {
		t.Helper()
		if got < lo || got > hi {
			t.Errorf("%s: %.2f dB, want %.1f..%.1f", name, got, lo, hi)
		}
	}
	// 標準の左右配置は基準。離れているので、ほとんど変わらない
	for _, f := range []float64{40, 50, 63, 80, 1000} {
		check("standard", gain(p, f), -0.5, 0.5)
	}
	// 1か所にまとめると、同じ正面の大きさで放射エネルギーが2倍(約+3 dB)。メインの帯域は変わらない
	one := with(sub(0, 1))
	check("single 40 Hz", gain(one, 40), 2.7, 3.2)
	check("single 1 kHz", gain(one, 1000), -0.05, 0.05)
	// カーディオイドは減る
	card := with(sub(-10, 0), sub(10, 0), sub(-10, -1.2), sub(10, -1.2))
	card.Sub.Alignment = project.SubAlignManual
	for i := 2; i < 4; i++ {
		card.Venue.Subs[i].SubPolarity, card.Venue.Subs[i].SubDelayMs = project.SubPolarityInverted, 3.5
	}
	full := gain(card, 50)
	check("cardioid 50 Hz", full, -7, -3)
	half := card.Clone()
	half.Reverb.SubCoupling = 0.5
	check("half coupling", gain(half, 50), full+0.5, -0.5)
	// アリーナの標準はカーディオイドなので減る
	def := emissionProject(t)
	check("arena default 50 Hz", gain(def, 50), -7, -3)
	// サブだけを鳴らすときは、クロスオーバーより上でもサブの倍率そのもの
	solo := card.Clone()
	solo.Venue.Solo = project.SoloSub
	e := lateSubEmissionFor(solo, pr)
	check("solo 120 Hz", gain(solo, 120)-10*math.Log10(e.powerAt(120)), -0.3, 0.3)
	// メインの台数で、サブの残響の大きさは変わらない(ミックス段の √台数 を打ち消す)
	mono := one.Clone()
	mono.Venue.Speakers = mono.Venue.Speakers[:1]
	a, b := lateSubEmissionFor(mono, pr), lateSubEmissionFor(one, pr)
	if d := a.powerAt(50) * 1 / (b.powerAt(50) * 2); math.Abs(d-1) > 1e-9 {
		t.Errorf("sub reverb depends on the number of mains: ratio %v", d)
	}
	// 反映しない・鳴らないときは働かない
	for name, mut := range map[string]func(*project.Project){
		"coupling 0": func(p *project.Project) { p.Reverb.SubCoupling = 0 },
		"sub off":    func(p *project.Project) { p.Sub.Enabled = "off" },
		"main solo":  func(p *project.Project) { p.Venue.Solo = project.SoloMain },
	} {
		q := card.Clone()
		mut(&q)
		if lateSubEmissionFor(q, pr).Active {
			t.Errorf("%s: must be inactive", name)
		}
	}
}

// 標準のカーディオイドで、反映が会場IRに実際に掛かり、時刻はずれず、低域だけが変わる。
func TestReverbIRSubCoupling(t *testing.T) {
	t.Parallel()
	irFor := func(coupling float64) []float32 {
		p := emissionProject(t)
		p.Reverb.SubCoupling = coupling
		pp, err := prepare(p)
		if err != nil {
			t.Fatal(err)
		}
		ir, err := reverbIR(context.Background(), pp)
		if err != nil {
			t.Fatal(err)
		}
		return ir[0]
	}
	off, on := irFor(0), irFor(1)
	if len(off) != len(on) {
		t.Fatalf("length %d vs %d", len(on), len(off))
	}
	// 1/3オクターブ帯域のエネルギーの差
	diff := func(f float64) float64 {
		var a, b float64
		for k := -8; k <= 8; k++ {
			g := f * math.Pow(2, float64(k)/48)
			a += math.Pow(10, firGainDb(off, g)/10)
			b += math.Pow(10, firGainDb(on, g)/10)
		}
		return 10 * math.Log10(b/a)
	}
	pr, _ := venue.Get("arena")
	fir := lateSubEmissionFIR(lateSubEmissionFor(emissionProject(t), pr))
	if d, want := diff(50), firGainDb(fir, 50); math.Abs(d-want) > 0.7 || d > -3 {
		t.Errorf("50 Hz: %.2f dB, want %.2f", d, want)
	}
	if d := diff(1000); math.Abs(d) > 0.1 {
		t.Errorf("1 kHz: %.2f dB, want 0", d)
	}
	// 中高域は変わらないので、ずれが無ければ相関は 1 に近い
	var xy, xx, yy float64
	for i := range off {
		x, y := float64(off[i]), float64(on[i])
		xy, xx, yy = xy+x*y, xx+x*x, yy+y*y
	}
	if c := xy / math.Sqrt(xx*yy); c < 0.95 {
		t.Errorf("IR correlation %.3f: the group delay is not compensated", c)
	}
}

// FIRは、低域の目標の細かい形まで追う。
func TestLateSubEmissionFIRFollowsTarget(t *testing.T) {
	t.Parallel()
	p := emissionProject(t)
	p.Venue.Solo = project.SoloSub // サブだけなら、目標は放射エネルギーの倍率そのもの
	pr, _ := venue.Get("arena")
	e := lateSubEmissionFor(p, pr)
	fir := lateSubEmissionFIR(e)
	for f := 25.0; f <= 100; f += 2.5 {
		if got, want := firGainDb(fir, f), 10*math.Log10(e.powerAt(f)); math.Abs(got-want) > 0.6 {
			t.Errorf("%g Hz: %.2f dB, want %.2f", f, got, want)
		}
	}
}
