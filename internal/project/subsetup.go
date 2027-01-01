package project

import "math"

// SubSetup はサブの音響モデルと時間合わせ(sub.model / sub.alignment)。各台の極性・遅延と組で決まるので、会場プリセットが持つ。
type SubSetup struct {
	Model     string `json:"model"`
	Alignment string `json:"alignment"`
}

// ClassicSubSetup は、左右1台ずつのサブを基準点(FOH)で自動で合わせる設定。
// 既定をカーディオイドに変える前の全会場の既定で、項目の欠けた保存済みデータの補いにも使う。
func ClassicSubSetup() SubSetup { return SubSetup{SubModelClassic, SubAlignFOH} }

// CardioidSubSetup は、各台の極性・遅延をそのまま使う設定。
func CardioidSubSetup() SubSetup { return SubSetup{SubModelPhysical, SubAlignManual} }

// SetSubSetup は設定を反映する。
func (s *Sub) SetSubSetup(a SubSetup) { s.Model, s.Alignment = a.Model, a.Alignment }

// CardioidSubs はステージ前端の左右(中心から ±x m)に、正相のサブと、その1.2 m後ろで極性を反転したサブを組で置く4発。
// 客席側で足し合わさり、ステージ側で打ち消すよう、後列を1.2 mぶん(3.50 ms)遅らせる。
// commonMs は、基準点(FOH)でメインと位相を合わせるための全台共通の遅延(venue.AlignSubArray の結果と一致させる)。
// 画面の「カーディオイド」ボタン(frontend/src/lib/subArray.ts の buildSubPreset)と同じ配置にする。
func CardioidSubs(x, commonMs float64) []Speaker {
	const rearY, rearMs, z = -1.2, 3.5, 0.5
	front := func(id string, x float64) Speaker {
		return Speaker{ID: id, X: x, Z: z, SubPolarity: SubPolarityNormal, SubDelayMs: commonMs}
	}
	rear := func(id string, x float64) Speaker {
		return Speaker{ID: id, X: x, Y: rearY, Z: z, SubPolarity: SubPolarityInverted, SubDelayMs: math.Round((commonMs+rearMs)*100) / 100}
	}
	return []Speaker{front("SUB-FL", -x), rear("SUB-RL", -x), front("SUB-FR", x), rear("SUB-RR", x)}
}

// legacyDefaultSubs は、既定をカーディオイドに変える前の既定のサブ。
func legacyDefaultSubs() []Speaker {
	return []Speaker{{ID: "SubL", X: -7, Y: 1, Z: 0.3}, {ID: "SubR", X: 7, Y: 1, Z: 0.3}}
}
