package render

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"testing"

	"tottemolive/internal/venue"
)

// 先行プレビューの窓は、曲全体の同じ範囲と(ラウドネスの推定の誤差を除いて)同じ音になる。
func TestPreviewWindowMatchesFull(t *testing.T) {
	t.Parallel()
	// 空気吸収の補正が有効でも、窓は同じ会場IR(補正入り)を通る
	for _, comp := range []float64{0, 0.5} {
		t.Run(fmt.Sprintf("airCompensation=%v", comp), func(t *testing.T) { checkWindowMatchesFull(t, comp) })
	}
}

func checkWindowMatchesFull(t *testing.T, airComp float64) {
	dir := t.TempDir()
	p := testProject(makeSource(t, dir))
	p.Spatial.AirCompensation = airComp
	full, err := newTestEngine(t).Preview(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := newTestEngine(t)
	for _, start := range []float64{0, 1.5, 3.2, 5, 100} { // 100 は曲の外(終わり近くに寄せられる)
		w, err := e.previewWindow(context.Background(), p, start, 2)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(w.TotalSec-float64(len(full.Audio[0]))/48000) > 1e-9 {
			t.Errorf("start %v: total %.3f s, want %.3f s", start, w.TotalSec, float64(len(full.Audio[0]))/48000)
		}
		off := int(math.Round(w.StartSec * 48000))
		if len(w.Audio[0]) != 2*48000 || off+len(w.Audio[0]) > len(full.Audio[0]) {
			t.Fatalf("start %v: window %d samples at %d (full %d)", start, len(w.Audio[0]), off, len(full.Audio[0]))
		}
		// 窓と全体の同じ範囲を、最小二乗のゲインで合わせて、残差とゲインの差を見る
		var xy, xx, yy float64
		for c := 0; c < 2; c++ {
			for i, v := range w.Audio[c] {
				f := float64(full.Audio[c][off+i])
				xy += float64(v) * f
				xx += float64(v) * float64(v)
				yy += f * f
			}
		}
		if xx == 0 || yy == 0 {
			t.Fatalf("start %v: silent window", start)
		}
		gain := xy / xx // 窓に掛けると全体に合うゲイン
		resid := 1 - xy*xy/(xx*yy)
		gainDb := 20 * math.Log10(math.Abs(gain))
		t.Logf("start %.1f s (window at %.2f s): gain error %.2f dB, residual %.1e", start, w.StartSec, gainDb, resid)
		if resid > 1e-9 { // 形が一致する
			t.Errorf("start %v: window differs from full (residual %.1e)", start, resid)
		}
		if math.Abs(gainDb) > 2 {
			t.Errorf("start %v: loudness estimate off by %.2f dB", start, gainDb)
		}
	}
	// 窓が曲全体なら、推定せず正確に一致する
	w, err := e.PreviewWindow(context.Background(), p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Audio[0]) != len(full.Audio[0]) {
		t.Fatalf("whole-song window: %d vs %d samples", len(w.Audio[0]), len(full.Audio[0]))
	}
	for c := range w.Audio {
		for i := range w.Audio[c] {
			if d := math.Abs(float64(w.Audio[c][i] - full.Audio[c][i])); d > 1e-4 {
				t.Fatalf("whole-song window differs at ch%d sample %d by %v", c, i, d)
			}
		}
	}
}

// 窓の処理は、続く曲全体の処理のPA段を再利用できる(デコード・PAをやり直さない)。
func TestPreviewWindowSharesPAStage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := testProject(makeSource(t, dir))
	e := newTestEngine(t)
	if _, err := e.PreviewWindow(context.Background(), p, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Preview(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
	st := e.Stats()
	if st["pa"].Computed != 1 || st["pa"].Hits < 1 {
		t.Errorf("pa stage: %+v", st["pa"])
	}
	if got := e.decodes.Load(); got != 2 { // レベル合わせの測定 + PA段
		t.Errorf("decoded %d times, want 2", got)
	}
}

// 長い曲(音量が時間とともに変わる)でも、窓のラウドネスの推定が曲の位置に依らず 1.5 dB 以内に収まる
// (既定値で最大 1.15 dB。直接音の多い既定値にする前は 0.93 dB)。
func TestPreviewWindowLoudnessOnLongSong(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := testProject(makeSource(t, dir)) // ffmpegの有無の確認
	long := filepath.Join(dir, "long.wav")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=220:duration=40:sample_rate=44100",
		"-f", "lavfi", "-i", "sine=frequency=1800:duration=40:sample_rate=44100",
		"-filter_complex", "[0]volume=0.5[a];[1]volume='0.05+0.4*abs(sin(t/6))':eval=frame[b];[a][b]amix=inputs=2:normalize=0", long).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	p.Sources[0].Path = long
	full, err := newTestEngine(t).Preview(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := newTestEngine(t)
	for _, start := range []float64{0, 8, 18, 30} {
		w, err := e.previewWindow(context.Background(), p, start, 6)
		if err != nil {
			t.Fatal(err)
		}
		off := int(math.Round(w.StartSec * 48000))
		var xy, xx float64
		for c := 0; c < 2; c++ {
			for i, v := range w.Audio[c] {
				xy += float64(v) * float64(full.Audio[c][off+i])
				xx += float64(v) * float64(v)
			}
		}
		gainDb := 20 * math.Log10(math.Abs(xy/xx))
		t.Logf("start %.0f s: loudness estimate error %.2f dB", start, gainDb)
		if math.Abs(gainDb) > 1.5 {
			t.Errorf("start %v: loudness estimate off by %.2f dB", start, gainDb)
		}
	}
}

// 曲の途中(s0 > lookback、a > 0)から始まる窓でも、残響IR長ぶんの遡りで曲全体と一致することを確かめる。
func TestPreviewWindowLookbackReverbTail(t *testing.T) {
	dir := t.TempDir()
	p := testProject(makeSource(t, dir)) // ffmpeg の有無確認
	src := filepath.Join(dir, "six_sec.wav")
	// 1〜2 秒の強い過渡音が 2.5 秒開始の窓に長い残響尾を落とすようにする
	out, err := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=6:sample_rate=48000",
		"-filter_complex", "[0]volume='if(between(t,1.5,2.2),0.9,0.05)':eval=frame", src).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	p.Sources[0].Path = src
	// livehouse(RT60 0.5 s)で、s0=2.5 s ならフル lookback(~0.6 s)でも a>0、IR/8(~0.075 s)だと残響尾が欠ける
	p, err = venue.Apply(p, "livehouse")
	if err != nil {
		t.Fatal(err)
	}
	full, err := newTestEngine(t).Preview(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	e := newTestEngine(t)
	w, err := e.previewWindow(context.Background(), p, 2.5, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	off := int(math.Round(w.StartSec * sampleRate))
	var xy, xx, yy float64
	for c := 0; c < 2; c++ {
		for i, v := range w.Audio[c] {
			f := float64(full.Audio[c][off+i])
			xy += float64(v) * f
			xx += float64(v) * float64(v)
			yy += f * f
		}
	}
	resid := 1 - xy*xy/(xx*yy)
	t.Logf("lookback window at %.2f s: residual %.1e", w.StartSec, resid)
	if resid > 1e-9 {
		t.Errorf("lookback window differs from full (residual %.1e > 1e-9)", resid)
	}
}
