package spatial

import "math"

// PAスピーカーの向き・周波数依存指向性・簡易ラインアレイ。
//
// 座標系:
//   - ステージ中央が原点、x 右、y 客席側、z 高さ。
//   - SpeakerAim.YawDeg = 0 で客席側(+y)を向き、上から見て右回りが正(Listener.YawDeg と同じ回転方向)。
//   - SpeakerAim.TiltDeg = 0 で水平、負で下向き(客席へ向ける)、正で上向き。
const (
	DirectivityOmni      = "omni"
	DirectivityHorn      = "horn"
	DirectivityLineArray = "line-array"

	// directivityFloorDb は背面・側面での最低ゲイン(回折・漏れ込みで完全な無音にはならない)。
	directivityFloorDb = -24.0
	directivityFloor   = 0.06309573444801933 // 10^(-24/20)
	// ホーン/キャビネットが無指向から指向性へ遷移する中心周波数(Hz)。
	hornHorizTransHz = 350.0
	hornVertTransHz  = 450.0
	// dirTaps は指向性を含む線形位相FIRのタップ数。
	// 最大のHRIR長(synthetic / brown-duda の 192 タップ)と畳み込んでも 512 以下に収まる最大の奇数(192 + 321 - 1 = 512)。
	dirTaps = 321
)

// SpeakerAim はスピーカーの向き(度)。
type SpeakerAim struct {
	YawDeg  float64 // 0 = +y(客席側)、正で上から見て右回り
	TiltDeg float64 // 0 = 水平、負で下向き、正で上向き
}

// DirectivityParams は PA の指向性・簡易ラインアレイの設定。
type DirectivityParams struct {
	Mode          string  // "omni" / "horn" / "line-array"
	HorizDeg      float64 // 水平 -6 dB 全幅(度)
	VertDeg       float64 // 単一ユニット垂直 -6 dB 全幅(度)
	ArrayElements int     // 簡易ラインアレイの素子数(1〜16)
	ArrayLengthM  float64 // ラインアレイ全長(m)
	ArraySplayDeg float64 // ラインアレイ全体の垂直スプレイ角(度)
}

// Active は指向性処理が有効か("omni" または空なら false)。
func (p DirectivityParams) Active() bool {
	return p.Mode == DirectivityHorn || p.Mode == DirectivityLineArray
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

// hornAxisGain は周波数 f(Hz) と軸外し角 thetaRad での単一ホーン軸の振幅ゲイン(0〜1)。
// 低域は無指向へ近づき、高域ほど -6 dB 半角 halfRad の指向性へ収束する。
func hornAxisGain(f, thetaRad, halfRad, transHz float64) float64 {
	// 0〜1 の遷移係数(f = transHz で約 0.71)
	t := 0.0
	if f > 0 {
		t = f / math.Hypot(f, transHz)
	}
	// raised-cosine を累乗して theta = halfRad でちょうど 0.5(-6 dB)にする
	c := math.Max(math.Abs(math.Cos(thetaRad*0.5)), 1e-6)
	ch := math.Min(math.Max(math.Cos(halfRad*0.5), 1e-6), 0.999999)
	exp := -1.0 / math.Log2(ch) // c^exp = 0.5 at theta = halfRad
	pat := math.Pow(c, exp)
	// 低域側は無指向(1.0)とブレンド
	return (1-t)*1.0 + t*pat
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
func DirectivityGain(f, hDeg, vDeg float64, p DirectivityParams) float64 {
	if !p.Active() {
		return 1.0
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
	return designFIR(sr, dirTaps, false, func(f float64) float64 {
		return DirectivityAttnDb(f, hDeg, vDeg, p)
	})
}

// CombineFIRs は空気吸収(＋FOH補正)と PA 指向性を1本の線形位相FIRにまとめる。
// どちらも無効なら nil(従来経路とビット一致)。指向性が無効なときは空気吸収FIR(長さ airTaps)とビット一致。
// 指向性が有効なときは長さ dirTaps、直流正規化なし(群遅延 (dirTaps-1)/2)。
// 空気吸収が無効でも指向性が有効な場合は指向性だけのFIRを返す。
func CombineFIRs(dist, airScale float64, comp AirComp, hDeg, vDeg float64, dir DirectivityParams, sr int) []float32 {
	airOn := dist > 0 && airScale > 0
	dirOn := dir.Active()
	if !airOn && !dirOn {
		return nil
	}
	if !dirOn {
		// 従来どおりの空気吸収(＋補正)FIRとビット一致
		return AirFIRComp(dist, airScale, comp, sr)
	}
	return designFIR(sr, dirTaps, false, func(f float64) float64 {
		attn := 0.0
		if airOn {
			attn = math.Min(airScale*AirAbsorptionDbPerM(f)*dist, airMaxAttnDb)
			if comp.active(airScale) {
				attn -= comp.BoostDb(f, airScale)
			}
		}
		attn += DirectivityAttnDb(f, hDeg, vDeg, dir)
		return attn
	})
}
