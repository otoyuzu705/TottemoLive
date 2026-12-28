package spatial

import "math"

// CombineFIRsWithRolloff は NewDirectStream が使う combineFIRsWithRolloff をそのまま呼ぶ薄い包み。
// 空気吸収・PA指向性のどちらも無効なら nil を返す(再生経路と同一の分岐・同一のFIR)。
func CombineFIRsWithRolloff(dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64, dir DirectivityParams, sr int) []float32 {
	return combineFIRsWithRolloff(dist, rolloff, airScale, comp, hDeg, vDeg, dir, sr)
}

// dirichletCosSum は Σ_{m=-c}^{c} cos(2π x m) を返す。
func dirichletCosSum(x float64, c int) float64 {
	l := float64(2*c + 1)
	sx := math.Sin(math.Pi * x)
	if math.Abs(sx) < 1e-12 {
		return l
	}
	return math.Sin(math.Pi*l*x) / sx
}

// hannWindowDTFT は designFIRMag の Hann 窓 w[m] = 0.5 + 0.5*cos(π m/(c+1)) (m=-c..c, taps=2c+1)
// を 1/grid で正規化した周波数応答 W(dnu) = (1/grid) Σ_{m=-c}^{c} w[m] cos(2π dnu m) を返す。
func hannWindowDTFT(dnu float64, c, grid int) float64 {
	delta := 0.5 / float64(c+1)
	return (0.5*dirichletCosSum(dnu, c) +
		0.25*dirichletCosSum(dnu-delta, c) +
		0.25*dirichletCosSum(dnu+delta, c)) / float64(grid)
}

// hannBinKernel は片側FFTビン k(0..grid/2)の設計振幅 M[k] が正規化周波数 nu(=f/sr) の
// 零位相FIR応答に寄与する重みを返す。
func hannBinKernel(nu float64, k, c, grid int) float64 {
	half := grid / 2
	if k == 0 {
		return hannWindowDTFT(nu, c, grid)
	}
	if k == half {
		return hannWindowDTFT(nu-0.5, c, grid)
	}
	fk := float64(k) / float64(grid)
	return hannWindowDTFT(nu-fk, c, grid) + hannWindowDTFT(nu+fk, c, grid)
}

// bandKernelRow は1つの評価周波数 f_q における設計ビン [kStart..kEnd] の重み列。
type bandKernelRow struct {
	freq    float64
	kStart  int
	weights []float64
}

// DirectBandModel は固定のサンプルレート・1/3オクターブ帯域中心周波数 hz・指向性設定に対する
// 窓関数法FIR(combineFIRsWithRolloff と同じ設計目標 × Hann 窓)の帯域平均パワー評価器。
// 分布計算で全格子に FFT/IFFT の FIR を作らずに、帯域近傍の設計ビンだけを評価する。
type DirectBandModel struct {
	dir      DirectivityParams
	dirOn    bool
	detailed bool

	df      float64
	kMin    int
	kMax    int
	rawMin  int
	numBins int
	numRaw  int

	// 設計ビン k ∈ [0..kMax] 向けの事前計算(dirOn 用)
	airPerM []float64
	tH      []float64
	tV      []float64
	// 1/3 オクターブ平滑化の範囲(k ∈ [kMin..kMax])
	smoothLo []int
	smoothHi []int
	// 詳細ラインアレイの基準値(k ∈ [kMin..kMax])
	refSmooth    []float64
	refRmsSmooth []float64
	// 詳細ラインアレイの素子位置・向き(ローカル座標、前計算して高速評価する)
	elemPoses []arrayElemPose

	// 帯域内の評価周波数 f_q ごとの Hann 窓カーネル重み
	dirRows []bandKernelRow
	// 空気吸収のみ(airTaps=255, normDC=true)のカーネル重みと DC 正規化用重み
	airRows   []bandKernelRow
	airKMin   int
	airKMax   int
	airDCWt   []float64
	airDCBins int

	// horn / line-array 用の定数
	halfH float64
	halfV float64
}

// DirectBandWorkspace は DirectBandModel.FilterBandPower / GainBandPower で使い回す作業領域。
// ゴルーチンごとに1つ確保して並列評価する。
type DirectBandWorkspace struct {
	mags      []float64
	powRaw    []float64
	rmsRaw    []float64
	hornRaw   []float64
	sumRe     []float64
	sumIm     []float64
	sumSq     []float64
	sumHornSq []float64
	elems     []detailedElem
}

// NewWorkspace はこのモデルで使い回せる作業領域を返す。
func (m *DirectBandModel) NewWorkspace() *DirectBandWorkspace {
	nBin := m.kMax - m.kMin + 1
	if airN := m.airKMax - m.airKMin + 1; airN > nBin {
		nBin = airN
	}
	if nBin < 1 {
		nBin = 1
	}
	ws := &DirectBandWorkspace{
		mags: make([]float64, nBin),
	}
	if m.detailed {
		ws.powRaw = make([]float64, m.numRaw)
		ws.rmsRaw = make([]float64, m.numRaw)
		ws.hornRaw = make([]float64, m.numRaw)
		ws.sumRe = make([]float64, m.numRaw+1)
		ws.sumIm = make([]float64, m.numRaw+1)
		ws.sumSq = make([]float64, m.numRaw+1)
		ws.sumHornSq = make([]float64, m.numRaw)
		ws.elems = make([]detailedElem, m.dir.ArrayElements)
	}
	return ws
}

// buildBandKernelRows は [fLo, fHi] の一様中点求積点ごとに [k-pad..k+pad] の Hann 窓カーネル重みを作る。
func buildBandKernelRows(sr int, fLo, fHi float64, taps, pad int) (rows []bandKernelRow, kMin, kMax int) {
	c := (taps - 1) / 2
	half := airGrid / 2
	df := float64(sr) / float64(airGrid)
	bandW := fHi - fLo
	// FIR(長さ 321, 半幅 160 サンプル = 3.33 ms)のパワー応答のナイキスト間隔は ~75 Hz。
	// ~25 Hz 間隔(最小 9 点)で積分すると、帯域内のうねりをほぼ完全に捉えられる。
	q := int(math.Ceil(bandW / 25.0))
	if q < 9 {
		q = 9
	}
	kMin = half
	kMax = 0
	rows = make([]bandKernelRow, q)
	for i := 0; i < q; i++ {
		f := fLo + bandW*(float64(i)+0.5)/float64(q)
		nu := f / float64(sr)
		kc := int(math.Round(f / df))
		ks := max(0, kc-pad)
		ke := min(half, kc+pad)
		w := make([]float64, ke-ks+1)
		for k := ks; k <= ke; k++ {
			w[k-ks] = hannBinKernel(nu, k, c, airGrid)
		}
		rows[i] = bandKernelRow{freq: f, kStart: ks, weights: w}
		if ks < kMin {
			kMin = ks
		}
		if ke > kMax {
			kMax = ke
		}
	}
	return rows, kMin, kMax
}

// NewDirectBandModel は帯域中心周波数 hz(Hz)・指向性設定 dir の窓関数法FIR帯域パワー評価器を返す。
// padBins <= 0 のときは既定値(32 ビン ≒ ±750 Hz)を使う。
func NewDirectBandModel(sr int, hz float64, dir DirectivityParams, padBins int) *DirectBandModel {
	if padBins <= 0 {
		padBins = 32
	}
	if dir.Mode == DirectivityLineArrayDetailed && !detailedArrayActive(dir) {
		dir.Mode = DirectivityHorn
	}
	m := &DirectBandModel{
		dir:   dir,
		dirOn: dir.Active(),
		df:    float64(sr) / float64(airGrid),
		halfH: clampBeamRad(dir.HorizDeg),
		halfV: clampBeamRad(dir.VertDeg),
	}
	m.detailed = m.dirOn && dir.Mode == DirectivityLineArrayDetailed

	fLo := hz / detailedArraySmoothHalfRatio
	fHi := hz * detailedArraySmoothHalfRatio
	half := airGrid / 2

	// 空気吸収のみ経路(airTaps=255, normDC=true)のカーネルを準備
	airRows, airKMin, airKMax := buildBandKernelRows(sr, fLo, fHi, airTaps, padBins)
	m.airRows = airRows
	m.airKMin = airKMin
	m.airKMax = airKMax
	// normDC 用: DC(f=0)に寄与する低域ビンの重み
	airC := (airTaps - 1) / 2
	dcBins := min(half+1, padBins+1)
	m.airDCBins = dcBins
	m.airDCWt = make([]float64, dcBins)
	for k := 0; k < dcBins; k++ {
		m.airDCWt[k] = hannBinKernel(0, k, airC, airGrid)
	}

	// 指向性あり経路(dirTaps=321, normDC=false)のカーネルを準備
	if m.dirOn {
		dirRows, kMin, kMax := buildBandKernelRows(sr, fLo, fHi, dirTaps, padBins)
		m.dirRows = dirRows
		m.kMin = kMin
		m.kMax = kMax
	} else {
		m.kMin = airKMin
		m.kMax = airKMax
	}
	m.numBins = m.kMax - m.kMin + 1

	// airPerM を必要な最大ビンまで前計算
	maxNeed := max(m.kMax, max(m.airKMax, m.airDCBins-1))
	m.airPerM = make([]float64, maxNeed+1)
	m.tH = make([]float64, maxNeed+1)
	m.tV = make([]float64, maxNeed+1)
	for k := 0; k <= maxNeed; k++ {
		f := float64(k) * m.df
		m.airPerM[k] = AirAbsorptionDbPerM(f)
		if f > 0 {
			m.tH[k] = f / math.Hypot(f, hornHorizTransHz)
			m.tV[k] = f / math.Hypot(f, hornVertTransHz)
		}
	}

	if m.detailed {
		// smoothPowerOctave(k) が読む生ビン [rawMin..rawMax]
		m.smoothLo = make([]int, m.numBins)
		m.smoothHi = make([]int, m.numBins)
		rawMin := half
		rawMax := 0
		for i := 0; i < m.numBins; i++ {
			k := m.kMin + i
			lo := int(math.Floor(float64(k) / detailedArraySmoothHalfRatio))
			hi := int(math.Ceil(float64(k) * detailedArraySmoothHalfRatio))
			if lo < 0 {
				lo = 0
			}
			if hi > half {
				hi = half
			}
			m.smoothLo[i] = lo
			m.smoothHi[i] = hi
			if lo < rawMin {
				rawMin = lo
			}
			if hi > rawMax {
				rawMax = hi
			}
		}
		m.rawMin = rawMin
		m.numRaw = rawMax - rawMin + 1

		// rawMin..rawMax を含むように tH, tV も拡張
		if rawMax >= len(m.tH) {
			oldLen := len(m.tH)
			ntH := make([]float64, rawMax+1)
			ntV := make([]float64, rawMax+1)
			copy(ntH, m.tH)
			copy(ntV, m.tV)
			for k := oldLen; k <= rawMax; k++ {
				f := float64(k) * m.df
				if f > 0 {
					ntH[k] = f / math.Hypot(f, hornHorizTransHz)
					ntV[k] = f / math.Hypot(f, hornVertTransHz)
				}
			}
			m.tH = ntH
			m.tV = ntV
		}

		// 詳細ラインアレイの基準値(γ=1 の同じ S・L・n、refDist, rolloff=0, h=0, v=0)を1回だけ計算
		// こうすると円弧と J カーブを同じ入力レベルで比べられる。
		refDist := detailedArrayRefDistM(dir.ArrayLengthM)
		refParams := dir
		refParams.ArrayCurve = 1
		refElems := buildDetailedElems(refDist, 0, 0, 0, refParams)
		refPow := make([]float64, m.numRaw)
		refRms := make([]float64, m.numRaw)
		for j := 0; j < m.numRaw; j++ {
			k := m.rawMin + j
			f := float64(k) * m.df
			refPow[j], refRms[j], _ = evalDetailedPowAt(f, refElems)
		}
		m.refSmooth = m.smoothRange(refPow)
		m.refRmsSmooth = m.smoothRange(refRms)
		if clampArrayCurve(dir.ArrayCurve) != 1.0 {
			m.elemPoses = computeArrayElemPoses(dir.ArrayElements, dir.ArrayLengthM, dir.ArraySplayDeg, dir.ArrayCurve)
		}
	}
	return m
}

// smoothRange は生ビン [rawMin..rawMax] のパワー配列を smoothPowerOctave と同じ定義で平滑化する。
func (m *DirectBandModel) smoothRange(raw []float64) []float64 {
	prefix := make([]float64, m.numRaw+1)
	for j := 0; j < m.numRaw; j++ {
		prefix[j+1] = prefix[j] + raw[j]
	}
	out := make([]float64, m.numBins)
	for i := 0; i < m.numBins; i++ {
		k := m.kMin + i
		if k == 0 {
			out[i] = math.Sqrt(math.Max(raw[0], 0))
			continue
		}
		lo := m.smoothLo[i] - m.rawMin
		hi := m.smoothHi[i] - m.rawMin
		avg := (prefix[hi+1] - prefix[lo]) / float64(hi-lo+1)
		out[i] = math.Sqrt(math.Max(avg, 0))
	}
	return out
}

// BandFreqs は FilterBandResp / GainBandResp が出力する 1/3 オクターブ帯域内の
// 評価周波数(Hz)のスライスを返す。
func (m *DirectBandModel) BandFreqs() []float64 {
	rows := m.dirRows
	if !m.dirOn {
		rows = m.airRows
	}
	freqs := make([]float64, len(rows))
	for i := range rows {
		freqs[i] = rows[i].freq
	}
	return freqs
}

// evalRowsResp は設計振幅列 mags(先頭が kBase)から各評価周波数の零位相FIR応答を dst に書き、
// その帯域平均パワーを返す。
func evalRowsResp(rows []bandKernelRow, kBase int, mags, dst []float64) float64 {
	sumP := 0.0
	for i := range rows {
		r := &rows[i]
		off := r.kStart - kBase
		acc := 0.0
		w := r.weights
		for j, wk := range w {
			acc += wk * mags[off+j]
		}
		if dst != nil {
			dst[i] = acc
		}
		sumP += acc * acc
	}
	return sumP / float64(len(rows))
}

// arrayElemPose は詳細ラインアレイの1素子分のローカル座標での位置(pf, pu)とピッチ角(alphaRad)。
type arrayElemPose struct {
	pf, pu   float64
	alphaRad float64
}

// 8点 Gauss-Legendre 求積の正側分点と重み。
var gl8X = [4]float64{
	0.18343464249564980,
	0.52553240991632899,
	0.79666647741362674,
	0.96028985649753623,
}

var gl8W = [4]float64{
	0.36268378337836198,
	0.31370664587788729,
	0.22238103445337447,
	0.10122853629037626,
}

// clampArrayCurve は下段への集中 γ を安全な [1, 4] に丸める(0/NaN/Inf は 1)。
func clampArrayCurve(curve float64) float64 {
	g := finiteOr(curve, 1.0)
	if g < 1.0 {
		return 1.0
	}
	if g > 4.0 {
		return 4.0
	}
	return g
}

// integrateJCurveStep は t ∈ [a, b](t=0 が上端、t=1 が下端)の J カーブ接線積分を返す。
// s = L*(0.5 - t), ds = -L*dt より d(pf)/dt = L*sin(α(t)), d(pu)/dt = -L*cos(α(t))。
// α(t) = S/2 - S*t^γ。a==0 のときは t=b*u^2 の置換で t=0 近傍の非整数べきの精度を保つ。
func integrateJCurveStep(a, b, lengthM, splayRad, gamma float64) (dpf, dpu float64) {
	if a == b {
		return 0, 0
	}
	halfS := splayRad * 0.5
	eval := func(t float64) (sf, su float64) {
		alpha := halfS - splayRad*math.Pow(t, gamma)
		s, c := math.Sincos(alpha)
		return lengthM * s, -lengthM * c
	}
	if a == 0 {
		// t = b * u^2, dt = 2*b*u*du (u ∈ [0, 1])
		for k := 0; k < 4; k++ {
			for _, sign := range [2]float64{-1, 1} {
				u := 0.5 + 0.5*sign*gl8X[k]
				t := b * u * u
				sf, su := eval(t)
				w := 0.5 * gl8W[k] * 2 * b * u
				dpf += w * sf
				dpu += w * su
			}
		}
		return dpf, dpu
	}
	mid := 0.5 * (a + b)
	half := 0.5 * (b - a)
	for k := 0; k < 4; k++ {
		dx := half * gl8X[k]
		w := half * gl8W[k]
		sf1, su1 := eval(mid - dx)
		sf2, su2 := eval(mid + dx)
		dpf += w * (sf1 + sf2)
		dpu += w * (su1 + su2)
	}
	return dpf, dpu
}

// computeArrayElemPoses は各素子(i=0 が下端側、i=n-1 が上端側)のローカル位置とピッチ角を返す。
// γ=1 および S < 1e-6 は既存の円弧・直線の式をそのまま通す(ビット一致)。
func computeArrayElemPoses(arrayElements int, arrayLengthM, arraySplayDeg, arrayCurve float64) []arrayElemPose {
	n := arrayElements
	if n < 1 {
		n = 1
	}
	lengthM := math.Max(finiteOr(arrayLengthM, 0), 0)
	splayDeg := math.Min(math.Max(finiteOr(arraySplayDeg, 0), 0), 170)
	splayRad := splayDeg * math.Pi / 180
	gamma := clampArrayCurve(arrayCurve)
	invN := 1.0 / float64(n)
	poses := make([]arrayElemPose, n)

	if gamma == 1.0 || splayRad < 1e-6 {
		for i := 0; i < n; i++ {
			u := (float64(i)+0.5)*invN - 0.5
			alpha := u * splayRad
			var pf, pu float64
			if splayRad < 1e-6 {
				pu = u * lengthM
				pf = -0.5 * pu * alpha
			} else {
				r := lengthM / splayRad
				sh := math.Sin(alpha * 0.5)
				pf = -2.0 * r * sh * sh
				pu = r * math.Sin(alpha)
			}
			poses[i] = arrayElemPose{pf: pf, pu: pu, alphaRad: alpha}
		}
		return poses
	}

	halfS := splayRad * 0.5
	// 弧長中点 t=0.5 を原点 (0, 0) にし、上側(t < 0.5)・下側(t > 0.5)それぞれ区間ごとに積分する。
	// t_i = 1 - (i+0.5)/n (i=0 が下端側、i=n-1 が上端側)。
	// 下側(t >= 0.5)は i が減る向きに t が増える。
	pf, pu, prevT := 0.0, 0.0, 0.5
	for i := n - 1; i >= 0; i-- {
		t := 1.0 - (float64(i)+0.5)*invN
		if t < 0.5 {
			continue
		}
		dpf, dpu := integrateJCurveStep(prevT, t, lengthM, splayRad, gamma)
		pf += dpf
		pu += dpu
		prevT = t
		alpha := halfS - splayRad*math.Pow(t, gamma)
		poses[i] = arrayElemPose{pf: pf, pu: pu, alphaRad: alpha}
	}
	// 上側(t < 0.5)は i が増える向きに t が減る。
	pf, pu, prevT = 0.0, 0.0, 0.5
	for i := 0; i < n; i++ {
		t := 1.0 - (float64(i)+0.5)*invN
		if t >= 0.5 {
			continue
		}
		dpf, dpu := integrateJCurveStep(t, prevT, lengthM, splayRad, gamma)
		pf -= dpf
		pu -= dpu
		prevT = t
		alpha := halfS - splayRad*math.Pow(t, gamma)
		poses[i] = arrayElemPose{pf: pf, pu: pu, alphaRad: alpha}
	}
	return poses
}

// buildDetailedElemsInto はローカル座標系の円弧/Jカーブに N 個の素子中心を配置し、
// 受音点(中心距離 dist、水平角 hDeg、垂直角 vDeg)に対する各素子の幾何と指向性係数を前計算して
// 既存スライス elems へ書き込む。buildDetailedElems が nil を渡して共有する。
func buildDetailedElemsInto(elems []detailedElem, dist, rolloff, hDeg, vDeg float64, p DirectivityParams) []detailedElem {
	return buildDetailedElemsWithPoses(elems, nil, dist, rolloff, hDeg, vDeg, p)
}

func buildDetailedElemsWithPoses(elems []detailedElem, poses []arrayElemPose, dist, rolloff, hDeg, vDeg float64, p DirectivityParams) []detailedElem {
	n := p.ArrayElements
	if n < 1 {
		n = 1
	}
	if cap(elems) < n {
		elems = make([]detailedElem, n)
	}
	elems = elems[:n]
	lengthM := math.Max(finiteOr(p.ArrayLengthM, 0), 0)
	splayDeg := math.Min(math.Max(finiteOr(p.ArraySplayDeg, 0), 0), 170)
	splayRad := splayDeg * math.Pi / 180
	gamma := clampArrayCurve(p.ArrayCurve)

	distSafe := math.Max(finiteOr(dist, RefDistanceM), detailedArrayMinDistM)
	rolloffSafe := finiteOr(rolloff, 0)
	gCenter := Gain(distSafe, rolloffSafe)
	if gCenter <= 0 || math.IsNaN(gCenter) || math.IsInf(gCenter, 0) {
		gCenter = 1.0
	}

	hRad := math.Mod(finiteOr(hDeg, 0)+540, 360) - 180
	hRad *= math.Pi / 180
	vRad := math.Min(math.Max(finiteOr(vDeg, 0), -90), 90) * math.Pi / 180
	halfH := clampBeamRad(finiteOr(p.HorizDeg, 90))
	halfV := clampBeamRad(finiteOr(p.VertDeg, 60))

	cosVT := math.Cos(vRad)
	tf := distSafe * cosVT * math.Cos(hRad)
	tr := distSafe * cosVT * math.Sin(hRad)
	tu := distSafe * math.Sin(vRad)

	invN := 1.0 / float64(n)
	elemLen := lengthM * invN
	useJCurve := poses == nil && gamma != 1.0 && splayRad >= 1e-6
	if useJCurve {
		poses = computeArrayElemPoses(n, lengthM, splayDeg, gamma)
	}
	for i := 0; i < n; i++ {
		var pf, pu, alpha, ca, sa float64
		if poses != nil {
			pose := poses[i]
			pf, pu, alpha = pose.pf, pose.pu, pose.alphaRad
			sa, ca = math.Sincos(alpha)
		} else {
			// γ=1 および S < 1e-6 は既存の式をそのまま通す(ビット一致)。
			u := (float64(i)+0.5)*invN - 0.5
			alpha = u * splayRad
			ca, sa = math.Cos(alpha), math.Sin(alpha)
			if splayRad < 1e-6 {
				// splay=0 は直線。極小角度では 2 次テイラー展開で桁落ちを避ける。
				pu = u * lengthM
				pf = -0.5 * pu * alpha
			} else {
				r := lengthM / splayRad
				sh := math.Sin(alpha * 0.5)
				pf = -2.0 * r * sh * sh // R * (cos(alpha) - 1) <= 0 (上下端ほど後退)
				pu = r * sa
			}
		}

		df := tf - pf
		dr := tr
		du := tu - pu
		dElem := math.Sqrt(df*df + dr*dr + du*du)
		if dElem < detailedArrayMinDistM {
			dElem = detailedArrayMinDistM
		}

		// 素子 i の向き(ローカル軸を pitch alpha 回転)で見た受音点方向
		ef := df*ca + du*sa
		er := dr
		eu := -df*sa + du*ca
		hElem := math.Atan2(er, ef)
		vElem := math.Atan2(eu, math.Hypot(ef, er))

		patH := hornPatternFactor(hElem, halfH)
		patV := hornPatternFactor(vElem, halfV)
		cosVE := math.Cos(vElem)
		if cosVE < 0 {
			cosVE = 0
		}

		// 中心距離減衰の二重適用を避けるため、中心距離ゲインに対する比を掛ける
		relDist := Gain(dElem, rolloffSafe) / gCenter
		elems[i] = detailedElem{
			pf:           pf,
			pu:           pu,
			alphaRad:     alpha,
			distM:        dElem,
			delayDiffSec: (dElem - distSafe) / SpeedOfSound,
			// 各素子が占有する区間長 L/N の垂直開口 sinc 係数(離散点音源のグレーティングローブを抑制)
			sincCoeff: math.Pi * elemLen * math.Sin(vElem) / SpeedOfSound,
			weight:    relDist * invN,
			dropH:     cosVE * (1 - patH),
			dropV:     1 - patV,
		}
	}
	return elems
}

// evalDetailedRangeFast は [rawMin..rawMax] の生ビンで evalDetailedPowAtWithT と同等の
// cohPow / rmsPow / hornRmsPow を、素子外ループ + 複素回転の漸化式で高速に計算する。
func (m *DirectBandModel) evalDetailedRangeFast(elems []detailedElem, ws *DirectBandWorkspace) {
	numRaw := m.numRaw
	sumRe := ws.sumRe[:numRaw]
	sumIm := ws.sumIm[:numRaw]
	sumSq := ws.sumSq[:numRaw]
	sumHornSq := ws.sumHornSq[:numRaw]
	clear(sumRe)
	clear(sumIm)
	clear(sumSq)
	clear(sumHornSq)

	df := m.df
	rawMin := m.rawMin
	tH := m.tH[rawMin:]
	tV := m.tV[rawMin:]
	twoPiDf := 2 * math.Pi * df

	for i := range elems {
		e := &elems[i]
		dropH := e.dropH
		dropV := e.dropV
		weight := e.weight

		dPhi := -twoPiDf * e.delayDiffSec
		ds, dc := math.Sincos(dPhi)
		ps, pc := math.Sincos(float64(rawMin) * dPhi)

		dX := df * e.sincCoeff
		sds, sdc := math.Sincos(dX)
		x := float64(rawMin) * dX
		xs, xc := math.Sincos(x)

		for j := 0; j < numRaw; j++ {
			gh := 1 - tH[j]*dropH
			gv := 1 - tV[j]*dropV
			gHorn := gh * gv
			if gHorn < directivityFloor {
				gHorn = directivityFloor
			}
			gHorn *= weight
			sumHornSq[j] += gHorn * gHorn

			ap := 1.0
			if x > 1e-6 || x < -1e-6 {
				ap = xs / x
			}
			g := gHorn * ap
			sumSq[j] += g * g
			sumRe[j] += g * pc
			sumIm[j] += g * ps

			npc := pc*dc - ps*ds
			ps = ps*dc + pc*ds
			pc = npc

			nxc := xc*sdc - xs*sds
			xs = xs*sdc + xc*sds
			xc = nxc
			x += dX
		}
	}

	nElems := float64(len(elems))
	powRaw := ws.powRaw[:numRaw]
	rmsRaw := ws.rmsRaw[:numRaw]
	hornRaw := ws.hornRaw[:numRaw]
	for j := 0; j < numRaw; j++ {
		re, im := sumRe[j], sumIm[j]
		powRaw[j] = re*re + im*im
		rmsRaw[j] = sumSq[j] * nElems
		hornRaw[j] = sumHornSq[j] * nElems
	}
}

// smoothAt は prefix 配列を使って [rawMin..rawMax] の 1/3 オクターブ平均 sqrt を得る。
func (m *DirectBandModel) smoothAt(prefix []float64, i int) float64 {
	lo := m.smoothLo[i] - m.rawMin
	hi := m.smoothHi[i] - m.rawMin
	avg := (prefix[hi+1] - prefix[lo]) / float64(hi-lo+1)
	if avg <= 0 {
		return 0
	}
	return math.Sqrt(avg)
}

// FilterBandPower は combineFIRsWithRolloff(dist, rolloff, airScale, comp, hDeg, vDeg, dir, sr)
// の 1/3 オクターブ帯域平均パワー(距離減衰 Gain^2 を除く)を返す。
func (m *DirectBandModel) FilterBandPower(dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64, ws *DirectBandWorkspace) float64 {
	return m.FilterBandResp(dist, rolloff, airScale, comp, hDeg, vDeg, ws, nil)
}

// FilterBandResp は combineFIRsWithRolloff の 1/3 オクターブ帯域内の零位相FIR応答を
// dstResp(nil 可、長さは len(BandFreqs()))に書き込み、その平均パワー(距離減衰 Gain^2 を除く)を返す。
func (m *DirectBandModel) FilterBandResp(dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64, ws *DirectBandWorkspace, dstResp []float64) float64 {
	airOn := dist > 0 && airScale > 0
	if !airOn && !m.dirOn {
		for i := range dstResp {
			dstResp[i] = 1.0
		}
		return 1.0
	}

	if !m.dirOn {
		// 空気吸収のみ(airTaps=255, normDC=true)
		n := m.airKMax - m.airKMin + 1
		mags := ws.mags[:n]
		for i := 0; i < n; i++ {
			k := m.airKMin + i
			mags[i] = math.Pow(10, -airAttnDbWithPerM(m.airPerM[k], dist, airScale, comp)/20)
		}
		pow := evalRowsResp(m.airRows, m.airKMin, mags, dstResp)
		// DC 正規化(sum = H_unnorm(0))を低域ビンで近似(tail は < 1e-4)
		dcSum := 0.0
		wSum := 0.0
		for k := 0; k < m.airDCBins; k++ {
			wk := m.airDCWt[k]
			wSum += wk
			var mk float64
			if k >= m.airKMin && k <= m.airKMax {
				mk = mags[k-m.airKMin]
			} else {
				mk = math.Pow(10, -airAttnDbWithPerM(m.airPerM[k], dist, airScale, comp)/20)
			}
			dcSum += wk * mk
		}
		if wSum > 0 {
			dc := dcSum / wSum
			if dc > 0 {
				invDC := 1.0 / dc
				pow *= invDC * invDC
				for i := range dstResp {
					dstResp[i] *= invDC
				}
			}
		}
		if math.IsNaN(pow) || math.IsInf(pow, 0) || pow < 0 {
			clear(dstResp)
			return 0
		}
		return pow
	}

	// 指向性あり(dirTaps=321, normDC=false)
	mags := ws.mags[:m.numBins]
	if m.detailed {
		ws.elems = buildDetailedElemsWithPoses(ws.elems, m.elemPoses, dist, rolloff, hDeg, vDeg, m.dir)
		refDist := detailedArrayRefDistM(m.dir.ArrayLengthM)
		headroom := detailedArrayBoundHeadroom(dist, refDist, hDeg, vDeg, m.dir)
		m.evalDetailedRangeFast(ws.elems, ws)

		// 3本の prefix sum を ws.sumRe, ws.sumIm, ws.sumSq に再利用して確保ゼロにする
		numRaw := m.numRaw
		pPow := ws.sumRe[:numRaw+1]
		pRms := ws.sumIm[:numRaw+1]
		pHorn := ws.sumSq[:numRaw+1]
		pPow[0], pRms[0], pHorn[0] = 0, 0, 0
		for j := 0; j < numRaw; j++ {
			pPow[j+1] = pPow[j] + ws.powRaw[j]
			pRms[j+1] = pRms[j] + ws.rmsRaw[j]
			pHorn[j+1] = pHorn[j] + ws.hornRaw[j]
		}
		for i := 0; i < m.numBins; i++ {
			k := m.kMin + i
			var mag, rms, horn float64
			if k == 0 {
				mag = math.Sqrt(math.Max(ws.powRaw[0], 0))
				rms = math.Sqrt(math.Max(ws.rmsRaw[0], 0))
				horn = math.Sqrt(math.Max(ws.hornRaw[0], 0))
			} else {
				mag = m.smoothAt(pPow, i)
				rms = m.smoothAt(pRms, i)
				horn = m.smoothAt(pHorn, i)
			}
			g := finalizeDetailedGain(mag, rms, horn, m.refSmooth[i], m.refRmsSmooth[i], headroom)
			if airOn {
				g *= math.Pow(10, -airAttnDbWithPerM(m.airPerM[k], dist, airScale, comp)/20)
			}
			mags[i] = g
		}
	} else {
		hRad := math.Mod(hDeg+540, 360) - 180
		hRad *= math.Pi / 180
		vRad := math.Min(math.Max(vDeg, -90), 90) * math.Pi / 180
		patH := hornPatternFactor(hRad, m.halfH)
		patV := hornPatternFactor(vRad, m.halfV)
		cosV := math.Cos(vRad)
		if cosV < 0 {
			cosV = 0
		}
		dropH := cosV * (1 - patH)
		dropV := 1 - patV
		useArray := m.dir.Mode == DirectivityLineArray && m.dir.ArrayElements > 1 && m.dir.ArrayLengthM > 0

		for i := 0; i < m.numBins; i++ {
			k := m.kMin + i
			gh := 1 - m.tH[k]*dropH
			var gv float64
			if useArray {
				gv = arrayVertFactor(float64(k)*m.df, vRad, m.dir, m.halfV)
			} else {
				gv = 1 - m.tV[k]*dropV
			}
			g := math.Max(gh*gv, directivityFloor)
			if airOn {
				g *= math.Pow(10, -airAttnDbWithPerM(m.airPerM[k], dist, airScale, comp)/20)
			}
			mags[i] = g
		}
	}
	pow := evalRowsResp(m.dirRows, m.kMin, mags, dstResp)
	if math.IsNaN(pow) || math.IsInf(pow, 0) || pow < 0 {
		clear(dstResp)
		return 0
	}
	return pow
}

// GainBandPower は距離減衰 Gain^2 を含む 1/3 オクターブ帯域平均パワー g_i^2 を返す。
func (m *DirectBandModel) GainBandPower(dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64, ws *DirectBandWorkspace) float64 {
	gd := Gain(dist, rolloff)
	return gd * gd * m.FilterBandPower(dist, rolloff, airScale, comp, hDeg, vDeg, ws)
}
