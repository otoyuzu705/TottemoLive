package venue

import (
	"fmt"
	"math"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

const (
	subCancelRatioGuard    = 1e-2
	subPhaseSkipWrapDeg    = 15.0
	subPairMaxXDiffM       = 0.5
	subMaxDropDb           = 60.0
	defaultSubCrossoverHz  = 90.0
	defaultDistanceRolloff = 0.55
	SubGuardNoMains        = "no-mains"
	SubGuardNoSubs         = "no-subs"
	SubGuardCancelled      = "cancelled"
)

// SubUnitTiming はサブウーファー1台ごとの実効遅延と到達時間。
type SubUnitTiming struct {
	ID           string  `json:"id"`
	ConfiguredMs float64 `json:"configuredMs"`
	AutoMs       float64 `json:"autoMs"`
	EffectiveMs  float64 `json:"effectiveMs"`
	FOHArrivalMs float64 `json:"fohArrivalMs"`
	Inverted     bool    `json:"inverted"`
}

// SubPairTiming は前後ペア(前列=正相、後列=逆相)の遅延差情報。
type SubPairTiming struct {
	FrontID          string  `json:"frontId"`
	RearID           string  `json:"rearId"`
	SpacingMs        float64 `json:"spacingMs"`
	ConfiguredDiffMs float64 `json:"configuredDiffMs"`
	EffectiveDiffMs  float64 `json:"effectiveDiffMs"`
	FOHDiffMs        float64 `json:"fohDiffMs"`
}

// SubTiming は会場基準点(FOH)におけるサブの時間合わせ状態と再計算の提案。
type SubTiming struct {
	Units            []SubUnitTiming `json:"units"`
	Pairs            []SubPairTiming `json:"pairs"`
	CrossoverHz      float64         `json:"crossoverHz"`
	PhaseDiffDeg     float64         `json:"phaseDiffDeg"`
	DropDb           float64         `json:"dropDb"`
	CommonDelayMs    float64         `json:"commonDelayMs"`
	ProposedCommonMs float64         `json:"proposedCommonMs"`
	Capped           bool            `json:"capped"`
	Guarded          string          `json:"guarded"`
	CurrentCancelled bool            `json:"currentCancelled"`
}

type pathSum struct {
	re     float64
	im     float64
	absSum float64
	meanMs float64
}

func wrapPi(rad float64) float64 {
	const twoPi = math.Pi * 2
	x := math.Mod(rad+math.Pi, twoPi)
	if x < 0 {
		x += twoPi
	}
	return x - math.Pi
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clampSubDelayMs(ms float64) float64 {
	if !isFiniteFloat(ms) || ms < project.SubDelayMinMs {
		return project.SubDelayMinMs
	}
	if ms > project.SubDelayMaxMs {
		return project.SubDelayMaxMs
	}
	return ms
}

func subDist3(a [3]float64, b [3]float64) float64 {
	dx := a[0] - b[0]
	dy := a[1] - b[1]
	dz := a[2] - b[2]
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

func samplesToMs(samp, sr int) float64 {
	return float64(samp) * 1000.0 / float64(sr)
}

func effectiveCrossoverHz(fc float64, sr int) float64 {
	if !isFiniteFloat(fc) || fc <= 0 {
		return defaultSubCrossoverHz
	}
	maxHz := float64(sr) * 0.49
	if fc < 1 {
		return 1
	}
	if fc > maxHz {
		return maxHz
	}
	return fc
}

func effectiveRolloff(rolloff float64) float64 {
	if !isFiniteFloat(rolloff) {
		return defaultDistanceRolloff
	}
	if rolloff < 0 {
		return 0
	}
	return rolloff
}

func sumMainDirectPath(mains []project.Speaker, ref [3]float64, sr int, omega, rolloff float64) pathSum {
	var out pathSum
	var wSum, tSum float64
	for _, m := range mains {
		dist := subDist3([3]float64{m.X, m.Y, m.Z}, ref)
		amp := spatial.Gain(dist, rolloff)
		samp := spatial.DelaySamples(dist, sr)
		s, c := math.Sincos(-omega * float64(samp))
		out.re += amp * c
		out.im += amp * s
		out.absSum += amp
		wSum += amp
		tSum += amp * (dist / spatial.SpeedOfSound * 1000.0)
	}
	if wSum > 0 {
		out.meanMs = tSum / wSum
	}
	return out
}

func sumSubDirectPathUnits(units []spatial.SubUnit, ref [3]float64, sr int, omega, rolloff float64) pathSum {
	var out pathSum
	var wSum, tSum float64
	for _, u := range units {
		dist := subDist3([3]float64{u.X, u.Y, u.Z}, ref)
		amp := spatial.Gain(dist, rolloff) * u.GainLin
		samp := spatial.DelaySamples(dist, sr) + u.ExtraDelaySamp
		s, c := math.Sincos(-omega * float64(samp))
		g := u.Polarity * amp
		out.re += g * c
		out.im += g * s
		out.absSum += amp
		wSum += amp
		tSum += amp * (dist/spatial.SpeedOfSound*1000.0 + samplesToMs(u.ExtraDelaySamp, sr))
	}
	if wSum > 0 {
		out.meanMs = tSum / wSum
	}
	return out
}

func sumSubDirectPathSpeakers(subs []project.Speaker, delaysMs []float64, ref [3]float64, sr int, omega, rolloff float64) pathSum {
	var out pathSum
	var wSum, tSum float64
	for i, sp := range subs {
		dist := subDist3([3]float64{sp.X, sp.Y, sp.Z}, ref)
		amp := spatial.Gain(dist, rolloff) * dsp.DbToLin(sp.SubGainDb)
		pol := 1.0
		if sp.SubPolarity == project.SubPolarityInverted {
			pol = -1.0
		}
		delayMs := delaysMs[i]
		samp := spatial.DelaySamples(dist, sr) + int(math.Round(delayMs*1e-3*float64(sr)))
		s, c := math.Sincos(-omega * float64(samp))
		g := pol * amp
		out.re += g * c
		out.im += g * s
		out.absSum += amp
		wSum += amp
		tSum += amp * (dist/spatial.SpeedOfSound*1000.0 + delayMs)
	}
	if wSum > 0 {
		out.meanMs = tSum / wSum
	}
	return out
}

func isCancelled(sum pathSum) bool {
	mag := math.Hypot(sum.re, sum.im)
	return !isFiniteFloat(mag) || sum.absSum <= 0 || mag < sum.absSum*subCancelRatioGuard
}

func computeCommonDelay(
	mains []project.Speaker,
	subs []project.Speaker,
	relDelaysMs []float64,
	ref [3]float64,
	fc, rolloff float64,
	sr int,
) (commonDelayMs float64, capped bool, guarded string) {
	if len(mains) == 0 {
		return 0, false, SubGuardNoMains
	}
	if len(subs) == 0 {
		return 0, false, SubGuardNoSubs
	}

	omega := 2 * math.Pi * fc / float64(sr)
	main := sumMainDirectPath(mains, ref, sr, omega, rolloff)
	sub := sumSubDirectPathSpeakers(subs, relDelaysMs, ref, sr, omega, rolloff)
	if isCancelled(main) || isCancelled(sub) {
		return 0, false, SubGuardCancelled
	}

	diffRad := wrapPi(math.Atan2(sub.im, sub.re) - math.Atan2(main.im, main.re))
	periodMs := 1000.0 / fc
	omegaMs := 2 * math.Pi * fc / 1000.0
	tau0Ms := diffRad / omegaMs
	tauPosMs := math.Mod(math.Mod(tau0Ms, periodMs)+periodMs, periodMs)
	meanDiffMs := main.meanMs - sub.meanMs
	rawMs := tau0Ms + math.Round((meanDiffMs-tau0Ms)/periodMs)*periodMs

	maxBaseMs := 0.0
	for _, d := range relDelaysMs {
		if d > maxBaseMs {
			maxBaseMs = d
		}
	}
	maxCommonMs := math.Max(0, math.Floor((project.SubDelayMaxMs-maxBaseMs)*100+1e-9)/100)

	chosenMs := rawMs
	if rawMs < 0 {
		if math.Abs(diffRad*180.0/math.Pi) < subPhaseSkipWrapDeg {
			chosenMs = 0
		} else if tauPosMs <= maxCommonMs {
			chosenMs = tauPosMs
		} else {
			capped = true
			if math.Abs(wrapPi(diffRad-omegaMs*maxCommonMs)) < math.Abs(diffRad) {
				chosenMs = maxCommonMs
			} else {
				chosenMs = 0
			}
		}
	} else if rawMs > maxCommonMs {
		capped = true
		kMax := math.Floor((maxCommonMs - tau0Ms) / periodMs)
		candidateMs := tau0Ms + kMax*periodMs
		if kMax >= 0 && candidateMs >= 0 {
			chosenMs = candidateMs
		} else if math.Abs(wrapPi(diffRad-omegaMs*maxCommonMs)) < math.Abs(diffRad) {
			chosenMs = maxCommonMs
		} else {
			chosenMs = 0
		}
	}

	rounded := round2(chosenMs)
	if rounded < 0 {
		rounded = 0
	} else if rounded > maxCommonMs {
		rounded = maxCommonMs
	}
	return rounded, capped, ""
}

func relativeSubDelays(subs []project.Speaker) (minDelay float64, rel []float64) {
	rel = make([]float64, len(subs))
	if len(subs) == 0 {
		return 0, rel
	}
	minDelay = clampSubDelayMs(subs[0].SubDelayMs)
	for _, s := range subs[1:] {
		if d := clampSubDelayMs(s.SubDelayMs); d < minDelay {
			minDelay = d
		}
	}
	for i, s := range subs {
		rel[i] = clampSubDelayMs(clampSubDelayMs(s.SubDelayMs) - minDelay)
	}
	return minDelay, rel
}

func detectSubPairs(subs []project.Speaker, units []SubUnitTiming, foh []int, sr int) []SubPairTiming {
	pairs := []SubPairTiming{}
	for ri, r := range subs {
		if r.SubPolarity != project.SubPolarityInverted {
			continue
		}
		bestIdx := -1
		bestDist := math.Inf(1)
		bestDy := math.Inf(1)
		for fi, f := range subs {
			if f.SubPolarity == project.SubPolarityInverted {
				continue
			}
			dx := math.Abs(f.X - r.X)
			dy := f.Y - r.Y
			if dx > subPairMaxXDiffM+1e-9 || dy <= 0 {
				continue
			}
			dist := math.Hypot(dx, dy)
			if dist < bestDist-1e-12 || (math.Abs(dist-bestDist) <= 1e-12 && dy < bestDy) {
				bestIdx = fi
				bestDist = dist
				bestDy = dy
			}
		}
		if bestIdx < 0 {
			continue
		}
		f := subs[bestIdx]
		fohFront := int(math.Round(f.SubDelayMs * 1e-3 * float64(sr)))
		fohRear := int(math.Round(r.SubDelayMs * 1e-3 * float64(sr)))
		if bestIdx < len(foh) {
			fohFront += foh[bestIdx]
		}
		if ri < len(foh) {
			fohRear += foh[ri]
		}
		pairs = append(pairs, SubPairTiming{
			FrontID:          f.ID,
			RearID:           r.ID,
			SpacingMs:        (f.Y - r.Y) / spatial.SpeedOfSound * 1000.0,
			ConfiguredDiffMs: r.SubDelayMs - f.SubDelayMs,
			EffectiveDiffMs:  units[ri].EffectiveMs - units[bestIdx].EffectiveMs,
			FOHDiffMs:        samplesToMs(fohRear-fohFront, sr),
		})
	}
	return pairs
}

// SubTimingFor はプロジェクトと会場の基準点(FOH)におけるサブの時間合わせ状態と再計算の提案を返す。
// サブが off でも配置確認のため計算し、classic では実際に再生される値(各台設定無効)を返す。
func SubTimingFor(p project.Project) (SubTiming, error) {
	p = p.Clone()
	p.Normalize()
	pr, ok := Get(p.Venue.Preset)
	if !ok {
		return SubTiming{}, fmt.Errorf("venue: unknown preset %q", p.Venue.Preset)
	}

	const sr = project.OutputSampleRate
	fc := effectiveCrossoverHz(p.Sub.CrossoverHz, sr)
	rolloff := effectiveRolloff(p.Spatial.DistanceRolloff)
	ref := FOHReference(pr)

	physical := p.Sub.Model == project.SubModelPhysical
	usesFOH := !physical || p.Sub.Alignment != project.SubAlignManual

	params := SubModelParamsFor(pr, p, sr)
	foh := SubAlignDelays(p, pr, sr)

	units := make([]SubUnitTiming, len(p.Venue.Subs))
	for i, s := range p.Venue.Subs {
		propSamp := spatial.DelaySamples(subDist3([3]float64{s.X, s.Y, s.Z}, ref), sr)
		autoSamp := 0
		if usesFOH && i < len(foh) {
			autoSamp = foh[i]
		}
		effSamp := 0
		if i < len(params.Subs) {
			effSamp = params.Subs[i].ExtraDelaySamp
		}
		cfgMs := 0.0
		inv := false
		if physical {
			cfgMs = s.SubDelayMs
			inv = s.SubPolarity == project.SubPolarityInverted
		}
		effMs := samplesToMs(effSamp, sr)
		units[i] = SubUnitTiming{
			ID:           s.ID,
			ConfiguredMs: cfgMs,
			AutoMs:       samplesToMs(autoSamp, sr),
			EffectiveMs:  effMs,
			FOHArrivalMs: samplesToMs(propSamp+effSamp, sr),
			Inverted:     inv,
		}
	}

	pairs := []SubPairTiming{}
	commonMs := 0.0
	if physical {
		pairs = detectSubPairs(p.Venue.Subs, units, foh, sr)
		commonMs, _ = relativeSubDelays(p.Venue.Subs)
	}

	_, relDelays := relativeSubDelays(p.Venue.Subs)
	proposedMs, capped, propGuard := computeCommonDelay(p.Venue.Speakers, p.Venue.Subs, relDelays, ref, fc, rolloff, sr)

	phaseDiffDeg := 0.0
	dropDb := 0.0
	guarded := propGuard
	currentCancelled := false
	if len(p.Venue.Speakers) > 0 && len(p.Venue.Subs) > 0 {
		omega := 2 * math.Pi * fc / float64(sr)
		main := sumMainDirectPath(p.Venue.Speakers, ref, sr, omega, rolloff)
		sub := sumSubDirectPathUnits(params.Subs, ref, sr, omega, rolloff)
		if isCancelled(main) || isCancelled(sub) {
			currentCancelled = true
		} else {
			diffRad := wrapPi(math.Atan2(sub.im, sub.re) - math.Atan2(main.im, main.re))
			phaseDiffDeg = diffRad * 180.0 / math.Pi
			drop := -20.0 * math.Log10(math.Max(math.Abs(math.Cos(diffRad/2)), 1e-12))
			if drop < 0 {
				drop = 0
			} else if drop > subMaxDropDb {
				drop = subMaxDropDb
			}
			dropDb = drop
		}
	}

	return SubTiming{
		Units:            units,
		Pairs:            pairs,
		CrossoverHz:      fc,
		PhaseDiffDeg:     phaseDiffDeg,
		DropDb:           dropDb,
		CommonDelayMs:    commonMs,
		ProposedCommonMs: proposedMs,
		Capped:           capped,
		Guarded:          guarded,
		CurrentCancelled: currentCancelled,
	}, nil
}

// AlignSubArray は各台の subDelayMs から共通分(最小値)を引いた相対差を保ったまま、
// FOH基準点でメインと位相を合わせる共通遅延を再計算して全台に加え、sub.model=physical / sub.alignment=manual にする。
// guarded(no-mains / no-subs / cancelled)のときは、遅延・model・alignment を何も変えずに返す。
// 引数の p は書き換えない。
func AlignSubArray(p project.Project) (project.Project, SubTiming, error) {
	orig := p.Clone()
	norm := orig.Clone()
	norm.Normalize()

	pr, ok := Get(norm.Venue.Preset)
	if !ok {
		return orig, SubTiming{}, fmt.Errorf("venue: unknown preset %q", norm.Venue.Preset)
	}

	const sr = project.OutputSampleRate
	fc := effectiveCrossoverHz(norm.Sub.CrossoverHz, sr)
	rolloff := effectiveRolloff(norm.Spatial.DistanceRolloff)
	ref := FOHReference(pr)

	_, relDelays := relativeSubDelays(norm.Venue.Subs)
	commonMs, _, guarded := computeCommonDelay(norm.Venue.Speakers, norm.Venue.Subs, relDelays, ref, fc, rolloff, sr)
	if guarded != "" {
		timing, err := SubTimingFor(orig)
		if err != nil {
			return orig, SubTiming{}, err
		}
		timing.Guarded = guarded
		return orig, timing, nil
	}

	out := norm.Clone()
	out.Sub.Model = project.SubModelPhysical
	out.Sub.Alignment = project.SubAlignManual
	for i := range out.Venue.Subs {
		out.Venue.Subs[i].SubDelayMs = round2(clampSubDelayMs(relDelays[i] + commonMs))
	}

	timing, err := SubTimingFor(out)
	if err != nil {
		return orig, SubTiming{}, err
	}
	return out, timing, nil
}
