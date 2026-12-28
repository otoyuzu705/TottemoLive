package venue

import (
	"testing"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

func irEnergy(ir [][]float32) float64 {
	s := 0.0
	for _, ch := range ir {
		for _, v := range ch {
			s += float64(v) * float64(v)
		}
	}
	return s
}

func TestEnumerateImageSourcesAllSurfaces(t *testing.T) {
	pr, _ := Get("hall")
	r := pr.Reverb
	l := project.Listener{X: 0, Y: 18, Z: 1.2}
	s := pr.Speakers[0]

	// 1次反射は6面(左右壁・前壁・後壁・床・天井)すべてが出る
	r.EarlyOrder = 1
	imgs := EnumerateImageSources(pr, r, l, s, EarlyOptions{})
	if len(imgs) != 6 {
		t.Fatalf("order 1 expected 6 image sources, got %d", len(imgs))
	}
	seen := map[string]bool{}
	for _, img := range imgs {
		seen[img.Surface] = true
	}
	for _, want := range []string{"left", "right", "front", "rear", "floor", "ceiling"} {
		if !seen[want] {
			t.Errorf("missing 1st-order surface %q (got %v)", want, seen)
		}
	}

	// 2次反射まで含めると 24 個
	r.EarlyOrder = 2
	imgs2 := EnumerateImageSources(pr, r, l, s, EarlyOptions{})
	if len(imgs2) != 24 {
		t.Fatalf("order 2 expected 24 image sources, got %d", len(imgs2))
	}

	// 天井高を上げると、天井反射の距離が伸び仰角が上がる
	rLow := r
	rLow.EarlyOrder = 1
	rLow.CeilingHeightM = 10
	rHigh := rLow
	rHigh.CeilingHeightM = 24
	findCeiling := func(rv project.Reverb) ImageSource {
		for _, img := range EnumerateImageSources(pr, rv, l, s, EarlyOptions{}) {
			if img.Surface == "ceiling" {
				return img
			}
		}
		t.Fatal("ceiling image missing")
		return ImageSource{}
	}
	cLow, cHigh := findCeiling(rLow), findCeiling(rHigh)
	if cHigh.DistM <= cLow.DistM || cHigh.ElDeg <= cLow.ElDeg {
		t.Errorf("higher ceiling should raise dist & elevation: low=(%.1fm, %.1f°) high=(%.1fm, %.1f°)",
			cLow.DistM, cLow.ElDeg, cHigh.DistM, cHigh.ElDeg)
	}

	// 野外(天井高0 / outdoor材質)では床反射のみ
	outPr, _ := Get("outdoor")
	outImgs := EnumerateImageSources(outPr, outPr.Reverb, l, outPr.Speakers[0], EarlyOptions{})
	if len(outImgs) != 1 || outImgs[0].Surface != "floor" {
		t.Errorf("outdoor should have only floor reflection, got %+v", outImgs)
	}
}

func TestEarlyIRMaterialAndAudienceDensity(t *testing.T) {
	pr, _ := Get("hall")
	set, err := spatial.LoadSet(spatial.KemarName, 48000, spatial.SetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	l := project.Listener{X: 0, Y: 18, Z: 1.2}
	s := pr.Speakers[0]
	opts := EarlyOptions{Rolloff: 0.55, AirAbsorption: 1}

	rConc := pr.Reverb
	rConc.WallMaterial = "concrete"
	rConc.AudienceDensity = 0
	rCurt := rConc
	rCurt.WallMaterial = "curtain"

	eConc := irEnergy(BuildSpeakerEarlyIR(pr, rConc, l, s, set, 48000, opts))
	eCurt := irEnergy(BuildSpeakerEarlyIR(pr, rCurt, l, s, set, 48000, opts))
	if eCurt >= eConc {
		t.Errorf("curtain should absorb more early reflection energy than concrete: curtain=%v concrete=%v", eCurt, eConc)
	}

	// 観客密度 0 -> 1 で床の鏡面反射が弱まり、吸音と散乱が効いて全体エネルギーが下がる
	rFull := rConc
	rFull.AudienceDensity = 1.0
	eEmpty := irEnergy(BuildSpeakerEarlyIR(pr, rConc, l, s, set, 48000, opts))
	eFull := irEnergy(BuildSpeakerEarlyIR(pr, rFull, l, s, set, 48000, opts))
	if eFull >= eEmpty {
		t.Errorf("audience should reduce total early reflection energy: full=%v empty=%v", eFull, eEmpty)
	}
	if AudienceRTScale(1) >= AudienceRTScale(0) || AudienceHighDampScale(1) >= AudienceHighDampScale(0) {
		t.Error("audience density should shorten RT and lower high damp frequency")
	}
}

func TestEarlyIRWithLineArrayReducesCeilingEnergy(t *testing.T) {
	pr, _ := Get("hall")
	set, _ := spatial.LoadSet(spatial.BrownDudaName, 48000, spatial.SetOptions{HeadShadow: 1})
	l := project.Listener{X: 0, Y: 18, Z: 1.2}
	s := project.Speaker{ID: "L", X: -6, Y: 0, Z: 6, AimYawDeg: -5, AimTiltDeg: -10}
	r := pr.Reverb
	r.EarlyOrder = 1
	r.WallMaterial = "concrete"

	omniOpts := EarlyOptions{Rolloff: 0.55, Directivity: spatial.DirectivityParams{Mode: spatial.DirectivityOmni}}
	arrOpts := EarlyOptions{
		Rolloff: 0.55,
		Directivity: spatial.DirectivityParams{
			Mode: spatial.DirectivityLineArray, HorizDeg: 90, VertDeg: 60,
			ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 0,
		},
	}
	eOmni := irEnergy(BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, omniOpts))
	eArr := irEnergy(BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, arrOpts))
	if eArr >= eOmni {
		t.Errorf("line array should radiate less energy into wall/ceiling early reflections than omni: array=%v omni=%v", eArr, eOmni)
	}
}

func TestCriticalDistanceFor(t *testing.T) {
	arena, _ := Get("arena")
	r := arena.Reverb
	rLow := r
	rLow.CeilingHeightM = 12
	rHigh := r
	rHigh.CeilingHeightM = 40
	if CriticalDistanceFor(arena, rHigh) <= CriticalDistanceFor(arena, rLow) {
		t.Error("higher ceiling should increase volume and critical distance")
	}
	rEmpty := r
	rEmpty.AudienceDensity = 0
	rFull := r
	rFull.AudienceDensity = 1
	if CriticalDistanceFor(arena, rFull) <= CriticalDistanceFor(arena, rEmpty) {
		t.Error("higher audience density should shorten RT and increase critical distance")
	}
}

func TestEarlyIRWithLineArrayDetailed(t *testing.T) {
	pr, _ := Get("hall")
	set, _ := spatial.LoadSet(spatial.BrownDudaName, 48000, spatial.SetOptions{HeadShadow: 1})
	l := project.Listener{X: 0, Y: 18, Z: 1.2}
	s := project.Speaker{ID: "L", X: -6, Y: 0, Z: 6, AimYawDeg: -5, AimTiltDeg: -10}
	r := pr.Reverb
	r.EarlyOrder = 1
	r.WallMaterial = "concrete"

	omniOpts := EarlyOptions{Rolloff: 0.55, AirAbsorption: 1, Directivity: spatial.DirectivityParams{Mode: spatial.DirectivityOmni}}
	hornOpts := EarlyOptions{Rolloff: 0.55, AirAbsorption: 1, Directivity: spatial.DirectivityParams{Mode: spatial.DirectivityHorn, HorizDeg: 90, VertDeg: 60}}
	arrOpts := EarlyOptions{
		Rolloff: 0.55, AirAbsorption: 1,
		Directivity: spatial.DirectivityParams{
			Mode: spatial.DirectivityLineArray, HorizDeg: 90, VertDeg: 60,
			ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4,
		},
	}
	detOpts := EarlyOptions{
		Rolloff: 0.55, AirAbsorption: 1,
		Directivity: spatial.DirectivityParams{
			Mode: spatial.DirectivityLineArrayDetailed, HorizDeg: 90, VertDeg: 60,
			ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4,
		},
	}
	detOneOpts := detOpts
	detOneOpts.Directivity.ArrayElements = 1

	irOmni := BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, omniOpts)
	irHorn := BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, hornOpts)
	irArr := BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, arrOpts)
	irDet := BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, detOpts)
	irDetOne := BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, detOneOpts)

	eOmni, eHorn, eArr, eDet := irEnergy(irOmni), irEnergy(irHorn), irEnergy(irArr), irEnergy(irDet)
	t.Logf("early IR energy: omni=%.6f horn=%.6f line-array=%.6f line-array-detailed=%.6f", eOmni, eHorn, eArr, eDet)
	if eDet >= eOmni {
		t.Errorf("line-array-detailed should reduce early reflection energy vs omni: det=%v omni=%v", eDet, eOmni)
	}
	if eDet == eArr || eDet == eHorn {
		t.Errorf("line-array-detailed should differ from horn/simple line-array")
	}
	// N=1 は horn とビット一致
	for c := range irHorn {
		for i := range irHorn[c] {
			if irDetOne[c][i] != irHorn[c][i] {
				t.Fatalf("N=1 early IR differs from horn at ch=%d i=%d: %g vs %g", c, i, irDetOne[c][i], irHorn[c][i])
			}
		}
	}
	// スプレイ角・傾き変更で初期反射が変化すること
	detWideOpts := detOpts
	detWideOpts.Directivity.ArraySplayDeg = 24
	eDetWide := irEnergy(BuildSpeakerEarlyIR(pr, r, l, s, set, 48000, detWideOpts))
	sSteep := s
	sSteep.AimTiltDeg = -25
	eDetSteep := irEnergy(BuildSpeakerEarlyIR(pr, r, l, sSteep, set, 48000, detOpts))
	t.Logf("detailed early IR sensitivity: splay4=%.6f splay24=%.6f tilt-25=%.6f", eDet, eDetWide, eDetSteep)
	if eDetWide == eDet || eDetSteep == eDet {
		t.Errorf("early IR should respond to splay and tilt changes")
	}
}
