package venue

import (
	"hash/fnv"
	"math"
	"math/rand"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

// 鏡像音源法(Image Source Method)による方向別初期反射の生成。
//
// 部屋は直方体(shoebox):
//   x ∈ [-WidthM/2, +WidthM/2]  (左壁 / 右壁)
//   y ∈ [-stageDepth, DepthM]   (ステージ奥の前壁 / 客席奥の後壁)
//   z ∈ [0, CeilingHeightM]     (床 / 天井)
// 野外(CeilingHeightM <= 0 または WallMaterial == "outdoor")では壁・天井の反射を無くし、床(地面)の1次反射のみを作る。
//
// 各鏡像音源は:
//   - リスナーから見た 3D 方位角・仰角で HRIR(実測 KEMAR 含む)を畳み込む
//   - 反射した壁面の材質(6オクターブ帯域の吸音率・散乱率)と観客密度に応じた周波数特性を掛ける
//   - 散乱エネルギーは短い決定論的な拡散バーストとして直後に重ね、観客密度や粗い壁面で尖った反射を和らげる
//   - スピーカー実位置からの出射方向に応じた PA 指向性(ホーン/簡易ラインアレイ)を掛ける

const (
	earlyFiltTaps = 127
	earlyFiltFFT  = 512
	// earlyScatterMaxMs は1つの鏡像の散乱バーストの最大長(ms)。
	earlyScatterMaxMs = 20.0
	// earlyMaxOrder は許容する最大反射次数。
	earlyMaxOrder = 2
	// earlyMaxIRSec は巨大会場でのメモリ肥大を防ぐための初期反射IR長の上限(秒)。
	earlyMaxIRSec = 1.2
)

// EarlyOptions は初期反射IRの計算に使う空間パラメーター。
type EarlyOptions struct {
	Rolloff       float64
	AirAbsorption float64
	AirComp       spatial.AirComp
	Directivity   spatial.DirectivityParams
	StageDepthM   float64 // 0 のとき min(6, pr.DepthM*0.25)
}

// ImageSource は鏡像音源1つ分の幾何情報と反射回数(テスト・診断用)。
type ImageSource struct {
	NX, NY, NZ    int
	X, Y, Z       float64 // 鏡像の座標(m)
	AzDeg, ElDeg  float64 // リスナーから見た到来方向(度)
	DistM         float64 // 伝搬距離(m)
	DepHDeg       float64 // 実スピーカー軸から見た出射水平角(度)
	DepVDeg       float64 // 実スピーカー軸から見た出射垂直角(度)
	BounceLeft    int
	BounceRight   int
	BounceFront   int
	BounceRear    int
	BounceFloor   int
	BounceCeiling int
	Surface       string // 1次反射の主面("left" / "right" / "front" / "rear" / "floor" / "ceiling" / "multi")
}

// stageDepthFor はステージ奥の壁までの距離(m)。スピーカーが y=0 にあるため部屋の内側に収める。
func stageDepthFor(pr Preset, opts EarlyOptions) float64 {
	if opts.StageDepthM > 0 {
		return opts.StageDepthM
	}
	return math.Min(6.0, math.Max(pr.DepthM*0.25, 1.5))
}

// mirrorCoord は範囲 [lo, hi] 内で n 次鏡像の座標を返す(Allen & Berkley 1979)。
func mirrorCoord(s, lo, hi float64, n int) float64 {
	L := hi - lo
	u := s - lo
	if n%2 == 0 {
		return lo + float64(n)*L + u
	}
	return lo + float64(n+1)*L - u
}

// bounceCounts は軸方向の鏡像次数 n から、負側(lo壁)と正側(hi壁)の反射回数を返す。
func bounceCounts(n int) (loCount, hiCount int) {
	if n > 0 {
		return n / 2, (n + 1) / 2
	}
	if n < 0 {
		m := -n
		return (m + 1) / 2, m / 2
	}
	return 0, 0
}

// departureIndex は鏡像音源 s_img(n) の実スピーカーからの出射方向を得るためのリスナー鏡像次数。
// 奇数次は n、偶数次は -n で、|s_img(n) - l| == |l_img(depIdx) - s| となる。
func departureIndex(n int) int {
	if n%2 == 0 {
		return -n
	}
	return n
}

func primarySurface(img ImageSource) string {
	order := img.BounceLeft + img.BounceRight + img.BounceFront + img.BounceRear + img.BounceFloor + img.BounceCeiling
	if order > 1 {
		return "multi"
	}
	switch {
	case img.BounceLeft == 1:
		return "left"
	case img.BounceRight == 1:
		return "right"
	case img.BounceFront == 1:
		return "front"
	case img.BounceRear == 1:
		return "rear"
	case img.BounceFloor == 1:
		return "floor"
	case img.BounceCeiling == 1:
		return "ceiling"
	default:
		return "multi"
	}
}

// IsOutdoorRoom は天井高・材質から野外(壁・天井反射なし)かを返す。
func IsOutdoorRoom(pr Preset, r project.Reverb) bool {
	return r.CeilingHeightM <= 0 || r.WallMaterial == "outdoor" || (pr.WallMaterial == "outdoor" && r.CeilingHeightM <= 0)
}

// EnumerateImageSources はスピーカー s とリスナー l に対する鏡像音源一覧を返す。
func EnumerateImageSources(pr Preset, r project.Reverb, l project.Listener, s project.Speaker, opts EarlyOptions) []ImageSource {
	order := r.EarlyOrder
	if order < 1 {
		order = 1
	}
	if order > earlyMaxOrder {
		order = earlyMaxOrder
	}
	outdoor := IsOutdoorRoom(pr, r)
	x0, x1 := -pr.WidthM/2, pr.WidthM/2
	y0, y1 := -stageDepthFor(pr, opts), pr.DepthM
	z0, z1 := 0.0, math.Max(r.CeilingHeightM, 0.5)
	aim := spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg}

	// スピーカーが壁の外にある場合は鏡像生成の基準をわずかに内側にクランプする
	sx := math.Min(math.Max(s.X, x0+0.05), x1-0.05)
	sy := math.Min(math.Max(s.Y, y0+0.05), y1-0.05)
	sz := math.Min(math.Max(s.Z, z0+0.05), z1-0.05)
	if outdoor {
		sz = math.Max(s.Z, 0.05)
		// 野外は地面(z=0)の1次反射のみ
		ix, iy, iz := s.X, s.Y, -sz
		az, el, dist := spatial.Direction(l.X, l.Y, l.Z, l.YawDeg, ix, iy, iz)
		lzImg := -math.Max(l.Z, 0.05)
		depH, depV := spatial.SpeakerLocalAngles(s.X, s.Y, sz, aim, l.X, l.Y, lzImg)
		return []ImageSource{{
			NX: 0, NY: 0, NZ: -1,
			X: ix, Y: iy, Z: iz,
			AzDeg: az, ElDeg: el, DistM: dist,
			DepHDeg: depH, DepVDeg: depV,
			BounceFloor: 1,
			Surface:     "floor",
		}}
	}

	lx := math.Min(math.Max(l.X, x0+0.05), x1-0.05)
	ly := math.Min(math.Max(l.Y, y0+0.05), y1-0.05)
	lz := math.Min(math.Max(l.Z, z0+0.05), z1-0.05)

	var out []ImageSource
	for nx := -order; nx <= order; nx++ {
		for ny := -order; ny <= order; ny++ {
			for nz := -order; nz <= order; nz++ {
				sum := absInt(nx) + absInt(ny) + absInt(nz)
				if sum == 0 || sum > order {
					continue
				}
				ix := mirrorCoord(sx, x0, x1, nx)
				iy := mirrorCoord(sy, y0, y1, ny)
				iz := mirrorCoord(sz, z0, z1, nz)
				az, el, dist := spatial.Direction(lx, ly, lz, l.YawDeg, ix, iy, iz)

				lxDep := mirrorCoord(lx, x0, x1, departureIndex(nx))
				lyDep := mirrorCoord(ly, y0, y1, departureIndex(ny))
				lzDep := mirrorCoord(lz, z0, z1, departureIndex(nz))
				depH, depV := spatial.SpeakerLocalAngles(sx, sy, sz, aim, lxDep, lyDep, lzDep)

				bL, bR := bounceCounts(nx)
				bF, bB := bounceCounts(ny)
				bFl, bC := bounceCounts(nz)
				img := ImageSource{
					NX: nx, NY: ny, NZ: nz,
					X: ix, Y: iy, Z: iz,
					AzDeg: az, ElDeg: el, DistM: dist,
					DepHDeg: depH, DepVDeg: depV,
					BounceLeft: bL, BounceRight: bR,
					BounceFront: bF, BounceRear: bB,
					BounceFloor: bFl, BounceCeiling: bC,
				}
				img.Surface = primarySurface(img)
				out = append(out, img)
			}
		}
	}
	return out
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// reflectionMag は周波数 f(Hz) における、鏡像 img の鏡面反射ゲインと散乱ゲインを返す。
// 吸音率 α・散乱率 s に対し、エネルギー保存則:
//   - 鏡面反射エネルギー = ∏ (1 - α_b) * (1 - s_b)
//   - 散乱エネルギー     = ∏ (1 - α_b) - 鏡面反射エネルギー
func reflectionMag(f float64, img ImageSource, wall, floor Material) (spec, scat float64) {
	alphaW := math.Min(math.Max(interpBand(wall.Absorption, f), 0), 1)
	scatW := math.Min(math.Max(interpBand(wall.Scattering, f), 0), 1)
	alphaF := math.Min(math.Max(interpBand(floor.Absorption, f), 0), 1)
	scatF := math.Min(math.Max(interpBand(floor.Scattering, f), 0), 1)

	nWall := img.BounceLeft + img.BounceRight + img.BounceFront + img.BounceRear + img.BounceCeiling
	nFloor := img.BounceFloor

	eTotal := math.Pow(1-alphaW, float64(nWall)) * math.Pow(1-alphaF, float64(nFloor))
	eSpec := eTotal * math.Pow(1-scatW, float64(nWall)) * math.Pow(1-scatF, float64(nFloor))
	eScat := math.Max(eTotal-eSpec, 0)
	return math.Sqrt(eSpec), math.Sqrt(eScat)
}

// designMagFIR は振幅特性 magFn(f) を持つ線形位相FIR(長さ earlyFiltTaps)を設計する。
func designMagFIR(sr int, magFn func(f float64) float64) []float32 {
	return designMagFIRBins(sr, func(_ int, f float64) float64 { return magFn(f) })
}

// designMagFIRBins はビン番号 k と周波数 f(Hz) から振幅特性 magFn(k, f) を持つ線形位相FIRを設計する。
func designMagFIRBins(sr int, magFn func(k int, f float64) float64) []float32 {
	spec := make([]complex128, earlyFiltFFT/2+1)
	for k := range spec {
		m := magFn(k, float64(k)*float64(sr)/earlyFiltFFT)
		if math.IsNaN(m) || math.IsInf(m, 0) || m < 0 {
			m = 0
		}
		spec[k] = complex(m, 0)
	}
	imp := fourier.NewFFT(earlyFiltFFT).Sequence(nil, spec)
	h := make([]float32, earlyFiltTaps)
	c := (earlyFiltTaps - 1) / 2
	for i := range h {
		n := ((i-c)%earlyFiltFFT + earlyFiltFFT) % earlyFiltFFT
		w := 0.5 + 0.5*math.Cos(math.Pi*float64(i-c)/float64(c+1))
		h[i] = float32(imp[n] / earlyFiltFFT * w)
	}
	return h
}

// convolveShort は短いFIR同士を直接畳み込む。
func convolveShort(a, b []float32) []float32 {
	out := make([]float32, len(a)+len(b)-1)
	for i, av := range a {
		for j, bv := range b {
			out[i+j] += av * bv
		}
	}
	return out
}

// EarlyIRTailSamples は、この会場・設定で初期反射IRが必要としうる最大長(サンプル数)。
func EarlyIRTailSamples(pr Preset, r project.Reverb, l project.Listener, speakers []project.Speaker, sr int, opts EarlyOptions) int {
	maxDist := 0.0
	for _, s := range speakers {
		for _, img := range EnumerateImageSources(pr, r, l, s, opts) {
			if img.DistM > maxDist {
				maxDist = img.DistM
			}
		}
	}
	tail := spatial.DelaySamples(maxDist, sr) + int(earlyScatterMaxMs*1e-3*float64(sr)) + earlyFiltTaps + 256
	maxSamples := int(earlyMaxIRSec * float64(sr))
	return min(max(tail, 1), maxSamples)
}

// BuildSpeakerEarlyIR はスピーカー1本に対する方向別初期反射のステレオIR(L, R)を生成する。
// 出力の各要素は絶対時刻(0 = 音源発音時刻)からの応答なので、直接音と時間軸が一致する。
func BuildSpeakerEarlyIR(pr Preset, r project.Reverb, l project.Listener, s project.Speaker, set spatial.Set, sr int, opts EarlyOptions) [][]float32 {
	imgs := EnumerateImageSources(pr, r, l, s, opts)
	if len(imgs) == 0 {
		return [][]float32{{0}, {0}}
	}
	wall := wallWithAudience(GetMaterial(r.WallMaterial), r.AudienceDensity)
	floor := floorMaterial(r.AudienceDensity)

	maxLen := int(earlyMaxIRSec * float64(sr))
	filtCenter := (earlyFiltTaps - 1) / 2
	scatterLen := max(int(earlyScatterMaxMs*1e-3*float64(sr)), 1)

	// まず必要長さを決める
	irLen := 1
	hrirs := make([]spatial.HRIR, len(imgs))
	for i, img := range imgs {
		h := set.Lookup(img.AzDeg, img.ElDeg)
		hrirs[i] = h
		d := spatial.DelaySamples(img.DistM, sr)
		end := d + len(h.L) + filtCenter + scatterLen + 1
		if end > irLen {
			irLen = end
		}
	}
	irLen = min(irLen, maxLen)
	out := [][]float32{make([]float32, irLen), make([]float32, irLen)}

	// 散乱用の決定論的シード(スピーカー・会場・設定に固定)
	hash := fnv.New64a()
	hash.Write([]byte(pr.ID))
	hash.Write([]byte(s.ID))
	hash.Write([]byte(r.WallMaterial))
	baseSeed := int64(hash.Sum64())

	for i, img := range imgs {
		delay := spatial.DelaySamples(img.DistM, sr)
		if delay >= irLen {
			continue
		}
		distGain := spatial.Gain(img.DistM, opts.Rolloff)
		// 詳細ラインアレイは鏡像ごとに1回だけ指向性スペクトル(実経路長・出射方向)を計算し、鏡面・散乱で共用する
		var dirSpec []float64
		if opts.Directivity.Mode == spatial.DirectivityLineArrayDetailed {
			dirSpec = spatial.DetailedArraySpectrum(img.DistM, opts.Rolloff, img.DepHDeg, img.DepVDeg, opts.Directivity, sr, earlyFiltFFT/2+1)
		}
		dirGainAt := func(k int, f float64) float64 {
			if dirSpec != nil {
				return dirSpec[k]
			}
			return spatial.DirectivityGain(f, img.DepHDeg, img.DepVDeg, opts.Directivity)
		}
		// 鏡面成分の周波数特性(壁材質・観客密度 × PA指向性 × 空気吸収)
		specFIR := designMagFIRBins(sr, func(k int, f float64) float64 {
			sm, _ := reflectionMag(f, img, wall, floor)
			g := sm * dirGainAt(k, f)
			if opts.AirAbsorption > 0 && img.DistM > 0 {
				attn := math.Min(opts.AirAbsorption*spatial.AirAbsorptionDbPerM(f)*img.DistM, 80.0)
				if opts.AirComp.Amount > 0 && opts.AirComp.RefDistM > 0 {
					attn -= opts.AirComp.BoostDb(f, opts.AirAbsorption)
				}
				g *= math.Pow(10, -attn/20)
			}
			return g * distGain
		})
		h := hrirs[i]
		// HRIR と合成し、線形位相フィルタの群遅延 filtCenter を引いて到着時刻を合わせる
		fl := convolveShort(h.L, specFIR)
		fr := convolveShort(h.R, specFIR)
		start := delay - filtCenter
		for k := range fl {
			if j := start + k; j >= 0 && j < irLen {
				out[0][j] += fl[k]
				out[1][j] += fr[k]
			}
		}

		// 散乱成分(壁面や観客密度でエネルギーが大きいときだけ短い拡散バーストを加える)
		_, scatMid := reflectionMag(1000, img, wall, floor)
		if scatMid > 0.02 {
			rng := rand.New(rand.NewSource(baseSeed + int64(i)*104729 + int64(img.NX*31+img.NY*17+img.NZ*7)))
			// 鏡面と同じ方向・距離・指向性・散乱帯域特性の短い減衰ノイズ
			scatFIR := designMagFIRBins(sr, func(k int, f float64) float64 {
				_, scm := reflectionMag(f, img, wall, floor)
				g := scm * dirGainAt(k, f)
				if opts.AirAbsorption > 0 && img.DistM > 0 {
					attn := math.Min(opts.AirAbsorption*spatial.AirAbsorptionDbPerM(f)*img.DistM, 80.0)
					if opts.AirComp.Amount > 0 && opts.AirComp.RefDistM > 0 {
						attn -= opts.AirComp.BoostDb(f, opts.AirAbsorption)
					}
					g *= math.Pow(10, -attn/20)
				}
				return g * distGain
			})
			burst := make([]float32, scatterLen)
			// 単位エネルギーに正規化された指数減衰バースト(立ち上がりあり)
			var eSum float64
			fade := max(scatterLen/6, 1)
			for k := range burst {
				env := math.Exp(-3.0 * float64(k) / float64(scatterLen))
				if k < fade {
					env *= float64(k) / float64(fade)
				}
				v := (rng.Float64()*2 - 1) * env
				burst[k] = float32(v)
				eSum += v * v
			}
			if eSum > 0 {
				norm := float32(1.0 / math.Sqrt(eSum))
				for k := range burst {
					burst[k] *= norm
				}
			}
			// 散乱エネルギーは同じ方向へ少し遅れて(直達反射の直後 2ms 程度から)広がる
			sl := convolveShort(convolveShort(burst, scatFIR), h.L)
			srBuf := convolveShort(convolveShort(burst, scatFIR), h.R)
			scatStart := delay + max(int(0.002*float64(sr)), 1) - filtCenter
			for k := range sl {
				if j := scatStart + k; j >= 0 && j < irLen {
					out[0][j] += sl[k]
					out[1][j] += srBuf[k]
				}
			}
		}
	}
	return out
}
