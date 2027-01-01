package spatial

import (
	"math"

	"gonum.org/v1/gonum/dsp/fourier"
)

// 空気吸収(ISO 9613-1)。空気が高域を吸収する量は、距離に比例して dB が増え、周波数のほぼ2乗で大きくなる。
// 大気の条件は、標準的な 20 ℃・相対湿度 50 %・1気圧。spatial.airAbsorption は、この物理値に対する倍率
// (1 で物理値、0 で吸収なし)。
const (
	airTempK     = 293.15
	airHumidity  = 50.0 // 相対湿度(%)
	airMaxAttnDb = 80.0 // これ以上は減衰させない(FIRのダイナミックレンジの限界)

	// airTaps は吸収フィルタ(線形位相FIR)のタップ数。群遅延は (airTaps-1)/2 サンプル。
	airTaps = 255
	// airGrid は周波数サンプリングで設計するときのFFT長。
	airGrid = 2048
)

// AirGroupDelay は吸収フィルタの群遅延(サンプル)。Direct はこの分だけ伝搬遅延から引いて、全体の遅れを合わせる。
const AirGroupDelay = (airTaps - 1) / 2

// AirAbsorptionDbPerM は周波数 f(Hz)の純音が空気中を 1 m 進むときの吸収(dB/m)。ISO 9613-1 の式
// (20 ℃・相対湿度 50 %・1気圧)。1 kHz で約 0.005、4 kHz で約 0.02、8 kHz で約 0.08、16 kHz で約 0.3 dB/m。
func AirAbsorptionDbPerM(f float64) float64 {
	const t0, t01 = 293.15, 273.16
	t := airTempK
	// 水蒸気のモル濃度 h(%): 飽和蒸気圧と相対湿度から
	psat := math.Pow(10, -6.8346*math.Pow(t01/t, 1.261)+4.6151) // 圧力比 psat/pr
	h := airHumidity * psat
	frO := 24 + 4.04e4*h*(0.02+h)/(0.391+h) // 酸素の緩和周波数
	frN := math.Pow(t/t0, -0.5) * (9 + 280*h*math.Exp(-4.170*(math.Pow(t/t0, -1.0/3)-1)))
	f2 := f * f
	return 8.686 * f2 * (1.84e-11*math.Sqrt(t/t0) +
		math.Pow(t/t0, -2.5)*(0.01275*math.Exp(-2239.1/t)/(frO+f2/frO)+0.1068*math.Exp(-3352/t)/(frN+f2/frN)))
}

// AirComp は、PAが基準点(FOH)で聴いて、空気吸収で失われる高域を補うEQ。
type AirComp struct {
	RefDistM   float64 // スピーカーから基準点までの距離(m)
	Amount     float64 // 補正の割合(spatial.airCompensation、0〜1)
	MaxBoostDb float64 // 持ち上げの上限(spatial.airCompensationMaxDb)
}

// active は補正が効くか(割合・距離・吸収の倍率がどれも正)。
func (c AirComp) active(scale float64) bool { return c.Amount > 0 && c.RefDistM > 0 && scale > 0 }

// BoostDb は周波数 f(Hz)での補正の持ち上げ量(dB、0以上)。scale は spatial.airAbsorption。
func (c AirComp) BoostDb(f, scale float64) float64 {
	if !c.active(scale) {
		return 0
	}
	return math.Min(c.Amount*scale*AirAbsorptionDbPerM(f)*c.RefDistM, c.MaxBoostDb)
}

// AirFIR は、距離 dist(m)を進んだ音が空気に吸収される高域の減衰を表す線形位相FIR(長さ airTaps、直流ゲイン1)。
// 各周波数の減衰は scale × α(f) × dist(dB。scale=1 で物理値)で、周波数サンプリングで設計して窓を掛ける。
// dist または scale が 0 以下なら nil(吸収なし)。
func AirFIR(dist, scale float64, sr int) []float32 {
	if dist <= 0 || scale <= 0 {
		return nil
	}
	return designAirFIR(sr, func(f float64) float64 {
		return math.Min(scale*AirAbsorptionDbPerM(f)*dist, airMaxAttnDb)
	})
}

// airAttnDb は距離 dist(m)・倍率 scale・補正 comp の空気吸収減衰(dB、負なら持ち上げ)を返す。
// dist または scale が 0 以下なら 0。AirFIRComp で使用し、内部で DirectBandModel と共有する airAttnDbWithPerM を呼ぶ。
func airAttnDb(f, dist, scale float64, comp AirComp) float64 {
	if dist <= 0 || scale <= 0 {
		return 0
	}
	return airAttnDbWithPerM(AirAbsorptionDbPerM(f), dist, scale, comp)
}

func airAttnDbWithPerM(perM, dist, scale float64, comp AirComp) float64 {
	if dist <= 0 || scale <= 0 {
		return 0
	}
	attn := math.Min(scale*perM*dist, airMaxAttnDb)
	if comp.active(scale) {
		attn -= math.Min(comp.Amount*scale*perM*comp.RefDistM, comp.MaxBoostDb)
	}
	return attn
}

// AirFIRComp は AirFIR に補正EQを合わせた線形位相FIR(各周波数の減衰 = min(scale·α(f)·dist, airMaxAttnDb) − 補正)。
// 補正が効かないときは AirFIR と同じ(ビット一致)。dist・scale が 0 以下なら nil。
func AirFIRComp(dist, scale float64, comp AirComp, sr int) []float32 {
	if dist <= 0 || scale <= 0 {
		return nil
	}
	return designAirFIR(sr, func(f float64) float64 {
		return airAttnDb(f, dist, scale, comp)
	})
}

// AirCompFIR は補正EQだけの線形位相FIR(長さ airTaps、群遅延 AirGroupDelay)。残響の励起に使う。補正が効かなければ nil。
func AirCompFIR(comp AirComp, scale float64, sr int) []float32 {
	if !comp.active(scale) {
		return nil
	}
	return designAirFIR(sr, func(f float64) float64 { return -comp.BoostDb(f, scale) })
}

// designAirFIR は、周波数 f(Hz)の減衰 attnDb(f)(dB、負なら持ち上げ)を持つ線形位相FIR(長さ airTaps、直流ゲイン1)を、
// 周波数サンプリングで設計して窓を掛けて作る。
func designAirFIR(sr int, attnDb func(f float64) float64) []float32 {
	return designFIR(sr, airTaps, true, attnDb)
}

// designFIR は、周波数 f(Hz)の減衰 attnDb(f)(dB、負なら持ち上げ)を持つ線形位相FIR(長さ taps、奇数を想定)を、
// 周波数サンプリングで設計してHann窓を掛けて作る。normDC が true のときは窓による直流ゲインのずれを戻す
// (空気吸収のように低域がほぼ平坦なフィルタ向け。指向性のように低域で大きく下がるフィルタでは false にする)。
func designFIR(sr, taps int, normDC bool, attnDb func(f float64) float64) []float32 {
	return designFIRMag(sr, taps, normDC, func(_ int, f float64) float64 {
		return math.Pow(10, -attnDb(f)/20)
	})
}

// designFIRMag は、片側FFTビン(0〜ナイキスト)の振幅 magAt(k, f) を持つ線形位相FIR(長さ taps、奇数を想定)を、
// 周波数サンプリングで設計してHann窓を掛けて作る。
func designFIRMag(sr, taps int, normDC bool, magAt func(k int, f float64) float64) []float32 {
	return designFIRMagGrid(sr, taps, airGrid, normDC, magAt)
}

// designFIRMagGrid は FFT長 grid を指定する版。周波数の刻みは sr/grid。時間側の折り返しを避けるため、grid は taps 以上にする。
func designFIRMagGrid(sr, taps, grid int, normDC bool, magAt func(k int, f float64) float64) []float32 {
	// 周波数応答(振幅)を、0〜ナイキストの片側のbinに並べる。位相はゼロ(あとで中心にずらして線形位相にする)
	spec := make([]complex128, grid/2+1)
	for k := range spec {
		m := magAt(k, float64(k)*float64(sr)/float64(grid))
		if math.IsNaN(m) || math.IsInf(m, 0) || m < 0 {
			m = 0
		}
		spec[k] = complex(m, 0)
	}
	imp := fourier.NewFFT(grid).Sequence(nil, spec) // ゼロ位相のインパルス応答(循環)。正規化は grid で割る
	h := make([]float32, taps)
	c := (taps - 1) / 2
	var sum float64
	for i := range h {
		n := ((i-c)%grid + grid) % grid                            // 中心(0)の前後
		w := 0.5 + 0.5*math.Cos(math.Pi*float64(i-c)/float64(c+1)) // Hann窓
		v := imp[n] / float64(grid) * w
		h[i] = float32(v)
		sum += v
	}
	if normDC && sum > 0 { // 窓による直流ゲインのずれを戻す(低域の音量を変えない)
		for i := range h {
			h[i] = float32(float64(h[i]) / sum)
		}
	}
	return h
}
