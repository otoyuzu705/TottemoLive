package spatial

import (
	"context"
	"math"
	"testing"
)

func TestSpeakerLocalAngles(t *testing.T) {
	// 真正面(+y方向): (0, 0)
	h, v := SpeakerLocalAngles(0, 0, 8, SpeakerAim{YawDeg: 0, TiltDeg: 0}, 0, 20, 8)
	if math.Abs(h) > 1e-6 || math.Abs(v) > 1e-6 {
		t.Errorf("on-axis: h=%v v=%v", h, v)
	}
	// 客席が下(z=1.2)にあるとき、スピーカーが水平なら負の垂直角、下向き(-20°)に傾けると 0 に近づく
	_, vFlat := SpeakerLocalAngles(0, 0, 8, SpeakerAim{YawDeg: 0, TiltDeg: 0}, 0, 20, 1.2)
	_, vTilt := SpeakerLocalAngles(0, 0, 8, SpeakerAim{YawDeg: 0, TiltDeg: -20}, 0, 20, 1.2)
	if vFlat >= -10 {
		t.Errorf("expected negative vertical angle, got %v", vFlat)
	}
	if math.Abs(vTilt) >= math.Abs(vFlat) {
		t.Errorf("tilting down should align vertical angle closer to 0: tilt=%v flat=%v", vTilt, vFlat)
	}
	// 内向きトーイン(左スピーカー x=-12 を右=+x側へ向けるのは負の aimYawDeg)
	hStraight, _ := SpeakerLocalAngles(-12, 0, 8, SpeakerAim{YawDeg: 0}, 0, 20, 8)
	hToeIn, _ := SpeakerLocalAngles(-12, 0, 8, SpeakerAim{YawDeg: -30}, 0, 20, 8)
	if math.Abs(hToeIn) >= math.Abs(hStraight) {
		t.Errorf("toe-in should reduce horizontal off-axis angle: straight=%v toeIn=%v", hStraight, hToeIn)
	}
}

func TestDirectivityOmniAndHorn(t *testing.T) {
	omni := DirectivityParams{Mode: DirectivityOmni, HorizDeg: 90, VertDeg: 60}
	if g := DirectivityGain(8000, 90, 45, omni); g != 1.0 {
		t.Errorf("omni gain=%v, want 1", g)
	}
	if CombineFIRs(0, 0, AirComp{}, 45, 30, omni, 48000) != nil {
		t.Error("CombineFIRs should return nil when both air and directivity are off")
	}

	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}
	// 正面は全帯域で 0 dB
	for _, f := range []float64{100, 1000, 8000} {
		if g := DirectivityGain(f, 0, 0, horn); math.Abs(g-1.0) > 1e-6 {
			t.Errorf("horn on-axis %.0f Hz: gain=%v", f, g)
		}
	}
	// 軸外し(水平45°): 高域は -6 dB 付近まで減衰し、低域(100 Hz)はほぼ無指向
	gLow := 20 * math.Log10(DirectivityGain(100, 45, 0, horn))
	gHigh := 20 * math.Log10(DirectivityGain(8000, 45, 0, horn))
	if gLow < -2.5 {
		t.Errorf("horn 100 Hz off-axis 45 deg too attenuated: %.2f dB", gLow)
	}
	if math.Abs(gHigh+6.0) > 0.8 {
		t.Errorf("horn 8 kHz off-axis 45 deg: %.2f dB, want ~-6 dB", gHigh)
	}
	// 背面はフロア(-24 dB)で止まる
	if gBack := 20 * math.Log10(DirectivityGain(8000, 180, 0, horn)); gBack < directivityFloorDb-0.05 {
		t.Errorf("horn rear gain %.2f dB below floor", gBack)
	}
}

func TestLineArrayVerticalBeaming(t *testing.T) {
	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}
	arrTight := DirectivityParams{Mode: DirectivityLineArray, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 0}
	arrWide := DirectivityParams{Mode: DirectivityLineArray, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 20}

	// 垂直 20° オフアクシス高域(4 kHz): ラインアレイは単一ホーンより強く絞る
	gHorn := 20 * math.Log10(DirectivityGain(4000, 0, 20, horn))
	gArr := 20 * math.Log10(DirectivityGain(4000, 0, 20, arrTight))
	if gArr >= gHorn-3 {
		t.Errorf("line array should beam narrower vertically than horn at 4 kHz: array=%.1f horn=%.1f", gArr, gHorn)
	}
	// スプレイ角を広げると垂直 12° の減衰が緩む
	gTight12 := 20 * math.Log10(DirectivityGain(4000, 0, 12, arrTight))
	gWide12 := 20 * math.Log10(DirectivityGain(4000, 0, 12, arrWide))
	if gWide12 <= gTight12 {
		t.Errorf("wider splay should widen vertical beam at 12 deg: wide=%.1f tight=%.1f", gWide12, gTight12)
	}
	// 低域(80 Hz)は波長がアレイ長より長いので、あまり絞られない
	gLow := 20 * math.Log10(DirectivityGain(80, 0, 20, arrTight))
	if gLow < -3 {
		t.Errorf("line array should stay broad at 80 Hz: %.1f dB", gLow)
	}
}

func TestDirectWithDirectivity(t *testing.T) {
	set, _ := LoadSet(KemarName, 48000, SetOptions{})
	in := make([]float32, 8192)
	for i := range in {
		in[i] = float32(math.Sin(2 * math.Pi * 6000 * float64(i) / 48000))
	}
	dir := DirectivityParams{Mode: DirectivityLineArray, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4}
	onAxis, err := Direct(context.Background(), in, 48000, 20, 0, 0, set, DirectParams{Rolloff: 1, Directivity: dir, HorizAngleDeg: 0, VertAngleDeg: 0})
	if err != nil {
		t.Fatal(err)
	}
	offAxis, err := Direct(context.Background(), in, 48000, 20, 0, 0, set, DirectParams{Rolloff: 1, Directivity: dir, HorizAngleDeg: 0, VertAngleDeg: 30})
	if err != nil {
		t.Fatal(err)
	}
	if energy(offAxis[0]) >= energy(onAxis[0])*0.3 {
		t.Errorf("off-axis 6 kHz energy should drop significantly: off=%v on=%v", energy(offAxis[0]), energy(onAxis[0]))
	}
}
