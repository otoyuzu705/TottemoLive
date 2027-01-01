package venue

import (
	"math"

	"tottemolive/internal/project"
)

const (
	// DefaultSideArrayOffsetMs はサイドアレイの遅延提案で使う時間差(ms)。
	// メインのすぐ外側に吊るので、境目の席で同時に届かせ、重なる範囲の打ち消しを小さくする。
	DefaultSideArrayOffsetMs = 0.0
	// defaultSideArrayHorizDeg / defaultSideArrayVertDeg は初期配置の開き角(-6 dB 全幅)。
	defaultSideArrayHorizDeg = 60.0
	defaultSideArrayVertDeg  = 40.0
	// sideArrayEdgeFrac は左右端の代表席の横位置(客席の半幅に対する割合)。
	sideArrayEdgeFrac = 0.85
	// sideArrayAimDepthFrac は初期配置で狙う席と、境目の席の距離を決める奥行き割合。
	sideArrayAimDepthFrac = 0.35
	// sideArrayEarHeightM は代表席の耳の高さ(m)。
	sideArrayEarHeightM = 1.2
)

// sideArrayGainDepthFracs は音量提案の代表席の奥行き割合。
var sideArrayGainDepthFracs = []float64{0.15, 0.35, 0.6}

// sideArraySign はサイドアレイが受け持つ側(-1 = x が負の側、+1 = 正の側)を返す。
// 中央(x=0)に置かれたときは向きで決める(正の向きは x が負の側)。
func sideArraySign(f project.Fill) float64 {
	if f.X < 0 || (f.X == 0 && f.AimYawDeg > 0) {
		return -1
	}
	return 1
}

// SideArrayRefPoints はサイドアレイの音量提案の代表席(アレイがある側の客席端寄り、奥行き 15 / 35 / 60%)を返す。
// 位置は会場だけで決まり、アレイの向きや細かい位置には依らない。
func SideArrayRefPoints(pr Preset, sides []project.Fill) [][3]float64 {
	var pts [][3]float64
	for _, sign := range []float64{-1, 1} {
		for _, f := range sides {
			if sideArraySign(f) != sign {
				continue
			}
			for _, d := range sideArrayGainDepthFracs {
				pts = append(pts, [3]float64{sign * sideArrayEdgeFrac * pr.WidthM / 2, d * pr.DepthM, sideArrayEarHeightM})
			}
			break
		}
	}
	return pts
}

// nearestSpeaker は点 pt に最も近いメインを返す(mains は空でないこと)。
func nearestSpeaker(mains []project.Speaker, pt [3]float64) project.Speaker {
	best, bestD := mains[0], math.Inf(1)
	for _, s := range mains {
		if d := subDist3([3]float64{s.X, s.Y, s.Z}, pt); d < bestD {
			best, bestD = s, d
		}
	}
	return best
}

// SideArrayBoundaryPoint はメインとサイドアレイの受け持ちの境目にある席を返す。
// サイドアレイに最も近いメインから見て、メインの向きとサイドアレイの向きの中間の方向、
// 客席奥行きの 35% の距離。客席の外に出るときは端に収める。
func SideArrayBoundaryPoint(pr Preset, mains []project.Speaker, f project.Fill) [3]float64 {
	if len(mains) == 0 {
		return [3]float64{f.X, pr.DepthM * sideArrayAimDepthFrac, sideArrayEarHeightM}
	}
	m := nearestSpeaker(mains, [3]float64{f.X, f.Y, f.Z})
	diff := math.Remainder(f.AimYawDeg-m.AimYawDeg, 360)
	yaw := (m.AimYawDeg + diff/2) * math.Pi / 180
	r := pr.DepthM * sideArrayAimDepthFrac
	half := pr.WidthM / 2
	return [3]float64{
		math.Min(math.Max(m.X-math.Sin(yaw)*r, -half), half),
		math.Min(math.Max(m.Y+math.Cos(yaw)*r, 0), pr.DepthM),
		sideArrayEarHeightM,
	}
}

// FillDelayRef は補助スピーカー f の種類に応じた、遅延提案の代表席と時間差(ms)を返す。
func FillDelayRef(pr Preset, mains []project.Speaker, f project.Fill) (point [3]float64, offsetMs float64) {
	switch f.Kind {
	case project.FillKindSide:
		return SideArrayBoundaryPoint(pr, mains, f), DefaultSideArrayOffsetMs
	case project.FillKindDelay:
		return delaySeat(pr, f, delayRearFrac), DefaultDelayOffsetMs
	}
	return DefaultFrontFillRefPoint(pr, f), DefaultFrontFillOffsetMs
}

// DefaultSideArrayLayout は会場 pr とメイン mains に対するサイドアレイ(左右1台ずつ)の初期配置と遅延を返す
// (音量は未設定の 0 dB。音量の提案込みの初期配置は render.DefaultSideArrays を使う)。
// 最も外側のメインのさらに外側(中央からメインまでの距離の 1/4、0.5〜4 m。客席の幅は超えない)に同じ高さで並べ、客席の端寄りを向ける。
// mains が空なら pr.Speakers を使う。標準の会場プリセットには加えない。
func DefaultSideArrayLayout(pr Preset, mains []project.Speaker) []project.Fill {
	if len(mains) == 0 {
		mains = pr.Speakers
	}
	half := pr.WidthM / 2
	sides := make([]project.Fill, 0, 2)
	for _, side := range []struct {
		id   string
		sign float64
	}{{"SL", -1}, {"SR", 1}} {
		outer := mains[0]
		for _, s := range mains[1:] {
			if s.X*side.sign > outer.X*side.sign {
				outer = s
			}
		}
		ox := math.Max(outer.X*side.sign, 0)
		x := math.Min(ox+math.Min(math.Max(ox/4, 0.5), 4), half)
		dx := sideArrayEdgeFrac*half - x
		dy := sideArrayAimDepthFrac*pr.DepthM - outer.Y
		if dy < 1 {
			dy = 1
		}
		f := project.Fill{
			ID:   side.id,
			Kind: project.FillKindSide,
			X:    side.sign * x,
			Y:    outer.Y,
			Z:    outer.Z,
			// 向きの正は x が負の側なので、外側を向く符号は -sign
			AimYawDeg:  math.Round(-side.sign * math.Atan2(dx, dy) * 180 / math.Pi),
			AimTiltDeg: math.Round(math.Atan2(sideArrayEarHeightM-outer.Z, math.Hypot(dx, dy)) * 180 / math.Pi),
			Input:      project.FillInputMono,
			LowCutHz:   project.FillDefaultLowCut,
			HorizDeg:   defaultSideArrayHorizDeg,
			VertDeg:    defaultSideArrayVertDeg,
		}
		sides = append(sides, f)
	}
	tmp := project.Project{Venue: project.Venue{Preset: pr.ID, Speakers: mains, Fills: sides}}
	for i := range sides {
		pt, off := FillDelayRef(pr, mains, sides[i])
		if sug, err := SuggestFillDelay(tmp, pr, i, pt, off); err == nil {
			sides[i].DelayMs = sug.DelayMs
		}
	}
	return sides
}
