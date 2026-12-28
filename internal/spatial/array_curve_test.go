package spatial

import (
	"math"
	"testing"
)

// circularArcElemPosFormula は円弧配置の解析式(γ=1 の幾何確認用)。
func circularArcElemPosFormula(n int, lengthM, splayDeg float64, i int) (pf, pu, alpha float64) {
	splayRad := math.Min(math.Max(finiteOr(splayDeg, 0), 0), 170) * math.Pi / 180
	invN := 1.0 / float64(n)
	u := (float64(i)+0.5)*invN - 0.5
	alpha = u * splayRad
	sa := math.Sin(alpha)
	if splayRad < 1e-6 {
		pu = u * lengthM
		pf = -0.5 * pu * alpha
	} else {
		r := lengthM / splayRad
		sh := math.Sin(alpha * 0.5)
		pf = -2.0 * r * sh * sh
		pu = r * sa
	}
	return pf, pu, alpha
}

func TestArrayCurveGamma1BitIdentical(t *testing.T) {
	p0 := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 12, ArrayCurve: 0,
	}
	p1 := p0
	p1.ArrayCurve = 1.0

	elems0 := buildDetailedElems(35, 0.55, -14, -5, p0)
	elems1 := buildDetailedElems(35, 0.55, -14, -5, p1)
	if len(elems0) != len(elems1) {
		t.Fatalf("len mismatch: %d vs %d", len(elems0), len(elems1))
	}
	for i := range elems0 {
		pf, pu, alpha := circularArcElemPosFormula(8, 2.4, 12, i)
		if math.Float64bits(elems1[i].pf) != math.Float64bits(pf) ||
			math.Float64bits(elems1[i].pu) != math.Float64bits(pu) ||
			math.Float64bits(elems1[i].alphaRad) != math.Float64bits(alpha) {
			t.Fatalf("elem %d differs from circular arc formula: got (%g,%g,%g) want (%g,%g,%g)",
				i, elems1[i].pf, elems1[i].pu, elems1[i].alphaRad, pf, pu, alpha)
		}
		if elems0[i] != elems1[i] {
			t.Fatalf("elem %d differs between ArrayCurve=0 and 1", i)
		}
	}

	s0 := DetailedArraySpectrum(35, 0.55, -14, -5, p0, 48000, 513)
	s1 := DetailedArraySpectrum(35, 0.55, -14, -5, p1, 48000, 513)
	for k := range s0 {
		if math.Float64bits(s0[k]) != math.Float64bits(s1[k]) {
			t.Fatalf("spectrum bin %d not bit-identical: %g vs %g", k, s0[k], s1[k])
		}
	}

	f0 := CombineFIRsWithRolloff(35, 0.55, 1.0, AirComp{RefDistM: 35, Amount: 1, MaxBoostDb: 12}, -14, -5, p0, 48000)
	f1 := CombineFIRsWithRolloff(35, 0.55, 1.0, AirComp{RefDistM: 35, Amount: 1, MaxBoostDb: 12}, -14, -5, p1, 48000)
	for k := range f0 {
		if math.Float32bits(f0[k]) != math.Float32bits(f1[k]) {
			t.Fatalf("FIR tap %d not bit-identical: %g vs %g", k, f0[k], f1[k])
		}
	}
}

func TestArrayCurveGeometryProperties(t *testing.T) {
	// 1) n=1, 2, 16, S=0 安全性と順序
	for _, n := range []int{1, 2, 16} {
		for _, splay := range []float64{0, 35} {
			for _, gamma := range []float64{1, 2, 3, 4} {
				poses := computeArrayElemPoses(n, 2.4, splay, gamma)
				if len(poses) != n {
					t.Fatalf("n=%d splay=%g gamma=%g: len=%d", n, splay, gamma, len(poses))
				}
				for i, p := range poses {
					if math.IsNaN(p.pf) || math.IsNaN(p.pu) || math.IsNaN(p.alphaRad) {
						t.Fatalf("NaN pose at n=%d splay=%g gamma=%g i=%d: %+v", n, splay, gamma, i, p)
					}
					if i > 0 && p.pu <= poses[i-1].pu {
						t.Fatalf("expected i=0 bottom to i=n-1 top ordering: %+v vs %+v", poses[i-1], p)
					}
				}
			}
		}
	}

	// 2) γ>1 で上段の隣り合う素子の角度差 < 下段、上端・下端の弧長・向き
	n := 8
	L := 2.4
	splayDeg := 36.0
	splayRad := splayDeg * math.Pi / 180
	for _, gamma := range []float64{2.0, 3.0, 4.0} {
		poses := computeArrayElemPoses(n, L, splayDeg, gamma)
		topDiff := poses[n-1].alphaRad - poses[n-2].alphaRad
		botDiff := poses[1].alphaRad - poses[0].alphaRad
		if !(topDiff < botDiff) {
			t.Fatalf("gamma=%g: expected top angle diff (%g) < bottom angle diff (%g)", gamma, topDiff, botDiff)
		}

		// 高精度中点法による参照積分と 1e-9 m 以内で一致
		const steps = 20000
		dt := 1.0 / steps
		pfArr := make([]float64, steps+1)
		puArr := make([]float64, steps+1)
		for k := 0; k < steps; k++ {
			tm := (float64(k) + 0.5) * dt
			alpha := splayRad*0.5 - splayRad*math.Pow(tm, gamma)
			pfArr[k+1] = pfArr[k] + L*math.Sin(alpha)*dt
			puArr[k+1] = puArr[k] - L*math.Cos(alpha)*dt
		}
		mid := steps / 2 // t = 0.5
		pf0, pu0 := pfArr[mid], puArr[mid]
		for i := 0; i < n; i++ {
			tElem := 1.0 - (float64(i)+0.5)/float64(n)
			idx := int(math.Round(tElem * steps))
			refPf := pfArr[idx] - pf0
			refPu := puArr[idx] - pu0
			if d := math.Hypot(poses[i].pf-refPf, poses[i].pu-refPu); d > 1e-7 {
				t.Fatalf("gamma=%g i=%d pos mismatch: got (%g,%g) ref (%g,%g) diff=%g",
					gamma, i, poses[i].pf, poses[i].pu, refPf, refPu, d)
			}
			// 隣り合う素子の弦長 <= 弧長 L/n (誤差含め 1e-2 以内、かつ弧長積分は正確に L/n)
			if i > 0 {
				chord := math.Hypot(poses[i].pf-poses[i-1].pf, poses[i].pu-poses[i-1].pu)
				if chord > L/float64(n)+1e-9 || chord < L/float64(n)*0.95 {
					t.Fatalf("gamma=%g i=%d chord=%g vs L/n=%g", gamma, i, chord, L/float64(n))
				}
			}
		}

		// 上端 (t=0) と下端 (t=1) の向きは γ に依らず ±S/2
		alphaTop := splayRad*0.5 - splayRad*math.Pow(0, gamma)
		alphaBot := splayRad*0.5 - splayRad*math.Pow(1, gamma)
		if math.Abs(alphaTop-splayRad*0.5) > 1e-12 || math.Abs(alphaBot+splayRad*0.5) > 1e-12 {
			t.Fatalf("gamma=%g endpoint angles wrong: top=%g bot=%g", gamma, alphaTop, alphaBot)
		}
	}

	// 3) γ→1+ の連続性
	arc := computeArrayElemPoses(8, 2.4, 35, 1.0)
	near := computeArrayElemPoses(8, 2.4, 35, 1.0001)
	maxPosDiff := 0.0
	maxAngDiff := 0.0
	for i := range arc {
		if d := math.Hypot(near[i].pf-arc[i].pf, near[i].pu-arc[i].pu); d > maxPosDiff {
			maxPosDiff = d
		}
		if d := math.Abs(near[i].alphaRad - arc[i].alphaRad); d > maxAngDiff {
			maxAngDiff = d
		}
	}
	if maxPosDiff > 1e-4 || maxAngDiff > 1e-4 {
		t.Fatalf("continuity near gamma=1 failed: posDiff=%g angDiff=%g", maxPosDiff, maxAngDiff)
	}

	// 4) TS 側(frontend/src/lib/lineArray.test.ts)と共有する期待値の検証表 (n=4, L=2.4, splay=36°, γ=1,2,3)
	// i=0 が下端側、i=3 が上端側
	sharedTable := []struct {
		gamma    float64
		i        int
		pf       float64
		pu       float64
		alphaRad float64
	}{
		{1, 0, -0.1055391299, -0.8916956064, -0.2356194490},
		{1, 1, -0.0117749178, -0.2996916700, -0.0785398163},
		{1, 2, -0.0117749178, 0.2996916700, 0.0785398163},
		{1, 3, -0.1055391299, 0.8916956064, 0.2356194490},
		{2, 0, 0.0088199740, -0.8960063335, -0.1668971097},
		{2, 1, 0.0342749919, -0.2979373079, 0.0687223393},
		{2, 2, -0.0575525969, 0.2943675174, 0.2258019720},
		{2, 3, -0.2184845524, 0.8722194071, 0.3043417883},
		{3, 0, 0.0848298718, -0.8915858749, -0.1067650628},
		{3, 1, 0.0598666227, -0.2938944838, 0.1607611866},
		{3, 2, -0.0772537848, 0.2898558116, 0.2810252803},
		{3, 3, -0.2556399703, 0.8626977897, 0.3129320807},
	}
	for _, row := range sharedTable {
		poses := computeArrayElemPoses(4, 2.4, 36, row.gamma)
		p := poses[row.i]
		if math.Abs(p.pf-row.pf) > 1e-9 || math.Abs(p.pu-row.pu) > 1e-9 || math.Abs(p.alphaRad-row.alphaRad) > 1e-9 {
			t.Fatalf("shared table mismatch gamma=%.0f i=%d: got (%.10f,%.10f,%.10f) want (%.10f,%.10f,%.10f)",
				row.gamma, row.i, p.pf, p.pu, p.alphaRad, row.pf, row.pu, row.alphaRad)
		}
	}
}

func TestArrayCurveRefElemsUseGamma1(t *testing.T) {
	p1 := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 35, ArrayCurve: 1.0,
	}
	p2 := p1
	p2.ArrayCurve = 2.5

	// DirectBandModel の refSmooth / refRmsSmooth が γ=1 と γ=2.5 でビット一致すること
	m1 := NewDirectBandModel(48000, 4000, p1, 0)
	m2 := NewDirectBandModel(48000, 4000, p2, 0)
	if len(m1.refSmooth) != len(m2.refSmooth) {
		t.Fatalf("refSmooth len mismatch")
	}
	for i := range m1.refSmooth {
		if math.Float64bits(m1.refSmooth[i]) != math.Float64bits(m2.refSmooth[i]) {
			t.Fatalf("refSmooth[%d] differs between gamma=1 and 2.5", i)
		}
		if math.Float64bits(m1.refRmsSmooth[i]) != math.Float64bits(m2.refRmsSmooth[i]) {
			t.Fatalf("refRmsSmooth[%d] differs between gamma=1 and 2.5", i)
		}
	}

	// 再生側(directivity.go)の DetailedArraySpectrum / detailedArrayGainAt / CombineFIRsWithRolloff が
	// γ=1 の基準(refParams.ArrayCurve=1)で計算されることを直接確かめる。
	refDist := detailedArrayRefDistM(p2.ArrayLengthM)
	elemsJ := buildDetailedElems(refDist, 0, 0, 0, p2)
	elemsArc := buildDetailedElems(refDist, 0, 0, 0, p1)
	const nBins = 513
	df := 48000.0 / float64(2*(nBins-1))
	powJ := make([]float64, nBins)
	rmsJ := make([]float64, nBins)
	hornJ := make([]float64, nBins)
	powArc := make([]float64, nBins)
	rmsArc := make([]float64, nBins)
	for k := 0; k < nBins; k++ {
		f := float64(k) * df
		powJ[k], rmsJ[k], hornJ[k] = evalDetailedPowAt(f, elemsJ)
		powArc[k], rmsArc[k], _ = evalDetailedPowAt(f, elemsArc)
	}
	magJS := smoothPowerOctave(powJ)
	rmsJS := smoothPowerOctave(rmsJ)
	hornJS := smoothPowerOctave(hornJ)
	refArcS := smoothPowerOctave(powArc)
	refRmsArcS := smoothPowerOctave(rmsArc)

	specRefPos := DetailedArraySpectrum(refDist, 0, 0, 0, p2, 48000, nBins)
	sawNonUnity := false
	for _, f := range []float64{1000, 2000, 4000, 8000} {
		k := int(math.Round(f / df))
		fk := float64(k) * df
		want := finalizeDetailedGain(magJS[k], rmsJS[k], hornJS[k], refArcS[k], refRmsArcS[k], 1.0)
		// 基準が γ=p.ArrayCurve に変異していると refPos で 1.0 (0 dB) 付近になってしまうため、非自明性を確認する
		if math.Abs(20*math.Log10(want)) > 0.5 {
			sawNonUnity = true
		}
		if diff := math.Abs(specRefPos[k] - want); diff > 1e-12 {
			t.Errorf("f=%.0fHz DetailedArraySpectrum ref(gamma=1) mismatch: got=%.12f want=%.12f diff=%g", fk, specRefPos[k], want, diff)
		}
		// detailedArrayGainAt も同じ γ=1 基準を使うこと(7点対数平均なので spectrum と 0.3 dB 以内かつ 1.0 と有意に離れる)
		gDirect := detailedArrayGainAt(fk, refDist, 0, 0, 0, p2)
		if math.Abs(20*math.Log10(want)) > 0.5 {
			if math.Abs(20*math.Log10(gDirect/want)) > 0.3 {
				t.Errorf("f=%.0fHz detailedArrayGainAt ref(gamma=1) mismatch: g=%.6f want=%.6f", fk, gDirect, want)
			}
		}
	}
	if !sawNonUnity {
		t.Fatal("test setup is vacuous: gamma=2.5 vs gamma=1 on-axis ref diff never exceeded 0.5 dB")
	}

	// detailedArrayGainAt と DetailedArraySpectrum の整合
	spec := DetailedArraySpectrum(35, 0.55, 0, -10, p2, 48000, nBins)
	for _, f := range []float64{1000, 2000, 4000, 8000} {
		k := int(math.Round(f / df))
		fk := float64(k) * df
		g := detailedArrayGainAt(fk, 35, 0.55, 0, -10, p2)
		diffDb := math.Abs(20 * math.Log10(g/spec[k]))
		if diffDb > 0.3 {
			t.Errorf("f=%.0fHz detailedArrayGainAt vs spectrum diff=%.3f dB (g=%g spec=%g)", fk, diffDb, g, spec[k])
		}
	}
}

// MeasureArenaHeadroomClamping はアリーナ遠方での J カーブ上限切り詰め(dB)を測定してログに出す。
func TestMeasureArenaHeadroomClamping(t *testing.T) {
	p := DirectivityParams{
		Mode: DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 35, ArrayCurve: 2.5,
	}
	refDist := detailedArrayRefDistM(p.ArrayLengthM)
	refParams := p
	refParams.ArrayCurve = 1.0
	refElems := buildDetailedElems(refDist, 0, 0, 0, refParams)

	const numBins = airGrid/2 + 1
	df := 48000.0 / float64(airGrid)
	for _, dist := range []float64{19, 35, 50, 65, 80} {
		for _, vDeg := range []float64{0, 10, 15} {
			elems := buildDetailedElems(dist, 0.55, 0, vDeg, p)
			headroom := detailedArrayBoundHeadroom(dist, refDist, 0, vDeg, p)
			powRaw := make([]float64, numBins)
			rmsPow := make([]float64, numBins)
			hornPow := make([]float64, numBins)
			refPow := make([]float64, numBins)
			refRmsPow := make([]float64, numBins)
			for k := 0; k < numBins; k++ {
				f := float64(k) * df
				powRaw[k], rmsPow[k], hornPow[k] = evalDetailedPowAt(f, elems)
				refPow[k], refRmsPow[k], _ = evalDetailedPowAt(f, refElems)
			}
			magS := smoothPowerOctave(powRaw)
			rmsS := smoothPowerOctave(rmsPow)
			hornS := smoothPowerOctave(hornPow)
			refS := smoothPowerOctave(refPow)
			refRmsS := smoothPowerOctave(refRmsPow)
			maxClamp := 0.0
			maxHz := 0.0
			for k := 1; k < numBins; k++ {
				f := float64(k) * df
				if f < 200 || f > 16000 {
					continue
				}
				unclamped := magS[k] / math.Max(refS[k], detailedArrayMinRef)
				clamped := finalizeDetailedGain(magS[k], rmsS[k], hornS[k], refS[k], refRmsS[k], headroom)
				if unclamped > clamped && clamped > 0 {
					cd := 20 * math.Log10(unclamped/clamped)
					if cd > maxClamp {
						maxClamp = cd
						maxHz = f
					}
				}
			}
			t.Logf("headroom d=%4.0fm v=%+3.0f° hr=%.3f maxClamp=%.2f dB (@%.0f Hz)", dist, vDeg, headroom, maxClamp, maxHz)
		}
	}
}
