package render

import (
	"fmt"
	"math"
	"sort"
	"testing"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

func intPtr(v int) *int { return &v }

// renderDirectProcImpulsePowers は実際の directProc に単位インパルス HRIR を通して
// 位置 (x, y, listener.Z) における 1/3 オクターブ帯域平均パワー(uncorrelated, identical)を返す。
// サブ経路は評価対象外のため無効化して呼ぶ。
func renderDirectProcImpulsePowers(t *testing.T, p project.Project, pr venue.Preset, x, y, hz float64, fft *fourier.FFT, buf []float64) (uncPow, idPow float64) {
	t.Helper()
	pp := p.Clone()
	pp.Normalize()
	pp.Sub.Enabled = "off"
	pp.Listener.X = x
	pp.Listener.Y = y
	pp.Listener.YawDeg = 0
	prep := &prepared{
		p:   pp,
		pr:  pr,
		set: unitHRIRSet{},
	}

	run := func(l, r float32) []float32 {
		// fillPrep 内の LR4(IIR)の尾まで出すため、インパルスの後に十分なゼロを流す。
		const pad = 4096
		inL := make([]float32, pad)
		inR := make([]float32, pad)
		inL[0], inR[0] = l, r
		d := newDirectProc(prep)
		d.Push([][]float32{inL, inR})
		d.Flush()
		out := d.out.collect(d.out.produced)
		return out[0] // unitHRIRSet は左右同一
	}
	respL := run(1, 0)
	respR := run(0, 1)
	pL := bandAvgPowerFromIR(respL, sampleRate, hz, fft, buf)
	pR := bandAvgPowerFromIR(respR, sampleRate, hz, fft, buf)
	uncPow = pL + pR

	nId := max(len(respL), len(respR))
	sumId := make([]float32, nId)
	copy(sumId, respL)
	for i, v := range respR {
		sumId[i] += v
	}
	idPow = bandAvgPowerFromIR(sumId, sampleRate, hz, fft, buf)
	return uncPow, idPow
}

// TestMainHeatmapAndSeatWithFillsMatchPlayback は directProc(単位インパルス HRIR)の応答と
// MainHeatmapFor / MainSeatLevelFor(フィルあり、LR4・ゲイン・入力選択・遅延 0..200 ms)を照合する。
func TestMainHeatmapAndSeatWithFillsMatchPlayback(t *testing.T) {
	const cols, rows = 11, 11
	const nFFT = 32768
	fft := fourier.NewFFT(nFFT)
	buf := make([]float64, nFFT)

	arena, _ := venue.Get("arena")
	base, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	base.Sub.Enabled = "off"

	// 1. 既定フロントフィル + 各種指向性 × 帯域 × 代表格子点(MainHeatmapFor & MainSeatLevelFor vs directProc)
	modes := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	bands := []float64{500, 1000, 2000, 4000, 8000}
	type seatCell struct {
		name string
		c, r int
	}
	cells := []seatCell{
		{"front-center", 5, 1},
		{"front-left", 2, 1},
		{"center", 5, 5},
		{"rear-right", 8, 9},
	}

	maxMapUnc, maxMapIdSh, maxSeatUnc, maxSeatIdSh, maxSeatVsMap := 0.0, 0.0, 0.0, 0.0, 0.0
	var worstMapUnc, worstMapIdSh, worstSeatUnc, worstSeatIdSh string
	var deepCount int

	for _, mode := range modes {
		p := base.Clone()
		p.Spatial.PaDirectivity = mode
		p.Venue.Fills = DefaultFrontFills(p, arena)
		for _, hz := range bands {
			hmUnc, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
			if err != nil {
				t.Fatal(err)
			}
			hmId, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalIdentical})
			if err != nil {
				t.Fatal(err)
			}
			for _, sc := range cells {
				x := -arena.WidthM/2 + arena.WidthM*float64(sc.c)/float64(cols-1)
				y := arena.DepthM * float64(sc.r) / float64(rows-1)
				idx := sc.r*cols + sc.c

				refUnc, refId := renderDirectProcImpulsePowers(t, p, arena, x, y, hz, fft, buf)
				wantUnc := powerToDbFloored(refUnc, MainHeatmapMinDb)
				wantId := powerToDbFloored(refId, MainHeatmapMinDb)
				interfRef := 0.0
				if refUnc > 0 && refId > 0 {
					interfRef = 10 * math.Log10(refId/refUnc)
				}

				du := math.Abs(hmUnc.LevelDb[idx] - wantUnc)
				if du > maxMapUnc {
					maxMapUnc = du
					worstMapUnc = fmt.Sprintf("%s %.0fHz %s got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, hmUnc.LevelDb[idx], wantUnc, hmUnc.LevelDb[idx]-wantUnc)
				}
				if du > 0.25 {
					t.Errorf("map unc >0.25 dB: %s %.0fHz %s got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, hmUnc.LevelDb[idx], wantUnc, hmUnc.LevelDb[idx]-wantUnc)
				}
				di := math.Abs(hmId.LevelDb[idx] - wantId)
				if interfRef >= -12.0 {
					if di > maxMapIdSh {
						maxMapIdSh = di
						worstMapIdSh = fmt.Sprintf("%s %.0fHz %s interf=%.2f got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, interfRef, hmId.LevelDb[idx], wantId, hmId.LevelDb[idx]-wantId)
					}
					if di > 0.25 {
						t.Errorf("map id >0.25 dB: %s %.0fHz %s interf=%.2f got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, interfRef, hmId.LevelDb[idx], wantId, hmId.LevelDb[idx]-wantId)
					}
				} else {
					deepCount++
				}

				ps := p.Clone()
				ps.Listener.X, ps.Listener.Y = x, y
				sUnc, err := MainSeatLevelFor(ps, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
				if err != nil {
					t.Fatal(err)
				}
				sId, err := MainSeatLevelFor(ps, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Signal: MainSignalIdentical})
				if err != nil {
					t.Fatal(err)
				}
				dsu := math.Abs(sUnc.LevelDb - wantUnc)
				if dsu > maxSeatUnc {
					maxSeatUnc = dsu
					worstSeatUnc = fmt.Sprintf("%s %.0fHz %s got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, sUnc.LevelDb, wantUnc, sUnc.LevelDb-wantUnc)
				}
				if dsu > 0.2 {
					t.Errorf("seat unc >0.2 dB: %s %.0fHz %s got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, sUnc.LevelDb, wantUnc, sUnc.LevelDb-wantUnc)
				}
				if interfRef >= -12.0 {
					dsi := math.Abs(sId.LevelDb - wantId)
					if dsi > maxSeatIdSh {
						maxSeatIdSh = dsi
						worstSeatIdSh = fmt.Sprintf("%s %.0fHz %s interf=%.2f got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, interfRef, sId.LevelDb, wantId, sId.LevelDb-wantId)
					}
					if dsi > 0.2 {
						t.Errorf("seat id >0.2 dB: %s %.0fHz %s interf=%.2f got=%.3f want=%.3f diff=%+.3f", mode, hz, sc.name, interfRef, sId.LevelDb, wantId, sId.LevelDb-wantId)
					}
				}
				if dsm := math.Abs(sUnc.LevelDb - hmUnc.LevelDb[idx]); dsm > maxSeatVsMap {
					maxSeatVsMap = dsm
				}
			}
		}
	}

	// 2. 入力種別(left/right/mono)・低域カット(200..400 Hz 帯域で LR4 位相と減衰が効く)・遅延 0/25/200 ms の照合
	pMix := base.Clone()
	pMix.Spatial.PaDirectivity = spatial.DirectivityOmni
	pMix.Venue.Fills = []project.Fill{
		{ID: "FL", Kind: project.FillKindFront, X: -4, Y: 0, Z: 1.4, Input: project.FillInputLeft, GainDb: -2, DelayMs: 0, LowCutHz: 300, HorizDeg: 100, VertDeg: 60},
		{ID: "FM", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: 3, DelayMs: 25, LowCutHz: 180, HorizDeg: 90, VertDeg: 50},
		{ID: "FR", Kind: project.FillKindFront, X: 4, Y: 0, Z: 1.4, Input: project.FillInputRight, GainDb: -6, DelayMs: 200, LowCutHz: 400, HorizDeg: 120, VertDeg: 70},
	}
	mixPts := [][2]float64{{0, 7}, {-6, 14}, {8, 21}}
	maxMixErr := 0.0
	var worstMix string
	for _, hz := range []float64{250, 500, 1000, 4000} {
		for _, pt := range mixPts {
			refUnc, refId := renderDirectProcImpulsePowers(t, pMix, arena, pt[0], pt[1], hz, fft, buf)
			wantUnc := powerToDbFloored(refUnc, MainHeatmapMinDb)
			wantId := powerToDbFloored(refId, MainHeatmapMinDb)
			ps := pMix.Clone()
			ps.Listener.X, ps.Listener.Y = pt[0], pt[1]
			for _, tc := range []struct {
				sig  string
				want float64
			}{
				{MainSignalUncorrelated, wantUnc},
				{MainSignalIdentical, wantId},
			} {
				seat, err := MainSeatLevelFor(ps, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Signal: tc.sig})
				if err != nil {
					t.Fatal(err)
				}
				if d := math.Abs(seat.LevelDb - tc.want); d > maxMixErr {
					maxMixErr = d
					worstMix = fmt.Sprintf("mix %.0fHz (%.0f,%.0f) %s seat=%.3f want=%.3f diff=%+.3f", hz, pt[0], pt[1], tc.sig, seat.LevelDb, tc.want, seat.LevelDb-tc.want)
				}
				if math.Abs(seat.LevelDb-tc.want) > 0.25 {
					t.Errorf("mix %.0fHz (%.0f,%.0f) %s seat=%.3f want=%.3f diff=%+.3f", hz, pt[0], pt[1], tc.sig, seat.LevelDb, tc.want, seat.LevelDb-tc.want)
				}
			}
		}
		// 格子点(11x11 の中心 c=5, r=1: x=0, y=7)でも照合
		hmUnc, err := MainHeatmapFor(pMix, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
		if err != nil {
			t.Fatal(err)
		}
		hmId, err := MainHeatmapFor(pMix, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalIdentical})
		if err != nil {
			t.Fatal(err)
		}
		refUnc, refId := renderDirectProcImpulsePowers(t, pMix, arena, 0, arena.DepthM*0.1, hz, fft, buf)
		idx := 1*cols + 5
		if d := math.Abs(hmUnc.LevelDb[idx] - powerToDbFloored(refUnc, MainHeatmapMinDb)); d > 0.25 {
			t.Errorf("mix map unc %.0fHz got=%.3f want=%.3f diff=%+.3f", hz, hmUnc.LevelDb[idx], powerToDbFloored(refUnc, MainHeatmapMinDb), d)
		}
		if d := math.Abs(hmId.LevelDb[idx] - powerToDbFloored(refId, MainHeatmapMinDb)); d > 0.25 {
			t.Errorf("mix map id %.0fHz got=%.3f want=%.3f diff=%+.3f", hz, hmId.LevelDb[idx], powerToDbFloored(refId, MainHeatmapMinDb), d)
		}
	}

	// 3. 200 ms 遅延でも 1k/4k Hz で MainHeatmapFor と directProc が一致する(特に 25 Hz 間隔の sinc 因子確認)
	pLong := base.Clone()
	pLong.Spatial.PaDirectivity = spatial.DirectivityOmni
	pLong.Venue.Fills = []project.Fill{
		{ID: "FF1", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: 0, DelayMs: 200, LowCutHz: 120, HorizDeg: 100, VertDeg: 60},
	}
	for _, hz := range []float64{500, 1000, 2000, 4000} {
		hm, err := MainHeatmapFor(pLong, MainHeatmapRequest{Hz: hz, Cols: 3, Rows: 3, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
		if err != nil {
			t.Fatal(err)
		}
		refUnc, _ := renderDirectProcImpulsePowers(t, pLong, arena, 0, arena.DepthM*0.5, hz, fft, buf)
		want := powerToDbFloored(refUnc, MainHeatmapMinDb)
		got := hm.LevelDb[4]
		if d := math.Abs(got - want); d > 0.2 {
			t.Errorf("200ms map unc %.0fHz got=%.3f want=%.3f diff=%+.3f", hz, got, want, got-want)
		}
	}

	// 4. LR4 位相が干渉に効くこと(低域カット違いの同位置2フィルが 250 Hz で打ち消し/ずれを起こす)
	pPhase := base.Clone()
	pPhase.Spatial.PaDirectivity = spatial.DirectivityOmni
	pPhase.Venue.Solo = project.SoloFill
	pPhase.Venue.Fills = []project.Fill{
		{ID: "F1", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: 0, DelayMs: 0, LowCutHz: 20, HorizDeg: 180, VertDeg: 180},
		{ID: "F2", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: 0, DelayMs: 0, LowCutHz: 250, HorizDeg: 180, VertDeg: 180},
	}
	pPhase.Listener = project.Listener{X: 0, Y: 10, Z: 1.2}
	refUncP, refIdP := renderDirectProcImpulsePowers(t, pPhase, arena, 0, 10, 250, fft, buf)
	seatPhase, err := MainSeatLevelFor(pPhase, MainHeatmapRequest{Hz: 250, SpeakerIndex: -1, Target: MainTargetFill, Signal: MainSignalIdentical})
	if err != nil {
		t.Fatal(err)
	}
	if d := math.Abs(seatPhase.LevelDb - powerToDbFloored(refIdP, MainHeatmapMinDb)); d > 0.1 {
		t.Errorf("LR4 phase mismatch at 250Hz: seat=%.3f want=%.3f (unc=%.3f)", seatPhase.LevelDb, powerToDbFloored(refIdP, MainHeatmapMinDb), powerToDbFloored(refUncP, MainHeatmapMinDb))
	}

	t.Logf("with fills | map unc max=%.3f dB (%s) | map id(>-12dB) max=%.3f dB (%s) | seat unc max=%.3f dB (%s) | seat id(>-12dB) max=%.3f dB (%s) | seat-map=%.3f dB | mix max=%.3f dB (%s) | deep=%d",
		maxMapUnc, worstMapUnc, maxMapIdSh, worstMapIdSh, maxSeatUnc, worstSeatUnc, maxSeatIdSh, worstSeatIdSh, maxSeatVsMap, maxMixErr, worstMix, deepCount)
}

// TestMainHeatmapTargetsMutesAndSignals は Target/FillIndex/ミュート/Solo/RefDb不変/相関規則/検証を確かめる。
func TestMainHeatmapTargetsMutesAndSignals(t *testing.T) {
	arena, _ := venue.Get("arena")
	base, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	base.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed

	// 1. フィル無し・ミュート無しで Target="" と Target="main" はビット一致
	hmAll, err := MainHeatmapFor(base, MainHeatmapRequest{Hz: 2000, Cols: 9, Rows: 9, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	hmMain, err := MainHeatmapFor(base, MainHeatmapRequest{Hz: 2000, Cols: 9, Rows: 9, SpeakerIndex: -1, Target: MainTargetMain, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if hmAll.RefDb != hmMain.RefDb {
		t.Fatalf("RefDb mismatch: all=%v main=%v", hmAll.RefDb, hmMain.RefDb)
	}
	for i := range hmAll.LevelDb {
		if math.Float64bits(hmAll.LevelDb[i]) != math.Float64bits(hmMain.LevelDb[i]) ||
			math.Float64bits(hmAll.InterferenceDb[i]) != math.Float64bits(hmMain.InterferenceDb[i]) {
			t.Fatalf("bit mismatch at %d", i)
		}
	}

	// 2. フィルを足しても・ミュートしても・Solo しても RefDb が動かない
	p := base.Clone()
	p.Venue.Fills = DefaultFrontFills(p, arena)
	p.Venue.Fills[1].Muted = true
	for _, tc := range []struct {
		name string
		mod  func(*project.Project)
		req  MainHeatmapRequest
	}{
		{"all with fills", func(*project.Project) {}, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated}},
		{"main muted all", func(q *project.Project) { q.Venue.MainMuted = true }, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated}},
		{"solo fill", func(q *project.Project) { q.Venue.Solo = project.SoloFill }, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated}},
		{"target main", func(q *project.Project) { q.Venue.MainMuted = true }, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Target: MainTargetMain, Signal: MainSignalUncorrelated}},
		{"target fill", func(q *project.Project) { q.Venue.Solo = project.SoloMain }, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Target: MainTargetFill, Signal: MainSignalUncorrelated}},
		{"single fill", func(*project.Project) {}, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, FillIndex: intPtr(1), Signal: MainSignalUncorrelated}},
		{"all muted", func(q *project.Project) {
			q.Venue.MainMuted = true
			for i := range q.Venue.Fills {
				q.Venue.Fills[i].Muted = true
			}
		}, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated}},
	} {
		q := p.Clone()
		tc.mod(&q)
		hm, err := MainHeatmapFor(q, tc.req)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if hm.RefDb != hmAll.RefDb {
			t.Errorf("%s: RefDb=%v, want %v", tc.name, hm.RefDb, hmAll.RefDb)
		}
		for i, v := range hm.LevelDb {
			if math.IsNaN(v) || math.IsInf(v, 0) || math.IsNaN(hm.InterferenceDb[i]) || math.IsInf(hm.InterferenceDb[i], 0) {
				t.Fatalf("%s: NaN/Inf at %d", tc.name, i)
			}
		}
		// MainSeatLevelFor でも同じ RefDb
		q.Listener = project.Listener{X: 0, Y: 10, Z: 1.2}
		seat, err := MainSeatLevelFor(q, tc.req)
		if err != nil {
			t.Fatalf("%s seat: %v", tc.name, err)
		}
		if math.Abs(seat.RefDb-hmAll.RefDb) > 0.2 {
			t.Errorf("%s seat RefDb=%.3f vs %.3f", tc.name, seat.RefDb, hmAll.RefDb)
		}
	}

	// 3. ミュートされたフィルは Target="" から除外され、Solo=fill はミュートを上書きする
	pMuteCheck := base.Clone()
	pMuteCheck.Venue.Fills = []project.Fill{
		{ID: "FF1", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, Input: project.FillInputMono, GainDb: 0, LowCutHz: 120, HorizDeg: 100, VertDeg: 60, Muted: true},
	}
	hmMutedFill, err := MainHeatmapFor(pMuteCheck, MainHeatmapRequest{Hz: 1000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	hmNoFill, err := MainHeatmapFor(base, MainHeatmapRequest{Hz: 1000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for i := range hmMutedFill.LevelDb {
		if math.Float64bits(hmMutedFill.LevelDb[i]) != math.Float64bits(hmNoFill.LevelDb[i]) {
			t.Fatalf("muted fill leaked into Target=\"\" at %d", i)
		}
	}
	pSoloFill := pMuteCheck.Clone()
	pSoloFill.Venue.Solo = project.SoloFill
	hmSoloFill, err := MainHeatmapFor(pSoloFill, MainHeatmapRequest{Hz: 1000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	hmSingleFill, err := MainHeatmapFor(pMuteCheck, MainHeatmapRequest{Hz: 1000, Cols: 5, Rows: 5, SpeakerIndex: -1, FillIndex: intPtr(0), Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for i := range hmSoloFill.LevelDb {
		if math.Float64bits(hmSoloFill.LevelDb[i]) != math.Float64bits(hmSingleFill.LevelDb[i]) {
			t.Fatalf("solo=fill did not match single fill at %d", i)
		}
	}

	// 4. 相関規則と打ち消し基準: 同位置 mono 2台は unc でも +3.01 dB、L+R 2台は unc で 0 dB、1台は 0 dB
	pRule := base.Clone()
	pRule.Spatial.PaDirectivity = spatial.DirectivityOmni
	pRule.Spatial.AirAbsorption = 0
	pRule.Venue.Fills = []project.Fill{
		{ID: "M1", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, Input: project.FillInputMono, LowCutHz: 120, HorizDeg: 180, VertDeg: 180},
		{ID: "M2", Kind: project.FillKindFront, X: 0, Y: 0, Z: 1.4, Input: project.FillInputMono, LowCutHz: 120, HorizDeg: 180, VertDeg: 180},
	}
	hmMono2Unc, err := MainHeatmapFor(pRule, MainHeatmapRequest{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, Target: MainTargetFill, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(hmMono2Unc.InterferenceDb[4]-10*math.Log10(2)) > 1e-9 {
		t.Errorf("co-located mono2 unc interference=%.6f, want +3.0103", hmMono2Unc.InterferenceDb[4])
	}
	pRuleLR := pRule.Clone()
	pRuleLR.Venue.Fills[0].Input = project.FillInputLeft
	pRuleLR.Venue.Fills[1].Input = project.FillInputRight
	hmLRUnc, err := MainHeatmapFor(pRuleLR, MainHeatmapRequest{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, Target: MainTargetFill, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if hmLRUnc.InterferenceDb[4] != 0 {
		t.Errorf("co-located L+R unc interference=%v, want 0", hmLRUnc.InterferenceDb[4])
	}
	hmOneFill, err := MainHeatmapFor(pRule, MainHeatmapRequest{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, FillIndex: intPtr(0), Signal: MainSignalIdentical})
	if err != nil {
		t.Fatal(err)
	}
	if hmOneFill.InterferenceDb[4] != 0 {
		t.Errorf("single fill interference=%v, want 0", hmOneFill.InterferenceDb[4])
	}
	// 単一 mono フィルは identical - uncorrelated = +3.01 dB
	hmOneFillUnc, err := MainHeatmapFor(pRule, MainHeatmapRequest{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, FillIndex: intPtr(0), Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs((hmOneFill.LevelDb[4]-hmOneFillUnc.LevelDb[4])-10*math.Log10(2)) > 1e-9 {
		t.Errorf("single mono fill id-unc=%.6f, want +3.0103", hmOneFill.LevelDb[4]-hmOneFillUnc.LevelDb[4])
	}

	// 5. メイン0台 + フィルあり(NaN なし、RefDb=-60)
	pNoMain := p.Clone()
	pNoMain.Venue.Speakers = nil
	hmNoMain, err := MainHeatmapFor(pNoMain, MainHeatmapRequest{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if hmNoMain.RefDb != MainHeatmapMinDb {
		t.Errorf("no-main RefDb=%v, want %v", hmNoMain.RefDb, MainHeatmapMinDb)
	}
	for i, v := range hmNoMain.LevelDb {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("no-main NaN/Inf at %d", i)
		}
	}

	// 6. 不正指定のエラー確認
	bad := []MainHeatmapRequest{
		{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, Target: "sub", Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: 0, FillIndex: intPtr(0), Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, FillIndex: intPtr(-2), Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, FillIndex: intPtr(99), Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: -1, Target: MainTargetMain, FillIndex: intPtr(0), Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: 0, Target: MainTargetFill, Signal: MainSignalUncorrelated},
	}
	for _, req := range bad {
		if _, err := MainHeatmapFor(p, req); err == nil {
			t.Errorf("expected error for req=%+v", req)
		}
		if _, err := MainSeatLevelFor(p, req); err == nil {
			t.Errorf("expected seat error for req=%+v", req)
		}
	}
}

// TestSuggestFillGainAndDefaultFrontFills は音量提案と DefaultFrontFills の性質を検証する。
func TestSuggestFillGainAndDefaultFrontFills(t *testing.T) {
	arena, _ := venue.Get("arena")
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	p.Venue.Fills = venue.DefaultFrontFillLayout(arena, p.Venue.Speakers)

	// 1. 提案ゲインで実際に 1〜4 kHz 平均パワー差が max(mainDb, centerMainDb) + targetRelDb に一致する
	sug, err := SuggestFillGain(p, arena, -3.0)
	if err != nil {
		t.Fatal(err)
	}
	if sug.Capped {
		t.Fatalf("unexpected cap: %+v", sug)
	}
	if got := len(sug.Points); got != len(p.Venue.Fills)*2-1 {
		t.Fatalf("ref points count=%d, want %d", got, len(p.Venue.Fills)*2-1)
	}
	targetMainDb := math.Max(sug.MainDb, sug.CenterMainDb)
	if got := (sug.FillZeroDb + sug.GainDb) - targetMainDb; math.Abs(got-(-3.0)) > 1e-9 {
		t.Fatalf("rel dB vs max(ref,center)=%.12f, want -3.0 (main=%.2f center=%.2f)", got, sug.MainDb, sug.CenterMainDb)
	}
	if wantDiff := (sug.FillZeroDb + sug.GainDb) - sug.MainDb; math.Abs(sug.FillMinusMainDb-wantDiff) > 1e-12 {
		t.Fatalf("FillMinusMainDb=%.12f, want %.12f", sug.FillMinusMainDb, wantDiff)
	}

	// 1b. 詳細ラインアレイ・開き角 4° のように前方にメインが届きにくい設定では客席中央基準が選ばれる
	pNarrow := p.Clone()
	pNarrow.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	pNarrow.Spatial.ArraySplayDeg = 4
	sugNarrow, err := SuggestFillGain(pNarrow, arena, -3.0)
	if err != nil {
		t.Fatal(err)
	}
	if sugNarrow.CenterMainDb <= sugNarrow.MainDb {
		t.Fatalf("expected narrow line array centerMainDb (%.2f) > ref mainDb (%.2f)", sugNarrow.CenterMainDb, sugNarrow.MainDb)
	}
	if !sugNarrow.Capped {
		if got := (sugNarrow.FillZeroDb + sugNarrow.GainDb) - sugNarrow.CenterMainDb; math.Abs(got-(-3.0)) > 1e-9 {
			t.Fatalf("narrow rel dB vs center=%.12f, want -3.0", got)
		}
	}
	t.Logf("arena narrow 4deg: refMain=%.2f centerMain=%.2f gain=%.2f fillMinusMain=%.2f",
		sugNarrow.MainDb, sugNarrow.CenterMainDb, sugNarrow.GainDb, sugNarrow.FillMinusMainDb)

	// 2. listener・既存の gainDb・ミュート・Solo に依らない
	p2 := p.Clone()
	p2.Listener = project.Listener{X: 30, Y: 60, Z: 2.5, YawDeg: 90}
	p2.Venue.MainMuted = true
	p2.Venue.Solo = project.SoloMain
	for i := range p2.Venue.Fills {
		p2.Venue.Fills[i].GainDb = -18
		p2.Venue.Fills[i].Muted = true
	}
	sug2, err := SuggestFillGain(p2, arena, -3.0)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(sug2.GainDb-sug.GainDb) > 1e-12 {
		t.Fatalf("suggestion depended on listener/existing gain/mute: %.12f vs %.12f", sug2.GainDb, sug.GainDb)
	}

	// 3. 範囲外で丸められて Capped=true
	low, err := SuggestFillGain(p, arena, -60.0)
	if err != nil {
		t.Fatal(err)
	}
	if !low.Capped || low.GainDb != project.FillGainMinDb {
		t.Fatalf("low cap failed: %+v", low)
	}
	high, err := SuggestFillGain(p, arena, 40.0)
	if err != nil {
		t.Fatal(err)
	}
	if !high.Capped || high.GainDb != project.FillGainMaxDb {
		t.Fatalf("high cap failed: %+v", high)
	}

	// 4. DefaultFrontFills が指向性・距離減衰の違いを反映する
	pOmni := p.Clone()
	pOmni.Spatial.PaDirectivity = spatial.DirectivityOmni
	pArr := p.Clone()
	pArr.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	fOmni := DefaultFrontFills(pOmni, arena)
	fArr := DefaultFrontFills(pArr, arena)
	if math.Abs(fOmni[0].GainDb-fArr[0].GainDb) < 0.1 {
		t.Errorf("expected directivity to affect default fill gain: omni=%.2f array=%.2f", fOmni[0].GainDb, fArr[0].GainDb)
	}
	pFlat := pOmni.Clone()
	pFlat.Spatial.DistanceRolloff = 0
	pSteep := pOmni.Clone()
	pSteep.Spatial.DistanceRolloff = 1.0
	fFlat := DefaultFrontFills(pFlat, arena)
	fSteep := DefaultFrontFills(pSteep, arena)
	if fSteep[0].GainDb >= fFlat[0].GainDb {
		t.Errorf("steeper rolloff should reduce fill gain (closer fill gets relatively louder): flat=%.2f steep=%.2f", fFlat[0].GainDb, fSteep[0].GainDb)
	}
	// 全フィル共通ゲイン & 元の Project を変更しない
	for i := 1; i < len(fArr); i++ {
		if fArr[i].GainDb != fArr[0].GainDb {
			t.Errorf("fill[%d].GainDb=%v != fill[0]=%v", i, fArr[i].GainDb, fArr[0].GainDb)
		}
	}
	if pArr.Venue.Fills[0].GainDb != 0 {
		t.Errorf("DefaultFrontFills mutated input project")
	}

	// 5. エラー確認
	noMain := p.Clone()
	noMain.Venue.Speakers = nil
	if _, err := SuggestFillGain(noMain, arena, -3); err == nil {
		t.Error("expected error with no mains")
	}
	noFill := p.Clone()
	noFill.Venue.Fills = nil
	if _, err := SuggestFillGain(noFill, arena, -3); err == nil {
		t.Error("expected error with no fills")
	}
	if _, err := SuggestFillGain(p, arena, math.NaN()); err == nil {
		t.Error("expected error with NaN targetRelDb")
	}
}

// TestFillTableVenuesAndDirectivity はアリーナ・ドーム・ホール・クラブ × omni/line-array-detailed の
// 前方(5m・15%)・中央・後方で既定フィル追加前後の帯域レベル(1k/2k/4k/8k)と到達時間差・レベル差を出力する。
func TestFillTableVenuesAndDirectivity(t *testing.T) {
	venues := []string{"arena", "dome", "hall", "club"}
	modes := []string{spatial.DirectivityOmni, spatial.DirectivityLineArrayDetailed}
	bands := []float64{1000, 2000, 4000, 8000}

	earliestArrivalMs := func(x, y, z float64, mains []project.Speaker, fills []project.Fill) (mainMs, fillMs float64) {
		mainMs = math.Inf(1)
		for _, s := range mains {
			_, _, d := spatial.Direction(x, y, z, 0, s.X, s.Y, s.Z)
			ms := float64(spatial.DelaySamples(d, sampleRate)) * 1000.0 / sampleRate
			if ms < mainMs {
				mainMs = ms
			}
		}
		fillMs = math.Inf(1)
		for _, f := range fills {
			_, _, d := spatial.Direction(x, y, z, 0, f.X, f.Y, f.Z)
			ms := float64(spatial.DelaySamples(d, sampleRate)+fillDelaySamples(f.DelayMs, sampleRate)) * 1000.0 / sampleRate
			if ms < fillMs {
				fillMs = ms
			}
		}
		return mainMs, fillMs
	}

	meanPowerDb := func(p project.Project, reqTarget string, x, y, z float64) float64 {
		sum := 0.0
		ps := p.Clone()
		ps.Listener = project.Listener{X: x, Y: y, Z: z}
		for _, hz := range fillGainBandsHz {
			s, err := MainSeatLevelFor(ps, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Target: reqTarget, Signal: MainSignalUncorrelated})
			if err != nil {
				t.Fatal(err)
			}
			sum += math.Pow(10, s.LevelDb/10)
		}
		return 10 * math.Log10(math.Max(sum/float64(len(fillGainBandsHz)), 1e-24))
	}

	for _, vid := range venues {
		pr, _ := venue.Get(vid)
		for _, mode := range modes {
			p, err := venue.Apply(project.New(), vid)
			if err != nil {
				t.Fatal(err)
			}
			p.Spatial.PaDirectivity = mode
			fills := DefaultFrontFills(p, pr)
			p.Venue.Fills = fills

			// フィル正面とフィル間(中央に最も近い1組)を選ぶ
			xs := make([]float64, len(fills))
			for i, f := range fills {
				xs[i] = f.X
			}
			sort.Float64s(xs)
			frontX := xs[0]
			for _, x := range xs[1:] {
				if math.Abs(x) < math.Abs(frontX) {
					frontX = x
				}
			}
			midX := 0.0
			bestMid := math.Inf(1)
			for i := 0; i+1 < len(xs); i++ {
				m := (xs[i] + xs[i+1]) * 0.5
				if math.Abs(m) < bestMid {
					bestMid = math.Abs(m)
					midX = m
				}
			}

			type seatDef struct {
				name string
				x, y float64
			}
			y15 := pr.DepthM * 0.15
			seats := []seatDef{
				{"前方5m中央", 0, 5},
				{"前方5m正面", frontX, 5},
				{"前方5m間", midX, 5},
				{fmt.Sprintf("前15%%(%.1fm)中央", y15), 0, y15},
				{fmt.Sprintf("前15%%(%.1fm)正面", y15), frontX, y15},
				{fmt.Sprintf("前15%%(%.1fm)間", y15), midX, y15},
				{fmt.Sprintf("中央(%.1fm)", pr.DepthM*0.5), 0, pr.DepthM * 0.5},
				{fmt.Sprintf("後方(%.1fm)", pr.DepthM*0.9), 0, pr.DepthM * 0.9},
			}

			t.Logf("=== %s (%s) dir=%s fills=%d gain=%.2f dB delay0=%.2f ms (refY=%.1f m, x front=%.2f, mid=%.2f) ===",
				vid, pr.Name, mode, len(fills), fills[0].GainDb, fills[0].DelayMs, venue.DefaultFrontFillRefPoint(pr, fills[0])[1], frontX, midX)
			if sug, err := SuggestFillGain(p, pr, DefaultFrontFillTargetRelDb); err == nil {
				t.Logf("  suggest: refMain=%.2f dB centerMain=%.2f dB gain=%.2f dB F-M(ref)=%+.2f dB capped=%v",
					sug.MainDb, sug.CenterMainDb, sug.GainDb, sug.FillMinusMainDb, sug.Capped)
			}
			for _, s := range seats {
				mMs, fMs := earliestArrivalMs(s.x, s.y, 1.2, p.Venue.Speakers, fills)
				mainAvg := meanPowerDb(p, MainTargetMain, s.x, s.y, 1.2)
				fillAvg := meanPowerDb(p, MainTargetFill, s.x, s.y, 1.2)
				ps := p.Clone()
				ps.Listener = project.Listener{X: s.x, Y: s.y, Z: 1.2}
				cols := ""
				for _, hz := range bands {
					before, err := MainSeatLevelFor(ps, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Target: MainTargetMain, Signal: MainSignalUncorrelated})
					if err != nil {
						t.Fatal(err)
					}
					after, err := MainSeatLevelFor(ps, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
					if err != nil {
						t.Fatal(err)
					}
					cols += fmt.Sprintf(" %4.0f:%+.2f/%+.2f(%+.2f)", hz, before.LevelDb, after.LevelDb, after.LevelDb-before.LevelDb)
				}
				t.Logf("  %-18s dt=%+5.2fms F-M=%+5.2fdB |%s", s.name, fMs-mMs, fillAvg-mainAvg, cols)
			}
		}
	}
}

func BenchmarkMainHeatmapDetailed16WithFillsGrid97(b *testing.B) {
	arena, _ := venue.Get("arena")
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		b.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 16
	p.Venue.Fills = DefaultFrontFills(p, arena)
	req := MainHeatmapRequest{
		Hz:           4000,
		Cols:         97,
		Rows:         85,
		SpeakerIndex: -1,
		Signal:       MainSignalIdentical,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := MainHeatmapFor(p, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMainHeatmapDetailed16WithFills(b *testing.B) {
	arena, _ := venue.Get("arena")
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		b.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 16
	p.Venue.Fills = DefaultFrontFills(p, arena)
	req := MainHeatmapRequest{
		Hz:           4000,
		Cols:         44,
		Rows:         39,
		SpeakerIndex: -1,
		Signal:       MainSignalIdentical,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := MainHeatmapFor(p, req); err != nil {
			b.Fatal(err)
		}
	}
}
