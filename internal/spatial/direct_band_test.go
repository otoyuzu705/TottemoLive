package spatial

import (
	"fmt"
	"math"
	"testing"

	"gonum.org/v1/gonum/dsp/fourier"
)

// bandAvgPowerFromIR はインパルス応答 ir(サンプルレート sr)の 1/3 オクターブ帯域
// [hz*2^(-1/6), hz*2^(+1/6)] 内の平均パワーを FFT(長さ len(buf))で求める。
// fft と buf は呼び出し側で使い回せる。
func bandAvgPowerFromIR(ir []float32, sr int, hz float64, fft *fourier.FFT, buf []float64) float64 {
	const halfRatio = detailedArraySmoothHalfRatio
	nFFT := len(buf)
	clear(buf)
	n := min(len(ir), nFFT)
	for i := 0; i < n; i++ {
		buf[i] = float64(ir[i])
	}
	spec := fft.Coefficients(nil, buf)
	fLo := hz / halfRatio
	fHi := hz * halfRatio
	df := float64(sr) / float64(nFFT)
	kLo := int(math.Ceil(fLo / df))
	kHi := int(math.Floor(fHi / df))
	if kLo < 1 {
		kLo = 1
	}
	if kHi >= len(spec) {
		kHi = len(spec) - 1
	}
	if kHi < kLo {
		k := int(math.Round(hz / df))
		if k < 0 {
			k = 0
		}
		if k >= len(spec) {
			k = len(spec) - 1
		}
		re, im := real(spec[k]), imag(spec[k])
		return re*re + im*im
	}
	sum := 0.0
	for k := kLo; k <= kHi; k++ {
		re, im := real(spec[k]), imag(spec[k])
		sum += re*re + im*im
	}
	return sum / float64(kHi-kLo+1)
}

func TestHannWindowDTFTMatchesDirectSum(t *testing.T) {
	for _, taps := range []int{airTaps, dirTaps} {
		c := (taps - 1) / 2
		for _, dnu := range []float64{0, 1e-13, 0.0005, 0.003, 0.01, 0.05, 0.25, 0.499} {
			want := 0.0
			for m := -c; m <= c; m++ {
				w := 0.5 + 0.5*math.Cos(math.Pi*float64(m)/float64(c+1))
				want += w * math.Cos(2*math.Pi*dnu*float64(m))
			}
			want /= float64(airGrid)
			got := hannWindowDTFT(dnu, c, airGrid)
			if math.Abs(got-want) > 1e-12 {
				t.Errorf("taps=%d dnu=%g: got=%.15g want=%.15g diff=%g", taps, dnu, got, want, got-want)
			}
		}
	}
}

func TestDirectBandModelAccuracyVsFIR(t *testing.T) {
	const sr = 48000
	const nFFT = 16384
	fft := fourier.NewFFT(nFFT)
	buf := make([]float64, nFFT)

	cases := []struct {
		name string
		dir  DirectivityParams
		dist float64
		air  float64
		comp AirComp
		hDeg float64
		vDeg float64
	}{
		{"omni-noair", DirectivityParams{Mode: DirectivityOmni}, 20, 0, AirComp{}, 0, 0},
		{"omni-air", DirectivityParams{Mode: DirectivityOmni}, 60, 1, AirComp{RefDistM: 35, Amount: 0.5, MaxBoostDb: 9}, 0, 0},
		{"omni-air-near", DirectivityParams{Mode: DirectivityOmni}, 20, 1, AirComp{RefDistM: 35, Amount: 0.5, MaxBoostDb: 9}, 0, 0},
		{"horn-offaxis", DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}, 30, 1, AirComp{RefDistM: 35, Amount: 0.5, MaxBoostDb: 9}, 40, -25},
		{"array-offaxis", DirectivityParams{Mode: DirectivityLineArray, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4}, 15, 1, AirComp{}, 20, -45},
		{"detailed-notch", DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4}, 17, 1, AirComp{RefDistM: 35, Amount: 0.5, MaxBoostDb: 9}, 45, -35},
		{"detailed-16", DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 16, ArrayLengthM: 4.8, ArraySplayDeg: 6}, 30, 1, AirComp{}, 35, -30},
		{"detailed-fallback", DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 1, ArrayLengthM: 2.4, ArraySplayDeg: 4}, 25, 1, AirComp{}, 30, -20},
	}

	bands := []float64{500, 1000, 2000, 4000, 8000}
	for _, pad := range []int{16, 24, 32, 48, 64} {
		maxErr := 0.0
		var worst string
		for _, hz := range bands {
			for _, tc := range cases {
				model := NewDirectBandModel(sr, hz, tc.dir, pad)
				ws := model.NewWorkspace()
				gotPow := model.FilterBandPower(tc.dist, 0.55, tc.air, tc.comp, tc.hDeg, tc.vDeg, ws)
				fir := combineFIRsWithRolloff(tc.dist, 0.55, tc.air, tc.comp, tc.hDeg, tc.vDeg, tc.dir, sr)
				wantPow := 1.0
				if fir != nil {
					wantPow = bandAvgPowerFromIR(fir, sr, hz, fft, buf)
				}
				gotDb := 10 * math.Log10(math.Max(gotPow, 1e-12))
				wantDb := 10 * math.Log10(math.Max(wantPow, 1e-12))
				errDb := math.Abs(gotDb - wantDb)
				if errDb > maxErr {
					maxErr = errDb
					worst = fmt.Sprintf("%s @%.0fHz (got=%.4f want=%.4f diff=%+.4f)", tc.name, hz, gotDb, wantDb, gotDb-wantDb)
				}
				if pad == 32 && errDb > 0.05 {
					t.Errorf("pad=%d %s hz=%.0f: got=%.4f want=%.4f diff=%+.4f dB", pad, tc.name, hz, gotDb, wantDb, gotDb-wantDb)
				}
			}
		}
		t.Logf("pad=%d max |model - FIR| = %.4f dB (%s)", pad, maxErr, worst)
	}
}
