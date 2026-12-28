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

func TestDetailedArrayGeometry(t *testing.T) {
	// splay = 0: 直線配置、上下対称、区間中央
	pStraight := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 0,
	}
	elems0 := buildDetailedElems(10, 0.55, 0, 0, pStraight)
	if len(elems0) != 8 {
		t.Fatalf("got %d elems, want 8", len(elems0))
	}
	for i, e := range elems0 {
		wantU := (float64(i)+0.5)/8.0 - 0.5
		if math.Abs(e.pu-wantU*2.4) > 1e-12 || e.pf != 0 || e.alphaRad != 0 {
			t.Errorf("straight elem[%d]: pf=%g pu=%g alpha=%g, want pf=0 pu=%g alpha=0", i, e.pf, e.pu, e.alphaRad, wantU*2.4)
		}
	}

	// splay > 0: 上下対称の円弧、中央が原点、上下端ほど後退(pf < 0)、splay=0 との連続性
	pCurved := pStraight
	pCurved.ArraySplayDeg = 20
	elemsC := buildDetailedElems(10, 0.55, 0, 0, pCurved)
	r := 2.4 / (20 * math.Pi / 180)
	for i := 0; i < 4; i++ {
		lo, hi := elemsC[i], elemsC[7-i]
		if math.Abs(lo.pf-hi.pf) > 1e-12 || math.Abs(lo.pu+hi.pu) > 1e-12 || math.Abs(lo.alphaRad+hi.alphaRad) > 1e-12 {
			t.Errorf("curved arc asymmetric at pair (%d,%d): lo=(%g,%g,%g) hi=(%g,%g,%g)",
				i, 7-i, lo.pf, lo.pu, lo.alphaRad, hi.pf, hi.pu, hi.alphaRad)
		}
		// 円弧中心 (-r, 0) からの半径が R に一致
		radErr := math.Abs(math.Hypot(lo.pf+r, lo.pu) - r)
		if radErr > 1e-12 {
			t.Errorf("elem[%d] off circle by %g m", i, radErr)
		}
	}
	// 上下端ほど後退(pf が負で絶対値が大きくなる)
	if !(elemsC[0].pf < elemsC[1].pf && elemsC[1].pf < elemsC[2].pf && elemsC[2].pf < elemsC[3].pf && elemsC[3].pf < 0) {
		t.Errorf("outer elements should recede backward: pf=[%.5f, %.5f, %.5f, %.5f]",
			elemsC[0].pf, elemsC[1].pf, elemsC[2].pf, elemsC[3].pf)
	}
	// 奇数素子の中央素子は原点(0, 0)、角度0
	pOdd := pCurved
	pOdd.ArrayElements = 7
	elemsO := buildDetailedElems(10, 0.55, 0, 0, pOdd)
	if math.Abs(elemsO[3].pf) > 1e-15 || math.Abs(elemsO[3].pu) > 1e-15 || math.Abs(elemsO[3].alphaRad) > 1e-15 {
		t.Errorf("odd center elem not at origin: pf=%g pu=%g alpha=%g", elemsO[3].pf, elemsO[3].pu, elemsO[3].alphaRad)
	}
	// 極小スプレイの連続性
	pTiny := pStraight
	pTiny.ArraySplayDeg = 1e-5
	elemsT := buildDetailedElems(10, 0.55, 0, 0, pTiny)
	for i := range elemsT {
		if math.Abs(elemsT[i].pf-elems0[i].pf) > 1e-6 || math.Abs(elemsT[i].pu-elems0[i].pu) > 1e-6 {
			t.Errorf("tiny splay discontinuous at %d: (%g,%g) vs (%g,%g)", i, elemsT[i].pf, elemsT[i].pu, elems0[i].pf, elems0[i].pu)
		}
	}
}

func TestDetailedArrayOneElementMatchesHorn(t *testing.T) {
	const sr = 48000
	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}
	for _, tc := range []struct {
		name string
		p    DirectivityParams
	}{
		{"N=1", DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 1, ArrayLengthM: 2.4, ArraySplayDeg: 10}},
		{"L=0", DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 0, ArraySplayDeg: 10}},
	} {
		for _, f := range []float64{80, 500, 2000, 8000} {
			got := DirectivityGain(f, 35, 18, tc.p)
			want := DirectivityGain(f, 35, 18, horn)
			if got != want {
				t.Errorf("%s gain %.0f Hz: got %v, want %v", tc.name, f, got, want)
			}
			if DirectivityAttnDb(f, 35, 18, tc.p) != DirectivityAttnDb(f, 35, 18, horn) {
				t.Errorf("%s attn %.0f Hz mismatch", tc.name, f)
			}
		}
		fGot := CombineFIRs(12, 1, AirComp{RefDistM: 15, Amount: 0.5, MaxBoostDb: 9}, 35, 18, tc.p, sr)
		fWant := CombineFIRs(12, 1, AirComp{RefDistM: 15, Amount: 0.5, MaxBoostDb: 9}, 35, 18, horn, sr)
		if idx, ok := equalSlices(fGot, fWant); !ok {
			t.Errorf("%s CombineFIRs differs from horn at tap %d", tc.name, idx)
		}
		dfGot := DirectivityFIR(35, 18, tc.p, sr)
		dfWant := DirectivityFIR(35, 18, horn, sr)
		if idx, ok := equalSlices(dfGot, dfWant); !ok {
			t.Errorf("%s DirectivityFIR differs from horn at tap %d", tc.name, idx)
		}
	}
	// DirectStream でもビット一致
	set, _ := LoadSet(BrownDudaName, sr, SetOptions{HeadShadow: 1})
	in := make([]float32, 2048)
	for i := range in {
		in[i] = float32(math.Sin(2 * math.Pi * 1500 * float64(i) / sr))
	}
	p1 := DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 1, ArrayLengthM: 2.4, ArraySplayDeg: 12}
	out1, err := Direct(context.Background(), in, sr, 12, 20, -5, set, DirectParams{Rolloff: 0.55, AirAbsorption: 1, Directivity: p1, HorizAngleDeg: 30, VertAngleDeg: 15})
	if err != nil {
		t.Fatal(err)
	}
	outH, err := Direct(context.Background(), in, sr, 12, 20, -5, set, DirectParams{Rolloff: 0.55, AirAbsorption: 1, Directivity: horn, HorizAngleDeg: 30, VertAngleDeg: 15})
	if err != nil {
		t.Fatal(err)
	}
	if idx, ok := equalSlices(out1[0], outH[0]); !ok {
		t.Errorf("DirectStream N=1 L channel differs from horn at %d", idx)
	}
	if idx, ok := equalSlices(out1[1], outH[1]); !ok {
		t.Errorf("DirectStream N=1 R channel differs from horn at %d", idx)
	}
}

func TestDetailedArrayQuantitative(t *testing.T) {
	const sr = 48000
	const numBins = airGrid/2 + 1
	df := float64(sr) / airGrid
	binDb := func(spec []float64, f float64) float64 {
		k := int(math.Round(f / df))
		if k >= len(spec) {
			k = len(spec) - 1
		}
		return 20 * math.Log10(spec[k])
	}
	base := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4,
	}
	horn := DirectivityParams{Mode: DirectivityHorn, HorizDeg: 90, VertDeg: 60}

	// 1. 距離依存ログ(中心距離減衰の二重適用なし確認含む)
	t.Log("--- Distance dependence (N=8, L=2.4m, splay=4°, rolloff=0.55) ---")
	for _, v := range []float64{0, 10} {
		for _, d := range []float64{2, 5, 10, 20, 40} {
			s := DetailedArraySpectrum(d, 0.55, 0, v, base, sr, numBins)
			t.Logf("v=%2.0f° d=%2.0fm: 200Hz=%+.2fdB 1kHz=%+.2fdB 4kHz=%+.2fdB 8kHz=%+.2fdB 16kHz=%+.2fdB",
				v, d, binDb(s, 200), binDb(s, 1000), binDb(s, 4000), binDb(s, 8000), binDb(s, 16000))
		}
	}
	// 正面 100 Hz 付近は距離が変わっても指向性スペクトル自体はおおよそ 0 dB(二重減衰なし)
	s10 := DetailedArraySpectrum(10, 1.0, 0, 0, base, sr, numBins)
	s30 := DetailedArraySpectrum(30, 1.0, 0, 0, base, sr, numBins)
	if math.Abs(binDb(s10, 100)) > 0.5 || math.Abs(binDb(s30, 100)) > 0.5 {
		t.Errorf("double distance attenuation suspected at 100 Hz: d=10m %+.2f dB, d=30m %+.2f dB", binDb(s10, 100), binDb(s30, 100))
	}
	// 近距離(2m)と遠距離(20m)で高域または軸外しの応答差が出る
	sNear := DetailedArraySpectrum(2, 0.55, 0, 0, base, sr, numBins)
	sFar := DetailedArraySpectrum(20, 0.55, 0, 0, base, sr, numBins)
	if math.Abs(binDb(sNear, 4000)-binDb(sFar, 4000)) < 0.2 {
		t.Errorf("expected finite-distance difference at 4 kHz: near=%.2f dB far=%.2f dB", binDb(sNear, 4000), binDb(sFar, 4000))
	}
	// 正面高域(8kHz, 16kHz)が消失しないこと
	if binDb(s10, 8000) < -3.0 || binDb(s10, 16000) < -3.0 {
		t.Errorf("on-axis HF collapsed at d=10m: 8kHz=%.2f dB 16kHz=%.2f dB", binDb(s10, 8000), binDb(s10, 16000))
	}

	// 2. 軸外し応答(垂直・水平・背面)
	t.Log("--- Off-axis vertical (d=15m, h=0°, splay=4°) ---")
	for _, v := range []float64{0, 5, 10, 20, 40} {
		s := DetailedArraySpectrum(15, 0.55, 0, v, base, sr, numBins)
		t.Logf("v=%2.0f°: 200Hz=%+.2fdB 1kHz=%+.2fdB 2kHz=%+.2fdB 4kHz=%+.2fdB 8kHz=%+.2fdB",
			v, binDb(s, 200), binDb(s, 1000), binDb(s, 2000), binDb(s, 4000), binDb(s, 8000))
	}
	sV0 := DetailedArraySpectrum(15, 0.55, 0, 0, base, sr, numBins)
	sV20 := DetailedArraySpectrum(15, 0.55, 0, 20, base, sr, numBins)
	hornV20 := 20 * math.Log10(DirectivityGain(4000, 0, 20, horn))
	if binDb(sV20, 4000) >= hornV20-2.0 {
		t.Errorf("detailed line array should beam narrower vertically than horn at 4 kHz/20°: arr=%.2f horn=%.2f", binDb(sV20, 4000), hornV20)
	}
	if binDb(sV20, 4000) >= binDb(sV0, 4000)-6.0 {
		t.Errorf("detailed line array 20° vertical off-axis drop too weak: 0°=%.2f 20°=%.2f", binDb(sV0, 4000), binDb(sV20, 4000))
	}

	t.Log("--- Off-axis horizontal (d=15m, v=0°, splay=4°) ---")
	for _, h := range []float64{0, 45, 90, 180} {
		s := DetailedArraySpectrum(15, 0.55, h, 0, base, sr, numBins)
		t.Logf("h=%3.0f°: 200Hz=%+.2fdB 1kHz=%+.2fdB 4kHz=%+.2fdB 8kHz=%+.2fdB",
			h, binDb(s, 200), binDb(s, 1000), binDb(s, 4000), binDb(s, 8000))
	}
	sH45 := DetailedArraySpectrum(15, 0.55, 45, 0, base, sr, numBins)
	if math.Abs(binDb(sH45, 8000)+6.0) > 1.0 {
		t.Errorf("horizontal 45° 8 kHz: %.2f dB, want ~-6 dB", binDb(sH45, 8000))
	}
	sH180 := DetailedArraySpectrum(15, 0.55, 180, 0, base, sr, numBins)
	if g := binDb(sH180, 8000); g > -23.0 || g < directivityFloorDb-0.05 {
		t.Errorf("rear 180° 8 kHz: %.2f dB, want near floor %.1f dB", g, directivityFloorDb)
	}

	// 3. 素子間干渉・帯域平滑化と素子数
	t.Log("--- Element count & smoothing (d=15m, splay=4°) ---")
	elems := buildDetailedElems(15, 0.55, 0, 12, base)
	rawPow := make([]float64, numBins)
	for k := 0; k < numBins; k++ {
		rawPow[k], _, _ = evalDetailedPowAt(float64(k)*df, elems)
	}
	smMag := smoothPowerOctave(rawPow)
	rawMinDb, smMinDb := 0.0, 0.0
	for k := int(1000 / df); k <= int(12000/df); k++ {
		rd := 20 * math.Log10(math.Max(math.Sqrt(rawPow[k]), 1e-6))
		sd := 20 * math.Log10(math.Max(smMag[k], 1e-6))
		if rd < rawMinDb {
			rawMinDb = rd
		}
		if sd < smMinDb {
			smMinDb = sd
		}
	}
	t.Logf("1-12 kHz notch floor at v=12°: raw min=%.2f dB, 1/3-oct smoothed min=%.2f dB", rawMinDb, smMinDb)
	if smMinDb <= rawMinDb {
		t.Errorf("smoothing should fill deep comb notches: raw=%.2f smoothed=%.2f", rawMinDb, smMinDb)
	}
	for _, n := range []int{1, 2, 4, 8, 16} {
		p := base
		p.ArrayElements = n
		s0 := DetailedArraySpectrum(15, 0.55, 0, 0, p, sr, numBins)
		s15 := DetailedArraySpectrum(15, 0.55, 0, 15, p, sr, numBins)
		t.Logf("N=%2d: on-axis 4kHz=%+.2fdB 12kHz=%+.2fdB | v=15° 4kHz=%+.2fdB",
			n, binDb(s0, 4000), binDb(s0, 12000), binDb(s15, 4000))
		hfLimit := -3.0
		if n == 2 {
			// N=2・L=2.4m では各箱が 1.2m の剛体開口となり、15m では 12kHz の指向角ずれでわずかに減衰する
			hfLimit = -8.0
		}
		if binDb(s0, 12000) < hfLimit {
			t.Errorf("N=%d on-axis 12 kHz collapsed: %.2f dB (want >= %.1f dB)", n, binDb(s0, 12000), hfLimit)
		}
	}

	// 4. 開き角(splay)効果
	t.Log("--- Splay angle (d=15m, N=8, L=2.4m) ---")
	var s12BySplay []float64
	for _, sp := range []float64{0, 4, 10, 20, 30} {
		p := base
		p.ArraySplayDeg = sp
		s0 := DetailedArraySpectrum(15, 0.55, 0, 0, p, sr, numBins)
		s12 := DetailedArraySpectrum(15, 0.55, 0, 12, p, sr, numBins)
		s12BySplay = append(s12BySplay, binDb(s12, 4000))
		t.Logf("splay=%2.0f°: v=0° 4kHz=%+.2fdB | v=12° 1kHz=%+.2fdB 4kHz=%+.2fdB 8kHz=%+.2fdB",
			sp, binDb(s0, 4000), binDb(s12, 1000), binDb(s12, 4000), binDb(s12, 8000))
	}
	if s12BySplay[4] <= s12BySplay[0]+3.0 {
		t.Errorf("splay=30° should clearly widen 4 kHz coverage at v=12° vs splay=0°: 30°=%.2f 0°=%.2f", s12BySplay[4], s12BySplay[0])
	}
}

func TestDetailedArrayFIRAndTiming(t *testing.T) {
	const sr = 48000
	dir := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4,
	}
	// FIR 対称性・長さ・目標振幅一致(空気吸収併用含む)
	spec := DetailedArraySpectrum(20, 1.0, 25, 12, dir, sr, airGrid/2+1)
	fir := CombineFIRs(20, 1.0, AirComp{}, 25, 12, dir, sr)
	if len(fir) != dirTaps {
		t.Fatalf("len=%d, want %d", len(fir), dirTaps)
	}
	for i := 0; i < len(fir)/2; i++ {
		if math.Abs(float64(fir[i]-fir[len(fir)-1-i])) > 1e-6 {
			t.Fatalf("FIR not symmetric at tap %d", i)
		}
	}
	df := float64(sr) / airGrid
	for _, f := range []float64{500, 1000, 2000, 4000, 8000} {
		k := int(math.Round(f / df))
		want := 20*math.Log10(spec[k]) - math.Min(AirAbsorptionDbPerM(float64(k)*df)*20, airMaxAttnDb)
		got := firResponseDb(fir, float64(k)*df, sr)
		t.Logf("FIR+air %.0f Hz: got=%.2f dB want=%.2f dB (diff=%.2f)", f, got, want, got-want)
		if math.Abs(got-want) > 2.0 {
			t.Errorf("FIR+air %.0f Hz mismatch: got=%.2f want=%.2f", f, got, want)
		}
	}

	// 中心の HRTF と伝搬時刻を維持し、中心距離減衰が二重適用されないこと
	imp := make([]float32, 64)
	imp[0] = 1
	synSet, _ := LoadSet(SyntheticName, sr, SetOptions{HeadShadow: 1})
	base, err := Direct(context.Background(), imp, sr, 34.3, 30, 0, synSet, DirectParams{Rolloff: 0.55})
	if err != nil {
		t.Fatal(err)
	}
	withDet, err := Direct(context.Background(), imp, sr, 34.3, 30, 0, synSet, DirectParams{
		Rolloff: 0.55, Directivity: dir, HorizAngleDeg: 0, VertAngleDeg: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if d := peakIndex(withDet[0]) - peakIndex(base[0]); d < -2 || d > 2 {
		t.Errorf("detailed array shifted arrival L by %d samples (want ±2)", d)
	}
	if d := peakIndex(withDet[1]) - peakIndex(base[1]); d < -2 || d > 2 {
		t.Errorf("detailed array shifted arrival R by %d samples (want ±2)", d)
	}
	// 左右比が中心 HRTF と整合すること
	ratioBase := energy(base[1]) / energy(base[0])
	ratioDet := energy(withDet[1]) / energy(withDet[0])
	if math.Abs(ratioDet/ratioBase-1.0) > 0.1 {
		t.Errorf("center HRTF L/R ratio shifted: det=%.3f base=%.3f", ratioDet, ratioBase)
	}
	// 低域(200Hz)の DirectStream ゲインが Gain(d, rolloff) と一致(二重減衰なし)
	tone := make([]float32, 8192)
	for i := range tone {
		tone[i] = float32(math.Sin(2 * math.Pi * 200 * float64(i) / sr))
	}
	t10, _ := Direct(context.Background(), tone, sr, 10, 0, 0, synSet, DirectParams{Rolloff: 1.0, Directivity: dir, HorizAngleDeg: 0, VertAngleDeg: 0})
	t20, _ := Direct(context.Background(), tone, sr, 20, 0, 0, synSet, DirectParams{Rolloff: 1.0, Directivity: dir, HorizAngleDeg: 0, VertAngleDeg: 0})
	levelRatioDb := 10 * math.Log10(energy(t20[0])/energy(t10[0]))
	t.Logf("DirectStream 200Hz 20m/10m (rolloff=1): %+.2f dB (want ~-6.0 dB)", levelRatioDb)
	if math.Abs(levelRatioDb+6.0) > 0.8 {
		t.Errorf("unexpected distance scaling (double attenuation?): %+.2f dB", levelRatioDb)
	}
}

func TestDetailedArrayExtremeSafety(t *testing.T) {
	const sr = 48000
	const numBins = airGrid/2 + 1
	cases := []struct {
		name      string
		d, ro     float64
		h, v      float64
		n         int
		l, splay  float64
		hor, vert float64
	}{
		{"ultra-close zero", 0, 0.55, 0, 0, 8, 2.4, 4, 90, 60},
		{"ultra-close 1mm", 0.001, 1.0, 20, -10, 8, 2.4, 15, 90, 60},
		{"ultra-close 10cm", 0.1, 1.5, 90, 45, 16, 8.0, 30, 40, 20},
		{"rear 180", 10, 0.55, 180, 0, 8, 2.4, 4, 90, 60},
		{"wrapped huge angles", 15, 0.55, 540, -120, 8, 2.4, 300, 160, 120},
		{"negative splay", 15, 0.55, 0, 10, 8, 2.4, -20, 90, 60},
		{"max splay 170", 5, 0.55, 0, 60, 16, 4.0, 170, 90, 60},
		{"NaN/Inf inputs", math.NaN(), math.Inf(1), math.NaN(), math.Inf(-1), 8, 2.4, math.NaN(), math.NaN(), math.Inf(1)},
		{"extreme rolloff", 2, 1.5, 0, -40, 8, 2.4, 20, 90, 60},
	}
	for _, c := range cases {
		p := DirectivityParams{
			Mode: DirectivityLineArrayDetailed, HorizDeg: c.hor, VertDeg: c.vert,
			ArrayElements: c.n, ArrayLengthM: c.l, ArraySplayDeg: c.splay,
		}
		spec := DetailedArraySpectrum(c.d, c.ro, c.h, c.v, p, sr, numBins)
		if len(spec) != numBins {
			t.Fatalf("%s: len=%d, want %d", c.name, len(spec), numBins)
		}
		for k, g := range spec {
			if math.IsNaN(g) || math.IsInf(g, 0) || g < directivityFloor-1e-12 || g > MaxGain+1e-12 {
				t.Fatalf("%s bin %d invalid gain: %v", c.name, k, g)
			}
		}
		fir := CombineFIRs(c.d, 1, AirComp{}, c.h, c.v, p, sr)
		for i, v := range fir {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("%s FIR tap %d invalid: %v", c.name, i, v)
			}
		}
	}
	// 極付近(±90°)で水平角 0°↔180° の連続性
	p := DirectivityParams{Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60, ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4}
	for _, v := range []float64{-90, 90} {
		a := DetailedArraySpectrum(10, 0.55, 0, v, p, sr, 257)
		b := DetailedArraySpectrum(10, 0.55, 180, v, p, sr, 257)
		for k := range a {
			if math.Abs(a[k]-b[k]) > 1e-12 {
				t.Errorf("pole v=%.0f bin %d depends on hDeg: %v vs %v", v, k, a[k], b[k])
				break
			}
		}
	}
	// nadir 通過の連続性
	aim := SpeakerAim{YawDeg: 0, TiltDeg: -10}
	h1, v1 := SpeakerLocalAngles(0, 0, 8, aim, 0, -1.15, 1.2)
	h2, v2 := SpeakerLocalAngles(0, 0, 8, aim, 0, -1.25, 1.2)
	s1 := DetailedArraySpectrum(6.8, 0.55, h1, v1, p, sr, 257)
	s2 := DetailedArraySpectrum(6.8, 0.55, h2, v2, p, sr, 257)
	for _, f := range []float64{500, 2000, 8000} {
		k := int(math.Round(f / (float64(sr) / 512)))
		diff := 20 * math.Log10(s2[k]/s1[k])
		if math.Abs(diff) > 1.0 {
			t.Errorf("nadir jump at %.0f Hz: %.2f dB", f, diff)
		}
	}
}

// octavePowerAvgDb は線形周波数ビン配列 spec から中心周波数 fc(Hz)の 1 オクターブ帯域
// [fc/sqrt(2), fc*sqrt(2)] のパワー平均(dB)を返す。
func octavePowerAvgDb(spec []float64, sr int, fc float64) float64 {
	numBins := len(spec)
	df := float64(sr) / float64(2*(numBins-1))
	lo := int(math.Ceil(fc / math.Sqrt2 / df))
	hi := int(math.Floor(fc * math.Sqrt2 / df))
	if lo < 0 {
		lo = 0
	}
	if hi >= numBins {
		hi = numBins - 1
	}
	var sum float64
	count := 0
	for k := lo; k <= hi; k++ {
		sum += spec[k] * spec[k]
		count++
	}
	if count == 0 || sum <= 0 {
		return directivityFloorDb
	}
	return 10 * math.Log10(sum/float64(count))
}

func TestDetailedArrayArenaFarFieldAndSplay(t *testing.T) {
	const sr = 48000
	const numBins = airGrid/2 + 1
	const rolloff = 0.55

	// アリーナ標準配置: L=(-12,0,8) yaw=-5 tilt=-10, R=(12,0,8) yaw=+5 tilt=-10, 中央35m 耳1.2m
	aimL := SpeakerAim{YawDeg: -5, TiltDeg: -10}
	aimR := SpeakerAim{YawDeg: 5, TiltDeg: -10}
	hL, vL := SpeakerLocalAngles(-12, 0, 8, aimL, 0, 35, 1.2)
	hR, vR := SpeakerLocalAngles(12, 0, 8, aimR, 0, 35, 1.2)
	dL := math.Sqrt(12*12 + 35*35 + (1.2-8)*(1.2-8))
	dR := math.Sqrt((-12)*(-12) + 35*35 + (1.2-8)*(1.2-8))
	if math.Abs(dL-dR) > 1e-12 || math.Abs(hL+hR) > 1e-12 || math.Abs(vL-vR) > 1e-12 {
		t.Fatalf("L/R arena geometry not symmetric: L=(d=%.4f,h=%.4f,v=%.4f) R=(d=%.4f,h=%.4f,v=%.4f)",
			dL, hL, vL, dR, hR, vR)
	}
	t.Logf("arena center 35m (ear=1.2m): d=%.2fm L=(h=%.2f°,v=%.2f°) R=(h=%.2f°,v=%.2f°)", dL, hL, vL, hR, vR)

	bands := []float64{2000, 4000, 8000}
	splays := []float64{0, 4, 30}
	avgDb := make(map[float64][]float64, len(splays))
	for _, splay := range splays {
		p := DirectivityParams{
			Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
			ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: splay,
		}
		specL := DetailedArraySpectrum(dL, rolloff, hL, vL, p, sr, numBins)
		specR := DetailedArraySpectrum(dR, rolloff, hR, vR, p, sr, numBins)
		for k := range specL {
			if math.Abs(specL[k]-specR[k]) > 1e-12 {
				t.Fatalf("splay=%.0f° bin %d L/R mismatch: %v vs %v", splay, k, specL[k], specR[k])
			}
		}
		vals := make([]float64, len(bands))
		for i, fc := range bands {
			vals[i] = octavePowerAvgDb(specL, sr, fc)
		}
		avgDb[splay] = vals
		t.Logf("arena 35m (N=8, L=2.4m, splay=%2.0f°): 2kHz=%+.2fdB 4kHz=%+.2fdB 8kHz=%+.2fdB (1-oct power avg, L=R)",
			splay, vals[0], vals[1], vals[2])
	}

	// 既定(splay=4°)で遠方の強め合いが頭打ちで消えず、各帯域で十分な正の利得が出ること
	for i, fc := range bands {
		if avgDb[4][i] <= 1.5 {
			t.Errorf("default splay=4° lost far-field constructive gain at %.0f Hz: %+.2f dB", fc, avgDb[4][i])
		}
	}
	// 開き角 0°/4°/30° の間で明確な差が出ること
	for i, fc := range bands {
		maxV := math.Max(avgDb[0][i], math.Max(avgDb[4][i], avgDb[30][i]))
		minV := math.Min(avgDb[0][i], math.Min(avgDb[4][i], avgDb[30][i]))
		spread := maxV - minV
		t.Logf("arena 35m %.0fHz splay spread (0/4/30°): %.2f dB", fc, spread)
		if spread < 2.0 {
			t.Errorf("insufficient splay separation at %.0f Hz: spread=%.2f dB (0°=%+.2f, 4°=%+.2f, 30°=%+.2f)",
				fc, spread, avgDb[0][i], avgDb[4][i], avgDb[30][i])
		}
	}
}

func TestDetailedArrayBoundHeadroomSafety(t *testing.T) {
	const sr = 48000
	const numBins = airGrid/2 + 1
	p := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4,
	}

	// 1. 基準距離 max(10m, 4L) は会場に依存しない固定式
	if got := detailedArrayRefDistM(2.4); got != 10.0 {
		t.Errorf("refDist(2.4m)=%v, want 10", got)
	}
	if got := detailedArrayRefDistM(4.0); got != 16.0 {
		t.Errorf("refDist(4.0m)=%v, want 16", got)
	}
	if got := detailedArrayRefDistM(10.0); got != 40.0 {
		t.Errorf("refDist(10.0m)=%v, want 40", got)
	}

	// 2. 基準距離以内では余裕係数=1.0、従来 bound を超えない
	for _, tc := range []struct {
		l float64
		d float64
	}{
		{2.4, 2}, {2.4, 5}, {2.4, 10}, {10.0, 35}, {10.0, 40},
	} {
		pt := p
		pt.ArrayLengthM = tc.l
		refDist := detailedArrayRefDistM(tc.l)
		if hr := detailedArrayBoundHeadroom(tc.d, refDist, 0, 0, pt); hr != 1.0 {
			t.Errorf("L=%.1f d=%.1f <= refDist=%.1f: headroom=%v, want 1.0", tc.l, tc.d, refDist, hr)
		}
		elems := buildDetailedElems(tc.d, 0.55, 0, 0, pt)
		refElems := buildDetailedElems(refDist, 0, 0, 0, pt)
		spec := DetailedArraySpectrum(tc.d, 0.55, 0, 0, pt, sr, numBins)
		df := float64(sr) / airGrid
		rmsPow := make([]float64, numBins)
		hornPow := make([]float64, numBins)
		refRmsPow := make([]float64, numBins)
		for k := 0; k < numBins; k++ {
			f := float64(k) * df
			_, rmsPow[k], hornPow[k] = evalDetailedPowAt(f, elems)
			_, refRmsPow[k], _ = evalDetailedPowAt(f, refElems)
		}
		rmsSm := smoothPowerOctave(rmsPow)
		hornSm := smoothPowerOctave(hornPow)
		refRmsSm := smoothPowerOctave(refRmsPow)
		for k := 0; k < numBins; k++ {
			refRms := math.Max(refRmsSm[k], detailedArrayMinRef)
			bound := math.Min(hornSm[k], rmsSm[k]/refRms)
			if spec[k] > bound+1e-12 {
				t.Fatalf("L=%.1f d=%.1f bin %d exceeded base bound: %v > %v", tc.l, tc.d, k, spec[k], bound)
			}
		}
		for _, f := range []float64{0, 1000, 4000, 8000} {
			g := detailedArrayGainAt(f, tc.d, 0.55, 0, 0, pt)
			if g < directivityFloor-1e-12 || g > MaxGain+1e-12 {
				t.Fatalf("L=%.1f d=%.1f f=%.0f invalid gain: %v", tc.l, tc.d, f, g)
			}
		}
	}

	// 3. 正面の距離比平方根 1..2 クランプと遠方上限
	for _, tc := range []struct {
		d, want float64
	}{
		{10.0, 1.0},
		{22.5, 1.5},
		{40.0, 2.0},
		{100.0, 2.0},
	} {
		if got := detailedArrayBoundHeadroom(tc.d, 10.0, 0, 0, p); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("on-axis headroom(d=%.1f)=%v, want %v", tc.d, got, tc.want)
		}
	}

	// 4. MaxGain と分母下限の維持、複素和を直接ブーストしないこと
	if got := finalizeDetailedGain(10, 10, 10, 0.5, 0.5, 2.0); got != MaxGain {
		t.Errorf("MaxGain cap broken: got=%v, want %v", got, MaxGain)
	}
	if got := finalizeDetailedGain(0.5, 10, 10, 0.01, 0.01, 2.0); math.Abs(got-0.5/detailedArrayMinRef) > 1e-12 {
		t.Errorf("ref denominator floor broken: got=%v, want %v", got, 0.5/detailedArrayMinRef)
	}
	if got := finalizeDetailedGain(10, 1.0, 10, 1.0, 0.01, 1.0); math.Abs(got-MaxGain) > 1e-12 {
		t.Errorf("refRms denominator floor broken: got=%v, want %v", got, MaxGain)
	}
	// headroom が大きくても複素和自体(mag/refSafe)は増えない
	if got := finalizeDetailedGain(0.5, 1.0, 1.0, 1.0, 1.0, 2.0); math.Abs(got-0.5) > 1e-12 {
		t.Errorf("headroom must not boost raw complex sum: got=%v, want 0.5", got)
	}
	// 単一周波数経路とスペクトル経路の整合(遠方 d=35m, DC は完全一致)
	spec35 := DetailedArraySpectrum(35, 0.55, -14, -1, p, sr, numBins)
	dcSingle := detailedArrayGainAt(0, 35, 0.55, -14, -1, p)
	if math.Abs(dcSingle-spec35[0]) > 1e-12 {
		t.Errorf("DC single-freq vs spectrum mismatch: %v vs %v", dcSingle, spec35[0])
	}
	df := float64(sr) / airGrid
	for _, f := range []float64{500, 1000, 2000, 4000, 8000} {
		k := int(math.Round(f / df))
		sg := detailedArrayGainAt(float64(k)*df, 35, 0.55, -14, -1, p)
		diffDb := math.Abs(20 * math.Log10(sg/spec35[k]))
		if diffDb > 0.6 {
			t.Errorf("d=35m %.0fHz single-freq vs spectrum diff %.2f dB (single=%.4f spec=%.4f)", f, diffDb, sg, spec35[k])
		}
	}

	// 5. 後方(|h|>=90°)はワイドホーンでも余裕 1.0、角度単調性・極連続性・境界連続性
	for _, horiz := range []float64{90, 170} {
		pw := p
		pw.HorizDeg = horiz
		for _, h := range []float64{-180, -120, -90, 90, 120, 180} {
			for _, v := range []float64{-15, 0, 15} {
				if hr := detailedArrayBoundHeadroom(100, 10, h, v, pw); hr != 1.0 {
					t.Errorf("rear headroom not 1.0 (horiz=%.0f h=%.0f v=%.0f): %v", horiz, h, v, hr)
				}
			}
		}
	}
	// 後方 d=35m 8kHz はフロア付近に留まる
	specRear := DetailedArraySpectrum(35, 0.55, 180, 0, p, sr, numBins)
	if gDb := 20 * math.Log10(specRear[int(math.Round(8000/df))]); gDb > -23.0 || gDb < directivityFloorDb-0.05 {
		t.Errorf("rear d=35m 8kHz unexpected gain: %.2f dB", gDb)
	}
	// 水平・垂直の滑らかな単調減衰
	prevH := 2.1
	for h := 0.0; h <= 90.0; h += 1.0 {
		hr := detailedArrayBoundHeadroom(40, 10, h, 0, p)
		if hr > prevH+1e-12 || hr < 1.0 {
			t.Errorf("non-monotonic horiz headroom at h=%.0f: %v > %v", h, hr, prevH)
			break
		}
		prevH = hr
	}
	prevV := 2.1
	for v := 0.0; v <= 90.0; v += 1.0 {
		hr := detailedArrayBoundHeadroom(40, 10, 0, v, p)
		if hr > prevV+1e-12 || hr < 1.0 {
			t.Errorf("non-monotonic vert headroom at v=%.0f: %v > %v", v, hr, prevV)
			break
		}
		prevV = hr
	}
	// h=89->90->91 の境界連続性
	if d := math.Abs(detailedArrayBoundHeadroom(40, 10, 89, 0, p) - detailedArrayBoundHeadroom(40, 10, 90, 0, p)); d > 0.02 {
		t.Errorf("discontinuity near h=90°: diff=%v", d)
	}
	// 遠方 d=35m 極付近(±90°)の水平角非依存
	for _, v := range []float64{-90, 90} {
		a := DetailedArraySpectrum(35, 0.55, 0, v, p, sr, 257)
		b := DetailedArraySpectrum(35, 0.55, 180, v, p, sr, 257)
		for k := range a {
			if math.Abs(a[k]-b[k]) > 1e-12 {
				t.Errorf("far pole v=%.0f bin %d depends on hDeg: %v vs %v", v, k, a[k], b[k])
				break
			}
		}
	}

	// 6. 非有限値・負値・大回転角の境界安全性
	for _, d := range []float64{0, -5, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if hr := detailedArrayBoundHeadroom(d, 10, 0, 0, p); hr != 1.0 {
			t.Errorf("invalid dist=%v: headroom=%v, want 1.0", d, hr)
		}
	}
	for _, rd := range []float64{0, -10, math.NaN(), math.Inf(1)} {
		if hr := detailedArrayBoundHeadroom(35, rd, 0, 0, p); hr != 1.0 {
			t.Errorf("invalid refDist=%v: headroom=%v, want 1.0", rd, hr)
		}
	}
	for _, h := range []float64{-1000, -540, -180, 180, 540, 1000, math.NaN(), math.Inf(1)} {
		hr := detailedArrayBoundHeadroom(40, 10, h, 0, p)
		if math.IsNaN(hr) || math.IsInf(hr, 0) || hr < 1.0 || hr > 2.0 {
			t.Errorf("invalid headroom for h=%v: %v", h, hr)
		}
		if (h == -540 || h == 540) && hr != 1.0 {
			t.Errorf("wrapped rear h=%v: headroom=%v, want 1.0", h, hr)
		}
	}
	// 遠方での NaN/Inf 入力に対するスペクトル・単一周波数の安全性
	bad := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: math.NaN(), VertDeg: math.Inf(1),
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: math.NaN(),
	}
	badSpec := DetailedArraySpectrum(40, math.NaN(), math.Inf(1), math.NaN(), bad, sr, numBins)
	for k, g := range badSpec {
		if math.IsNaN(g) || math.IsInf(g, 0) || g < directivityFloor-1e-12 || g > MaxGain+1e-12 {
			t.Fatalf("bad far spec bin %d invalid: %v", k, g)
		}
	}
	if g := detailedArrayGainAt(4000, 40, math.NaN(), math.Inf(1), math.NaN(), bad); math.IsNaN(g) || math.IsInf(g, 0) || g < directivityFloor-1e-12 || g > MaxGain+1e-12 {
		t.Fatalf("bad far single-freq gain invalid: %v", g)
	}
}
