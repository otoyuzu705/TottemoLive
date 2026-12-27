package venue

import (
	"math"
	"math/cmplx"
	"testing"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

func renderSubCenterIR(pr Preset, p project.Project, sr int, reflMix, modeMix float64) []float64 {
	q := p.Clone()
	q.Sub.Enabled = "on"
	q.Sub.Model = project.SubModelPhysical
	q.Sub.ReflectionMix = reflMix
	q.Sub.ModeMix = modeMix
	q.Normalize()

	params := SubModelParamsFor(pr, q, sr)
	foh := FOHReference(pr)
	maxTail := spatial.SubPhysicalMaxTailSamples(params, foh[0], foh[1], foh[2])
	sum := make([]float64, maxTail+1)
	if len(params.Subs) == 0 {
		return sum
	}
	invN := 1.0 / float64(len(params.Subs))
	for _, u := range params.Subs {
		st := spatial.NewSubPhysicalStream(u, foh[0], foh[1], foh[2], params)
		out := append([]float32(nil), st.Process([]float32{1})...)
		out = append(out, st.Flush()...)
		for i, v := range out {
			sum[i] += float64(v) * invN
		}
	}
	return sum
}

func modeToDirectBandRatioDb(dirIR, modeIR []float64, sr int, fMin, fMax float64) (rmsDb, peakDb float64) {
	n := max(len(dirIR), len(modeIR))
	fftN := irFFTLen(max(n, sr)) // 周波数分解能 1 Hz 以上を確保
	dBuf := make([]float64, fftN)
	mBuf := make([]float64, fftN)
	copy(dBuf, dirIR)
	copy(mBuf, modeIR)

	fft := fourier.NewFFT(fftN)
	D := fft.Coefficients(nil, dBuf)
	M := fft.Coefficients(nil, mBuf)

	df := float64(sr) / float64(fftN)
	b0 := max(int(math.Ceil(fMin/df)), 0)
	b1 := min(int(math.Floor(fMax/df)), len(D)-1)

	var dPow, mPow, maxRatio float64
	for b := b0; b <= b1; b++ {
		dp := real(D[b])*real(D[b]) + imag(D[b])*imag(D[b])
		mp := real(M[b])*real(M[b]) + imag(M[b])*imag(M[b])
		dPow += dp
		mPow += mp
		if dp > 0 {
			if r := mp / dp; r > maxRatio {
				maxRatio = r
			}
		}
	}
	if dPow <= 0 {
		return -120, -120
	}
	return 10 * math.Log10(math.Max(mPow/dPow, 1e-12)), 10 * math.Log10(math.Max(maxRatio, 1e-12))
}

func TestSubModesStandardVenueTrend(t *testing.T) {
	const sr = 48000
	order := []string{"club", "livehouse", "hall", "arena", "dome"}
	rmsByID := make(map[string]float64, len(order))
	peakByID := make(map[string]float64, len(order))

	expectedAxisCount := func(lengthM float64) int {
		f1 := spatial.SpeedOfSound / (2 * lengthM)
		nMin := int(math.Max(math.Ceil(18.0/f1), 1))
		nMax := int(math.Floor(180.0 / f1))
		return nMax - nMin + 1
	}

	for _, id := range order {
		pr, ok := Get(id)
		if !ok {
			t.Fatalf("missing preset %q", id)
		}
		p := project.New()
		p, err := Apply(p, id)
		if err != nil {
			t.Fatal(err)
		}
		p.Sub.Enabled = "on"
		p.Sub.Model = project.SubModelPhysical
		p.Sub.ReflectionMix = 0
		p.Sub.ModeMix = 0.2
		p.Normalize()

		params := SubModelParamsFor(pr, p, sr)
		modes := spatial.BuildSubRoomModes(params.Room, sr)
		var counts [3]int
		var maxGap [3]float64
		var lastF [3]float64
		for _, m := range modes {
			if counts[m.Axis] > 0 {
				gap := m.FreqHz - lastF[m.Axis]
				if gap > maxGap[m.Axis] {
					maxGap[m.Axis] = gap
				}
			}
			lastF[m.Axis] = m.FreqHz
			counts[m.Axis]++
		}

		// 全標準会場の 18-180 Hz で間引きが起きていないことを確認する。
		lens := [3]float64{params.Room.WidthM, params.Room.DepthM, params.Room.HeightM}
		for axis, l := range lens {
			want := expectedAxisCount(l)
			if counts[axis] != want {
				t.Errorf("%s axis %d: mode count = %d, want %d (decimated)", id, axis, counts[axis], want)
			}
			f1 := spatial.SpeedOfSound / (2 * l)
			if counts[axis] >= 2 && math.Abs(maxGap[axis]-f1) > 1e-6 {
				t.Errorf("%s axis %d: max gap = %.6f Hz, want %.6f Hz", id, axis, maxGap[axis], f1)
			}
		}

		// 再生系 IR から直接音と軸モードを分離して 30-90 Hz 比を測る。
		dirIR := renderSubCenterIR(pr, p, sr, 0, 0)
		totIR := renderSubCenterIR(pr, p, sr, 0, p.Sub.ModeMix)
		modeIR := make([]float64, max(len(dirIR), len(totIR)))
		copy(modeIR, totIR)
		for i, v := range dirIR {
			modeIR[i] -= v
		}

		rmsDb, peakDb := modeToDirectBandRatioDb(dirIR, modeIR, sr, 30, 90)
		rmsByID[id] = rmsDb
		peakByID[id] = peakDb

		// ヒートマップとの一致確認(60 Hz, 会場中央)。
		foh := FOHReference(pr)
		p.Listener = project.Listener{X: foh[0], Y: foh[1], Z: foh[2]}
		hm, err := SubHeatmap(p, 60, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		omega := 2 * math.Pi * 60 / float64(sr)
		var dft complex128
		for i, v := range totIR {
			s, c := math.Sincos(-omega * float64(i))
			dft += complex(v*c, v*s)
		}
		dftDb := 20 * math.Log10(math.Max(cmplx.Abs(dft), 1e-3))
		if math.Abs(dftDb-hm[0]) > 0.05 {
			t.Errorf("%s: center 60 Hz IR %.3f dB != heatmap %.3f dB", id, dftDb, hm[0])
		}

		vol := params.Room.WidthM * params.Room.DepthM * params.Room.HeightM
		t.Logf("%-9s V=%7.0fm3 modeRT=%.3fs modes=%v(tot=%d) maxGap=[%.2f,%.2f,%.2f]Hz 30-90Hz: rms=%+.2f dB peak=%+.2f dB",
			id, vol, params.Room.ModeRTSec, counts, len(modes), maxGap[0], maxGap[1], maxGap[2], rmsDb, peakDb)
	}

	// 大会場(hall/arena/dome)は小部屋(club/livehouse)より弱く、容積増に伴い単調に減衰する。
	for _, small := range []string{"club", "livehouse"} {
		for _, large := range []string{"hall", "arena", "dome"} {
			if rmsByID[large] >= rmsByID[small] {
				t.Errorf("30-90Hz rms: %s (%.2f dB) should be weaker than %s (%.2f dB)", large, rmsByID[large], small, rmsByID[small])
			}
			if peakByID[large] >= peakByID[small] {
				t.Errorf("30-90Hz peak: %s (%.2f dB) should be weaker than %s (%.2f dB)", large, peakByID[large], small, peakByID[small])
			}
		}
	}
	if !(rmsByID["hall"] > rmsByID["arena"] && rmsByID["arena"] > rmsByID["dome"]) {
		t.Errorf("expected rms hall > arena > dome, got %.2f, %.2f, %.2f", rmsByID["hall"], rmsByID["arena"], rmsByID["dome"])
	}
	if !(peakByID["hall"] > peakByID["arena"] && peakByID["arena"] > peakByID["dome"]) {
		t.Errorf("expected peak hall > arena > dome, got %.2f, %.2f, %.2f", peakByID["hall"], peakByID["arena"], peakByID["dome"])
	}
}
