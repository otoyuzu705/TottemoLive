package spatial

import (
	"math"
	"runtime"
	"sync"
)

// 放射エネルギーを求める周波数(2/3オクターブごと)。間は対数周波数上のdBで補間する。
const (
	emissionLoHz   = 31.5
	emissionPoints = 15 // 31.5 Hz〜16 kHz
	emissionStep   = 2.0 / 3.0

	emissionFIRTaps = 1023
	// EmissionGroupDelay は EmissionFIR の群遅延(サンプル)。
	EmissionGroupDelay = (emissionFIRTaps - 1) / 2
)

// Emission は、スピーカーが全方向へ放射するエネルギーの、正面と同じ大きさで全方向へ放射した場合に対する比(指向係数 Q の逆数)。
// ゼロ値は無指向(どの周波数でも1)。
type Emission struct {
	active bool
	db     [emissionPoints]float64
}

// NewEmission は指向性 p の放射エネルギーを、全球での |利得|² の平均から求める。並列度で結果は変わらない。
func NewEmission(p DirectivityParams) Emission {
	if !p.Active() {
		return Emission{}
	}
	e := Emission{active: true}
	sem := make(chan struct{}, max(runtime.GOMAXPROCS(0), 1))
	var wg sync.WaitGroup
	for k := range e.db {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			f := emissionLoHz * math.Pow(2, float64(k)*emissionStep)
			e.db[k] = 10 * math.Log10(meanSquareGain(f, p, 2, 10))
		}()
	}
	wg.Wait()
	return e
}

// meanSquareGain は |利得|² の全球平均(立体角の重み付き)。左右対称なので水平は0〜180°だけを見る。
func meanSquareGain(f float64, p DirectivityParams, vStep, hStep float64) float64 {
	nv, nh := int(math.Round(180/vStep)), int(math.Round(180/hStep))
	var sum, weight float64
	for i := 0; i < nv; i++ {
		v := -90 + (float64(i)+0.5)*vStep
		c := math.Cos(v * math.Pi / 180)
		for j := 0; j <= nh; j++ {
			w := c
			if j == 0 || j == nh {
				w /= 2
			}
			g := DirectivityGain(f, float64(j)*hStep, v, p)
			sum += w * g * g
			weight += w
		}
	}
	return sum / weight
}

// PowerAt は周波数 f(Hz) での比(0〜1)。計算範囲の外は端の値。
func (e Emission) PowerAt(f float64) float64 {
	if !e.active {
		return 1
	}
	x := 0.0
	if f > emissionLoHz {
		x = math.Min(math.Log2(f/emissionLoHz)/emissionStep, emissionPoints-1)
	}
	i := min(int(x), emissionPoints-2)
	t := x - float64(i)
	return math.Pow(10, ((1-t)*e.db[i]+t*e.db[i+1])/10)
}

// EmissionFIR は振幅 magAt(f) を持つ線形位相FIR(群遅延 EmissionGroupDelay)。残響の励起に掛ける。
func EmissionFIR(sr int, magAt func(f float64) float64) []float32 {
	return designFIRMag(sr, emissionFIRTaps, false, func(_ int, f float64) float64 { return magAt(f) })
}
