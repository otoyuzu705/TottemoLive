package venue

import (
	"fmt"
	"math"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

// FOHReference はサブの時間合わせと空気吸収補正の基準点(客席中央、奥行の半分、耳の高さ)。
func FOHReference(pr Preset) [3]float64 {
	return [3]float64{0, pr.DepthM / 2, 1.2}
}

// SubAlignDelays はサブごとのFOH自動整合遅延(サンプル数)。
func SubAlignDelays(p project.Project, pr Preset, sr int) []int {
	pos := func(sp []project.Speaker) [][3]float64 {
		out := make([][3]float64, len(sp))
		for i, s := range sp {
			out[i] = [3]float64{s.X, s.Y, s.Z}
		}
		return out
	}
	return spatial.SubAlignDelays(FOHReference(pr), pos(p.Venue.Speakers), pos(p.Venue.Subs), sr)
}

// SubModelParamsFor はプロジェクトと会場プリセットからサブ物理モデルの共通パラメーターを組み立てる。
// classic 時は各台設定・一次反射・軸モードをすべて無効化し、FOH自動遅延のみを有効にする。
func SubModelParamsFor(pr Preset, p project.Project, sr int) spatial.SubModelParams {
	physical := p.Sub.Model == project.SubModelPhysical
	var foh []int
	if !physical || p.Sub.Alignment != project.SubAlignManual {
		foh = SubAlignDelays(p, pr, sr)
	}

	subs := make([]spatial.SubUnit, len(p.Venue.Subs))
	for i, s := range p.Venue.Subs {
		extra := 0
		if i < len(foh) {
			extra = foh[i]
		}
		pol := 1.0
		gainLin := 1.0
		if physical {
			extra += int(math.Round(s.SubDelayMs * 1e-3 * float64(sr)))
			if s.SubPolarity == project.SubPolarityInverted {
				pol = -1.0
			}
			gainLin = dsp.DbToLin(s.SubGainDb)
		}
		subs[i] = spatial.SubUnit{
			X: s.X, Y: s.Y, Z: s.Z,
			ExtraDelaySamp: extra,
			Polarity:       pol,
			GainLin:        gainLin,
		}
	}

	stageD := stageDepthFor(pr, EarlyOptions{})
	outdoor := IsOutdoorRoom(pr, p.Reverb)
	room := spatial.SubRoom{
		WidthM:  pr.WidthM,
		DepthM:  pr.DepthM + stageD,
		HeightM: p.Reverb.CeilingHeightM,
		X0:      -pr.WidthM / 2,
		Y0:      -stageD,
		Outdoor: outdoor,
	}
	if physical {
		floorMat := floorMaterial(p.Reverb.AudienceDensity)
		alphaF := math.Min(math.Max(floorMat.Absorption[0], 0), 1)
		room.FloorRefl = math.Sqrt(1 - alphaF)
		if !outdoor {
			wallMat := wallWithAudience(GetMaterial(p.Reverb.WallMaterial), p.Reverb.AudienceDensity)
			alphaW := math.Min(math.Max(wallMat.Absorption[0], 0), 1)
			room.WallRefl = math.Sqrt(1 - alphaW)
			baseRT := pr.RT60Sec * math.Max(p.Reverb.DecayScale, 0.05) * AudienceRTScale(p.Reverb.AudienceDensity)
			wallDamp := 1.0 + 3.0*alphaW
			room.ModeRTSec = baseRT / wallDamp
		}
	}

	reflMix, modeMix := 0.0, 0.0
	if physical {
		reflMix = p.Sub.ReflectionMix
		if !outdoor {
			modeMix = p.Sub.ModeMix
		}
	}

	return spatial.SubModelParams{
		SampleRate:    sr,
		Physical:      physical,
		Rolloff:       p.Spatial.DistanceRolloff,
		ReflectionMix: reflMix,
		ModeMix:       modeMix,
		Room:          room,
		Subs:          subs,
	}
}

// SubPhysicalTailSamples は物理サブモデルが持ちうる尾長(サンプル数)。classic/無効時は 0。
func SubPhysicalTailSamples(pr Preset, p project.Project, sr int) int {
	if p.Sub.Enabled != "on" || p.Sub.Model != project.SubModelPhysical || len(p.Venue.Subs) == 0 {
		return 0
	}
	params := SubModelParamsFor(pr, p, sr)
	// リスナー位置の反射最大距離を見積もるため現在の listener を使う
	return spatial.SubPhysicalMaxTailSamples(params, p.Listener.X, p.Listener.Y, p.Listener.Z)
}

// SubHeatmap は音源・ffmpeg不要でサブ音圧分布(dB、行優先)を返す。
// サブ無効またはサブ台数0のときは全面 -60dB を返す。
func SubHeatmap(p project.Project, hz float64, cols, rows int) ([]float64, error) {
	p = p.Clone()
	p.Normalize()
	pr, ok := Get(p.Venue.Preset)
	if !ok {
		return nil, fmt.Errorf("venue: unknown preset %q", p.Venue.Preset)
	}
	if p.Sub.Enabled != "on" || len(p.Venue.Subs) == 0 {
		if cols < 1 || rows < 1 {
			return nil, fmt.Errorf("spatial: heatmap grid must be positive (%dx%d)", cols, rows)
		}
		if cols > spatial.SubHeatmapMaxDim || rows > spatial.SubHeatmapMaxDim || int64(cols)*int64(rows) > spatial.SubHeatmapMaxCells {
			return nil, fmt.Errorf("spatial: heatmap grid too large (%dx%d)", cols, rows)
		}
		if math.IsNaN(hz) || math.IsInf(hz, 0) || hz <= 0 {
			return nil, fmt.Errorf("spatial: invalid heatmap frequency %v", hz)
		}
		out := make([]float64, cols*rows)
		for i := range out {
			out[i] = spatial.SubHeatmapMinDb
		}
		return out, nil
	}
	params := SubModelParamsFor(pr, p, project.OutputSampleRate)
	return spatial.SubHeatmap(params, pr.WidthM, pr.DepthM, p.Listener.Z, hz, cols, rows)
}
