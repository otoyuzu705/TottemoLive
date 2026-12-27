package spatial

import (
	"archive/zip"
	"bytes"
	"math"
	"testing"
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
	s44, err := loadKemar(44100)
	if err != nil {
		t.Fatal(err)
	}
	s48, err := loadKemar(48000)
	if err != nil {
		t.Fatal(err)
	}

	wantLen48 := int(math.Ceil(128.0 * 48000 / 44100))
	for _, dir := range [][2]float64{{0, 0}, {90, 0}, {-45, 40}} {
		h44 := s44.Lookup(dir[0], dir[1])
		h48 := s48.Lookup(dir[0], dir[1])
		if len(h44.L) != 128 || len(h44.R) != 128 {
			t.Fatalf("dir=%v: 44.1k len=(%d,%d), want 128", dir, len(h44.L), len(h44.R))
		}
		if len(h48.L) != wantLen48 || len(h48.R) != wantLen48 {
			t.Fatalf("dir=%v: 48k len=(%d,%d), want %d", dir, len(h48.L), len(h48.R), wantLen48)
		}

		// 到達時刻(秒)が一致する
		t44 := float64(peakIndex(h44.R)) / 44100
		t48 := float64(peakIndex(h48.R)) / 48000
		near(t, "peak arrival time (s)", t48, t44, 1.5/44100)

		// 周波数応答(ゲイン)が保たれる
		for _, f := range []float64{200, 1000, 4000, 8000, 12000} {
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
