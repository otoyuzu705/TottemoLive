package spatial

import (
	"math"
	"math/cmplx"
	"testing"
)

func runSubPhys(u SubUnit, lx, ly, lz float64, params SubModelParams, in []float32, chunk int) []float32 {
	s := NewSubPhysicalStream(u, lx, ly, lz, params)
	var out []float32
	for from := 0; from < len(in); from += chunk {
		out = append(out, s.Process(in[from:min(from+chunk, len(in))])...)
	}
	out = append(out, s.Flush()...)
	return out
}

func toneAmp(x []float32, f float64, sr int, from, to int) float64 {
	var re, im float64
	n := float64(to - from)
	for i := from; i < to; i++ {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i-from)/n)
		ph := 2 * math.Pi * f * float64(i) / float64(sr)
		re += float64(x[i]) * w * math.Cos(ph)
		im -= float64(x[i]) * w * math.Sin(ph)
	}
	return 2.0 * math.Hypot(re, im) / (0.5 * n)
}

func TestSubHeatmapReferenceAndInterference(t *testing.T) {
	const sr = 48000
	// Single sub at (0, 0, 1.2); listener at (0, 10, 1.2) -> exact 10m = 0 dB
	params := SubModelParams{
		SampleRate: sr,
		Physical:   true,
		Rolloff:    0.55,
		Subs:       []SubUnit{{X: 0, Y: 0, Z: 1.2, Polarity: 1, GainLin: 1}},
	}
	hm, err := SubHeatmap(params, 20, 20, 1.2, 60, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	// row 1 (y=10), col 1 (x=0)
	if got := hm[1*3+1]; math.Abs(got) > 1e-6 {
		t.Errorf("reference 10m single sub = %.6f dB, want 0", got)
	}

	// Two co-located subs: in-phase = 0 dB, out-of-phase = -60 dB
	inPhase := params
	inPhase.Subs = []SubUnit{
		{X: 0, Y: 0, Z: 1.2, Polarity: 1, GainLin: 1},
		{X: 0, Y: 0, Z: 1.2, Polarity: 1, GainLin: 1},
	}
	hmIn, err := SubHeatmap(inPhase, 20, 20, 1.2, 60, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := hmIn[1*3+1]; math.Abs(got) > 1e-6 {
		t.Errorf("in-phase pair = %.6f dB, want 0", got)
	}

	outPhase := inPhase
	outPhase.Subs[1].Polarity = -1
	hmOut, err := SubHeatmap(outPhase, 20, 20, 1.2, 60, 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got := hmOut[1*3+1]; got != SubHeatmapMinDb {
		t.Errorf("inverted pair = %.2f dB, want %v", got, SubHeatmapMinDb)
	}

	// Spatial interference: two subs spaced 5.7167m (~1 wavelength at 60Hz)
	// At x=0 equidistant -> constructive; at x offset giving half-wavelength diff -> dip
	spaced := SubModelParams{
		SampleRate: sr,
		Physical:   false,
		Rolloff:    0.55,
		Subs: []SubUnit{
			{X: -4, Y: 0, Z: 0.3, Polarity: 1, GainLin: 1},
			{X: 4, Y: 0, Z: 0.3, Polarity: 1, GainLin: 1},
		},
	}
	hmSp, err := SubHeatmap(spaced, 20, 20, 1.2, 60, 41, 21)
	if err != nil {
		t.Fatal(err)
	}
	minDb, maxDb := 100.0, -100.0
	for _, v := range hmSp {
		if v < minDb {
			minDb = v
		}
		if v > maxDb {
			maxDb = v
		}
	}
	if maxDb-minDb < 20 {
		t.Errorf("expected strong interference pattern, range %.1f..%.1f dB", minDb, maxDb)
	}
}

func TestSubCardioidFrontBackDifference(t *testing.T) {
	const sr = 48000
	spacing := 1.0 // front y=2, rear y=1
	rearDelay := DelaySamples(spacing, sr)
	params := SubModelParams{
		SampleRate: sr,
		Physical:   true,
		Rolloff:    0.55,
		Subs: []SubUnit{
			{X: 0, Y: 2, Z: 0.3, Polarity: 1, GainLin: 1, ExtraDelaySamp: 0},
			{X: 0, Y: 1, Z: 0.3, Polarity: -1, GainLin: 1, ExtraDelaySamp: rearDelay},
		},
	}
	// Compare 10m in front vs 10m behind (via direct transfer evaluation at (0, 12) vs (0, -9))
	evalDb := func(x, y, hz float64) float64 {
		omega := 2 * math.Pi * hz / sr
		var acc complex128
		for _, u := range params.Subs {
			d := dist3(u.X, u.Y, u.Z, x, y, 0.3)
			del := DelaySamples(d, sr) + u.ExtraDelaySamp
			g := 0.5 * u.Polarity * u.GainLin * Gain(d, params.Rolloff)
			s, c := math.Sincos(-omega * float64(del))
			acc += complex(g*c, g*s)
		}
		return 20 * math.Log10(math.Max(cmplx.Abs(acc), 1e-3))
	}
	for _, hz := range []float64{60, 85} {
		front := evalDb(0, 12, hz)
		back := evalDb(0, -9, hz)
		diff := front - back
		t.Logf("cardioid %.0f Hz: front %.1f dB, back %.1f dB, F/B %.1f dB", hz, front, back, diff)
		if diff < 18 {
			t.Errorf("%.0f Hz cardioid F/B = %.1f dB, want >= 18 dB", hz, diff)
		}
	}
}

func TestModeDTFTMatchesTimeDomainIR(t *testing.T) {
	const sr = 48000
	room := SubRoom{WidthM: 8, DepthM: 11.5, HeightM: 3.5, X0: -4, Y0: -1.5, ModeRTSec: 0.35}
	modes := BuildSubRoomModes(room, sr)
	if len(modes) == 0 {
		t.Fatal("expected indoor room modes")
	}
	irLen := SubModeIRLength(room, 1.0, sr)
	u := SubUnit{X: -2.0, Y: 1.0, Z: 0.3, Polarity: 1, GainLin: 1}
	ir := buildSubModeIR(u, 1.5, 4.0, 1.2, modes, 0.6, sr, irLen)
	if len(ir) != irLen {
		t.Fatalf("ir len %d != %d", len(ir), irLen)
	}
	for _, hz := range []float64{25, 42.9, 60, 98, 140} {
		omega := 2 * math.Pi * hz / sr
		var dft complex128
		for i, v := range ir {
			s, c := math.Sincos(-omega * float64(i))
			dft += complex(float64(v)*c, float64(v)*s)
		}
		var ana complex128
		for _, m := range modes {
			phi := m.Phi(u.X, u.Y, u.Z) * m.Phi(1.5, 4.0, 1.2)
			ana += complex(0.6*m.Amp*phi, 0) * modeDTFT(m, omega, sr, irLen)
		}
		errMag := cmplx.Abs(dft - ana)
		if errMag > 1e-3 {
			t.Errorf("%.1f Hz: DTFT mismatch dft=%v ana=%v err=%g", hz, dft, ana, errMag)
		}
	}
}

func TestSubPhysicalFreqResponseMatchesHeatmap(t *testing.T) {
	const sr = 48000
	room := SubRoom{
		WidthM: 12, DepthM: 17.5, HeightM: 5.0,
		X0: -6, Y0: -3.5,
		Outdoor:   false,
		WallRefl:  0.95,
		FloorRefl: 0.85,
		ModeRTSec: 0.38,
	}
	params := SubModelParams{
		SampleRate:    sr,
		Physical:      true,
		Rolloff:       0.55,
		ReflectionMix: 0.5,
		ModeMix:       0.35,
		Room:          room,
		Subs: []SubUnit{
			{X: -3, Y: 1.5, Z: 0.3, ExtraDelaySamp: 120, Polarity: 1, GainLin: 1.0},
			{X: 3, Y: 0.8, Z: 0.3, ExtraDelaySamp: 240, Polarity: -1, GainLin: dspDbToLin(-3)},
		},
	}
	// Listener grid (x=0, y=7) -> col 1, row 1 of 3x3 on width=12, depth=14
	lx, ly, lz := 0.0, 7.0, 1.2
	const n = 2 * sr
	for _, hz := range []float64{35, 60, 95, 130} {
		hm, err := SubHeatmap(params, 12, 14, lz, hz, 3, 3)
		if err != nil {
			t.Fatal(err)
		}
		wantDb := hm[1*3+1]

		in := make([]float32, n)
		for i := range in {
			in[i] = float32(math.Sin(2 * math.Pi * hz * float64(i) / sr))
		}
		sum := make([]float32, n)
		invN := float32(1.0 / float64(len(params.Subs)))
		for _, u := range params.Subs {
			sig := runSubPhys(u, lx, ly, lz, params, in, 4096)
			for i := 0; i < n && i < len(sig); i++ {
				sum[i] += sig[i] * invN
			}
		}
		gotAmp := toneAmp(sum, hz, sr, sr/2, n-sr/4)
		gotDb := 20 * math.Log10(math.Max(gotAmp, 1e-3))
		t.Logf("freq match %.0f Hz: rendered %.2f dB, heatmap %.2f dB", hz, gotDb, wantDb)
		if math.Abs(gotDb-wantDb) > 0.15 {
			t.Errorf("%.0f Hz mismatch: rendered %.3f dB vs heatmap %.3f dB", hz, gotDb, wantDb)
		}
	}
}

func dspDbToLin(db float64) float64 { return math.Pow(10, db/20) }

func TestSubPhysicalOutdoorDisablesModesAndWalls(t *testing.T) {
	roomOut := SubRoom{
		WidthM: 30, DepthM: 40, HeightM: 0, X0: -15, Y0: -6,
		Outdoor: true, WallRefl: 0.99, FloorRefl: 0.9, ModeRTSec: 0.6,
	}
	var mirrors [6]subMirror
	n := subReflectionsInto(0, 1, 0.3, roomOut, &mirrors)
	if n != 1 || mirrors[0].z >= 0 {
		t.Errorf("outdoor should have only 1 ground reflection, got %d (%+v)", n, mirrors[:n])
	}
	if modes := BuildSubRoomModes(roomOut, 48000); len(modes) != 0 {
		t.Errorf("outdoor should have 0 modes, got %d", len(modes))
	}
	if irLen := SubModeIRLength(roomOut, 1.0, 48000); irLen != 0 {
		t.Errorf("outdoor mode IR len = %d, want 0", irLen)
	}

	// Changing modeMix outdoor must not change heatmap
	p0 := SubModelParams{
		SampleRate: 48000, Physical: true, Rolloff: 0.55, ReflectionMix: 0.5, ModeMix: 0, Room: roomOut,
		Subs: []SubUnit{{X: 0, Y: 1, Z: 0.3, Polarity: 1, GainLin: 1}},
	}
	p1 := p0
	p1.ModeMix = 1
	a, _ := SubHeatmap(p0, 30, 40, 1.2, 60, 5, 5)
	b, _ := SubHeatmap(p1, 30, 40, 1.2, 60, 5, 5)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("outdoor heatmap changed with modeMix at %d: %v vs %v", i, a[i], b[i])
		}
	}
}

func TestSubPhysicalChunkInvariance(t *testing.T) {
	const sr = 48000
	room := SubRoom{
		WidthM: 8, DepthM: 11.5, HeightM: 3.5, X0: -4, Y0: -1.5,
		WallRefl: 0.95, FloorRefl: 0.9, ModeRTSec: 0.34,
	}
	params := SubModelParams{
		SampleRate: sr, Physical: true, Rolloff: 0.55, ReflectionMix: 0.4, ModeMix: 0.3, Room: room,
	}
	u := SubUnit{X: -1.5, Y: 1.0, Z: 0.3, ExtraDelaySamp: 333, Polarity: 1, GainLin: 0.9}
	in := make([]float32, 12345)
	for i := range in {
		in[i] = float32(math.Sin(float64(i)*0.02) * 0.5)
	}
	ref := runSubPhys(u, 1.0, 5.0, 1.2, params, in, 65536)
	for _, chunk := range []int{1, 997, 4096} {
		got := runSubPhys(u, 1.0, 5.0, 1.2, params, in, chunk)
		if len(got) != len(ref) {
			t.Fatalf("chunk %d: len %d != %d", chunk, len(got), len(ref))
		}
		for i := range ref {
			if got[i] != ref[i] {
				t.Fatalf("chunk %d: differs at %d (%v != %v)", chunk, i, got[i], ref[i])
			}
		}
	}
}

func TestSubHeatmapEdgeCases(t *testing.T) {
	p := SubModelParams{SampleRate: 48000, Physical: true, Rolloff: 0.55}
	// Empty subs -> all -60 dB
	hm, err := SubHeatmap(p, 10, 10, 1.2, 60, 2, 2)
	if err != nil || len(hm) != 4 {
		t.Fatalf("empty subs: %v len=%d", err, len(hm))
	}
	for _, v := range hm {
		if v != SubHeatmapMinDb {
			t.Errorf("empty subs value = %v, want %v", v, SubHeatmapMinDb)
		}
	}
	// Invalid grid / huge grid / invalid hz
	for _, tc := range []struct {
		hz         float64
		cols, rows int
	}{
		{60, 0, 10},
		{60, 10, -1},
		{60, 1000, 1000},
		{60, 100000, 100000},
		{math.NaN(), 4, 4},
		{math.Inf(1), 4, 4},
		{0, 4, 4},
		{-50, 4, 4},
	} {
		if _, err := SubHeatmap(p, 10, 10, 1.2, tc.hz, tc.cols, tc.rows); err == nil {
			t.Errorf("expected error for hz=%v cols=%d rows=%d", tc.hz, tc.cols, tc.rows)
		}
	}
	// cols=1, rows=1 ok; out-of-range frequency clamped to 20..150 without error
	p.Subs = []SubUnit{{X: 0, Y: 0, Z: 1.2, Polarity: 1, GainLin: 1}}
	hm1, err := SubHeatmap(p, 10, 10, 1.2, 5, 1, 1)
	if err != nil || len(hm1) != 1 || math.IsNaN(hm1[0]) {
		t.Errorf("1x1 low hz clamp failed: %v %v", hm1, err)
	}
	// dB upper clamp +24 dB (very close sub with huge gain)
	p.Rolloff = 1.5
	p.Subs = []SubUnit{{X: 0, Y: 0, Z: 1.2, Polarity: 1, GainLin: 100}}
	hmMax, err := SubHeatmap(p, 10, 10, 1.2, 60, 1, 1)
	if err != nil || hmMax[0] != SubHeatmapMaxDb {
		t.Errorf("upper dB clamp failed: %v %v", hmMax, err)
	}
}

func TestSubPhysicalSilenceBeforeDirectAndTail(t *testing.T) {
	const sr = 48000
	room := SubRoom{
		WidthM: 40, DepthM: 60, HeightM: 12,
		X0: -20, Y0: -10,
		Outdoor:   false,
		WallRefl:  0.9,
		FloorRefl: 0.85,
		ModeRTSec: 0.35,
	}
	u := SubUnit{X: -6.5, Y: 1.2, Z: 0.4, ExtraDelaySamp: 100, Polarity: 1, GainLin: 1.0}
	lx, ly, lz := 8.0, 28.0, 1.2
	dist := dist3(u.X, u.Y, u.Z, lx, ly, lz)
	directDelay := DelaySamples(dist, sr) + u.ExtraDelaySamp

	// ModeMix>0, ReflectionMix=0 で直接音とモード音の開始時刻・末尾を厳密に確認する。
	params := SubModelParams{
		SampleRate:    sr,
		Physical:      true,
		Rolloff:       0.55,
		ReflectionMix: 0,
		ModeMix:       0.5,
		Room:          room,
		Subs:          []SubUnit{u},
	}
	modeLen := SubModeIRLength(room, params.ModeMix, sr)
	wantTail := directDelay + modeLen - 1
	if got := SubPhysicalMaxTailSamples(params, lx, ly, lz); got != wantTail {
		t.Fatalf("SubPhysicalMaxTailSamples = %d, want %d (direct=%d, modeLen=%d)", got, wantTail, directDelay, modeLen)
	}

	ir := runSubPhys(u, lx, ly, lz, params, []float32{1}, 1024)
	if len(ir) != wantTail+1 {
		t.Fatalf("impulse IR len = %d, want %d", len(ir), wantTail+1)
	}

	// 直接音到達前は FFT 丸め誤差を除いて無音であること。
	const fftTol = 1e-5
	var maxPre float64
	for i := 0; i < directDelay; i++ {
		if a := math.Abs(float64(ir[i])); a > maxPre {
			maxPre = a
		}
	}
	if maxPre > fftTol {
		t.Errorf("energy before direct arrival (delay=%d): max |ir| = %g > %g", directDelay, maxPre, fftTol)
	}

	// 直接音到達時刻に直接音が乗っていること。
	wantDirect := Gain(dist, params.Rolloff)
	if math.Abs(float64(ir[directDelay])-wantDirect) > 1e-4 {
		t.Errorf("direct peak at %d = %g, want ~%g", directDelay, ir[directDelay], wantDirect)
	}

	// 直接音直後にモード音が存在し、末尾位置まで buildSubModeIR と一致すること。
	modes := BuildSubRoomModes(room, sr)
	modeIR := buildSubModeIR(u, lx, ly, lz, modes, params.ModeMix, sr, modeLen)
	if len(modeIR) != modeLen {
		t.Fatalf("modeIR len = %d, want %d", len(modeIR), modeLen)
	}
	var maxModeErr float64
	for i := 1; i < modeLen; i++ {
		if diff := math.Abs(float64(ir[directDelay+i] - modeIR[i])); diff > maxModeErr {
			maxModeErr = diff
		}
	}
	if maxModeErr > 1e-5 {
		t.Errorf("mode IR mismatch after direct arrival: max diff = %g", maxModeErr)
	}
	if got, want := ir[wantTail], modeIR[modeLen-1]; math.Abs(float64(got-want)) > 1e-5 {
		t.Errorf("tail sample at %d = %g, want %g", wantTail, got, want)
	}

	// 一次反射あり + 複数台でも SubPhysicalMaxTailSamples と最大実再生IR長が一致すること。
	paramsRefl := params
	paramsRefl.ReflectionMix = 0.6
	u2 := SubUnit{X: 11.0, Y: 0.5, Z: 0.3, ExtraDelaySamp: 450, Polarity: -1, GainLin: 0.8}
	paramsRefl.Subs = []SubUnit{u, u2}
	wantMultiTail := SubPhysicalMaxTailSamples(paramsRefl, lx, ly, lz)
	maxIRLen := 0
	for _, su := range paramsRefl.Subs {
		out := runSubPhys(su, lx, ly, lz, paramsRefl, []float32{1}, 4096)
		if len(out) > maxIRLen {
			maxIRLen = len(out)
		}
		var mirrors [6]subMirror
		nm := subReflectionsInto(su.X, su.Y, su.Z, room, &mirrors)
		var taps [7]SubTap
		buildSubTapsInto(su, mirrors[:nm], lx, ly, lz, paramsRefl.Rolloff, paramsRefl.ReflectionMix, sr, &taps)
		for i := 0; i < taps[0].Delay; i++ {
			if a := math.Abs(float64(out[i])); a > fftTol {
				t.Errorf("sub %+v: energy before direct delay %d at %d: %g", su, taps[0].Delay, i, a)
				break
			}
		}
	}
	if maxIRLen != wantMultiTail+1 {
		t.Errorf("multi-sub max IR len = %d, want %d", maxIRLen, wantMultiTail+1)
	}
}

func TestSubPhysicalMultiNonCentralIRMatchesHeatmap(t *testing.T) {
	const (
		sr    = 48000
		width = 18.0
		depth = 24.0
		lz    = 1.2
		cols  = 4
		rows  = 5
	)
	room := SubRoom{
		WidthM: width, DepthM: depth + 4.0, HeightM: 6.5,
		X0: -width / 2, Y0: -4.0,
		Outdoor:   false,
		WallRefl:  0.92,
		FloorRefl: 0.86,
		ModeRTSec: 0.36,
	}
	params := SubModelParams{
		SampleRate:    sr,
		Physical:      true,
		Rolloff:       0.55,
		ReflectionMix: 0.55,
		ModeMix:       0.45,
		Room:          room,
		Subs: []SubUnit{
			{X: -5.2, Y: 1.3, Z: 0.3, ExtraDelaySamp: 95, Polarity: 1, GainLin: 1.0},
			{X: 2.7, Y: 0.6, Z: 0.8, ExtraDelaySamp: 310, Polarity: -1, GainLin: dspDbToLin(-2.5)},
			{X: 4.1, Y: 3.2, Z: 0.4, ExtraDelaySamp: 180, Polarity: 1, GainLin: dspDbToLin(-1.0)},
		},
	}

	// 非中央を含む複数座席で実再生インパルス応答の DTFT と SubHeatmap を照合する。
	seats := [][2]int{
		{0, 0}, // 左最前
		{3, 4}, // 右最後方(遠方)
		{1, 3}, // 左後方
		{2, 2}, // やや右中央
	}
	freqs := []float64{32, 55, 83, 120}

	heatmaps := make([][]float64, len(freqs))
	for fi, hz := range freqs {
		hm, err := SubHeatmap(params, width, depth, lz, hz, cols, rows)
		if err != nil {
			t.Fatal(err)
		}
		heatmaps[fi] = hm
	}

	invN := 1.0 / float64(len(params.Subs))
	modes := BuildSubRoomModes(room, sr)
	irLen := SubModeIRLength(room, params.ModeMix, sr)

	for _, seat := range seats {
		c, r := seat[0], seat[1]
		x := -width/2 + width*float64(c)/float64(cols-1)
		y := depth * float64(r) / float64(rows-1)

		maxTail := SubPhysicalMaxTailSamples(params, x, y, lz)
		sumIR := make([]float32, maxTail+1)
		for _, u := range params.Subs {
			out := runSubPhys(u, x, y, lz, params, []float32{1}, 2048)
			for i, v := range out {
				sumIR[i] += v * float32(invN)
			}
		}

		for fi, hz := range freqs {
			omega := 2 * math.Pi * hz / sr
			var dft complex128
			for i, v := range sumIR {
				s, co := math.Sincos(-omega * float64(i))
				dft += complex(float64(v)*co, float64(v)*s)
			}
			gotDb := 20 * math.Log10(math.Max(cmplx.Abs(dft), 1e-3))
			gotDb = clampRange(gotDb, SubHeatmapMinDb, SubHeatmapMaxDb)
			wantDb := heatmaps[fi][r*cols+c]
			if math.Abs(gotDb-wantDb) > 0.05 {
				t.Errorf("seat (%d,%d) %.0f Hz: IR DTFT %.4f dB vs heatmap %.4f dB", c, r, hz, gotDb, wantDb)
			}

			// 分離事前計算が素朴な直接評価と一致することも確認する。
			var naive complex128
			var mirrors [6]subMirror
			var taps [7]SubTap
			for _, u := range params.Subs {
				nm := subReflectionsInto(u.X, u.Y, u.Z, room, &mirrors)
				nt := buildSubTapsInto(u, mirrors[:nm], x, y, lz, params.Rolloff, params.ReflectionMix, sr, &taps)
				for k := 0; k < nt; k++ {
					g := float64(taps[k].Gain) * invN
					s, co := math.Sincos(-omega * float64(taps[k].Delay))
					naive += complex(g*co, g*s)
				}
				var modeSum complex128
				for _, m := range modes {
					phi := m.Phi(u.X, u.Y, u.Z) * m.Phi(x, y, lz)
					modeSum += complex(params.ModeMix*u.Polarity*u.GainLin*invN*m.Amp*phi, 0) * modeDTFT(m, omega, sr, irLen)
				}
				s0, co0 := math.Sincos(-omega * float64(taps[0].Delay))
				naive += complex(co0, s0) * modeSum
			}
			naiveDb := clampRange(20*math.Log10(math.Max(cmplx.Abs(naive), 1e-3)), SubHeatmapMinDb, SubHeatmapMaxDb)
			if math.Abs(wantDb-naiveDb) > 1e-9 {
				t.Errorf("seat (%d,%d) %.0f Hz: separable %.12f dB vs naive %.12f dB", c, r, hz, wantDb, naiveDb)
			}
		}
	}
}

func TestSubPhysicalExtremeCoordinateGuards(t *testing.T) {
	const sr = 48000
	maxDelay := subMaxDelaySamples(sr)
	if maxDelay <= 0 || maxDelay > subHardMaxDelay {
		t.Fatalf("unexpected maxDelay = %d", maxDelay)
	}

	extremeCases := []struct {
		name  string
		room  SubRoom
		u     SubUnit
		lx    float64
		ly    float64
		lz    float64
		srVal int
	}{
		{
			name: "huge finite coords",
			room: SubRoom{WidthM: 20, DepthM: 20, HeightM: 5, X0: -10, Y0: -2, WallRefl: 0.9, FloorRefl: 0.8, ModeRTSec: 0.3},
			u:    SubUnit{X: 1e12, Y: -1e12, Z: 1e12, ExtraDelaySamp: math.MaxInt, Polarity: 1, GainLin: 1},
			lx:   -1e12, ly: 1e12, lz: 1e12,
			srVal: sr,
		},
		{
			name: "overflow dist3 coords",
			room: SubRoom{WidthM: 1e20, DepthM: 1e20, HeightM: 1e20, X0: -1e19, Y0: -1e19, WallRefl: 0.9, FloorRefl: 0.8, ModeRTSec: 0.3},
			u:    SubUnit{X: 1e200, Y: 0, Z: 0, ExtraDelaySamp: 1 << 50, Polarity: 1, GainLin: 1},
			lx:   -1e200, ly: 0, lz: 0,
			srVal: sr,
		},
		{
			name: "nan and inf coords",
			room: SubRoom{WidthM: math.Inf(1), DepthM: math.NaN(), HeightM: 5, X0: math.NaN(), Y0: 0, WallRefl: 0.9, FloorRefl: 0.8, ModeRTSec: 0.3},
			u:    SubUnit{X: math.NaN(), Y: math.Inf(1), Z: math.Inf(-1), ExtraDelaySamp: -100, Polarity: math.NaN(), GainLin: math.Inf(1)},
			lx:   math.Inf(1), ly: math.NaN(), lz: 1.2,
			srVal: sr,
		},
		{
			name: "zero sample rate",
			room: SubRoom{WidthM: 10, DepthM: 10, HeightM: 4, X0: -5, Y0: -2, WallRefl: 0.9, FloorRefl: 0.8, ModeRTSec: 0.3},
			u:    SubUnit{X: 0, Y: 1, Z: 0.3, ExtraDelaySamp: 1000, Polarity: 1, GainLin: 1},
			lx:   0, ly: 5, lz: 1.2,
			srVal: 0,
		},
		{
			name: "extreme room origin",
			room: SubRoom{WidthM: 1e308, DepthM: 1e308, HeightM: 1e308, X0: 1e308, Y0: -1e308, WallRefl: 0.9, FloorRefl: 0.8, ModeRTSec: 0.3},
			u:    SubUnit{X: 0, Y: 1, Z: 0.3, ExtraDelaySamp: 0, Polarity: 1, GainLin: 1},
			lx:   0, ly: 5, lz: 1.2,
			srVal: sr,
		},
	}

	for _, tc := range extremeCases {
		t.Run(tc.name, func(t *testing.T) {
			params := SubModelParams{
				SampleRate:    tc.srVal,
				Physical:      true,
				Rolloff:       0.55,
				ReflectionMix: 0.5,
				ModeMix:       0.4,
				Room:          tc.room,
				Subs:          []SubUnit{tc.u},
			}
			tail := SubPhysicalMaxTailSamples(params, tc.lx, tc.ly, tc.lz)
			if tail < 0 || tail > 2*subHardMaxDelay {
				t.Fatalf("unexpected tail = %d", tail)
			}
			s := NewSubPhysicalStream(tc.u, tc.lx, tc.ly, tc.lz, params)
			if len(s.ring) > subHardMaxDelay+1 {
				t.Fatalf("ring buffer too large: %d", len(s.ring))
			}
			// 短めの処理で panic や NaN/Inf が起きないことを確認する。
			out := append([]float32(nil), s.Process([]float32{1, 0, 0, 0})...)
			out = append(out, s.Flush()...)
			for i, v := range out {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					t.Fatalf("non-finite output at %d: %v", i, v)
				}
			}
		})
	}

	// 極端に大きい SampleRate でも上限でガードされること。
	if got := subMaxDelaySamples(math.MaxInt); got != subHardMaxDelay {
		t.Errorf("subMaxDelaySamples(MaxInt) = %d, want %d", got, subHardMaxDelay)
	}
	hugeRoom := SubRoom{WidthM: 10, DepthM: 10, HeightM: 4, X0: -5, Y0: -2, ModeRTSec: 1.0}
	if got := SubModeIRLength(hugeRoom, 1.0, math.MaxInt); got != subHardMaxDelay {
		t.Errorf("SubModeIRLength(MaxInt) = %d, want %d", got, subHardMaxDelay)
	}

	// SubHeatmap で極端に大きい会場寸法・サブ座標でも panic や NaN にならないこと。
	pBig := SubModelParams{
		SampleRate:    sr,
		Physical:      true,
		Rolloff:       0.55,
		ReflectionMix: 0.5,
		ModeMix:       0.4,
		Room:          SubRoom{WidthM: 1e308, DepthM: 1e308, HeightM: 1e308, X0: -1e307, Y0: -1e307, WallRefl: 0.9, FloorRefl: 0.8, ModeRTSec: 0.3},
		Subs:          []SubUnit{{X: 1e200, Y: -1e200, Z: 0.3, ExtraDelaySamp: math.MaxInt, Polarity: 1, GainLin: 1}},
	}
	hm, err := SubHeatmap(pBig, 1e308, 1e308, 1.2, 60, 4, 4)
	if err != nil {
		t.Fatalf("SubHeatmap big finite failed: %v", err)
	}
	for i, v := range hm {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < SubHeatmapMinDb || v > SubHeatmapMaxDb {
			t.Fatalf("SubHeatmap[%d] out of bounds: %v", i, v)
		}
	}
}

func TestBuildSubRoomModesNoDecimationAndCap(t *testing.T) {
	const sr = 48000
	expectedCount := func(lengthM float64) int {
		f1 := SpeedOfSound / (2 * lengthM)
		nMin := int(math.Max(math.Ceil(subModeMinHz/f1), 1))
		nMax := int(math.Floor(subModeMaxHz / f1))
		return nMax - nMin + 1
	}
	axisCounts := func(modes []RoomMode) [3]int {
		var c [3]int
		for _, m := range modes {
			c[m.Axis]++
		}
		return c
	}

	// ドーム相当(120x106x50m): 18-180Hz の全軸モードが間引きなしで含まれること。
	dome := SubRoom{WidthM: 120, DepthM: 106, HeightM: 50, X0: -60, Y0: -6, ModeRTSec: 1.0}
	domeModes := BuildSubRoomModes(dome, sr)
	dc := axisCounts(domeModes)
	wantDome := [3]int{expectedCount(120), expectedCount(106), expectedCount(50)}
	if dc != wantDome {
		t.Errorf("dome mode counts = %v, want %v (no decimation)", dc, wantDome)
	}

	// 異常な巨大部屋(1000x1000x100m): 長軸のみ安全上限で抑えられること。
	huge := SubRoom{WidthM: 1000, DepthM: 1000, HeightM: 100, X0: -500, Y0: -6, ModeRTSec: 1.0}
	hugeModes := BuildSubRoomModes(huge, sr)
	hc := axisCounts(hugeModes)
	wantHuge := [3]int{subMaxModesPerAxis, subMaxModesPerAxis, expectedCount(100)}
	if hc != wantHuge {
		t.Errorf("huge mode counts = %v, want %v", hc, wantHuge)
	}
}

func TestSubModeVolumeScale(t *testing.T) {
	const sr = 48000
	small := SubRoom{WidthM: 6, DepthM: 8, HeightM: 3, X0: -3, Y0: -1.5, ModeRTSec: 0.35}
	club := SubRoom{WidthM: 8, DepthM: 12.5, HeightM: 3.5, X0: -4, Y0: -2.5, ModeRTSec: 0.35}
	large := SubRoom{WidthM: 16, DepthM: 25, HeightM: 7, X0: -8, Y0: -5, ModeRTSec: 0.35} // 8 * club

	if got := subModeVolumeScale(small); got != 1.0 {
		t.Errorf("small volScale = %v, want 1.0", got)
	}
	if got := subModeVolumeScale(club); got != 1.0 {
		t.Errorf("club volScale = %v, want 1.0", got)
	}
	if got := subModeVolumeScale(large); math.Abs(got-1.0/8.0) > 1e-12 {
		t.Errorf("large volScale = %v, want %v", got, 1.0/8.0)
	}
	// 非有限・ゼロ高さは 0 で安全に無効化されること。
	for _, r := range []SubRoom{
		{WidthM: 10, DepthM: 10, HeightM: 0, ModeRTSec: 0.35},
		{WidthM: 1e308, DepthM: 1e308, HeightM: 1e308, ModeRTSec: 0.35},
		{WidthM: math.NaN(), DepthM: 10, HeightM: 4, ModeRTSec: 0.35},
	} {
		if got := BuildSubRoomModes(r, sr); len(got) != 0 {
			t.Errorf("expected 0 modes for invalid room %+v, got %d", r, len(got))
		}
	}

	mSmall := BuildSubRoomModes(club, sr)
	mLarge := BuildSubRoomModes(large, sr)
	if len(mSmall) == 0 || len(mLarge) == 0 {
		t.Fatal("expected modes for club and large")
	}
	if got, want := mLarge[0].Amp/mSmall[0].Amp, 1.0/8.0; math.Abs(got-want) > 1e-12 {
		t.Errorf("amp ratio large/club = %v, want %v", got, want)
	}
}

func TestBuildSubModeIRRecurrenceMatchesDirect(t *testing.T) {
	const sr = 48000
	room := SubRoom{WidthM: 120, DepthM: 106, HeightM: 50, X0: -60, Y0: -6, ModeRTSec: 1.0}
	modes := BuildSubRoomModes(room, sr)
	u := SubUnit{X: -10, Y: 1, Z: 0.3, Polarity: 1, GainLin: 1}
	irLen := subModeSyncBlock*3 + 123 // 複数ブロック境界をまたぐ長さ
	got := buildSubModeIR(u, 5.0, 42.0, 1.2, modes, 0.5, sr, irLen)
	if len(got) != irLen {
		t.Fatalf("got len %d, want %d", len(got), irLen)
	}
	fs := float64(sr)
	var maxDiff float64
	for _, i := range []int{0, 1, 2047, 2048, 2049, 4095, 4096, irLen - 1} {
		fi := float64(i)
		var sum float64
		for _, m := range modes {
			phi := m.Phi(u.X, u.Y, u.Z) * m.Phi(5.0, 42.0, 1.2)
			g := 0.5 * u.Polarity * u.GainLin * m.Amp * phi
			if !isFinite(g) || math.Abs(g) < 1e-12 {
				continue
			}
			sum += g * math.Exp(-m.Sigma/fs*fi) * math.Sin(2*math.Pi*m.FreqHz/fs*fi)
		}
		if d := math.Abs(float64(got[i] - float32(sum))); d > maxDiff {
			maxDiff = d
		}
	}
	if maxDiff > 1e-9 {
		t.Errorf("recurrence max diff = %g > 1e-9", maxDiff)
	}
}
