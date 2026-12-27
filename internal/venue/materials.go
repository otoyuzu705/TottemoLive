package venue

import "math"

// 6 オクターブ帯域(125, 250, 500, 1000, 2000, 4000 Hz)での壁・天井・床・観客の吸音率と散乱率。
// 4 kHz より上は 4 kHz の値をそのまま使う。
var octaveBandsHz = [6]float64{125, 250, 500, 1000, 2000, 4000}

// Material は壁・天井・床などの吸音・散乱特性。
type Material struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Absorption [6]float64 `json:"absorption"` // 0(全反射)〜1(全吸収)
	Scattering [6]float64 `json:"scattering"` // 0(鏡面反射)〜1(完全散乱)
}

var materials = []Material{
	{
		ID:         "concrete",
		Name:       "コンクリート",
		Absorption: [6]float64{0.01, 0.01, 0.02, 0.02, 0.02, 0.03},
		Scattering: [6]float64{0.05, 0.08, 0.12, 0.15, 0.18, 0.22},
	},
	{
		ID:         "wood",
		Name:       "木材",
		Absorption: [6]float64{0.15, 0.11, 0.10, 0.07, 0.06, 0.07},
		Scattering: [6]float64{0.10, 0.15, 0.22, 0.30, 0.35, 0.40},
	},
	{
		ID:         "curtain",
		Name:       "吸音幕",
		Absorption: [6]float64{0.07, 0.31, 0.49, 0.75, 0.70, 0.60},
		Scattering: [6]float64{0.12, 0.20, 0.32, 0.42, 0.48, 0.52},
	},
	{
		ID:         "carpet",
		Name:       "吸音材・カーペット",
		Absorption: [6]float64{0.05, 0.10, 0.25, 0.45, 0.65, 0.75},
		Scattering: [6]float64{0.10, 0.18, 0.30, 0.45, 0.55, 0.62},
	},
	{
		ID:         "membrane",
		Name:       "膜天井",
		Absorption: [6]float64{0.28, 0.22, 0.15, 0.10, 0.08, 0.07},
		Scattering: [6]float64{0.12, 0.18, 0.25, 0.32, 0.38, 0.45},
	},
	{
		ID:         "outdoor",
		Name:       "野外(開放)",
		Absorption: [6]float64{1.0, 1.0, 1.0, 1.0, 1.0, 1.0},
		Scattering: [6]float64{0.0, 0.0, 0.0, 0.0, 0.0, 0.0},
	},
}

// 床の材質(無人時と満員時)。audienceDensity で線形に補間する。
var (
	emptyFloorMaterial = Material{
		ID:         "floor-empty",
		Name:       "床(無人)",
		Absorption: [6]float64{0.02, 0.03, 0.04, 0.05, 0.05, 0.06},
		Scattering: [6]float64{0.05, 0.08, 0.10, 0.12, 0.15, 0.18},
	}
	crowdFloorMaterial = Material{
		ID:         "floor-crowd",
		Name:       "床(満員)",
		Absorption: [6]float64{0.35, 0.50, 0.72, 0.85, 0.88, 0.85},
		Scattering: [6]float64{0.15, 0.30, 0.50, 0.65, 0.75, 0.80},
	}
)

// Materials は壁・天井の材質一覧のコピーを返す。
func Materials() []Material {
	out := make([]Material, len(materials))
	copy(out, materials)
	return out
}

// GetMaterial は ID から材質を返す。不明な場合は concrete を返す。
func GetMaterial(id string) Material {
	for _, m := range materials {
		if m.ID == id {
			return m
		}
	}
	return materials[0]
}

// floorMaterial は観客密度 d(0〜1)で無人床と満員客席を補間した床の吸音・散乱特性を返す。
func floorMaterial(audienceDensity float64) Material {
	d := math.Min(math.Max(audienceDensity, 0), 1)
	var out Material
	for i := range out.Absorption {
		out.Absorption[i] = (1-d)*emptyFloorMaterial.Absorption[i] + d*crowdFloorMaterial.Absorption[i]
		out.Scattering[i] = (1-d)*emptyFloorMaterial.Scattering[i] + d*crowdFloorMaterial.Scattering[i]
	}
	return out
}

// wallWithAudience は観客密度 d による側壁・後壁付近のわずかな吸音・散乱増加を反映する。
func wallWithAudience(base Material, audienceDensity float64) Material {
	if base.ID == "outdoor" {
		return base
	}
	d := math.Min(math.Max(audienceDensity, 0), 1)
	out := base
	for i := range out.Absorption {
		// 観客は主に床と低い壁際でエネルギーを吸音・散乱させる
		out.Absorption[i] = math.Min(0.98, base.Absorption[i]+d*0.08*(1-base.Absorption[i]))
		out.Scattering[i] = math.Min(0.95, base.Scattering[i]+d*0.20*(1-base.Scattering[i]))
	}
	return out
}

// interpBand は6オクターブ帯域の配列 vals を周波数 f(Hz) で対数線形補間する。
func interpBand(vals [6]float64, f float64) float64 {
	if f <= octaveBandsHz[0] {
		return vals[0]
	}
	if f >= octaveBandsHz[5] {
		return vals[5]
	}
	lf := math.Log2(f)
	for i := 0; i < 5; i++ {
		if f <= octaveBandsHz[i+1] {
			l0, l1 := math.Log2(octaveBandsHz[i]), math.Log2(octaveBandsHz[i+1])
			t := (lf - l0) / (l1 - l0)
			return (1-t)*vals[i] + t*vals[i+1]
		}
	}
	return vals[5]
}

// AudienceRTScale は観客密度 d(0〜1)による後期残響時間の倍率(0で1.0、1で0.75)。
func AudienceRTScale(d float64) float64 {
	d = math.Min(math.Max(d, 0), 1)
	return 1.0 - 0.25*d
}

// AudienceHighDampScale は観客密度 d(0〜1)による高域ダンプ周波数の倍率(0で1.0、1で0.75)。
func AudienceHighDampScale(d float64) float64 {
	d = math.Min(math.Max(d, 0), 1)
	return 1.0 - 0.25*d
}
