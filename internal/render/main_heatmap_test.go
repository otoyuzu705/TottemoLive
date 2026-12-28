package render

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

// unitHRIRSet は左右同一・遅延なしの単位インパルス HRIR。
type unitHRIRSet struct{}

func (unitHRIRSet) Name() string { return "unit-impulse" }
func (unitHRIRSet) Lookup(_, _ float64) spatial.HRIR {
	return spatial.HRIR{L: []float32{1}, R: []float32{1}}
}

// bandAvgPowerFromIR はインパルス応答 ir の 1/3 オクターブ帯域 [f*2^(-1/6), f*2^(+1/6)] における
// パワーの帯域一様平均を返す(台形近似を避け、FFTビンを十分細かくして平均する)。
func bandAvgPowerFromIR(ir []float32, sr int, f float64, fft *fourier.FFT, buf []float64) float64 {
	nFFT := len(buf)
	clear(buf)
	for i, v := range ir {
		buf[i] = float64(v)
	}
	spec := fft.Coefficients(nil, buf)
	fLo := f / thirdOctHalfRatio
	fHi := f * thirdOctHalfRatio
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
		k := int(math.Round(f / df))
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

func renderDirectImpulsePower(p project.Project, pr venue.Preset, x, y, hz float64, signal string, fft *fourier.FFT, buf []float64) float64 {
	set := unitHRIRSet{}
	nSpk := len(p.Venue.Speakers)
	imp := []float32{1}
	var sum [2][]float32
	for i, s := range p.Venue.Speakers {
		az, el, dist := spatial.Direction(x, y, p.Listener.Z, 0, s.X, s.Y, s.Z)
		aim := spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg}
		hDeg, vDeg := spatial.SpeakerLocalAngles(s.X, s.Y, s.Z, aim, x, y, p.Listener.Z)
		ds := spatial.NewDirectStream(sampleRate, dist, az, el, set, spatial.DirectParams{
			Rolloff:       p.Spatial.DistanceRolloff,
			AirAbsorption: p.Spatial.AirAbsorption,
			AirComp:       airCompFor(p, pr, s),
			Directivity:   paDirectivityFor(p.Spatial),
			HorizAngleDeg: hDeg,
			VertAngleDeg:  vDeg,
		})
		l, _ := ds.Process(imp)
		resp := append([]float32(nil), l...)
		fl, _ := ds.Flush()
		resp = append(resp, fl...)

		ch := 0
		if signal == MainSignalUncorrelated && nSpk > 1 {
			ch = i % 2
		}
		if len(sum[ch]) < len(resp) {
			grown := make([]float32, len(resp))
			copy(grown, sum[ch])
			sum[ch] = grown
		}
		for k, v := range resp {
			sum[ch][k] += v
		}
	}
	if signal == MainSignalIdentical || nSpk == 1 {
		return bandAvgPowerFromIR(sum[0], sampleRate, hz, fft, buf)
	}
	return bandAvgPowerFromIR(sum[0], sampleRate, hz, fft, buf) + bandAvgPowerFromIR(sum[1], sampleRate, hz, fft, buf)
}

func TestMainHeatmapMatchesPlayback(t *testing.T) {
	// 11x11 格子にして x=-40%..+40%, y=10%..90% の代表点をぴったり格子上に載せる
	const cols, rows = 11, 11
	modes := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	bands := []float64{500, 1000, 2000, 4000, 8000}
	signals := []string{MainSignalUncorrelated, MainSignalIdentical}
	type seatPt struct {
		name string
		c, r int
		x, y float64
	}
	base, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get("arena")
	seats := []seatPt{
		{"front", 5, 1, 0, pr.DepthM * 0.1},
		{"center", 5, 5, 0, pr.DepthM * 0.5},
		{"left", 1, 5, -pr.WidthM * 0.4, pr.DepthM * 0.5},
		{"right", 9, 5, pr.WidthM * 0.4, pr.DepthM * 0.5},
		{"rear", 5, 9, 0, pr.DepthM * 0.9},
	}

	const nFFT = 32768 // df ≈ 1.46 Hz (最大遅延 ~14000 サンプル + FIR 321 を余裕で収容)
	fft := fourier.NewFFT(nFFT)
	buf := make([]float64, nFFT)

	maxAbsErr := 0.0
	var worstDesc string
	type errRec struct {
		desc string
		diff float64
		got  float64
		want float64
	}
	var over05 []errRec

	for _, mode := range modes {
		p := base.Clone()
		p.Spatial.PaDirectivity = mode
		for _, sig := range signals {
			for _, hz := range bands {
				hm, err := MainHeatmapFor(p, MainHeatmapRequest{
					Hz:           hz,
					Cols:         cols,
					Rows:         rows,
					SpeakerIndex: -1,
					Signal:       sig,
				})
				if err != nil {
					t.Fatalf("mode=%s sig=%s hz=%.0f: %v", mode, sig, hz, err)
				}
				for _, pt := range seats {
					got := hm.LevelDb[pt.r*cols+pt.c]
					refPow := renderDirectImpulsePower(p, pr, pt.x, pt.y, hz, sig, fft, buf)
					want := powerToDbFloored(refPow, MainHeatmapMinDb)
					diff := got - want
					abs := math.Abs(diff)
					desc := fmt.Sprintf("mode=%s sig=%s hz=%.0f seat=%s", mode, sig, hz, pt.name)
					if abs > maxAbsErr {
						maxAbsErr = abs
						worstDesc = fmt.Sprintf("%s (got=%.3f want=%.3f diff=%+.3f)", desc, got, want, diff)
					}
					if abs > 0.5 {
						over05 = append(over05, errRec{desc: desc, diff: diff, got: got, want: want})
					}
				}
			}
		}
	}

	t.Logf("max |map - playback| = %.3f dB at %s", maxAbsErr, worstDesc)
	for _, e := range over05 {
		t.Logf("  >0.5 dB: %s got=%.3f want=%.3f diff=%+.3f", e.desc, e.got, e.want, e.diff)
	}
	// 超過点の要因分解(単一スピーカー0で帯域内の傾き vs FIR窓・FFT平滑化差を確認)
	diagCases := []struct {
		mode string
		hz   float64
		seat seatPt
	}{
		{spatial.DirectivityLineArray, 500, seats[0]},
		{spatial.DirectivityLineArray, 1000, seats[0]},
		{spatial.DirectivityLineArrayDetailed, 500, seats[0]},
		{spatial.DirectivityLineArrayDetailed, 2000, seats[4]},
	}
	for _, dc := range diagCases {
		p := base.Clone()
		p.Spatial.PaDirectivity = dc.mode
		s := p.Venue.Speakers[0]
		_, _, dist := spatial.Direction(dc.seat.x, dc.seat.y, p.Listener.Z, 0, s.X, s.Y, s.Z)
		hDeg, vDeg := spatial.SpeakerLocalAngles(s.X, s.Y, s.Z, spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg}, dc.seat.x, dc.seat.y, p.Listener.Z)
		dir := paDirectivityFor(p.Spatial)
		comp := airCompFor(p, pr, s)
		mc := spatial.NewDirectGainModel(dc.hz, dir)
		gCenter := mc.GainAt(dist, p.Spatial.DistanceRolloff, p.Spatial.AirAbsorption, comp, hDeg, vDeg)
		// 1/3 オクターブ帯域内のターゲットパワー平均(25点対数等間隔)
		fLo, fHi := dc.hz/thirdOctHalfRatio, dc.hz*thirdOctHalfRatio
		sumPow := 0.0
		const ns = 25
		for i := 0; i < ns; i++ {
			fi := fLo * math.Pow(fHi/fLo, float64(i)/float64(ns-1))
			mi := spatial.NewDirectGainModel(fi, dir)
			gi := mi.GainAt(dist, p.Spatial.DistanceRolloff, p.Spatial.AirAbsorption, comp, hDeg, vDeg)
			sumPow += gi * gi
		}
		targetCenterDb := powerToDbFloored(gCenter*gCenter, MainHeatmapMinDb)
		targetBandDb := powerToDbFloored(sumPow/ns, MainHeatmapMinDb)
		// 実際の FIR 応答(spk0 のみ)
		p1 := p.Clone()
		p1.Venue.Speakers = p1.Venue.Speakers[:1]
		pbPow := renderDirectImpulsePower(p1, pr, dc.seat.x, dc.seat.y, dc.hz, MainSignalIdentical, fft, buf)
		pbBandDb := powerToDbFloored(pbPow, MainHeatmapMinDb)
		// FIR 中心周波数での応答
		firPow := func() float64 {
			set := unitHRIRSet{}
			az, el, d := spatial.Direction(dc.seat.x, dc.seat.y, p1.Listener.Z, 0, s.X, s.Y, s.Z)
			ds := spatial.NewDirectStream(sampleRate, d, az, el, set, spatial.DirectParams{
				Rolloff: p1.Spatial.DistanceRolloff, AirAbsorption: p1.Spatial.AirAbsorption, AirComp: comp,
				Directivity: dir, HorizAngleDeg: hDeg, VertAngleDeg: vDeg,
			})
			l, _ := ds.Process([]float32{1})
			resp := append([]float32(nil), l...)
			fl, _ := ds.Flush()
			resp = append(resp, fl...)
			clear(buf)
			for i, v := range resp {
				buf[i] = float64(v)
			}
			spec := fft.Coefficients(nil, buf)
			k := int(math.Round(dc.hz / (float64(sampleRate) / float64(len(buf)))))
			return real(spec[k])*real(spec[k]) + imag(spec[k])*imag(spec[k])
		}()
		t.Logf("  DIAG mode=%s hz=%.0f seat=%s: target(f)=%.3f target(band)=%.3f [slope=%+.3f] | fir(f)=%.3f pb(band)=%.3f [firErr@f=%+.3f, firErrBand=%+.3f]",
			dc.mode, dc.hz, dc.seat.name, targetCenterDb, targetBandDb, targetBandDb-targetCenterDb,
			powerToDbFloored(firPow, MainHeatmapMinDb), pbBandDb,
			powerToDbFloored(firPow, MainHeatmapMinDb)-targetCenterDb, pbBandDb-targetBandDb)
	}
	// omni/horn は 0.5 dB 以内。line-array / line-array-detailed は 321 タップ FIR の Hann 窓による
	// 深い軸外し谷(前方 -23 dB 付近)への漏れと帯域内傾き(最大実測 0.959 dB)を根拠に 1.1 dB 以内とする。
	for _, mode := range modes {
		tol := 0.5
		if mode == spatial.DirectivityLineArray || mode == spatial.DirectivityLineArrayDetailed {
			tol = 1.1
		}
		for _, e := range over05 {
			if strings.HasPrefix(e.desc, "mode="+mode+" ") && math.Abs(e.diff) > tol {
				t.Errorf("%s diff=%+.3f dB exceeds tol %.1f dB", e.desc, e.diff, tol)
			}
		}
	}
	if maxAbsErr > 1.1 {
		t.Errorf("overall max error %.3f dB exceeds 1.1 dB; worst: %s", maxAbsErr, worstDesc)
	}
}

func TestMainHeatmapSymmetryAndInterference(t *testing.T) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	// 1. 左右対称な配置で左右対称(奇数列・中心あり)
	for _, mode := range []string{spatial.DirectivityOmni, spatial.DirectivityLineArrayDetailed} {
		p.Spatial.PaDirectivity = mode
		for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
			hm, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 2000, Cols: 15, Rows: 11, SpeakerIndex: -1, Signal: sig})
			if err != nil {
				t.Fatal(err)
			}
			for r := 0; r < hm.Rows; r++ {
				for c := 0; c < hm.Cols/2; c++ {
					mc := hm.Cols - 1 - c
					dl := math.Abs(hm.LevelDb[r*hm.Cols+c] - hm.LevelDb[r*hm.Cols+mc])
					di := math.Abs(hm.InterferenceDb[r*hm.Cols+c] - hm.InterferenceDb[r*hm.Cols+mc])
					if dl > 1e-9 || di > 1e-9 {
						t.Fatalf("mode=%s sig=%s asymmetric at r=%d c=%d/%d: level diff=%g interf diff=%g", mode, sig, r, c, mc, dl, di)
					}
				}
			}
		}
	}

	// 2. 1台のとき干渉が0
	for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
		hm, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 4000, Cols: 9, Rows: 9, SpeakerIndex: 0, Signal: sig})
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range hm.InterferenceDb {
			if v != 0 {
				t.Fatalf("single speaker interference[%d]=%v, want 0", i, v)
			}
		}
	}

	// 3. identical の中央線上で2台なら +3.01 dB
	hmId, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 1000, Cols: 11, Rows: 11, SpeakerIndex: -1, Signal: MainSignalIdentical})
	if err != nil {
		t.Fatal(err)
	}
	wantBoost := 10 * math.Log10(2) // +3.0103 dB
	for r := 0; r < hmId.Rows; r++ {
		got := hmId.InterferenceDb[r*hmId.Cols+5]
		if math.Abs(got-wantBoost) > 1e-9 {
			t.Fatalf("centerline identical row %d: interference=%.6f, want %.6f", r, got, wantBoost)
		}
	}

	// 4. uncorrelated で L/R 各1台なら干渉0
	hmUnc, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 1000, Cols: 11, Rows: 11, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range hmUnc.InterferenceDb {
		if v != 0 {
			t.Fatalf("2-speaker uncorrelated interference[%d]=%v, want 0", i, v)
		}
	}

	// 5. 3台以上で同じチャンネル同士だけが干渉する(L1=0, R=1, L2=2 -> L1とL2だけ干渉)
	p3 := p.Clone()
	p3.Spatial.PaDirectivity = spatial.DirectivityOmni
	p3.Spatial.AirAbsorption = 0
	// L1 と L2 を完全に同位置に置き、R は別の位置(x=+20)。uncorrelated では L1+L2 が +3.01 dB に相当する分だけ強め合い、R とは無相関。
	p3.Venue.Speakers = []project.Speaker{
		{ID: "L1", X: -10, Y: 0, Z: 5},
		{ID: "R", X: 20, Y: 0, Z: 5},
		{ID: "L2", X: -10, Y: 0, Z: 5},
	}
	hm3, err := MainHeatmapFor(p3, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get(p3.Venue.Preset)
	for r := 0; r < hm3.Rows; r++ {
		y := pr.DepthM * float64(r) / float64(hm3.Rows-1)
		for c := 0; c < hm3.Cols; c++ {
			x := -pr.WidthM/2 + pr.WidthM*float64(c)/float64(hm3.Cols-1)
			_, _, dL := spatial.Direction(x, y, p3.Listener.Z, 0, -10, 0, 5)
			_, _, dR := spatial.Direction(x, y, p3.Listener.Z, 0, 20, 0, 5)
			gL := spatial.Gain(dL, p3.Spatial.DistanceRolloff)
			gR := spatial.Gain(dR, p3.Spatial.DistanceRolloff)
			wantPow := 4*gL*gL + gR*gR // (gL+gL)^2 + gR^2
			wantIncoh := 2*gL*gL + gR*gR
			wantInterf := 10 * math.Log10(wantPow/wantIncoh)
			got := hm3.InterferenceDb[r*hm3.Cols+c]
			if math.Abs(got-wantInterf) > 1e-9 {
				t.Fatalf("3-spk uncorrelated r=%d c=%d: got=%.9f want=%.9f", r, c, got, wantInterf)
			}
		}
	}
	// さらに L1=(0,0,5), R=(0,0,5) の同位置で、uncorrelated なら R は L1 と干渉しないこと
	p2Same := p.Clone()
	p2Same.Spatial.PaDirectivity = spatial.DirectivityOmni
	p2Same.Venue.Speakers = []project.Speaker{
		{ID: "L", X: 0, Y: 0, Z: 5},
		{ID: "R", X: 0, Y: 0, Z: 5},
	}
	hm2Same, err := MainHeatmapFor(p2Same, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range hm2Same.InterferenceDb {
		if v != 0 {
			t.Fatalf("co-located L/R uncorrelated interference[%d]=%v, want 0", i, v)
		}
	}
}

func TestMainHeatmapRefDbInvariant(t *testing.T) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	base, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 2000, Cols: 7, Rows: 7, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
		for _, idx := range []int{-1, 0, 1} {
			hm, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 2000, Cols: 7, Rows: 7, SpeakerIndex: idx, Signal: sig})
			if err != nil {
				t.Fatal(err)
			}
			if hm.RefDb != base.RefDb {
				t.Fatalf("RefDb changed for sig=%s idx=%d: got=%.12f want=%.12f", sig, idx, hm.RefDb, base.RefDb)
			}
		}
	}
}

func TestMainHeatmapValidationAndSafety(t *testing.T) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	origSpk := append([]project.Speaker(nil), p.Venue.Speakers...)
	origDir := p.Spatial.PaDirectivity

	badReqs := []MainHeatmapRequest{
		{Hz: 199.9, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 16000.1, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.NaN(), Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.Inf(1), Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 0, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 0, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: spatial.SubHeatmapMaxDim + 1, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: spatial.SubHeatmapMaxDim + 1, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -2, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: 2, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: "mono"},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: ""},
	}
	for _, req := range badReqs {
		if _, err := MainHeatmapFor(p, req); err == nil {
			t.Errorf("expected error for req=%+v", req)
		}
	}

	badVenue := p.Clone()
	badVenue.Venue.Preset = "no-such-venue"
	if _, err := MainHeatmapFor(badVenue, MainHeatmapRequest{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for unknown venue preset")
	}

	// スピーカー0台: SpeakerIndex=-1 なら全点 -60 / 干渉 0、SpeakerIndex=0 はエラー
	p0 := p.Clone()
	p0.Venue.Speakers = nil
	if _, err := MainHeatmapFor(p0, MainHeatmapRequest{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: 0, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for SpeakerIndex=0 with 0 speakers")
	}
	hm0, err := MainHeatmapFor(p0, MainHeatmapRequest{Hz: 1000, Cols: 4, Rows: 3, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if hm0.RefDb != MainHeatmapMinDb || len(hm0.LevelDb) != 12 || len(hm0.InterferenceDb) != 12 {
		t.Fatalf("unexpected empty-speaker result: ref=%.1f len=%d/%d", hm0.RefDb, len(hm0.LevelDb), len(hm0.InterferenceDb))
	}
	for i := range hm0.LevelDb {
		if hm0.LevelDb[i] != MainHeatmapMinDb || hm0.InterferenceDb[i] != 0 {
			t.Fatalf("empty-speaker cell %d: level=%v interf=%v", i, hm0.LevelDb[i], hm0.InterferenceDb[i])
		}
	}

	// 引数を書き換えない + NaN/Inf なし + 並列度でビット一致
	pMut := p.Clone()
	pMut.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	pMut.Spatial.AirAbsorption = 999 // Normalize がクランプするはず
	req := MainHeatmapRequest{Hz: 4000, Cols: 17, Rows: 15, SpeakerIndex: -1, Signal: MainSignalIdentical}
	h1, err := mainHeatmapForWithWorkers(pMut, req, 1)
	if err != nil {
		t.Fatal(err)
	}
	h4, err := mainHeatmapForWithWorkers(pMut, req, 4)
	if err != nil {
		t.Fatal(err)
	}
	if pMut.Spatial.AirAbsorption != 999 {
		t.Fatalf("caller project was mutated: AirAbsorption=%v", pMut.Spatial.AirAbsorption)
	}
	if len(p.Venue.Speakers) != len(origSpk) || p.Spatial.PaDirectivity != origDir {
		t.Fatal("base project mutated")
	}
	for i := range h1.LevelDb {
		lv, iv := h1.LevelDb[i], h1.InterferenceDb[i]
		if math.IsNaN(lv) || math.IsInf(lv, 0) || math.IsNaN(iv) || math.IsInf(iv, 0) {
			t.Fatalf("NaN/Inf at %d: level=%v interf=%v", i, lv, iv)
		}
		if math.Float64bits(lv) != math.Float64bits(h4.LevelDb[i]) || math.Float64bits(iv) != math.Float64bits(h4.InterferenceDb[i]) {
			t.Fatalf("parallel mismatch at %d: w1=(%v,%v) w4=(%v,%v)", i, lv, iv, h4.LevelDb[i], h4.InterferenceDb[i])
		}
	}
}

func TestMainHeatmapRecordStandardVenues(t *testing.T) {
	// 21x21 格子: x=±40% は c=2,18、y=15%/50%/90% は r=3,10,18 (20分割=5%刻み)
	const cols, rows = 21, 21
	type seat struct {
		label string
		c, r  int
	}
	seats := []seat{
		{"前15%", 10, 3},
		{"中50%", 10, 10},
		{"左端", 2, 10},
		{"右端", 18, 10},
		{"後90%", 10, 18},
	}
	bands := []float64{500, 1000, 2000, 4000, 8000}
	bandLabel := []string{"500", "1k", "2k", "4k", "8k"}

	for _, pr := range venue.List() {
		p, err := venue.Apply(project.New(), pr.ID)
		if err != nil {
			t.Fatal(err)
		}
		var parts []string
		for bi, hz := range bands {
			unc, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
			if err != nil {
				t.Fatal(err)
			}
			id, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalIdentical})
			if err != nil {
				t.Fatal(err)
			}
			var vals []string
			for _, s := range seats {
				idx := s.r*cols + s.c
				rel := unc.LevelDb[idx] - unc.RefDb
				intf := id.InterferenceDb[idx]
				vals = append(vals, fmt.Sprintf("%s:%+.1f(%+.1f)", s.label, rel, intf))
			}
			parts = append(parts, fmt.Sprintf("%sHz[%s]", bandLabel[bi], strings.Join(vals, " ")))
		}
		t.Logf("%-9s (%s) dir=%s | %s", pr.ID, pr.Name, p.Spatial.PaDirectivity, strings.Join(parts, " | "))
	}
}

func TestMainSeatLevelFor(t *testing.T) {
	// 1. 標準6会場 × 5帯域で x=0 の座席の InterferenceDb が 10log10(2) と 1e-9 以内で一致
	bands := []float64{500, 1000, 2000, 4000, 8000}
	wantBoost := 10 * math.Log10(2)
	for _, pr := range venue.List() {
		p, err := venue.Apply(project.New(), pr.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, yFrac := range []float64{0.15, 0.5, 0.85} {
			p.Listener.X = 0
			p.Listener.Y = pr.DepthM * yFrac
			for _, hz := range bands {
				got, err := MainSeatLevelFor(p, MainHeatmapRequest{
					Hz:           hz,
					Cols:         0, // 使われず検証もされないこと
					Rows:         0,
					SpeakerIndex: -1,
					Signal:       MainSignalIdentical,
				})
				if err != nil {
					t.Fatalf("venue=%s y=%.2f hz=%.0f: %v", pr.ID, p.Listener.Y, hz, err)
				}
				if math.Abs(got.InterferenceDb-wantBoost) > 1e-9 {
					t.Fatalf("venue=%s y=%.2f hz=%.0f: InterferenceDb=%.12f, want %.12f", pr.ID, p.Listener.Y, hz, got.InterferenceDb, wantBoost)
				}
			}
		}
	}

	// 2. MainSeatLevelFor と同じ点を格子に載せた MainHeatmapFor が一致(4つの指向性、中央以外の席を含む)、RefDb も一致
	const cols, rows = 11, 11
	modes := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	base, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get("arena")
	gridPts := []struct {
		name string
		c, r int
	}{
		{"front-left", 1, 1},
		{"center", 5, 5},
		{"right", 9, 5},
		{"rear-off", 3, 9},
	}
	for _, mode := range modes {
		p := base.Clone()
		p.Spatial.PaDirectivity = mode
		for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
			for _, idx := range []int{-1, 0} {
				hm, err := MainHeatmapFor(p, MainHeatmapRequest{
					Hz:           2000,
					Cols:         cols,
					Rows:         rows,
					SpeakerIndex: idx,
					Signal:       sig,
				})
				if err != nil {
					t.Fatal(err)
				}
				for _, pt := range gridPts {
					ps := p.Clone()
					ps.Listener.X = -pr.WidthM/2 + pr.WidthM*float64(pt.c)/float64(cols-1)
					ps.Listener.Y = pr.DepthM * float64(pt.r) / float64(rows-1)
					seat, err := MainSeatLevelFor(ps, MainHeatmapRequest{
						Hz:           2000,
						Cols:         999999, // 検証されないこと
						Rows:         -5,
						SpeakerIndex: idx,
						Signal:       sig,
					})
					if err != nil {
						t.Fatalf("mode=%s sig=%s idx=%d pt=%s: %v", mode, sig, idx, pt.name, err)
					}
					cell := pt.r*cols + pt.c
					if math.Float64bits(seat.LevelDb) != math.Float64bits(hm.LevelDb[cell]) {
						t.Fatalf("mode=%s sig=%s idx=%d pt=%s LevelDb mismatch: seat=%.12f map=%.12f", mode, sig, idx, pt.name, seat.LevelDb, hm.LevelDb[cell])
					}
					if math.Float64bits(seat.InterferenceDb) != math.Float64bits(hm.InterferenceDb[cell]) {
						t.Fatalf("mode=%s sig=%s idx=%d pt=%s InterferenceDb mismatch: seat=%.12f map=%.12f", mode, sig, idx, pt.name, seat.InterferenceDb, hm.InterferenceDb[cell])
					}
					if math.Float64bits(seat.RefDb) != math.Float64bits(hm.RefDb) {
						t.Fatalf("mode=%s sig=%s idx=%d pt=%s RefDb mismatch: seat=%.12f map=%.12f", mode, sig, idx, pt.name, seat.RefDb, hm.RefDb)
					}
				}
			}
		}
	}

	// 3. 不正な入力とスピーカー0台
	badReqs := []MainHeatmapRequest{
		{Hz: 199.9, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 16000.1, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.NaN(), SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.Inf(1), SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, SpeakerIndex: -2, Signal: MainSignalUncorrelated},
		{Hz: 1000, SpeakerIndex: 2, Signal: MainSignalUncorrelated},
		{Hz: 1000, SpeakerIndex: -1, Signal: "mono"},
		{Hz: 1000, SpeakerIndex: -1, Signal: ""},
	}
	for _, req := range badReqs {
		if _, err := MainSeatLevelFor(base, req); err == nil {
			t.Errorf("expected error for req=%+v", req)
		}
	}
	badVenue := base.Clone()
	badVenue.Venue.Preset = "no-such-venue"
	if _, err := MainSeatLevelFor(badVenue, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for unknown venue preset")
	}
	for _, badCoord := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		px := base.Clone()
		px.Listener.X = badCoord
		if _, err := MainSeatLevelFor(px, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
			t.Errorf("expected error for listener.X=%v", badCoord)
		}
		py := base.Clone()
		py.Listener.Y = badCoord
		if _, err := MainSeatLevelFor(py, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
			t.Errorf("expected error for listener.Y=%v", badCoord)
		}
		pz := base.Clone()
		pz.Listener.Z = badCoord
		if _, err := MainSeatLevelFor(pz, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
			t.Errorf("expected error for listener.Z=%v", badCoord)
		}
	}

	p0 := base.Clone()
	p0.Venue.Speakers = nil
	if _, err := MainSeatLevelFor(p0, MainHeatmapRequest{Hz: 1000, SpeakerIndex: 0, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for SpeakerIndex=0 with 0 speakers")
	}
	seat0, err := MainSeatLevelFor(p0, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if seat0.LevelDb != MainHeatmapMinDb || seat0.InterferenceDb != 0 || seat0.RefDb != MainHeatmapMinDb {
		t.Fatalf("unexpected empty-speaker seat result: %+v", seat0)
	}
}

func BenchmarkMainHeatmapDetailed16(b *testing.B) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		b.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 16
	req := MainHeatmapRequest{
		Hz:           4000,
		Cols:         44,
		Rows:         39,
		SpeakerIndex: -1,
		Signal:       MainSignalIdentical,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := MainHeatmapFor(p, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMainHeatmapDetailed16Grid97(b *testing.B) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		b.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 16
	req := MainHeatmapRequest{
		Hz:           4000,
		Cols:         97,
		Rows:         85,
		SpeakerIndex: -1,
		Signal:       MainSignalIdentical,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := MainHeatmapFor(p, req); err != nil {
			b.Fatal(err)
		}
	}
}
