package spatial

import "math"

// PAスピーカーの向き・周波数依存指向性・簡易ラインアレイ。
//
// 座標系:
//   - ステージ中央が原点、x 右、y 客席側、z 高さ。
//   - SpeakerAim.YawDeg = 0 で客席側(+y)を向き、上から見て右回りが正(Listener.YawDeg と同じ回転方向)。
//   - SpeakerAim.TiltDeg = 0 で水平、負で下向き(客席へ向ける)、正で上向き。
const (
	DirectivityOmni              = "omni"
	DirectivityHorn              = "horn"
	DirectivityLineArray         = "line-array"
	DirectivityLineArrayDetailed = "line-array-detailed"

	// directivityFloorDb は背面・側面での最低ゲイン(回折・漏れ込みで完全な無音にはならない)。
	directivityFloorDb = -24.0
	directivityFloor   = 0.06309573444801933 // 10^(-24/20)
	// ホーン/キャビネットが無指向から指向性へ遷移する中心周波数(Hz)。
	hornHorizTransHz = 350.0
	hornVertTransHz  = 450.0
	// dirTaps は指向性を含む線形位相FIRのタップ数。
	// 最大のHRIR長(synthetic / brown-duda の 192 タップ)と畳み込んでも 512 以下に収まる最大の奇数(192 + 321 - 1 = 512)。
	dirTaps = 321

	// detailedArrayMinDistM は超近接時の発散を防ぐ素子-受音点・中心-受音点の最小距離(m)。
	detailedArrayMinDistM = 0.05
	// detailedArraySmoothHalfRatio は 1/3 オクターブ帯域平滑化の片側比 2^(1/6)。
	detailedArraySmoothHalfRatio = 1.122462048309373
	// detailedArrayMinRef は基準化分母の下限(大スプレイ・高域での過剰ブースト防止)。
	detailedArrayMinRef = 0.2
)

// SpeakerAim はスピーカーの向き(度)。
type SpeakerAim struct {
	YawDeg  float64 // 0 = +y(客席側)、正で上から見て右回り
	TiltDeg float64 // 0 = 水平、負で下向き、正で上向き
}

// DirectivityParams は PA の指向性・簡易ラインアレイ・詳細ラインアレイの設定。
type DirectivityParams struct {
	Mode          string  // "omni" / "horn" / "line-array" / "line-array-detailed"
	HorizDeg      float64 // 水平 -6 dB 全幅(度)
	VertDeg       float64 // 単一ユニット垂直 -6 dB 全幅(度)
	ArrayElements int     // ラインアレイの素子数(1〜16)
	ArrayLengthM  float64 // ラインアレイ全長(m)
	ArraySplayDeg float64 // ラインアレイ全体の垂直スプレイ角(度)
}

// Active は指向性処理が有効か("omni" または空なら false)。
func (p DirectivityParams) Active() bool {
	return p.Mode == DirectivityHorn || p.Mode == DirectivityLineArray || p.Mode == DirectivityLineArrayDetailed
}

// detailedArrayActive は詳細ラインアレイ(2素子以上・正の全長)として計算するかを返す。
func detailedArrayActive(p DirectivityParams) bool {
	return p.Mode == DirectivityLineArrayDetailed &&
		p.ArrayElements > 1 &&
		!math.IsNaN(p.ArrayLengthM) && !math.IsInf(p.ArrayLengthM, 0) &&
		p.ArrayLengthM > 0
}

func finiteOr(x, def float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return def
	}
	return x
}

func detailedArrayRefDistM(lengthM float64) float64 {
	return math.Max(RefDistanceM, 4*math.Max(finiteOr(lengthM, 0), 0))
}

// speakerBasis はスピーカーの向きから前・右・上の単位ベクトルを返す。
func speakerBasis(aim SpeakerAim) (fwd, right, up [3]float64) {
	yaw := aim.YawDeg * math.Pi / 180
	tilt := aim.TiltDeg * math.Pi / 180
	cy, sy := math.Cos(yaw), math.Sin(yaw)
	ct, st := math.Cos(tilt), math.Sin(tilt)
	// 上から見て +y(客席側) から右回りに yaw 回転すると (-sin yaw, cos yaw)
	fwd = [3]float64{-sy * ct, cy * ct, st}
	right = [3]float64{-cy, -sy, 0}
	up = [3]float64{sy * st, -cy * st, ct} // fwd × right
	return
}

// SpeakerLocalAngles はスピーカー位置 (sx,sy,sz)・向き aim から見た点 (tx,ty,tz) の
// 軸外し水平角 hDeg(度、-180〜180)と垂直角 vDeg(度、-90〜90)を返す。正面は (0, 0)。
func SpeakerLocalAngles(sx, sy, sz float64, aim SpeakerAim, tx, ty, tz float64) (hDeg, vDeg float64) {
	dx, dy, dz := tx-sx, ty-sy, tz-sz
	fwd, right, up := speakerBasis(aim)
	lf := dx*fwd[0] + dy*fwd[1] + dz*fwd[2]
	lr := dx*right[0] + dy*right[1] + dz*right[2]
	lu := dx*up[0] + dy*up[1] + dz*up[2]
	hDeg = math.Atan2(lr, lf) * 180 / math.Pi
	vDeg = math.Atan2(lu, math.Hypot(lf, lr)) * 180 / math.Pi
	return
}

// clampBeamRad は -6 dB 全幅(度)から片側半角(ラジアン)を安全に求める。
func clampBeamRad(deg float64) float64 {
	return math.Min(math.Max(deg, 15), 170) * 0.5 * math.Pi / 180
}

// hornPatternFactor は周波数非依存の単一ホーン角度減衰係数(0〜1)。
// raised-cosine を累乗して theta = halfRad でちょうど 0.5(-6 dB)にする。
func hornPatternFactor(thetaRad, halfRad float64) float64 {
	c := math.Max(math.Abs(math.Cos(thetaRad*0.5)), 1e-6)
	ch := math.Min(math.Max(math.Cos(halfRad*0.5), 1e-6), 0.999999)
	exp := -1.0 / math.Log2(ch) // c^exp = 0.5 at theta = halfRad
	return math.Pow(c, exp)
}

// hornAxisGain は周波数 f(Hz) と軸外し角 thetaRad での単一ホーン軸の振幅ゲイン(0〜1)。
// 低域は無指向へ近づき、高域ほど -6 dB 半角 halfRad の指向性へ収束する。
func hornAxisGain(f, thetaRad, halfRad, transHz float64) float64 {
	// 0〜1 の遷移係数(f = transHz で約 0.71)
	t := 0.0
	if f > 0 {
		t = f / math.Hypot(f, transHz)
	}
	pat := hornPatternFactor(thetaRad, halfRad)
	// 低域側は無指向(1.0)とブレンド
	return (1-t)*1.0 + t*pat
}

// detailedElem は詳細ラインアレイの1素子分の周波数非依存な幾何・指向性係数。
type detailedElem struct {
	pf, pu       float64 // ローカル座標での位置(m): pf=前方(弧の上下端は負で後退), pu=上方向
	alphaRad     float64 // ローカルピッチ角(rad): 正で上向き、負で下向き
	distM        float64 // 素子中心から受音点までの実距離(m、安全下限クランプ済み)
	delayDiffSec float64 // 中心距離からの伝搬時間差 (distM - distCenter) / SpeedOfSound
	sincCoeff    float64 // 素子垂直開口 sinc(f * sincCoeff) の係数: π * (L/N) * sin(vElem) / c
	weight       float64 // (Gain(distM, rolloff) / Gain(distCenter, rolloff)) / N
	dropH        float64 // cos(v) * (1 - patH)
	dropV        float64 // 1 - patV
}

// buildDetailedElems はローカル座標系の上下対称な円弧に N 個の素子中心を配置し、
// 受音点(中心距離 dist、水平角 hDeg、垂直角 vDeg)に対する各素子の幾何と指向性係数を前計算する。
func buildDetailedElems(dist, rolloff, hDeg, vDeg float64, p DirectivityParams) []detailedElem {
	n := p.ArrayElements
	if n < 1 {
		n = 1
	}
	lengthM := math.Max(finiteOr(p.ArrayLengthM, 0), 0)
	splayDeg := math.Min(math.Max(finiteOr(p.ArraySplayDeg, 0), 0), 170)
	splayRad := splayDeg * math.Pi / 180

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
	elems := make([]detailedElem, n)
	for i := 0; i < n; i++ {
		u := (float64(i)+0.5)*invN - 0.5
		alpha := u * splayRad
		ca, sa := math.Cos(alpha), math.Sin(alpha)
		var pf, pu float64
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

// evalDetailedPowAt は前計算済み素子群を用いて周波数 f(Hz) での複素和パワー、
// 開口sinc込みの非コヒーレント素子RMSパワー、ホーン指向性のみの素子RMSパワーを返す。
func evalDetailedPowAt(f float64, elems []detailedElem) (cohPow, rmsPow, hornRmsPow float64) {
	var tH, tV float64
	if f > 0 {
		tH = f / math.Hypot(f, hornHorizTransHz)
		tV = f / math.Hypot(f, hornVertTransHz)
	}
	return evalDetailedPowAtWithT(f, tH, tV, elems)
}

// smoothPowerOctave は線形周波数ビンのパワー列を 1/3 オクターブ幅で RMS 平滑化する。
func smoothPowerOctave(power []float64) []float64 {
	numBins := len(power)
	prefix := make([]float64, numBins+1)
	for k, p := range power {
		prefix[k+1] = prefix[k] + p
	}
	out := make([]float64, numBins)
	for k := 0; k < numBins; k++ {
		if k == 0 {
			out[k] = math.Sqrt(math.Max(power[0], 0))
			continue
		}
		lo := int(math.Floor(float64(k) / detailedArraySmoothHalfRatio))
		hi := int(math.Ceil(float64(k) * detailedArraySmoothHalfRatio))
		if lo < 0 {
			lo = 0
		}
		if hi >= numBins {
			hi = numBins - 1
		}
		avg := (prefix[hi+1] - prefix[lo]) / float64(hi-lo+1)
		out[k] = math.Sqrt(math.Max(avg, 0))
	}
	return out
}

// detailedArrayBoundHeadroom は基準距離 refDist より遠方での詳細ラインアレイの
// コヒーレント強め合いを保つため、従来の上限 bound に掛ける余裕係数(1.0〜2.0)を返す。
// 基準距離以内・後方(|h|>=90°)・極(|v|>=90°)では 1.0 を返し、複素和自体はブーストしない。
func detailedArrayBoundHeadroom(dist, refDist, hDeg, vDeg float64, p DirectivityParams) float64 {
	distSafe := math.Max(finiteOr(dist, RefDistanceM), detailedArrayMinDistM)
	if refDist <= 0 || math.IsNaN(refDist) || math.IsInf(refDist, 0) || distSafe <= refDist {
		return 1.0
	}
	ratio := math.Min(math.Max(math.Sqrt(distSafe/refDist), 1.0), 2.0)
	if ratio <= 1.0 {
		return 1.0
	}
	hWrap := math.Mod(finiteOr(hDeg, 0), 360)
	if hWrap > 180 {
		hWrap -= 360
	} else if hWrap < -180 {
		hWrap += 360
	}
	hRad := hWrap * math.Pi / 180
	vDegClamped := math.Min(math.Max(finiteOr(vDeg, 0), -90), 90)
	if math.Abs(hWrap) >= 90 || math.Abs(vDegClamped) >= 90 {
		return 1.0
	}
	vRad := vDegClamped * math.Pi / 180
	cosH := math.Cos(hRad)
	cosV := math.Cos(vRad)
	if cosH <= 0 || cosV <= 0 {
		return 1.0
	}
	halfH := clampBeamRad(finiteOr(p.HorizDeg, 90))
	halfV := clampBeamRad(finiteOr(p.VertDeg, 60))
	patH := hornPatternFactor(hRad, halfH)
	patV := hornPatternFactor(vRad, halfV)
	// 余裕分は高域ホーンパターンと cosH*cosV で滑らかに落とし、後方・極は余裕 0 とする。
	return 1.0 + (ratio-1.0)*cosH*cosV*patH*patV
}

// finalizeDetailedGain は単一周波数・スペクトルの両経路で共通の基準化・上限緩和・クランプ処理。
func finalizeDetailedGain(mag, rmsElem, hornRms, ref, refRms, headroom float64) float64 {
	refSafe := math.Max(ref, detailedArrayMinRef)
	refRmsSafe := math.Max(refRms, detailedArrayMinRef)
	bound := math.Min(hornRms, rmsElem/refRmsSafe) * headroom
	return clampDetailedGain(mag/refSafe, bound)
}

func clampDetailedGain(mag, rmsElem float64) float64 {
	if math.IsNaN(mag) || math.IsInf(mag, 0) {
		return directivityFloor
	}
	if mag > rmsElem {
		mag = rmsElem
	}
	if mag < directivityFloor {
		mag = directivityFloor
	}
	if mag > MaxGain {
		mag = MaxGain
	}
	return mag
}

const detailedSmoothSamples = 7

// detailedArrayRef は詳細ラインアレイの基準距離(refDist, rolloff=0, h=0, v=0)での
// 平滑化済み基準値を前計算したもの。格子点・スピーカー位置に依らないので再利用できる。
type detailedArrayRef struct {
	refDist float64
	freqs   [detailedSmoothSamples]float64
	tH, tV  [detailedSmoothSamples]float64
	ref     float64
	refRms  float64
}

func newDetailedArrayRef(f float64, p DirectivityParams) detailedArrayRef {
	r := detailedArrayRef{refDist: detailedArrayRefDistM(p.ArrayLengthM)}
	refElems := buildDetailedElems(r.refDist, 0, 0, 0, p)
	if f <= 0 {
		r0, refRmsP0, _ := evalDetailedPowAt(0, refElems)
		r.ref = math.Sqrt(r0)
		r.refRms = math.Sqrt(refRmsP0)
		return r
	}
	fLo := f / detailedArraySmoothHalfRatio
	logSpan := math.Log(detailedArraySmoothHalfRatio * detailedArraySmoothHalfRatio)
	var sumRefP, sumRefRmsP float64
	for i := 0; i < detailedSmoothSamples; i++ {
		fi := fLo * math.Exp(logSpan*float64(i)/float64(detailedSmoothSamples-1))
		r.freqs[i] = fi
		r.tH[i] = fi / math.Hypot(fi, hornHorizTransHz)
		r.tV[i] = fi / math.Hypot(fi, hornVertTransHz)
		rp, refRmsP, _ := evalDetailedPowAt(fi, refElems)
		sumRefP += rp
		sumRefRmsP += refRmsP
	}
	r.ref = math.Sqrt(sumRefP / detailedSmoothSamples)
	r.refRms = math.Sqrt(sumRefRmsP / detailedSmoothSamples)
	return r
}

// detailedArrayGainAt は単一周波数 f(Hz) における詳細ラインアレイの平滑化・基準化済みゲインを返す。
func detailedArrayGainAt(f, dist, rolloff, hDeg, vDeg float64, p DirectivityParams) float64 {
	if !detailedArrayActive(p) {
		horn := p
		horn.Mode = DirectivityHorn
		return DirectivityGain(f, hDeg, vDeg, horn)
	}
	ref := newDetailedArrayRef(f, p)
	return detailedArrayGainAtWithRef(f, dist, rolloff, hDeg, vDeg, p, &ref)
}

func detailedArrayGainAtWithRef(f, dist, rolloff, hDeg, vDeg float64, p DirectivityParams, ref *detailedArrayRef) float64 {
	elems := buildDetailedElems(dist, rolloff, hDeg, vDeg, p)
	headroom := detailedArrayBoundHeadroom(dist, ref.refDist, hDeg, vDeg, p)
	if f <= 0 {
		p0, rmsP0, hornP0 := evalDetailedPowAt(0, elems)
		return finalizeDetailedGain(math.Sqrt(p0), math.Sqrt(rmsP0), math.Sqrt(hornP0), ref.ref, ref.refRms, headroom)
	}
	// 1/3 オクターブ帯域内の対数等間隔サンプルで帯域平滑化(DetailedArraySpectrum と整合)
	var sumP, sumRmsP, sumHornP float64
	for i := 0; i < detailedSmoothSamples; i++ {
		cp, rmsP, hornP := evalDetailedPowAtWithT(ref.freqs[i], ref.tH[i], ref.tV[i], elems)
		sumP += cp
		sumRmsP += rmsP
		sumHornP += hornP
	}
	mag := math.Sqrt(sumP / detailedSmoothSamples)
	rmsElem := math.Sqrt(sumRmsP / detailedSmoothSamples)
	hornRms := math.Sqrt(sumHornP / detailedSmoothSamples)
	return finalizeDetailedGain(mag, rmsElem, hornRms, ref.ref, ref.refRms, headroom)
}

func evalDetailedPowAtWithT(f, tH, tV float64, elems []detailedElem) (cohPow, rmsPow, hornRmsPow float64) {
	twoPiF := 2 * math.Pi * f
	var sumRe, sumIm, sumSq, sumHornSq float64
	for _, e := range elems {
		gh := 1 - tH*e.dropH
		gv := 1 - tV*e.dropV
		gHorn := math.Max(gh*gv, directivityFloor) * e.weight
		sumHornSq += gHorn * gHorn
		ap := 1.0
		if x := f * e.sincCoeff; math.Abs(x) > 1e-6 {
			ap = math.Sin(x) / x
		}
		g := gHorn * ap
		sumSq += g * g
		phi := -twoPiF * e.delayDiffSec
		s, c := math.Sincos(phi)
		sumRe += g * c
		sumIm += g * s
	}
	invScale := float64(len(elems))
	cohPow = sumRe*sumRe + sumIm*sumIm
	rmsPow = sumSq * invScale
	hornRmsPow = sumHornSq * invScale
	return cohPow, rmsPow, hornRmsPow
}

// DetailedArraySpectrum は 0〜Nyquist の numBins 個の周波数ビンにおける PA 指向性ゲインを返す。
// line-array-detailed かつ 2 素子以上・正の全長のとき、素子幾何を1回だけ計算してから
// 各周波数ビンの複素和(音速 343 m/s の伝搬位相差・個別向き・相対距離減衰・素子開口 sinc)を求め、
// 1/3 オクターブ帯域平滑化・基準化・安全下限/上限を適用する。
// N<=1 または全長<=0 のときは単一ホーンと同一の応答を返す。
func DetailedArraySpectrum(dist, rolloff, hDeg, vDeg float64, p DirectivityParams, sr, numBins int) []float64 {
	if numBins <= 0 || sr <= 0 {
		return nil
	}
	out := make([]float64, numBins)
	df := 0.0
	if numBins > 1 {
		df = float64(sr) / float64(2*(numBins-1))
	}
	if !detailedArrayActive(p) {
		fallback := p
		if p.Mode == DirectivityLineArrayDetailed {
			fallback.Mode = DirectivityHorn
		}
		for k := 0; k < numBins; k++ {
			out[k] = DirectivityGain(float64(k)*df, hDeg, vDeg, fallback)
		}
		return out
	}

	refDist := detailedArrayRefDistM(p.ArrayLengthM)
	elems := buildDetailedElems(dist, rolloff, hDeg, vDeg, p)
	refElems := buildDetailedElems(refDist, 0, 0, 0, p)
	headroom := detailedArrayBoundHeadroom(dist, refDist, hDeg, vDeg, p)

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
	magSmooth := smoothPowerOctave(powRaw)
	rmsSmooth := smoothPowerOctave(rmsPow)
	hornSmooth := smoothPowerOctave(hornPow)
	refSmooth := smoothPowerOctave(refPow)
	refRmsSmooth := smoothPowerOctave(refRmsPow)
	for k := 0; k < numBins; k++ {
		out[k] = finalizeDetailedGain(magSmooth[k], rmsSmooth[k], hornSmooth[k], refSmooth[k], refRmsSmooth[k], headroom)
	}
	return out
}

// arrayVertFactor は簡易ラインアレイの垂直方向の振幅係数(正面=1.0)。
// 近傍場の干渉・グレーティングローブや櫛歯ノッチを出さない滑らかな扇形モデル:
//   - ±splay/2 の内側はおおむね平坦(1.0)
//   - 外側は、全長 L(および湾曲時のフレネル実効長 L_eff)と素子数 n・単一素子の垂直角 halfV から決まる
//     -6 dB 半角 halfEdge で滑らかに減衰する
//   - 低域は単一ホーンと同じく hornVertTransHz 付近で無指向へ近づく
func arrayVertFactor(f, vRad float64, p DirectivityParams, halfV float64) float64 {
	n := p.ArrayElements
	if n <= 1 || p.ArrayLengthM <= 0 {
		return hornAxisGain(f, vRad, halfV, hornVertTransHz)
	}
	if f <= 0 {
		return 1.0
	}
	splayDeg := math.Min(math.Max(p.ArraySplayDeg, 0), 170)
	halfSplay := splayDeg * 0.5 * math.Pi / 180
	excess := math.Abs(vRad) - halfSplay
	if excess <= 0 {
		return 1.0
	}

	// 連続線音源の -6 dB 半角: sinc(π L sinθ / λ) = 0.5 → sinθ ≈ 0.603 λ / L。
	// スプレイで湾曲している場合は実効開口長 L_eff = min(L, sqrt(λ * L / splayRad)) を使う
	// (直線 splay=0 では L_eff = L となり連続的に遷移する)。
	lambda := SpeedOfSound / f
	effLen := p.ArrayLengthM
	if splayRad := halfSplay * 2; splayRad > 0 {
		effLen = math.Min(effLen, math.Sqrt(lambda*p.ArrayLengthM/splayRad))
	}
	halfLine := math.Pi * 0.5
	if sinHalf := 0.603 * lambda / effLen; sinHalf < 1 {
		halfLine = math.Asin(sinHalf)
	}
	if halfLine > halfV {
		halfLine = halfV
	}

	// 素子数 n が増えるほど単一素子の半角 halfV から連続線音源の半角 halfLine へ寄せる。
	couple := float64(n-1) / float64(n)
	halfEdge := (1-couple)*halfV + couple*halfLine

	// raised-cosine の累乗で excess = halfEdge のときちょうど 0.5(-6 dB)にする。
	// 1 - cos(x) = 2*sin^2(x/2) を使い、halfEdge が小さい場合も桁落ちしないようにする。
	logCos := func(theta float64) float64 {
		s := math.Sin(theta * 0.25)
		return math.Log1p(-2 * s * s)
	}
	lc := logCos(excess)
	lh := logCos(halfEdge)
	pat := 0.0
	if lh < 0 {
		pat = math.Exp(-math.Ln2 * (lc / lh))
	}
	t := f / math.Hypot(f, hornVertTransHz)
	return (1-t)*1.0 + t*pat
}

// DirectivityGain は周波数 f(Hz)・軸外し角 (hDeg, vDeg) での PA 指向性ゲイン(線形、directivityFloor〜1.0)。
// line-array-detailed の場合は基準距離での平滑化・基準化済みゲインを返す(有限距離の計算は
// DetailedArraySpectrum / CombineFIRs / DirectStream を使用する)。
func DirectivityGain(f, hDeg, vDeg float64, p DirectivityParams) float64 {
	if !p.Active() {
		return 1.0
	}
	if p.Mode == DirectivityLineArrayDetailed {
		if detailedArrayActive(p) {
			return detailedArrayGainAt(f, detailedArrayRefDistM(p.ArrayLengthM), 1.0, hDeg, vDeg, p)
		}
		p.Mode = DirectivityHorn
	}
	hRad := math.Mod(hDeg+540, 360) - 180
	hRad *= math.Pi / 180
	vRad := math.Min(math.Max(vDeg, -90), 90) * math.Pi / 180
	halfH := clampBeamRad(p.HorizDeg)
	halfV := clampBeamRad(p.VertDeg)

	gh := hornAxisGain(f, hRad, halfH, hornHorizTransHz)
	// 真上・真下(±90°)では水平角が不定で 0°↔180° に跳ぶため、cos(v) で水平の寄与を弱めて連続にする。
	cosV := math.Cos(vRad)
	if cosV < 0 {
		cosV = 0
	}
	gh = 1 - cosV*(1-gh)

	var gv float64
	if p.Mode == DirectivityLineArray && p.ArrayElements > 1 && p.ArrayLengthM > 0 {
		gv = arrayVertFactor(f, vRad, p, halfV)
	} else {
		gv = hornAxisGain(f, vRad, halfV, hornVertTransHz)
	}
	return math.Max(gh*gv, directivityFloor)
}

// DirectivityAttnDb は周波数 f(Hz)・軸外し角 (hDeg, vDeg) での減衰量(dB、0以上)。
func DirectivityAttnDb(f, hDeg, vDeg float64, p DirectivityParams) float64 {
	if !p.Active() {
		return 0
	}
	return -20 * math.Log10(DirectivityGain(f, hDeg, vDeg, p))
}

// DirectivityFIR は PA 指向性を表す線形位相FIR(長さ dirTaps、群遅延 (dirTaps-1)/2)。
// 無指向("omni")のときは nil。指向性の低域減衰をそのまま反映するため、直流正規化は行わない。
func DirectivityFIR(hDeg, vDeg float64, p DirectivityParams, sr int) []float32 {
	if !p.Active() {
		return nil
	}
	if p.Mode == DirectivityLineArrayDetailed {
		return combineFIRsWithRolloff(detailedArrayRefDistM(p.ArrayLengthM), 1.0, 0, AirComp{}, hDeg, vDeg, p, sr)
	}
	return designFIR(sr, dirTaps, false, func(f float64) float64 {
		return DirectivityAttnDb(f, hDeg, vDeg, p)
	})
}

// CombineFIRs は空気吸収(＋FOH補正)と PA 指向性を1本の線形位相FIRにまとめる。
// どちらも無効なら nil(従来経路とビット一致)。指向性が無効なときは空気吸収FIR(長さ airTaps)とビット一致。
// 指向性が有効なときは長さ dirTaps、直流正規化なし(群遅延 (dirTaps-1)/2)。
// 空気吸収が無効でも指向性が有効な場合は指向性だけのFIRを返す。
func CombineFIRs(dist, airScale float64, comp AirComp, hDeg, vDeg float64, dir DirectivityParams, sr int) []float32 {
	return combineFIRsWithRolloff(dist, 1.0, airScale, comp, hDeg, vDeg, dir, sr)
}

// combineAttnDb は空気吸収(＋FOH補正)と非詳細モードの PA 指向性の合計減衰(dB)を返す。
func combineAttnDb(f, dist, airScale float64, comp AirComp, hDeg, vDeg float64, dir DirectivityParams) float64 {
	attn := airAttnDb(f, dist, airScale, comp)
	if dir.Active() {
		attn += DirectivityAttnDb(f, hDeg, vDeg, dir)
	}
	return attn
}

// DirectGainModel は固定の周波数 f・指向性設定に対する direct フィルタ振幅評価器。
// line-array-detailed の基準値計算を複数の格子点・スピーカー間で再利用する。
type DirectGainModel struct {
	f        float64
	dir      DirectivityParams
	detailed bool
	ref      detailedArrayRef
	airPerM  float64 // AirAbsorptionDbPerM(f) を前計算
}

// NewDirectGainModel は周波数 f(Hz) と指向性設定 dir の評価器を返す。
func NewDirectGainModel(f float64, dir DirectivityParams) DirectGainModel {
	m := DirectGainModel{
		f:       f,
		dir:     dir,
		airPerM: AirAbsorptionDbPerM(f),
	}
	if dir.Mode == DirectivityLineArrayDetailed {
		if detailedArrayActive(dir) {
			m.detailed = true
			m.ref = newDetailedArrayRef(f, dir)
		} else {
			m.dir.Mode = DirectivityHorn
		}
	}
	return m
}

// FilterGain は combineFIRsWithRolloff の設計目標(HRIR と距離減衰 Gain を除く振幅)を返す。
func (m *DirectGainModel) FilterGain(dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64) float64 {
	airOn := dist > 0 && airScale > 0
	var mag float64
	if m.detailed {
		mag = detailedArrayGainAtWithRef(m.f, dist, rolloff, hDeg, vDeg, m.dir, &m.ref)
		if airOn {
			mag *= math.Pow(10, -airAttnDbWithPerM(m.airPerM, dist, airScale, comp)/20)
		}
	} else {
		if !airOn && !m.dir.Active() {
			return 1.0
		}
		attn := airAttnDbWithPerM(m.airPerM, dist, airScale, comp)
		if m.dir.Active() {
			attn += DirectivityAttnDb(m.f, hDeg, vDeg, m.dir)
		}
		mag = math.Pow(10, -attn/20)
	}
	if math.IsNaN(mag) || math.IsInf(mag, 0) || mag < 0 {
		return 0
	}
	return mag
}

// GainAt は NewDirectStream が掛ける振幅(HRIR を除く全部: 距離減衰 Gain × 空気吸収・FOH補正 × PA指向性)を返す。
func (m *DirectGainModel) GainAt(dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64) float64 {
	g := Gain(dist, rolloff) * m.FilterGain(dist, rolloff, airScale, comp, hDeg, vDeg)
	if math.IsNaN(g) || math.IsInf(g, 0) || g < 0 {
		return 0
	}
	return g
}

// DirectFilterGain は周波数 f(Hz) における combineFIRsWithRolloff の設計目標(HRIR と距離減衰 Gain を除く振幅)を返す。
func DirectFilterGain(f, dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64, dir DirectivityParams) float64 {
	m := NewDirectGainModel(f, dir)
	return m.FilterGain(dist, rolloff, airScale, comp, hDeg, vDeg)
}

// combineFIRsWithRolloff は距離減衰指数 rolloff を指定して空気吸収(＋FOH補正)と PA 指向性を
// 1本の線形位相FIRにまとめる。line-array-detailed 以外のモードは従来とビット一致。
func combineFIRsWithRolloff(dist, rolloff, airScale float64, comp AirComp, hDeg, vDeg float64, dir DirectivityParams, sr int) []float32 {
	airOn := dist > 0 && airScale > 0
	dirOn := dir.Active()
	if !airOn && !dirOn {
		return nil
	}
	if !dirOn {
		// 従来どおりの空気吸収(＋補正)FIRとビット一致
		return AirFIRComp(dist, airScale, comp, sr)
	}
	if dir.Mode == DirectivityLineArrayDetailed {
		if !detailedArrayActive(dir) {
			// N<=1 または全長<=0 は単一ホーンとビット一致
			dir.Mode = DirectivityHorn
		} else {
			gains := DetailedArraySpectrum(dist, rolloff, hDeg, vDeg, dir, sr, airGrid/2+1)
			return designFIRMag(sr, dirTaps, false, func(k int, f float64) float64 {
				mag := gains[k]
				if airOn {
					mag *= math.Pow(10, -airAttnDb(f, dist, airScale, comp)/20)
				}
				return mag
			})
		}
	}
	return designFIR(sr, dirTaps, false, func(f float64) float64 {
		return combineAttnDb(f, dist, airScale, comp, hDeg, vDeg, dir)
	})
}
