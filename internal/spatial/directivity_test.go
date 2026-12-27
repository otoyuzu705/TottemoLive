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
	// 群遅延補正: インパルスのピークが指向性ON/OFFで大きくずれないこと
	imp := make([]float32, 64)
	imp[0] = 1
	synSet, _ := LoadSet(SyntheticName, 48000, SetOptions{HeadShadow: 1})
	base, err := Direct(context.Background(), imp, 48000, 34.3, 0, 0, synSet, DirectParams{Rolloff: 1})
	if err != nil {
		t.Fatal(err)
	}
	withDir, err := Direct(context.Background(), imp, 48000, 34.3, 0, 0, synSet, DirectParams{Rolloff: 1, Directivity: dir, HorizAngleDeg: 0, VertAngleDeg: 0})
	if err != nil {
		t.Fatal(err)
	}
	if d := peakIndex(withDir[0]) - peakIndex(base[0]); d < -2 || d > 2 {
		t.Errorf("directivity shifted arrival by %d samples (want within ±2)", d)
	}
}

// -6 dB の垂直半角(度)を2分法で求める(0〜90°の範囲で単調減衰を前提)。
func verticalHalfWidthDb(f float64, p DirectivityParams, db float64) float64 {
	target := math.Pow(10, db/20)
	if DirectivityGain(f, 0, 90, p) > target {
		return 90
	}
	lo, hi := 0.0, 90.0
	for i := 0; i < 40; i++ {
		mid := 0.5 * (lo + hi)
		if DirectivityGain(f, 0, mid, p) > target {
			lo = mid
		} else {
			hi = mid
		}
	}
	return 0.5 * (lo + hi)
}

func TestLineArraySmoothFanAndParameters(t *testing.T) {
	def := DirectivityParams{Mode: DirectivityLineArray, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4}
	db := func(f, h, v float64, p DirectivityParams) float64 {
		return 20 * math.Log10(DirectivityGain(f, h, v, p))
	}

	// 垂直角テーブルの診断と単調減衰(グレーティングローブ・深いノッチなし)
	for _, f := range []float64{1000, 2000, 4000, 8000, 16000} {
		prev := 1.0
		for v := 0.0; v <= 90.0; v += 0.5 {
			g := DirectivityGain(f, 0, v, def)
			if g > prev+1e-12 {
				t.Errorf("non-monotonic vertical pattern at %.0f Hz: v=%.1f g=%.6f > prev=%.6f", f, v, g, prev)
				break
			}
			prev = g
		}
		// 対称性
		if gPos, gNeg := DirectivityGain(f, 0, 7, def), DirectivityGain(f, 0, -7, def); math.Abs(gPos-gNeg) > 1e-12 {
			t.Errorf("asymmetric at %.0f Hz: +7=%.6f -7=%.6f", f, gPos, gNeg)
		}
	}

	// 周波数単調性(固定角で高域ほど狭く/同程度になる)
	for _, v := range []float64{5, 7, 12, 20} {
		prev := 1.0
		for _, f := range []float64{80, 200, 500, 1000, 2000, 4000, 8000, 16000} {
			g := DirectivityGain(f, 0, v, def)
			if g > prev+1e-12 {
				t.Errorf("non-monotonic in frequency at v=%.0f: f=%.0f g=%.6f > prev=%.6f", v, f, g, prev)
			}
			prev = g
		}
	}

	// 既定の席(アリーナ: 右PA=(12,0,8), 下向き10°, 席=(0,19,1.2))で過剰に落ちないこと
	hDef, vDef := SpeakerLocalAngles(12, 0, 8, SpeakerAim{YawDeg: 0, TiltDeg: -10}, 0, 19, 1.2)
	for _, f := range []float64{1000, 2000, 4000} {
		got := db(f, hDef, vDef, def)
		t.Logf("default seat (h=%.1f°, v=%.1f°) %.0f Hz: %.2f dB", hDef, vDef, f, got)
		if got < -12.0 {
			t.Errorf("default seat %.0f Hz gain %.2f dB too attenuated (want >= -12 dB)", f, got)
		}
	}
	// 前後移動(y=20, 40, 60 m)で 4 kHz が極端に -24 -> -1.7 -> -24 と振れないこと
	for _, y := range []float64{20, 40, 60} {
		h, v := SpeakerLocalAngles(12, 0, 8, SpeakerAim{YawDeg: 0, TiltDeg: -10}, 0, y, 1.2)
		got := db(4000, h, v, def)
		t.Logf("arena y=%.0f m (h=%.1f°, v=%.1f°) 4 kHz: %.2f dB", y, h, v, got)
		if got < -12.0 {
			t.Errorf("arena y=%.0f m 4 kHz gain %.2f dB too attenuated", y, got)
		}
	}

	// スプレイ角を広げると -6 dB 幅が単調に広がる
	splays := []float64{0, 4, 10, 20, 30}
	prevW := 0.0
	for _, s := range splays {
		p := def
		p.ArraySplayDeg = s
		w := 2 * verticalHalfWidthDb(4000, p, -6)
		t.Logf("splay=%.0f°: 4 kHz -6 dB full width = %.2f°", s, w)
		if w <= prevW {
			t.Errorf("splay %.0f° width %.2f° did not widen over %.2f°", s, w, prevW)
		}
		prevW = w
	}
	// スプレイ 30° なら 4 kHz・2° は 4° のとき以上(ほぼ 0 dB)
	wide := def
	wide.ArraySplayDeg = 30
	if gWide, gDef := db(4000, 0, 2, wide), db(4000, 0, 2, def); gWide < gDef || gWide < -0.5 {
		t.Errorf("splay 30° 4 kHz 2°: %.2f dB (splay 4°: %.2f dB)", gWide, gDef)
	}

	// 素子数 n が意味を持つ: n=1 は単一ホーンと一致し、n を増やすと軸外しが単調に絞れる
	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: def.HorizDeg, VertDeg: def.VertDeg}
	p1 := def
	p1.ArrayElements = 1
	if math.Abs(DirectivityGain(4000, 0, 10, p1)-DirectivityGain(4000, 0, 10, horn)) > 1e-12 {
		t.Error("ArrayElements=1 should match single horn")
	}
	prevElemG := 1.1
	for _, n := range []int{1, 2, 4, 8, 16} {
		p := def
		p.ArrayElements = n
		g := db(4000, 0, 10, p)
		t.Logf("elements=%d (L=2.4 m, splay=4°) 4 kHz 10°: %.2f dB", n, g)
		if g >= prevElemG {
			t.Errorf("increasing elements to %d should narrow beam at 10°: %.2f >= %.2f", n, g, prevElemG)
		}
		prevElemG = g
	}

	// 全長 L が意味を持つ: L<=0 は単一ホーンと一致し、L を増やすと軸外しが単調に絞れる
	p0 := def
	p0.ArrayLengthM = 0
	if math.Abs(DirectivityGain(1000, 0, 10, p0)-DirectivityGain(1000, 0, 10, horn)) > 1e-12 {
		t.Error("ArrayLengthM=0 should match single horn")
	}
	prevLenG := 1.1
	for _, l := range []float64{0.6, 1.2, 2.4, 4.8} {
		p := def
		p.ArrayLengthM = l
		g := db(1000, 0, 10, p)
		t.Logf("length=%.1f m (n=8, splay=4°) 1 kHz 10°: %.2f dB", l, g)
		if g >= prevLenG {
			t.Errorf("increasing length to %.1f should narrow beam at 10°: %.2f >= %.2f", l, g, prevLenG)
		}
		prevLenG = g
	}
}

func TestDirectivityFIRMatchesTarget(t *testing.T) {
	const sr = 48000
	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}
	arr := DirectivityParams{Mode: DirectivityLineArray, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4}
	omni := DirectivityParams{Mode: DirectivityOmni, HorizDeg: 90, VertDeg: 60}

	// omni はビット一致(nil または AirFIRComp と同一)
	if DirectivityFIR(45, 0, omni, sr) != nil {
		t.Error("DirectivityFIR for omni should be nil")
	}
	airWant := AirFIRComp(40, 1, AirComp{RefDistM: 30, Amount: 0.5, MaxBoostDb: 9}, sr)
	airGot := CombineFIRs(40, 1, AirComp{RefDistM: 30, Amount: 0.5, MaxBoostDb: 9}, 45, 30, omni, sr)
	if i, ok := equalSlices(airGot, airWant); !ok {
		t.Fatalf("CombineFIRs with omni differs from AirFIRComp at tap %d", i)
	}

	// すべての HRIR セットとの畳み込み長が 512 以下に収まること
	for _, name := range SetNames() {
		set, err := LoadSet(name, sr, SetOptions{HeadShadow: 1})
		if err != nil {
			t.Fatal(err)
		}
		h := set.Lookup(30, 0)
		if total := len(h.L) + dirTaps - 1; total > 512 {
			t.Errorf("HRIR set %s + dirTaps exceeds 512: %d", name, total)
		}
	}

	// レビュー指摘の条件を含む実応答 vs 目標の比較
	cases := []struct {
		name string
		p    DirectivityParams
		h, v float64
		dist float64
		air  float64
		fs   []float64
		tol  float64
	}{
		{"horn (45,0)", horn, 45, 0, 0, 0, []float64{500, 1000, 2000, 4000, 8000}, 0.5},
		{"horn (60,30)", horn, 60, 30, 0, 0, []float64{500, 1000, 2000, 4000, 8000}, 0.8},
		{"line-array (0,20)", arr, 0, 20, 0, 0, []float64{400, 1000, 2000, 4000, 8000}, 2.0},
		{"line-array (0,0)", arr, 0, 0, 0, 0, []float64{100, 1000, 4000, 8000}, 0.1},
		{"combined horn+air", horn, 45, 0, 40, 1, []float64{500, 2000, 4000, 8000}, 0.8},
	}
	for _, c := range cases {
		fir := CombineFIRs(c.dist, c.air, AirComp{}, c.h, c.v, c.p, sr)
		if len(fir) != dirTaps {
			t.Fatalf("%s: len=%d, want %d", c.name, len(fir), dirTaps)
		}
		// 線形位相(対称)
		for i := 0; i < len(fir)/2; i++ {
			if math.Abs(float64(fir[i]-fir[len(fir)-1-i])) > 1e-6 {
				t.Fatalf("%s: not symmetric at %d", c.name, i)
			}
		}
		for _, f := range c.fs {
			want := -DirectivityAttnDb(f, c.h, c.v, c.p)
			if c.dist > 0 && c.air > 0 {
				want -= math.Min(c.air*AirAbsorptionDbPerM(f)*c.dist, airMaxAttnDb)
			}
			got := firResponseDb(fir, f, sr)
			t.Logf("%s %.0f Hz: got=%.2f dB want=%.2f dB (diff=%.2f)", c.name, f, got, want, got-want)
			if math.Abs(got-want) > c.tol {
				t.Errorf("%s %.0f Hz: got %.2f dB, want %.2f dB (tol %.2f)", c.name, f, got, want, c.tol)
			}
		}
	}
}

func TestDirectivityContinuityAtPoles(t *testing.T) {
	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}
	arr := DirectivityParams{Mode: DirectivityLineArray, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4}
	aim := SpeakerAim{YawDeg: 0, TiltDeg: -10}

	// レビュー指摘3の条件: horn を高さ8 m・下向き10°、耳の高さ1.2 mで y=-1.15 → -1.25 m へ移動
	h1, v1 := SpeakerLocalAngles(0, 0, 8, aim, 0, -1.15, 1.2)
	h2, v2 := SpeakerLocalAngles(0, 0, 8, aim, 0, -1.25, 1.2)
	for _, p := range []DirectivityParams{horn, arr} {
		for _, f := range []float64{500, 2000, 8000} {
			g1 := 20 * math.Log10(DirectivityGain(f, h1, v1, p))
			g2 := 20 * math.Log10(DirectivityGain(f, h2, v2, p))
			t.Logf("%s nadir %.0f Hz: (h=%.1f,v=%.2f)=%.2f dB -> (h=%.1f,v=%.2f)=%.2f dB (diff=%.2f)",
				p.Mode, f, h1, v1, g1, h2, v2, g2, g2-g1)
			if math.Abs(g2-g1) > 0.5 {
				t.Errorf("%s nadir discontinuity at %.0f Hz: %.2f -> %.2f dB", p.Mode, f, g1, g2)
			}
		}
		// 真上・真下(±90°)では水平角に完全に依存しない
		for _, v := range []float64{-90, 90} {
			a := DirectivityGain(2000, 0, v, p)
			b := DirectivityGain(2000, 180, v, p)
			if a != b {
				t.Errorf("%s pole v=%.0f depends on horizontal angle: 0°=%v vs 180°=%v", p.Mode, v, a, b)
			}
		}
	}
}
