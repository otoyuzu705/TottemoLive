package venue

import (
	"fmt"
	"math"

	"tottemolive/internal/project"
)

const (
	// DefaultDelayOffsetMs はディレイスピーカーの遅延提案で使う時間差(ms)。
	// 客席最後方でメインより遅らせ、音がステージから来る感覚を保つ。前の席ほど時間差は少し大きくなる。
	DefaultDelayOffsetMs = 10.0
	// delayDepthFrac は初期配置の奥行き(客席奥行きに対する割合)。
	delayDepthFrac = 0.55
	// delaySpanFrac は初期配置の横の広がり(客席の半幅に対する割合)。
	delaySpanFrac = 0.5
	// defaultDelayHorizDeg / defaultDelayVertDeg は初期配置の開き角(-6 dB 全幅)。
	defaultDelayHorizDeg = 90.0
	defaultDelayVertDeg  = 40.0
	// delayRearFrac は遅延提案の代表席(受け持つ範囲の奥)の位置。スピーカーから客席最後方までに対する割合。
	delayRearFrac = 0.95
	// delayAimFrac は初期配置で狙う席の位置(同上)。
	delayAimFrac    = 0.6
	delayEarHeightM = 1.2
)

// delayGainFracs は音量提案の代表席の位置(スピーカーから客席最後方までに対する割合)。
var delayGainFracs = []float64{0.3, 0.6, 0.9}

// delaySeat はディレイスピーカー f の後ろ側、客席最後方までの frac の位置にある席を返す。
// f が客席最後方より奥にあるときは最後方の席になる。
func delaySeat(pr Preset, f project.Fill, frac float64) [3]float64 {
	half := pr.WidthM / 2
	return [3]float64{
		math.Min(math.Max(f.X, -half), half),
		math.Min(math.Max(f.Y+frac*(pr.DepthM-f.Y), 0), pr.DepthM),
		delayEarHeightM,
	}
}

// DelayRefPoints はディレイスピーカーの音量提案の代表席(各スピーカーの正面、後ろ側の 30 / 60 / 90%)を返す。
func DelayRefPoints(pr Preset, delays []project.Fill) [][3]float64 {
	pts := make([][3]float64, 0, len(delays)*len(delayGainFracs))
	for _, f := range delays {
		for _, d := range delayGainFracs {
			pts = append(pts, delaySeat(pr, f, d))
		}
	}
	return pts
}

// defaultDelayCount は会場の幅からディレイスピーカーの台数(2〜4)を決める。
func defaultDelayCount(widthM float64) int {
	switch {
	case widthM <= 40:
		return 2
	case widthM <= 90:
		return 3
	default:
		return 4
	}
}

// DefaultDelayLayout は会場 pr とメイン mains に対するディレイスピーカーの初期配置と遅延を返す
// (音量は未設定の 0 dB。音量の提案込みの初期配置は render.DefaultDelaySpeakers を使う)。
// 客席奥行きの 55% に左右対称・等間隔で、最も高いメインと同じ高さに吊り、後方の席へ向ける。
// mains が空なら pr.Speakers を使う。標準の会場プリセットには加えない。
func DefaultDelayLayout(pr Preset, mains []project.Speaker) []project.Fill {
	if len(mains) == 0 {
		mains = pr.Speakers
	}
	z := delayEarHeightM
	for _, s := range mains {
		z = math.Max(z, s.Z)
	}
	n := defaultDelayCount(pr.WidthM)
	span := delaySpanFrac * pr.WidthM / 2
	delays := make([]project.Fill, n)
	for i := range delays {
		f := project.Fill{
			ID:       fmt.Sprintf("DL%d", i+1),
			Kind:     project.FillKindDelay,
			X:        span * (float64(i)/float64(n-1)*2 - 1),
			Y:        math.Round(pr.DepthM*delayDepthFrac*2) / 2,
			Z:        z,
			Input:    project.FillInputMono,
			LowCutHz: project.FillDefaultLowCut,
			HorizDeg: defaultDelayHorizDeg,
			VertDeg:  defaultDelayVertDeg,
		}
		aim := delaySeat(pr, f, delayAimFrac)
		f.AimTiltDeg = math.Round(math.Atan2(aim[2]-f.Z, aim[1]-f.Y) * 180 / math.Pi)
		delays[i] = f
	}
	tmp := project.Project{Venue: project.Venue{Preset: pr.ID, Speakers: mains, Fills: delays}}
	for i := range delays {
		pt, off := FillDelayRef(pr, mains, delays[i])
		if sug, err := SuggestFillDelay(tmp, pr, i, pt, off); err == nil {
			delays[i].DelayMs = sug.DelayMs
		}
	}
	return delays
}
