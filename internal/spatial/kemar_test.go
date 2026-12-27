package spatial

import (
	"archive/zip"
	"bytes"
	"math"
	"math/cmplx"
	"testing"

	"tottemolive/assets"
)

func TestKemarLateralization(t *testing.T) {
	set, err := LoadSet(KemarName, 48000, SetOptions{HeadShadow: 1})
	if err != nil {
		t.Fatal(err)
	}
	if set.Name() != KemarName {
		t.Fatalf("Name()=%q, want %q", set.Name(), KemarName)
	}

	h := set.Lookup(90, 0) // 真右
	eR, eL := energy(h.R), energy(h.L)
	if eR <= eL*2 {
		t.Errorf("right ear should dominate at +90 deg: R=%v L=%v", eR, eL)
	}
	pR, pL := peakIndex(h.R), peakIndex(h.L)
	if pR >= pL {
		t.Errorf("right ear should lead at +90 deg: R=%d L=%d", pR, pL)
	}
	itd := float64(pL-pR) / 48000
	if itd < 0.0004 || itd > 0.0009 {
		t.Errorf("ITD=%v s (pL=%d pR=%d), want 0.0004..0.0009", itd, pL, pR)
	}

	// 正面は左右のエネルギーと到達時間がほぼ揃う
	f := set.Lookup(0, 0)
	if energy(f.L) == 0 || energy(f.R) == 0 {
		t.Fatalf("front HRIR has zero energy: L=%v R=%v", energy(f.L), energy(f.R))
	}
	if ratio := energy(f.L) / energy(f.R); ratio < 0.5 || ratio > 2.0 {
		t.Errorf("front L/R energy ratio=%.3f, want near 1", ratio)
	}
	if diff := peakIndex(f.L) - peakIndex(f.R); diff < -2 || diff > 2 {
		t.Errorf("front peak diff=%d samples (L=%d R=%d)", diff, peakIndex(f.L), peakIndex(f.R))
	}

	// 実測 KEMAR では HeadShadow を変えても同じ HRIR が返る
	s0 := mustSet(t, KemarName, 0).Lookup(90, 0)
	for i := range h.L {
		if s0.L[i] != h.L[i] || s0.R[i] != h.R[i] {
			t.Fatalf("HeadShadow should not affect KEMAR (tap %d differs)", i)
		}
	}
}

func TestKemarMirrorAndWrap(t *testing.T) {
	set := mustSet(t, KemarName, 1)

	for _, el := range []float64{-20, 0, 40} {
		for _, az := range []float64{45, 90, 135} {
			pos := set.Lookup(az, el)
			neg := set.Lookup(-az, el)
			if len(neg.L) != len(pos.R) || len(neg.R) != len(pos.L) {
				t.Fatalf("az=%v el=%v: length mismatch", az, el)
			}
			for i := range pos.R {
				if neg.L[i] != pos.R[i] || neg.R[i] != pos.L[i] {
					t.Fatalf("az=%v el=%v tap %d: mirror mismatch", az, el, i)
				}
			}
		}
	}

	// ±180° を超える角度の折り返し
	for _, tc := range [][2]float64{{190, -170}, {270, -90}, {180, -180}} {
		a, b := set.Lookup(tc[0], 0), set.Lookup(tc[1], 0)
		for i := range a.L {
			if a.L[i] != b.L[i] || a.R[i] != b.R[i] {
				t.Fatalf("wrap %v vs %v tap %d differs", tc[0], tc[1], i)
			}
		}
	}
}

func TestKemarElevation(t *testing.T) {
	set := mustSet(t, KemarName, 1)

	els := []float64{-40, 0, 40, 90}
	hs := make([]HRIR, len(els))
	for i, el := range els {
		hs[i] = set.Lookup(0, el)
		if energy(hs[i].L) == 0 || energy(hs[i].R) == 0 {
			t.Fatalf("el=%v has zero energy", el)
		}
	}
	for i := 0; i < len(hs); i++ {
		for j := i + 1; j < len(hs); j++ {
			same := len(hs[i].L) == len(hs[j].L)
			if same {
				for k := range hs[i].L {
					if hs[i].L[k] != hs[j].L[k] || hs[i].R[k] != hs[j].R[k] {
						same = false
						break
					}
				}
			}
			if same {
				t.Errorf("elevations %v and %v returned identical HRIR", els[i], els[j])
			}
		}
	}

	// 最寄り仰角リングへの丸めと端のクランプ
	sameHRIR := func(a, b HRIR) bool {
		if len(a.L) != len(b.L) || len(a.R) != len(b.R) {
			return false
		}
		for i := range a.L {
			if a.L[i] != b.L[i] || a.R[i] != b.R[i] {
				return false
			}
		}
		return true
	}
	for _, tc := range [][2]float64{{2, 0}, {38, 40}, {-50, -40}, {100, 90}} {
		if !sameHRIR(set.Lookup(0, tc[0]), set.Lookup(0, tc[1])) {
			t.Errorf("elevation %v should snap to %v", tc[0], tc[1])
		}
	}
}

func TestKemarResample48k(t *testing.T) {
	// 生データの変換検証(補正前 44.1 kHz とリサンプリング後 48 kHz の一致)
	rawRings, rawSR, err := parseKemarZipRaw(assets.KemarCompactZip())
	if err != nil {
		t.Fatal(err)
	}
	if rawSR != 44100 {
		t.Fatalf("rawSR=%d, want 44100", rawSR)
	}
	raw44 := &kemarSet{sr: rawSR, rings: rawRings}
	wantLen48 := int(math.Ceil(128.0 * 48000 / 44100))
	for _, dir := range [][2]float64{{0, 0}, {90, 0}, {-45, 40}} {
		h44 := raw44.Lookup(dir[0], dir[1])
		h48 := HRIR{
			L: resampleHRIR(h44.L, rawSR, 48000),
			R: resampleHRIR(h44.R, rawSR, 48000),
		}
		if len(h44.L) != 128 || len(h44.R) != 128 {
			t.Fatalf("raw dir=%v: 44.1k len=(%d,%d), want 128", dir, len(h44.L), len(h44.R))
		}
		if len(h48.L) != wantLen48 || len(h48.R) != wantLen48 {
			t.Fatalf("raw dir=%v: 48k len=(%d,%d), want %d", dir, len(h48.L), len(h48.R), wantLen48)
		}
		t44 := float64(peakIndex(h44.R)) / 44100
		t48 := float64(peakIndex(h48.R)) / 48000
		near(t, "raw peak arrival time (s)", t48, t44, 1.5/44100)
		for _, f := range []float64{200, 1000, 4000, 8000, 12000} {
			near(t, "raw 48k vs 44.1k resp (R)", respDb(h48.R, f, 48000), respDb(h44.R, f, 44100), 1.0)
			near(t, "raw 48k vs 44.1k resp (L)", respDb(h48.L, f, 48000), respDb(h44.L, f, 44100), 1.0)
		}
	}

	// 補正後データの 44.1 kHz / 48 kHz の一致
	s44, err := loadKemar(44100)
	if err != nil {
		t.Fatal(err)
	}
	s48, err := loadKemar(48000)
	if err != nil {
		t.Fatal(err)
	}

	for _, dir := range [][2]float64{{0, 0}, {90, 0}, {-45, 40}} {
		h44 := s44.Lookup(dir[0], dir[1])
		h48 := s48.Lookup(dir[0], dir[1])
		if len(h44.L) != 128 || len(h44.R) != 128 {
			t.Fatalf("dir=%v: 44.1k len=(%d,%d), want 128", dir, len(h44.L), len(h44.R))
		}
		if len(h48.L) != wantLen48 || len(h48.R) != wantLen48 {
			t.Fatalf("dir=%v: 48k len=(%d,%d), want %d", dir, len(h48.L), len(h48.R), wantLen48)
		}

		// 到達時刻(秒)と位相ずれが一致する(実測の二重ピークでは離散サンプリングで最大点が入れ替わりうるため、
		// 相互相関ラグとエネルギー重心で比較する)
		if lag := xcorrLag(resampleHRIR(h44.R, 44100, 48000), h48.R); lag != 0 {
			t.Errorf("dir=%v: 48k vs resampled 44.1k xcorr lag=%d, want 0", dir, lag)
		}
		t44 := energyCentroid(h44.R) / 44100
		t48 := energyCentroid(h48.R) / 48000
		near(t, "energy centroid arrival time (s)", t48, t44, 0.5/44100)

		// 周波数応答(ゲイン)が保たれる
		for _, f := range []float64{0, 40, 90, 200, 1000, 4000, 8000, 12000} {
			near(t, "48k vs 44.1k resp (R)", respDb(h48.R, f, 48000), respDb(h44.R, f, 44100), 1.0)
			near(t, "48k vs 44.1k resp (L)", respDb(h48.L, f, 48000), respDb(h44.L, f, 44100), 1.0)
		}
	}

	// 直流ゲインが保たれる(アップサンプリング / ダウンサンプリング)
	imp := make([]float32, 64)
	imp[32] = 1
	for _, pair := range [][2]int{{44100, 48000}, {48000, 44100}} {
		out := resampleHRIR(imp, pair[0], pair[1])
		near(t, "resample DC gain", respDb(out, 0, pair[1]), 0, 0.05)
	}
}

func respComplex(h []float32, f float64, sr int) complex128 {
	var s complex128
	for n, v := range h {
		s += complex(float64(v), 0) * cmplx.Exp(complex(0, -2*math.Pi*f*float64(n)/float64(sr)))
	}
	return s
}

func energyCentroid(h []float32) float64 {
	var num, den float64
	for i, v := range h {
		e := float64(v) * float64(v)
		num += float64(i) * e
		den += e
	}
	if den == 0 {
		return 0
	}
	return num / den
}

func xcorrLag(a, b []float32) int {
	bestLag, bestVal := 0, math.Inf(-1)
	for lag := -16; lag <= 16; lag++ {
		var sum float64
		for i := range a {
			j := i + lag
			if j >= 0 && j < len(b) {
				sum += float64(a[i]) * float64(b[j])
			}
		}
		if sum > bestVal {
			bestVal, bestLag = sum, lag
		}
	}
	return bestLag
}

// TestKemarLowEndAndDiffuseEQ は全方向の低域ゲイン(サブとの LR4 クロスオーバー接続)、
// 正面の 1→2 kHz の山の緩和、HRIR 長制約、補正前後の到達時刻と ITD の保持を確認する。
func TestKemarLowEndAndDiffuseEQ(t *testing.T) {
	s48, err := loadKemar(48000)
	if err != nil {
		t.Fatal(err)
	}
	rawRings, rawSR, err := parseKemarZipRaw(assets.KemarCompactZip())
	if err != nil {
		t.Fatal(err)
	}
	raw48 := &kemarSet{sr: 48000, rings: make([]kemarRing, len(rawRings))}
	for i, r := range rawRings {
		hrirs := make([]HRIR, len(r.hrirs))
		for j, h := range r.hrirs {
			hrirs[j] = HRIR{
				L: resampleHRIR(h.L, rawSR, 48000),
				R: resampleHRIR(h.R, rawSR, 48000),
			}
		}
		raw48.rings[i] = kemarRing{elDeg: r.elDeg, azDeg: r.azDeg, hrirs: hrirs}
	}

	// 全方向で低域ゲイン・HRIR 長制約(airTaps と畳み込んで 512 以下)・NaN/Inf なしを確認
	const maxCombined = 512
	lowFreqs := []struct {
		f   float64
		tol float64
	}{{0, 2.0}, {40, 2.0}, {90, 2.0}, {120, 2.0}, {200, 2.5}}
	minDb := make([]float64, len(lowFreqs))
	maxDb := make([]float64, len(lowFreqs))
	for i := range lowFreqs {
		minDb[i], maxDb[i] = math.Inf(1), math.Inf(-1)
	}
	for _, ring := range s48.rings {
		for j, h := range ring.hrirs {
			az := ring.azDeg[j]
			for _, ear := range []struct {
				name string
				data []float32
			}{{"L", h.L}, {"R", h.R}} {
				if len(ear.data)+airTaps-1 > maxCombined {
					t.Fatalf("el=%d az=%d %s: len=%d exceeds air convolution limit", ring.elDeg, az, ear.name, len(ear.data))
				}
				for _, v := range ear.data {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
						t.Fatalf("el=%d az=%d %s: invalid sample %v", ring.elDeg, az, ear.name, v)
					}
				}
				for i, tc := range lowFreqs {
					g := respDb(ear.data, tc.f, 48000)
					minDb[i] = math.Min(minDb[i], g)
					maxDb[i] = math.Max(maxDb[i], g)
					if math.Abs(g) > tc.tol {
						t.Errorf("el=%d az=%d %s %.0f Hz: %.2f dB, want 0 ± %.1f dB", ring.elDeg, az, ear.name, tc.f, g, tc.tol)
					}
				}
			}
		}
	}
	for i, tc := range lowFreqs {
		t.Logf("all-dir %3.0f Hz: %+.2f .. %+.2f dB", tc.f, minDb[i], maxDb[i])
	}

	// 正面の 1→2 kHz / 1→2.5 kHz の山が緩和され、8 kHz の耳介ノッチが保たれる
	front := s48.Lookup(0, 0)
	rawFront := raw48.Lookup(0, 0)
	for _, f := range []float64{40, 90, 120, 200, 300, 500, 1000, 2000, 2500, 8000} {
		t.Logf("front %5.0f Hz: %+5.1f dB (raw %+5.1f dB)", f, respDb(front.R, f, 48000), respDb(rawFront.R, f, 48000))
	}
	jump2k := respDb(front.R, 2000, 48000) - respDb(front.R, 1000, 48000)
	jump25k := respDb(front.R, 2500, 48000) - respDb(front.R, 1000, 48000)
	rawJump2k := respDb(rawFront.R, 2000, 48000) - respDb(rawFront.R, 1000, 48000)
	if jump2k >= rawJump2k-5 || math.Abs(jump2k) > 4.0 {
		t.Errorf("front 1k->2k jump=%.2f dB (raw=%.2f dB), want mitigated within ±4 dB", jump2k, rawJump2k)
	}
	if math.Abs(jump25k) > 3.5 {
		t.Errorf("front 1k->2.5k jump=%.2f dB, want within ±3.5 dB", jump25k)
	}
	if notch := respDb(front.R, 8000, 48000) - respDb(front.R, 1000, 48000); notch > -10 {
		t.Errorf("front 8 kHz pinna notch lost: %.2f dB rel 1 kHz", notch)
	}

	// LR4(90 Hz) クロスオーバーでサブ(同じ到達時刻の単位インパルス)と足して平坦になる
	lr4 := func(f, fc float64, hp bool) complex128 {
		s := complex(0, f/fc)
		num := complex(1, 0)
		if hp {
			num = s * s
		}
		b2 := num / (s*s + complex(math.Sqrt2, 0)*s + 1)
		return b2 * b2
	}
	dFront := float64(peakIndex(front.R))
	for _, f := range []float64{40, 60, 80, 90, 100, 120, 150} {
		h := respComplex(front.R, f, 48000)
		sub := cmplx.Exp(complex(0, -2*math.Pi*f*dFront/48000))
		sumDb := 20 * math.Log10(cmplx.Abs(lr4(f, 90, true)*h+lr4(f, 90, false)*sub))
		near(t, "LR4 90Hz front+sub (dB)", sumDb, 0, 1.0)
	}

	// 補正前後で到達時刻(相互相関ラグ)と ITD が保たれる
	for _, az := range []float64{0, 30, 45, 60, 90, 135, 180} {
		c := s48.Lookup(az, 0)
		r := raw48.Lookup(az, 0)
		if lag := xcorrLag(r.R, c.R); lag < -1 || lag > 1 {
			t.Errorf("az=%v R: xcorr lag vs raw=%d, want -1..1", az, lag)
		}
		if lag := xcorrLag(r.L, c.L); lag < -1 || lag > 1 {
			t.Errorf("az=%v L: xcorr lag vs raw=%d, want -1..1", az, lag)
		}
		if az > 0 && az < 180 && peakIndex(c.R) >= peakIndex(c.L) {
			t.Errorf("az=%v: right ear should lead (R=%d L=%d)", az, peakIndex(c.R), peakIndex(c.L))
		}
	}
	side := s48.Lookup(90, 0)
	if itd := float64(peakIndex(side.L)-peakIndex(side.R)) / 48000; itd < 0.0004 || itd > 0.0009 {
		t.Errorf("az=90 ITD=%v s, want 0.0004..0.0009", itd)
	}
}

func TestKemarCorruptZip(t *testing.T) {
	if _, err := parseKemarZip(nil, 48000); err == nil {
		t.Error("empty data accepted")
	}
	if _, err := parseKemarZip([]byte("not a zip archive"), 48000); err == nil {
		t.Error("corrupt zip accepted")
	}

	makeZip := func(files map[string][]byte) []byte {
		t.Helper()
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, content := range files {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(content); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	// 有効なZIPだが HRIR WAV が含まれていない
	if _, err := parseKemarZip(makeZip(map[string][]byte{"README.txt": []byte("empty")}), 48000); err == nil {
		t.Error("zip without KEMAR WAV files accepted")
	}

	// ファイル名は一致するが中身が壊れた WAV
	if _, err := parseKemarZip(makeZip(map[string][]byte{"elev0/H0e000a.wav": []byte("RIFFbad")}), 48000); err == nil {
		t.Error("zip with corrupt WAV accepted")
	}
}
