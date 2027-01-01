package spatial

import "math"

const (
	// 低域(約12 Hz刻み)を分けられる長さ。
	subEmissionFIRTaps = 4095
	subEmissionGrid    = 16384
	// SubEmissionGroupDelay は SubEmissionFIR の群遅延(サンプル)。
	SubEmissionGroupDelay = (subEmissionFIRTaps - 1) / 2
)

// SubRadiatedPower は、サブ全台が周波数 f(Hz)で全方向へ放射するエネルギーの合計。
// 各台を振幅 (極性 × ゲイン / 台数) の点音源とみなし、1台だけを振幅1で鳴らした場合を1とする。
//
// 点音源どうしの干渉を全方向で平均すると、2台の積に cos(ωΔt)・sin(kd)/(kd) を掛けたものになる(Δt は遅延の差、d は距離)。
// 波長より十分近ければ振幅で、離れていればエネルギーで足され、カーディオイドのように打ち消す組では減る。
// 壁・床による放射の変化は含めない。
func SubRadiatedPower(subs []SubUnit, sr int, f float64) float64 {
	if len(subs) == 0 || sr <= 0 {
		return 0
	}
	w := 2 * math.Pi * f
	var sum float64
	for i, a := range subs {
		ga := a.Polarity * a.GainLin
		sum += ga * ga
		for _, b := range subs[:i] {
			kd := w / SpeedOfSound * dist3(a.X, a.Y, a.Z, b.X, b.Y, b.Z)
			s := 1.0
			if kd > 1e-6 {
				s = math.Sin(kd) / kd
			}
			dt := float64(a.ExtraDelaySamp-b.ExtraDelaySamp) / float64(sr)
			sum += 2 * ga * b.Polarity * b.GainLin * math.Cos(w*dt) * s
		}
	}
	n := float64(len(subs))
	return math.Max(sum, 0) / (n * n) // 丸め誤差で負にしない
}

// SubEmissionFIR は振幅 magAt(f) を持つ線形位相FIR(群遅延 SubEmissionGroupDelay)。低域の残響の励起に掛ける。
func SubEmissionFIR(sr int, magAt func(f float64) float64) []float32 {
	return designFIRMagGrid(sr, subEmissionFIRTaps, subEmissionGrid, false, func(_ int, f float64) float64 { return magAt(f) })
}
