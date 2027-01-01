package spatial

import (
	"math"
	"testing"
)

func TestEmission(t *testing.T) {
	t.Parallel()
	if got := NewEmission(DirectivityParams{Mode: DirectivityOmni}).PowerAt(1000); got != 1 {
		t.Errorf("omni = %v, want 1", got)
	}
	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}
	arr := DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4, ArrayCurve: 1}
	h, a := NewEmission(horn), NewEmission(arr)
	// 低域ほど全方向へ広がる。ホーンの高域は会場プリセットの Q=10 (−10 dB) に近い
	if !(h.PowerAt(63) > h.PowerAt(500) && h.PowerAt(500) > h.PowerAt(4000)) {
		t.Errorf("horn emission should fall with frequency")
	}
	if db := 10 * math.Log10(h.PowerAt(2000)); math.Abs(db+10) > 2 {
		t.Errorf("horn at 2 kHz = %.1f dB, want about -10", db)
	}
	if a.PowerAt(1000) >= h.PowerAt(1000) {
		t.Errorf("narrow array should radiate less than the horn at 1 kHz")
	}
	// 粗い格子と周波数の補間は、細かい格子での直接計算と 1 dB 以内で一致する
	for name, c := range map[string]struct {
		p DirectivityParams
		e Emission
	}{"horn": {horn, h}, "array": {arr, a}} {
		for _, f := range []float64{180, 1400, 7000} {
			want := 10 * math.Log10(meanSquareGain(f, c.p, 1, 5))
			if got := 10 * math.Log10(c.e.PowerAt(f)); math.Abs(got-want) > 1 {
				t.Errorf("%s %g Hz: %.2f dB, want %.2f", name, f, got, want)
			}
		}
	}
}
