package render

import (
	"math"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

// lateEmission は、後期残響の励起に反映する放射エネルギーの設定(reverb.paCoupling / fillCoupling)。反映しないときはゼロ値。
// 値だけを持つので、そのまま残響のキーに入れる。
type lateEmission struct {
	Active      bool
	MainOn      bool
	Main        spatial.DirectivityParams // 反映しないときはゼロ値(無指向と同じ)
	PaCoupling  float64
	Mains       int        // メインの台数(ミックス段の √台数 に対する補助1台の割合を決める)
	CrossoverHz float64    // サブが有効なときのクロスオーバー(0なら分けない)
	Fills       []lateFill // 反映しないときは空
	FillCoupl   float64
}

type lateFill struct{ GainDb, LowCutHz, HorizDeg, VertDeg float64 }

// lateEmissionFor は、反映する内容を返す。反映するものが無ければ、反映前と同じ計算にするためゼロ値。
func lateEmissionFor(p project.Project) lateEmission {
	e := lateEmission{MainOn: mainAudible(p), Mains: len(p.Venue.Speakers)}
	if dir := paDirectivityKey(p.Spatial); e.MainOn && dir.Active() && p.Reverb.PaCoupling > 0 {
		e.Main, e.PaCoupling = dir, p.Reverb.PaCoupling
	}
	if p.Reverb.FillCoupling > 0 {
		for _, f := range audibleFills(p.Venue) {
			e.Fills = append(e.Fills, lateFill{f.GainDb, f.LowCutHz, f.HorizDeg, f.VertDeg})
			e.FillCoupl = p.Reverb.FillCoupling
		}
	}
	e.Active = e.Mains > 0 && (e.Main.Active() || len(e.Fills) > 0)
	if !e.Active {
		return lateEmission{}
	}
	if subsActive(p) {
		e.CrossoverHz = p.Sub.CrossoverHz
	}
	return e
}

// lateEmissionFIR は、放射エネルギーと、メインの空気吸収の補正 comp をまとめた、残響の励起のEQ。
//
// 会場の残響のレベルは指向係数 pr.Q のスピーカーを前提に決めている(臨界距離)ので、1台の放射エネルギーを
// min(1, pr.Q × 全球平均) とする。1で抑えるのは、低域の残響の量を reverb.lowLevelDb とサブのレベルで決めているため。
// 系統の音は互いに遅れて届き、拡散音場ではエネルギーで足されるので、振幅ではなくエネルギーの和から1本のEQを作る
// (信号を足すと、遅延の差で櫛形の打ち消しが出る)。サブが受け持つクロスオーバーより下は変えない。
func lateEmissionFIR(e lateEmission, pr venue.Preset, comp spatial.AirComp, airScale float64) []float32 {
	capped := func(em spatial.Emission, f float64) float64 { return math.Min(1, pr.Q*em.PowerAt(f)) }
	mainEm := spatial.NewEmission(e.Main)
	fillEm := make([]spatial.Emission, len(e.Fills))
	for i, f := range e.Fills {
		fillEm[i] = spatial.NewEmission(fillDirectivity(project.Fill{HorizDeg: f.HorizDeg, VertDeg: f.VertDeg}))
	}
	return spatial.EmissionFIR(sampleRate, func(f float64) float64 {
		var pow float64
		if e.MainOn {
			m := 1.0
			if e.Main.Active() {
				m = 1 - e.PaCoupling + e.PaCoupling*capped(mainEm, f)
			}
			pow = m * math.Pow(10, comp.BoostDb(f, airScale)/10)
		}
		for i, fl := range e.Fills {
			g := dsp.DbToLin(fl.GainDb) * lr4HighPassMag(f, fl.LowCutHz)
			pow += e.FillCoupl * g * g * capped(fillEm[i], f) / float64(e.Mains)
		}
		if e.CrossoverHz > 0 { // クロスオーバーの少し上でなだらかに切り替える
			w := lr4HighPassMag(f, math.Sqrt2*e.CrossoverHz)
			pow = 1 - w + w*pow
		}
		return math.Sqrt(pow)
	})
}

// lr4HighPassMag は4次Linkwitz-Riley高域通過の振幅。
func lr4HighPassMag(f, fc float64) float64 {
	if fc <= 0 {
		return 1
	}
	x := f / fc
	x *= x
	x *= x
	return x / (1 + x)
}

// lateSubEmission は、後期残響の低域に反映するサブの放射エネルギーの設定(reverb.subCoupling)。反映しないときはゼロ値。
// 値だけを持つので、そのまま残響のキーに入れる。
type lateSubEmission struct {
	Active      bool
	Coupling    float64
	MainOn      bool // メインの高域が励起に入っているか
	Mains       int
	CrossoverHz float64
	LevelDb     float64
	Subs        []spatial.SubUnit
}

func lateSubEmissionFor(p project.Project, pr venue.Preset) lateSubEmission {
	if !subAudible(p) || !subsActive(p) || p.Reverb.SubCoupling <= 0 || len(p.Venue.Speakers) == 0 {
		return lateSubEmission{}
	}
	subs := venue.SubModelParamsFor(pr, p, sampleRate).Subs
	// 全台に共通の遅延は放射エネルギーに影響しないので除く(メインだけを動かしたときに残響を計算し直さない)
	first := subs[0].ExtraDelaySamp
	for _, s := range subs {
		first = min(first, s.ExtraDelaySamp)
	}
	for i := range subs {
		subs[i].ExtraDelaySamp -= first
	}
	return lateSubEmission{
		Active: true, Coupling: p.Reverb.SubCoupling,
		MainOn: mainAudible(p) || lateEmissionFor(p).Active, Mains: len(p.Venue.Speakers),
		CrossoverHz: p.Sub.CrossoverHz, LevelDb: p.Sub.LevelDb,
		Subs: subs,
	}
}

// powerAt は、残響の低域のエネルギーに掛ける倍率。
//
// 直接音では各台に (左右の合計 × レベル / 台数) を送り、残響の励起はその半分の大きさの1本の信号(radiatedProc)に、
// ミックス段で √メインの台数 を掛ける。この大きさは、メイン2本なら、離れて置いたサブ2台のエネルギーの和に等しい。
// 実際の放射エネルギー(台数に依らない)との比 4 / メインの台数 × SubRadiatedPower を、反映の割合だけ掛ける。
func (e lateSubEmission) powerAt(f float64) float64 {
	r := 4 / float64(e.Mains) * spatial.SubRadiatedPower(e.Subs, sampleRate, f)
	return 1 - e.Coupling + e.Coupling*r
}

// lateSubEmissionFIR は、サブの低域だけに √倍率 を掛けるEQ。励起の信号はメインの高域とサブの低域の和で、LR4 の両者は同相なので、
// 各周波数での振幅の割合で、サブの分だけを置き換える。
func lateSubEmissionFIR(e lateSubEmission) []float32 {
	level := dsp.DbToLin(e.LevelDb)
	return spatial.SubEmissionFIR(sampleRate, func(f float64) float64 {
		g := math.Sqrt(e.powerAt(f))
		if !e.MainOn {
			return g
		}
		hp := lr4HighPassMag(f, e.CrossoverHz)
		lp := (1 - hp) * level
		return (hp + lp*g) / (hp + lp)
	})
}
