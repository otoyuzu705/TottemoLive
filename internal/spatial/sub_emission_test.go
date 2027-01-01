package spatial

import (
	"math"
	"math/cmplx"
	"testing"
)

// sphereSubPower は、遠方での圧力の2乗を球面上で平均した放射エネルギー(式を使わない照合用)。
func sphereSubPower(subs []SubUnit, sr int, f float64) float64 {
	k := 2 * math.Pi * f / SpeedOfSound
	const nz, na = 200, 200
	var sum float64
	for i := 0; i < nz; i++ {
		z := -1 + (float64(i)+0.5)*2/nz
		r := math.Sqrt(1 - z*z)
		for j := 0; j < na; j++ {
			s, c := math.Sincos(2 * math.Pi * float64(j) / na)
			var p complex128
			for _, u := range subs {
				ph := k*(u.X*r*c+u.Y*r*s+u.Z*z) - 2*math.Pi*f*float64(u.ExtraDelaySamp)/float64(sr)
				p += complex(u.Polarity*u.GainLin/float64(len(subs)), 0) * cmplx.Rect(1, ph)
			}
			sum += real(p)*real(p) + imag(p)*imag(p)
		}
	}
	return sum / (nz * na)
}

func TestSubRadiatedPower(t *testing.T) {
	const sr = 48000
	unit := func(x, y float64, delay int, pol, g float64) SubUnit {
		return SubUnit{X: x, Y: y, Z: 0.3, ExtraDelaySamp: delay, Polarity: pol, GainLin: g}
	}
	for name, subs := range map[string][]SubUnit{
		"pair":     {unit(-4, 1, 0, 1, 1), unit(4, 1, 0, 1, 1)},
		"uneven":   {unit(-3, 1, 120, 1, 0.5), unit(1, 0, 0, -1, 1.5), unit(5, 2, 300, 1, 1)},
		"cardioid": {unit(-7, 0, 0, 1, 1), unit(-7, -1.2, 168, -1, 1), unit(7, 0, 0, 1, 1), unit(7, -1.2, 168, -1, 1)},
	} {
		for _, f := range []float64{25, 40, 63, 90, 140} {
			got, want := SubRadiatedPower(subs, sr, f), sphereSubPower(subs, sr, f)
			if math.Abs(got-want) > 0.002 {
				t.Errorf("%s %g Hz: %.4f, sphere %.4f", name, f, got, want)
			}
		}
	}
	if p := SubRadiatedPower([]SubUnit{unit(0, 0, 0, 1, 1), unit(0, 0, 0, 1, 1)}, sr, 60); math.Abs(p-1) > 1e-9 {
		t.Errorf("coincident pair: %v, want 1", p)
	}
	if p := SubRadiatedPower([]SubUnit{unit(0, 0, 0, 1, 1), unit(0, 0, 0, -1, 1)}, sr, 60); p != 0 {
		t.Errorf("cancelled pair: %v, want 0", p)
	}
	// 間隔が波長より十分短いカーディオイドは、正面の大きさをそろえると無指向の1/3
	const d, f = 0.343, 20.0
	card := []SubUnit{unit(0, 0, 0, 1, 1), unit(0, -d, 48, -1, 1)}
	onAxis := math.Pow(math.Sin(2*math.Pi*f*d/SpeedOfSound), 2)
	if r := SubRadiatedPower(card, sr, f) / onAxis; math.Abs(r-1.0/3) > 0.01 {
		t.Errorf("cardioid power / on-axis power: %.3f, want 1/3", r)
	}
}
