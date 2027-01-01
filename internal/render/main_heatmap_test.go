package render

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
	"tottemolive/internal/venue"
)

// bandAvgPowerFromIR はインパルス応答 ir(サンプルレート sr)の 1/3 オクターブ帯域
// [hz*2^(-1/6), hz*2^(+1/6)] 内の平均パワーを FFT(長さ len(buf))で求める。
// fft と buf は呼び出し側で使い回せる。
func bandAvgPowerFromIR(ir []float32, sr int, hz float64, fft *fourier.FFT, buf []float64) float64 {
	const halfRatio = 1.122462048309373 // 2^(1/6)
	nFFT := len(buf)
	clear(buf)
	n := min(len(ir), nFFT)
	for i := 0; i < n; i++ {
		buf[i] = float64(ir[i])
	}
	spec := fft.Coefficients(nil, buf)
	fLo := hz / halfRatio
	fHi := hz * halfRatio
	df := float64(sr) / float64(nFFT)
	kLo := int(math.Ceil(fLo / df))
	kHi := int(math.Floor(fHi / df))
	if kLo < 1 {
		kLo = 1
	}
	if kHi >= len(spec) {
		kHi = len(spec) - 1
	}
	if kHi < kLo {
		k := int(math.Round(hz / df))
		if k < 0 {
			k = 0
		}
		if k >= len(spec) {
			k = len(spec) - 1
		}
		re, im := real(spec[k]), imag(spec[k])
		return re*re + im*im
	}
	sum := 0.0
	for k := kLo; k <= kHi; k++ {
		re, im := real(spec[k]), imag(spec[k])
		sum += re*re + im*im
	}
	return sum / float64(kHi-kLo+1)
}

// unitHRIRSet は左右同一・遅延なしの単位インパルス HRIR。
type unitHRIRSet struct{}

func (unitHRIRSet) Name() string { return "unit-impulse" }
func (unitHRIRSet) Lookup(_, _ float64) spatial.HRIR {
	return spatial.HRIR{L: []float32{1}, R: []float32{1}}
}

// renderDirectImpulsePowersAt は speakerFeed と NewDirectStream を実際に通して、
// 位置 (x, y) における 1/3 オクターブ帯域平均パワー(uncorrelated, identical)を返す。
// nSpk==1 の特別扱いはしない(speakerFeed が (L+R)/2 を返す)。
func renderDirectImpulsePowersAt(p project.Project, pr venue.Preset, x, y, hz float64, fft *fourier.FFT, buf []float64) (uncPow, idPow float64) {
	set := unitHRIRSet{}
	nSpk := len(p.Venue.Speakers)
	if nSpk == 0 {
		return 0, 0
	}
	busL := [][]float32{{1}, {0}}
	busR := [][]float32{{0}, {1}}
	var sumL, sumR []float32

	runBus := func(bus [][]float32, dst *[]float32) {
		for i, s := range p.Venue.Speakers {
			feed := speakerFeed(bus, i, nSpk)
			az, el, dist := spatial.Direction(x, y, p.Listener.Z, 0, s.X, s.Y, s.Z)
			aim := spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg}
			hDeg, vDeg := spatial.SpeakerLocalAngles(s.X, s.Y, s.Z, aim, x, y, p.Listener.Z)
			ds := spatial.NewDirectStream(sampleRate, dist, az, el, set, spatial.DirectParams{
				Rolloff:       p.Spatial.DistanceRolloff,
				AirAbsorption: p.Spatial.AirAbsorption,
				AirComp:       airCompFor(p, pr, s),
				Directivity:   paDirectivityFor(p.Spatial),
				HorizAngleDeg: hDeg,
				VertAngleDeg:  vDeg,
			})
			l, _ := ds.Process(feed)
			resp := append([]float32(nil), l...)
			fl, _ := ds.Flush()
			resp = append(resp, fl...)
			if len(*dst) < len(resp) {
				grown := make([]float32, len(resp))
				copy(grown, *dst)
				*dst = grown
			}
			for k, v := range resp {
				(*dst)[k] += v
			}
		}
	}

	runBus(busL, &sumL)
	runBus(busR, &sumR)

	pL := bandAvgPowerFromIR(sumL, sampleRate, hz, fft, buf)
	pR := bandAvgPowerFromIR(sumR, sampleRate, hz, fft, buf)
	uncPow = pL + pR

	// 線形系なので sumL + sumR は bus=[[1],[1]] を通した場合と一致する。
	nId := max(len(sumL), len(sumR))
	sumId := make([]float32, nId)
	copy(sumId, sumL)
	for k, v := range sumR {
		sumId[k] += v
	}
	idPow = bandAvgPowerFromIR(sumId, sampleRate, hz, fft, buf)
	return uncPow, idPow
}

// renderDirectImpulsePower は信号種別 signal に対応する帯域平均パワーを返す。
func renderDirectImpulsePower(p project.Project, pr venue.Preset, x, y, hz float64, signal string, fft *fourier.FFT, buf []float64) float64 {
	unc, id := renderDirectImpulsePowersAt(p, pr, x, y, hz, fft, buf)
	if signal == MainSignalIdentical {
		return id
	}
	return unc
}

// speakerImpulseRespAt は1台のスピーカーについて speakerFeed を通さず単位インパルス応答を作る。
// 同一位置での複数帯域比較で NewDirectStream の結果を再利用するために使う。
func speakerImpulseRespAt(p project.Project, pr venue.Preset, i int, x, y float64) []float32 {
	s := p.Venue.Speakers[i]
	az, el, dist := spatial.Direction(x, y, p.Listener.Z, 0, s.X, s.Y, s.Z)
	aim := spatial.SpeakerAim{YawDeg: s.AimYawDeg, TiltDeg: s.AimTiltDeg}
	hDeg, vDeg := spatial.SpeakerLocalAngles(s.X, s.Y, s.Z, aim, x, y, p.Listener.Z)
	ds := spatial.NewDirectStream(sampleRate, dist, az, el, unitHRIRSet{}, spatial.DirectParams{
		Rolloff:       p.Spatial.DistanceRolloff,
		AirAbsorption: p.Spatial.AirAbsorption,
		AirComp:       airCompFor(p, pr, s),
		Directivity:   paDirectivityFor(p.Spatial),
		HorizAngleDeg: hDeg,
		VertAngleDeg:  vDeg,
	})
	l, _ := ds.Process([]float32{1})
	resp := append([]float32(nil), l...)
	fl, _ := ds.Flush()
	return append(resp, fl...)
}

// playbackPowersFromSpeakerFeed は実際に speakerFeed で各スピーカーの入力係数を決め、
// NewDirectStream 経由で得たインパルス応答を合算して 1/3 オクターブ帯域平均パワーを返す。
func playbackPowersFromSpeakerFeed(nSpk int, resps [][]float32, hz float64, fft *fourier.FFT, buf []float64) (uncPow, idPow float64) {
	busL := [][]float32{{1}, {0}}
	busR := [][]float32{{0}, {1}}
	maxLen := 0
	for _, r := range resps {
		if len(r) > maxLen {
			maxLen = len(r)
		}
	}
	sumL := make([]float32, maxLen)
	sumR := make([]float32, maxLen)
	sumId := make([]float32, maxLen)
	for i, r := range resps {
		wL := speakerFeed(busL, i, nSpk)[0]
		wR := speakerFeed(busR, i, nSpk)[0]
		for k, v := range r {
			sumL[k] += wL * v
			sumR[k] += wR * v
			sumId[k] += (wL + wR) * v
		}
	}
	pL := bandAvgPowerFromIR(sumL, sampleRate, hz, fft, buf)
	pR := bandAvgPowerFromIR(sumR, sampleRate, hz, fft, buf)
	return pL + pR, bandAvgPowerFromIR(sumId, sampleRate, hz, fft, buf)
}

func TestMainHeatmapMatchesPlayback(t *testing.T) {
	t.Parallel()
	// 11x11 格子にして x=-40%..+40%, y=10%..90% の代表点をぴったり格子上に載せる
	const cols, rows = 11, 11
	modes := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	bands := []float64{500, 1000, 2000, 4000, 8000}
	signals := []string{MainSignalUncorrelated, MainSignalIdentical}
	type seatPt struct {
		name string
		c, r int
		x, y float64
	}
	base, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get("arena")
	seats := []seatPt{
		{"front", 5, 1, 0, pr.DepthM * 0.1},
		{"center", 5, 5, 0, pr.DepthM * 0.5},
		{"left", 1, 5, -pr.WidthM * 0.4, pr.DepthM * 0.5},
		{"right", 9, 5, pr.WidthM * 0.4, pr.DepthM * 0.5},
		{"rear", 5, 9, 0, pr.DepthM * 0.9},
	}

	const nFFT = 32768 // df ≈ 1.46 Hz (最大遅延 ~14000 サンプル + FIR 321 を余裕で収容)
	fft := fourier.NewFFT(nFFT)
	buf := make([]float64, nFFT)

	maxAbsErr := 0.0
	var worstDesc string
	for _, mode := range modes {
		p := base.Clone()
		p.Spatial.PaDirectivity = mode
		for _, pt := range seats {
			for _, hz := range bands {
				refUnc, refId := renderDirectImpulsePowersAt(p, pr, pt.x, pt.y, hz, fft, buf)
				for _, sig := range signals {
					hm, err := MainHeatmapFor(p, MainHeatmapRequest{
						Hz:           hz,
						Cols:         cols,
						Rows:         rows,
						SpeakerIndex: -1,
						Signal:       sig,
					})
					if err != nil {
						t.Fatalf("mode=%s sig=%s hz=%.0f: %v", mode, sig, hz, err)
					}
					got := hm.LevelDb[pt.r*cols+pt.c]
					refPow := refUnc
					if sig == MainSignalIdentical {
						refPow = refId
					}
					want := powerToDbFloored(refPow, MainHeatmapMinDb)
					diff := got - want
					abs := math.Abs(diff)
					desc := fmt.Sprintf("mode=%s sig=%s hz=%.0f seat=%s", mode, sig, hz, pt.name)
					if abs > maxAbsErr {
						maxAbsErr = abs
						worstDesc = fmt.Sprintf("%s (got=%.3f want=%.3f diff=%+.3f)", desc, got, want, diff)
					}
					// 窓関数法FIRの応答に合わせているため全モード 0.5 dB 以内(実測は < 0.05 dB)
					if abs > 0.5 {
						t.Errorf("%s got=%.3f want=%.3f diff=%+.3f dB exceeds 0.5 dB", desc, got, want, diff)
					}
				}
			}
		}
	}

	t.Logf("max |map - playback| = %.3f dB at %s", maxAbsErr, worstDesc)
}

func TestMainHeatmapGridMatchesPlayback(t *testing.T) {
	if os.Getenv("TOTTEMOLIVE_FULL_HEATMAP_TEST") == "0" {
		t.Skip("disabled by TOTTEMOLIVE_FULL_HEATMAP_TEST=0")
	}
	start := time.Now()
	const cols, rows = 11, 21
	venues := []string{"arena", "dome"}
	modes := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	bands := []float64{500, 1000, 2000, 4000, 8000}

	const nFFT = 32768
	type cellErr struct {
		venue, mode string
		hz          float64
		x, y        float64
		got, want   float64
		diff        float64
		interfDb    float64
	}
	type modeBandStats struct {
		uncMax    float64
		idShallow float64
		idDeep    float64
		deepCount int
		uncWorst  cellErr
		idShWorst cellErr
		idDpWorst cellErr
	}

	stats := make(map[string]modeBandStats)
	var mu sync.Mutex
	var uncOver []cellErr

	type job struct {
		venueID string
		mode    string
		r       int
	}
	var jobs []job
	for _, vid := range venues {
		for _, mode := range modes {
			for r := 0; r < rows; r++ {
				jobs = append(jobs, job{venueID: vid, mode: mode, r: r})
			}
		}
	}

	// 事前計算した heatmap と preset を共有
	type hmKey struct {
		vid, mode, sig string
		hz             float64
	}
	hms := make(map[hmKey]MainHeatmap)
	projects := make(map[string]project.Project)
	presets := make(map[string]venue.Preset)
	for _, vid := range venues {
		pr, _ := venue.Get(vid)
		presets[vid] = pr
		base, err := venue.Apply(project.New(), vid)
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range modes {
			p := base.Clone()
			p.Spatial.PaDirectivity = mode
			projects[vid+"|"+mode] = p
			for _, hz := range bands {
				for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
					hm, err := MainHeatmapFor(p, MainHeatmapRequest{
						Hz:           hz,
						Cols:         cols,
						Rows:         rows,
						SpeakerIndex: -1,
						Signal:       sig,
					})
					if err != nil {
						t.Fatal(err)
					}
					hms[hmKey{vid, mode, sig, hz}] = hm
				}
			}
		}
	}

	// 行単位で並列実行(FIRを1点ごとに1回だけ作り、5帯域で使い回す)
	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	ch := make(chan job, len(jobs))
	for _, j := range jobs {
		ch <- j
	}
	close(ch)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			fft := fourier.NewFFT(nFFT)
			buf := make([]float64, nFFT)
			localStats := make(map[string]modeBandStats)
			var localUncOver []cellErr

			for j := range ch {
				pr := presets[j.venueID]
				p := projects[j.venueID+"|"+j.mode]
				nSpk := len(p.Venue.Speakers)
				y := pr.DepthM * float64(j.r) / float64(rows-1)
				resps := make([][]float32, nSpk)
				for c := 0; c < cols; c++ {
					x := -pr.WidthM/2 + pr.WidthM*float64(c)/float64(cols-1)
					for i := 0; i < nSpk; i++ {
						resps[i] = speakerImpulseRespAt(p, pr, i, x, y)
					}
					idx := j.r*cols + c
					for _, hz := range bands {
						uncPow, idPow := playbackPowersFromSpeakerFeed(nSpk, resps, hz, fft, buf)
						wantUnc := powerToDbFloored(uncPow, MainHeatmapMinDb)
						wantId := powerToDbFloored(idPow, MainHeatmapMinDb)
						interfDb := 0.0
						if uncPow > 0 && idPow > 0 {
							interfDb = 10 * math.Log10(idPow/uncPow)
						} else if idPow <= 0 && uncPow > 0 {
							interfDb = MainHeatmapMinDb
						}
						gotUnc := hms[hmKey{j.venueID, j.mode, MainSignalUncorrelated, hz}].LevelDb[idx]
						gotId := hms[hmKey{j.venueID, j.mode, MainSignalIdentical, hz}].LevelDb[idx]
						diffUnc := gotUnc - wantUnc
						diffId := gotId - wantId

						sk := fmt.Sprintf("%s|%.0f", j.mode, hz)
						st := localStats[sk]
						if a := math.Abs(diffUnc); a > st.uncMax {
							st.uncMax = a
							st.uncWorst = cellErr{j.venueID, j.mode, hz, x, y, gotUnc, wantUnc, diffUnc, interfDb}
						}
						if math.Abs(diffUnc) > 0.5 {
							localUncOver = append(localUncOver, cellErr{j.venueID, j.mode, hz, x, y, gotUnc, wantUnc, diffUnc, interfDb})
						}
						if interfDb < -12.0 {
							st.deepCount++
							if a := math.Abs(diffId); a > st.idDeep {
								st.idDeep = a
								st.idDpWorst = cellErr{j.venueID, j.mode, hz, x, y, gotId, wantId, diffId, interfDb}
							}
						} else {
							if a := math.Abs(diffId); a > st.idShallow {
								st.idShallow = a
								st.idShWorst = cellErr{j.venueID, j.mode, hz, x, y, gotId, wantId, diffId, interfDb}
							}
						}
						localStats[sk] = st
					}
				}
			}

			mu.Lock()
			for k, lst := range localStats {
				st := stats[k]
				if lst.uncMax > st.uncMax {
					st.uncMax = lst.uncMax
					st.uncWorst = lst.uncWorst
				}
				if lst.idShallow > st.idShallow {
					st.idShallow = lst.idShallow
					st.idShWorst = lst.idShWorst
				}
				if lst.idDeep > st.idDeep {
					st.idDeep = lst.idDeep
					st.idDpWorst = lst.idDpWorst
				}
				st.deepCount += lst.deepCount
				stats[k] = st
			}
			uncOver = append(uncOver, localUncOver...)
			mu.Unlock()
		}()
	}
	wg.Wait()

	maxUncAll := 0.0
	maxIdShallow := 0.0
	maxIdDeep := 0.0
	totalDeep := 0
	for _, mode := range modes {
		for _, hz := range bands {
			sk := fmt.Sprintf("%s|%.0f", mode, hz)
			st := stats[sk]
			if st.uncMax > maxUncAll {
				maxUncAll = st.uncMax
			}
			if st.idShallow > maxIdShallow {
				maxIdShallow = st.idShallow
			}
			if st.idDeep > maxIdDeep {
				maxIdDeep = st.idDeep
			}
			totalDeep += st.deepCount
			t.Logf("%-20s %5.0fHz | unc max=%.3f dB (%s %.1f,%.1f) | id(>-12dB) max=%.3f dB | id(<=-12dB, n=%d) max=%.3f dB",
				mode, hz, st.uncMax, st.uncWorst.venue, st.uncWorst.x, st.uncWorst.y,
				st.idShallow, st.deepCount, st.idDeep)
		}
	}
	t.Logf("11x21 arena+dome elapsed=%v | overall unc=%.3f dB | id(>-12dB)=%.3f dB | id(<=-12dB, n=%d)=%.3f dB",
		time.Since(start).Round(time.Millisecond), maxUncAll, maxIdShallow, totalDeep, maxIdDeep)

	for _, e := range uncOver {
		t.Errorf("unc >0.5 dB: %s %s %.0fHz (%.1f,%.1f) got=%.3f want=%.3f diff=%+.3f",
			e.venue, e.mode, e.hz, e.x, e.y, e.got, e.want, e.diff)
	}
	if maxUncAll > 0.5 {
		t.Errorf("uncorrelated max error %.3f dB exceeds 0.5 dB", maxUncAll)
	}
	// 左右同じ音の深い打ち消し以外の点: 帯域平均振幅一定の近似誤差を含め 0.5 dB 以内
	if maxIdShallow > 0.5 {
		t.Errorf("identical (interf > -12 dB) max error %.3f dB exceeds 0.5 dB", maxIdShallow)
	}
}

func TestMainSeatMatchesPlaybackNearCenterAndNotches(t *testing.T) {
	t.Parallel()
	start := time.Now()
	type seatDef struct {
		label string
		x, y  float64
	}
	venues := []struct {
		id      string
		notchYs []float64
	}{
		{"club", nil},
		{"arena", []float64{10.5}},
		{"dome", []float64{20.0}},
	}
	xs := []float64{0, 0.05, 0.1, 0.2, 0.35, 0.5, 1, 2, 5}
	modes := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	bands := []float64{500, 1000, 2000, 4000, 8000}

	const nFFT = 32768
	type seatJob struct {
		vid  string
		mode string
		pt   seatDef
	}
	var jobs []seatJob
	presets := make(map[string]venue.Preset)
	baseProjects := make(map[string]project.Project)
	for _, v := range venues {
		pr, _ := venue.Get(v.id)
		presets[v.id] = pr
		p, err := venue.Apply(project.New(), v.id)
		if err != nil {
			t.Fatal(err)
		}
		baseProjects[v.id] = p
		ys := []float64{pr.DepthM * 0.15}
		ys = append(ys, v.notchYs...)
		for _, mode := range modes {
			for _, y := range ys {
				for _, x := range xs {
					jobs = append(jobs, seatJob{
						vid:  v.id,
						mode: mode,
						pt:   seatDef{label: fmt.Sprintf("%s(x=%.2f,y=%.2f)", v.id, x, y), x: x, y: y},
					})
				}
			}
		}
	}

	var mu sync.Mutex
	maxUnc := 0.0
	maxIdShallow := 0.0
	maxIdDeep := 0.0
	deepCount := 0
	var worstUnc, worstSh, worstDp string

	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	ch := make(chan seatJob, len(jobs))
	for _, j := range jobs {
		ch <- j
	}
	close(ch)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			fft := fourier.NewFFT(nFFT)
			buf := make([]float64, nFFT)
			lMaxUnc, lMaxSh, lMaxDp := 0.0, 0.0, 0.0
			lDeep := 0
			var lWorstUnc, lWorstSh, lWorstDp string

			for j := range ch {
				pr := presets[j.vid]
				p := baseProjects[j.vid].Clone()
				p.Spatial.PaDirectivity = j.mode
				p.Listener.X = j.pt.x
				p.Listener.Y = j.pt.y
				nSpk := len(p.Venue.Speakers)
				resps := make([][]float32, nSpk)
				for i := 0; i < nSpk; i++ {
					resps[i] = speakerImpulseRespAt(p, pr, i, j.pt.x, j.pt.y)
				}
				for _, hz := range bands {
					uncPow, idPow := playbackPowersFromSpeakerFeed(nSpk, resps, hz, fft, buf)
					wantUnc := powerToDbFloored(uncPow, MainHeatmapMinDb)
					wantId := powerToDbFloored(idPow, MainHeatmapMinDb)
					interfDb := 0.0
					if uncPow > 0 && idPow > 0 {
						interfDb = 10 * math.Log10(idPow/uncPow)
					} else if idPow <= 0 && uncPow > 0 {
						interfDb = MainHeatmapMinDb
					}

					seatUnc, err := MainSeatLevelFor(p, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
					if err != nil {
						t.Errorf("MainSeatLevelFor unc %s %s %.0fHz: %v", j.pt.label, j.mode, hz, err)
						continue
					}
					seatId, err := MainSeatLevelFor(p, MainHeatmapRequest{Hz: hz, SpeakerIndex: -1, Signal: MainSignalIdentical})
					if err != nil {
						t.Errorf("MainSeatLevelFor id %s %s %.0fHz: %v", j.pt.label, j.mode, hz, err)
						continue
					}

					du := math.Abs(seatUnc.LevelDb - wantUnc)
					if du > lMaxUnc {
						lMaxUnc = du
						lWorstUnc = fmt.Sprintf("%s %s %.0fHz got=%.3f want=%.3f diff=%+.3f", j.pt.label, j.mode, hz, seatUnc.LevelDb, wantUnc, seatUnc.LevelDb-wantUnc)
					}
					if du > 0.5 {
						t.Errorf("seat unc >0.5 dB: %s %s %.0fHz got=%.3f want=%.3f diff=%+.3f", j.pt.label, j.mode, hz, seatUnc.LevelDb, wantUnc, seatUnc.LevelDb-wantUnc)
					}

					di := math.Abs(seatId.LevelDb - wantId)
					if interfDb < -12.0 {
						lDeep++
						if di > lMaxDp {
							lMaxDp = di
							lWorstDp = fmt.Sprintf("%s %s %.0fHz interf=%.2f got=%.3f want=%.3f diff=%+.3f", j.pt.label, j.mode, hz, interfDb, seatId.LevelDb, wantId, seatId.LevelDb-wantId)
						}
					} else {
						if di > lMaxSh {
							lMaxSh = di
							lWorstSh = fmt.Sprintf("%s %s %.0fHz interf=%.2f got=%.3f want=%.3f diff=%+.3f", j.pt.label, j.mode, hz, interfDb, seatId.LevelDb, wantId, seatId.LevelDb-wantId)
						}
					}

					// 谷の代表点(アリーナ y=10.5, ドーム y=20, x=0, line-array-detailed, 500 Hz, uncorrelated)をログに出す
					if j.mode == spatial.DirectivityLineArrayDetailed && hz == 500 && j.pt.x == 0 &&
						((j.vid == "arena" && j.pt.y == 10.5) || (j.vid == "dome" && j.pt.y == 20.0)) {
						t.Logf("NOTCH %s line-array-detailed 500Hz unc: seat=%.3f playback=%.3f diff=%+.3f dB",
							j.pt.label, seatUnc.LevelDb, wantUnc, seatUnc.LevelDb-wantUnc)
					}
				}
			}

			mu.Lock()
			if lMaxUnc > maxUnc {
				maxUnc = lMaxUnc
				worstUnc = lWorstUnc
			}
			if lMaxSh > maxIdShallow {
				maxIdShallow = lMaxSh
				worstSh = lWorstSh
			}
			if lMaxDp > maxIdDeep {
				maxIdDeep = lMaxDp
				worstDp = lWorstDp
			}
			deepCount += lDeep
			mu.Unlock()
		}()
	}
	wg.Wait()

	t.Logf("near-center+notch elapsed=%v | unc max=%.3f dB (%s) | id(>-12dB) max=%.3f dB (%s) | id(<=-12dB, n=%d) max=%.3f dB (%s)",
		time.Since(start).Round(time.Millisecond), maxUnc, worstUnc, maxIdShallow, worstSh, deepCount, maxIdDeep, worstDp)
	if maxUnc > 0.5 {
		t.Errorf("uncorrelated max error %.3f dB exceeds 0.5 dB: %s", maxUnc, worstUnc)
	}
	if maxIdShallow > 0.5 {
		t.Errorf("identical (interf > -12 dB) max error %.3f dB exceeds 0.5 dB: %s", maxIdShallow, worstSh)
	}
}

func TestMainHeatmapSingleSpeakerMonoSum(t *testing.T) {
	base, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get("arena")
	p := base.Clone()
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Venue.Speakers = []project.Speaker{
		{ID: "C", X: 0, Y: 0, Z: 8, AimYawDeg: 0, AimTiltDeg: -10},
	}

	const nFFT = 32768
	fft := fourier.NewFFT(nFFT)
	buf := make([]float64, nFFT)

	for _, hz := range []float64{500, 2000, 8000} {
		hmUnc, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
		if err != nil {
			t.Fatal(err)
		}
		hmId, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalIdentical})
		if err != nil {
			t.Fatal(err)
		}
		if hmUnc.RefDb != hmId.RefDb {
			t.Fatalf("hz=%.0f RefDb differs between signals: unc=%v id=%v", hz, hmUnc.RefDb, hmId.RefDb)
		}
		// FOH 基準点での再生(speakerFeed=(L+R)/2)と一致
		refPt := fohReference(pr)
		refUncPow, _ := renderDirectImpulsePowersAt(p, pr, refPt[0], refPt[1], hz, fft, buf)
		wantRefDb := powerToDbFloored(refUncPow, MainHeatmapMinDb)
		if math.Abs(hmUnc.RefDb-wantRefDb) > 0.2 {
			t.Fatalf("hz=%.0f single-speaker RefDb mismatch: got=%.3f want=%.3f", hz, hmUnc.RefDb, wantRefDb)
		}

		// 客席中央 (c=2, r=2) と前左 (c=1, r=1) で再生と一致 + identical - uncorrelated = +3.01 dB
		for _, pt := range [][2]int{{2, 2}, {1, 1}} {
			c, r := pt[0], pt[1]
			x := -pr.WidthM/2 + pr.WidthM*float64(c)/4.0
			y := pr.DepthM * float64(r) / 4.0
			uncPow, idPow := renderDirectImpulsePowersAt(p, pr, x, y, hz, fft, buf)
			wantUnc := powerToDbFloored(uncPow, MainHeatmapMinDb)
			wantId := powerToDbFloored(idPow, MainHeatmapMinDb)
			idx := r*5 + c
			if math.Abs(hmUnc.LevelDb[idx]-wantUnc) > 0.2 {
				t.Fatalf("hz=%.0f (%d,%d) unc mismatch: got=%.3f want=%.3f", hz, c, r, hmUnc.LevelDb[idx], wantUnc)
			}
			if math.Abs(hmId.LevelDb[idx]-wantId) > 0.2 {
				t.Fatalf("hz=%.0f (%d,%d) id mismatch: got=%.3f want=%.3f", hz, c, r, hmId.LevelDb[idx], wantId)
			}
			if math.Abs((hmId.LevelDb[idx]-hmUnc.LevelDb[idx])-10*math.Log10(2)) > 1e-9 {
				t.Fatalf("hz=%.0f (%d,%d) id-unc=%.6f, want 3.010300", hz, c, r, hmId.LevelDb[idx]-hmUnc.LevelDb[idx])
			}
			if hmUnc.InterferenceDb[idx] != 0 || hmId.InterferenceDb[idx] != 0 {
				t.Fatalf("single speaker interference must be 0")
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
			if math.Abs(sUnc.LevelDb-wantUnc) > 0.1 || math.Abs(sId.LevelDb-wantId) > 0.1 || math.Abs(sUnc.RefDb-wantRefDb) > 0.1 {
				t.Fatalf("hz=%.0f (%d,%d) seat mismatch: sUnc=%.3f sId=%.3f ref=%.3f want=(%.3f, %.3f, %.3f)",
					hz, c, r, sUnc.LevelDb, sId.LevelDb, sUnc.RefDb, wantUnc, wantId, wantRefDb)
			}
		}
	}

	// 全体2台のうち SpeakerIndex=0 を1台だけ選んだ場合は (L+R)/2 ではなく bus[0] を送るのでパワーは 1/2 にしない
	p2 := base.Clone()
	p2.Spatial.PaDirectivity = spatial.DirectivityOmni
	hmSelUnc, err := MainHeatmapFor(p2, MainHeatmapRequest{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: 0, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	hmSelId, err := MainHeatmapFor(p2, MainHeatmapRequest{Hz: 1000, Cols: 3, Rows: 3, SpeakerIndex: 0, Signal: MainSignalIdentical})
	if err != nil {
		t.Fatal(err)
	}
	if hmSelUnc.LevelDb[4] != hmSelId.LevelDb[4] {
		t.Fatalf("2-speaker venue with SpeakerIndex=0 must not halve uncorrelated: unc=%.6f id=%.6f", hmSelUnc.LevelDb[4], hmSelId.LevelDb[4])
	}
}

func TestMainHeatmapSymmetryAndInterference(t *testing.T) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	// 1. 左右対称な配置で左右対称(奇数列・中心あり)
	for _, mode := range []string{spatial.DirectivityOmni, spatial.DirectivityLineArrayDetailed} {
		p.Spatial.PaDirectivity = mode
		for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
			hm, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 2000, Cols: 15, Rows: 11, SpeakerIndex: -1, Signal: sig})
			if err != nil {
				t.Fatal(err)
			}
			for r := 0; r < hm.Rows; r++ {
				for c := 0; c < hm.Cols/2; c++ {
					mc := hm.Cols - 1 - c
					dl := math.Abs(hm.LevelDb[r*hm.Cols+c] - hm.LevelDb[r*hm.Cols+mc])
					di := math.Abs(hm.InterferenceDb[r*hm.Cols+c] - hm.InterferenceDb[r*hm.Cols+mc])
					if dl > 1e-9 || di > 1e-9 {
						t.Fatalf("mode=%s sig=%s asymmetric at r=%d c=%d/%d: level diff=%g interf diff=%g", mode, sig, r, c, mc, dl, di)
					}
				}
			}
		}
	}

	// 2. 1台のとき干渉が0
	for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
		hm, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 4000, Cols: 9, Rows: 9, SpeakerIndex: 0, Signal: sig})
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range hm.InterferenceDb {
			if v != 0 {
				t.Fatalf("single speaker interference[%d]=%v, want 0", i, v)
			}
		}
	}

	// 3. identical の中央線上で2台なら +3.01 dB
	hmId, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 1000, Cols: 11, Rows: 11, SpeakerIndex: -1, Signal: MainSignalIdentical})
	if err != nil {
		t.Fatal(err)
	}
	wantBoost := 10 * math.Log10(2) // +3.0103 dB
	for r := 0; r < hmId.Rows; r++ {
		got := hmId.InterferenceDb[r*hmId.Cols+5]
		if math.Abs(got-wantBoost) > 1e-9 {
			t.Fatalf("centerline identical row %d: interference=%.6f, want %.6f", r, got, wantBoost)
		}
	}

	// 4. uncorrelated で L/R 各1台なら干渉0
	hmUnc, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 1000, Cols: 11, Rows: 11, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range hmUnc.InterferenceDb {
		if v != 0 {
			t.Fatalf("2-speaker uncorrelated interference[%d]=%v, want 0", i, v)
		}
	}

	// 5. 3台以上で同じチャンネル同士だけが干渉する(L1=0, R=1, L2=2 -> L1とL2だけ干渉)
	p3 := p.Clone()
	p3.Spatial.PaDirectivity = spatial.DirectivityOmni
	p3.Spatial.AirAbsorption = 0
	// L1 と L2 を完全に同位置に置き、R は別の位置(x=+20)。uncorrelated では L1+L2 が +3.01 dB に相当する分だけ強め合い、R とは無相関。
	p3.Venue.Speakers = []project.Speaker{
		{ID: "L1", X: -10, Y: 0, Z: 5},
		{ID: "R", X: 20, Y: 0, Z: 5},
		{ID: "L2", X: -10, Y: 0, Z: 5},
	}
	hm3, err := MainHeatmapFor(p3, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get(p3.Venue.Preset)
	for r := 0; r < hm3.Rows; r++ {
		y := pr.DepthM * float64(r) / float64(hm3.Rows-1)
		for c := 0; c < hm3.Cols; c++ {
			x := -pr.WidthM/2 + pr.WidthM*float64(c)/float64(hm3.Cols-1)
			_, _, dL := spatial.Direction(x, y, p3.Listener.Z, 0, -10, 0, 5)
			_, _, dR := spatial.Direction(x, y, p3.Listener.Z, 0, 20, 0, 5)
			gL := spatial.Gain(dL, p3.Spatial.DistanceRolloff)
			gR := spatial.Gain(dR, p3.Spatial.DistanceRolloff)
			wantPow := 4*gL*gL + gR*gR // (gL+gL)^2 + gR^2
			wantIncoh := 2*gL*gL + gR*gR
			wantInterf := 10 * math.Log10(wantPow/wantIncoh)
			got := hm3.InterferenceDb[r*hm3.Cols+c]
			if math.Abs(got-wantInterf) > 1e-9 {
				t.Fatalf("3-spk uncorrelated r=%d c=%d: got=%.9f want=%.9f", r, c, got, wantInterf)
			}
		}
	}
	// さらに L1=(0,0,5), R=(0,0,5) の同位置で、uncorrelated なら R は L1 と干渉しないこと
	p2Same := p.Clone()
	p2Same.Spatial.PaDirectivity = spatial.DirectivityOmni
	p2Same.Venue.Speakers = []project.Speaker{
		{ID: "L", X: 0, Y: 0, Z: 5},
		{ID: "R", X: 0, Y: 0, Z: 5},
	}
	hm2Same, err := MainHeatmapFor(p2Same, MainHeatmapRequest{Hz: 2000, Cols: 5, Rows: 5, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range hm2Same.InterferenceDb {
		if v != 0 {
			t.Fatalf("co-located L/R uncorrelated interference[%d]=%v, want 0", i, v)
		}
	}
}

func TestMainHeatmapRefDbInvariant(t *testing.T) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	base, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 2000, Cols: 7, Rows: 7, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
		for _, idx := range []int{-1, 0, 1} {
			hm, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: 2000, Cols: 7, Rows: 7, SpeakerIndex: idx, Signal: sig})
			if err != nil {
				t.Fatal(err)
			}
			if hm.RefDb != base.RefDb {
				t.Fatalf("RefDb changed for sig=%s idx=%d: got=%.12f want=%.12f", sig, idx, hm.RefDb, base.RefDb)
			}
		}
	}
}

func TestMainHeatmapValidationAndSafety(t *testing.T) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	origSpk := append([]project.Speaker(nil), p.Venue.Speakers...)
	origDir := p.Spatial.PaDirectivity

	badReqs := []MainHeatmapRequest{
		{Hz: 199.9, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 16000.1, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.NaN(), Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.Inf(1), Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 0, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 0, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: spatial.SubHeatmapMaxDim + 1, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: spatial.SubHeatmapMaxDim + 1, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -2, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: 2, Signal: MainSignalUncorrelated},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: "mono"},
		{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: ""},
	}
	for _, req := range badReqs {
		if _, err := MainHeatmapFor(p, req); err == nil {
			t.Errorf("expected error for req=%+v", req)
		}
	}

	badVenue := p.Clone()
	badVenue.Venue.Preset = "no-such-venue"
	if _, err := MainHeatmapFor(badVenue, MainHeatmapRequest{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for unknown venue preset")
	}

	// スピーカー0台: SpeakerIndex=-1 なら全点 -60 / 干渉 0、SpeakerIndex=0 はエラー
	p0 := p.Clone()
	p0.Venue.Speakers = nil
	if _, err := MainHeatmapFor(p0, MainHeatmapRequest{Hz: 1000, Cols: 4, Rows: 4, SpeakerIndex: 0, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for SpeakerIndex=0 with 0 speakers")
	}
	hm0, err := MainHeatmapFor(p0, MainHeatmapRequest{Hz: 1000, Cols: 4, Rows: 3, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if hm0.RefDb != MainHeatmapMinDb || len(hm0.LevelDb) != 12 || len(hm0.InterferenceDb) != 12 {
		t.Fatalf("unexpected empty-speaker result: ref=%.1f len=%d/%d", hm0.RefDb, len(hm0.LevelDb), len(hm0.InterferenceDb))
	}
	for i := range hm0.LevelDb {
		if hm0.LevelDb[i] != MainHeatmapMinDb || hm0.InterferenceDb[i] != 0 {
			t.Fatalf("empty-speaker cell %d: level=%v interf=%v", i, hm0.LevelDb[i], hm0.InterferenceDb[i])
		}
	}

	// 引数を書き換えない + NaN/Inf なし + 並列度でビット一致
	pMut := p.Clone()
	pMut.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	pMut.Spatial.AirAbsorption = 999 // Normalize がクランプするはず
	req := MainHeatmapRequest{Hz: 4000, Cols: 17, Rows: 15, SpeakerIndex: -1, Signal: MainSignalIdentical}
	h1, err := mainHeatmapForWithWorkers(pMut, req, 1)
	if err != nil {
		t.Fatal(err)
	}
	h4, err := mainHeatmapForWithWorkers(pMut, req, 4)
	if err != nil {
		t.Fatal(err)
	}
	if pMut.Spatial.AirAbsorption != 999 {
		t.Fatalf("caller project was mutated: AirAbsorption=%v", pMut.Spatial.AirAbsorption)
	}
	if len(p.Venue.Speakers) != len(origSpk) || p.Spatial.PaDirectivity != origDir {
		t.Fatal("base project mutated")
	}
	for i := range h1.LevelDb {
		lv, iv := h1.LevelDb[i], h1.InterferenceDb[i]
		if math.IsNaN(lv) || math.IsInf(lv, 0) || math.IsNaN(iv) || math.IsInf(iv, 0) {
			t.Fatalf("NaN/Inf at %d: level=%v interf=%v", i, lv, iv)
		}
		if math.Float64bits(lv) != math.Float64bits(h4.LevelDb[i]) || math.Float64bits(iv) != math.Float64bits(h4.InterferenceDb[i]) {
			t.Fatalf("parallel mismatch at %d: w1=(%v,%v) w4=(%v,%v)", i, lv, iv, h4.LevelDb[i], h4.InterferenceDb[i])
		}
	}
}

func TestMainHeatmapRecordStandardVenues(t *testing.T) {
	skipUnlessLong(t)
	// 21x21 格子: x=±40% は c=2,18、y=15%/50%/90% は r=3,10,18 (20分割=5%刻み)
	const cols, rows = 21, 21
	type seat struct {
		label string
		c, r  int
	}
	seats := []seat{
		{"前15%", 10, 3},
		{"中50%", 10, 10},
		{"左端", 2, 10},
		{"右端", 18, 10},
		{"後90%", 10, 18},
	}
	bands := []float64{500, 1000, 2000, 4000, 8000}
	bandLabel := []string{"500", "1k", "2k", "4k", "8k"}

	for _, pr := range venue.List() {
		p, err := venue.Apply(project.New(), pr.ID)
		if err != nil {
			t.Fatal(err)
		}
		var parts []string
		for bi, hz := range bands {
			unc, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
			if err != nil {
				t.Fatal(err)
			}
			id, err := MainHeatmapFor(p, MainHeatmapRequest{Hz: hz, Cols: cols, Rows: rows, SpeakerIndex: -1, Signal: MainSignalIdentical})
			if err != nil {
				t.Fatal(err)
			}
			var vals []string
			for _, s := range seats {
				idx := s.r*cols + s.c
				rel := unc.LevelDb[idx] - unc.RefDb
				intf := id.InterferenceDb[idx]
				vals = append(vals, fmt.Sprintf("%s:%+.1f(%+.1f)", s.label, rel, intf))
			}
			parts = append(parts, fmt.Sprintf("%sHz[%s]", bandLabel[bi], strings.Join(vals, " ")))
		}
		t.Logf("%-9s (%s) dir=%s | %s", pr.ID, pr.Name, p.Spatial.PaDirectivity, strings.Join(parts, " | "))
	}
}

func TestMainSeatLevelFor(t *testing.T) {
	// 1. 標準6会場 × 5帯域で x=0 の座席の InterferenceDb が 10log10(2) と 1e-9 以内で一致
	bands := []float64{500, 1000, 2000, 4000, 8000}
	wantBoost := 10 * math.Log10(2)
	for _, pr := range venue.List() {
		p, err := venue.Apply(project.New(), pr.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, yFrac := range []float64{0.15, 0.5, 0.85} {
			p.Listener.X = 0
			p.Listener.Y = pr.DepthM * yFrac
			for _, hz := range bands {
				got, err := MainSeatLevelFor(p, MainHeatmapRequest{
					Hz:           hz,
					Cols:         0, // 使われず検証もされないこと
					Rows:         0,
					SpeakerIndex: -1,
					Signal:       MainSignalIdentical,
				})
				if err != nil {
					t.Fatalf("venue=%s y=%.2f hz=%.0f: %v", pr.ID, p.Listener.Y, hz, err)
				}
				if math.Abs(got.InterferenceDb-wantBoost) > 1e-9 {
					t.Fatalf("venue=%s y=%.2f hz=%.0f: InterferenceDb=%.12f, want %.12f", pr.ID, p.Listener.Y, hz, got.InterferenceDb, wantBoost)
				}
			}
		}
	}

	// 2. MainSeatLevelFor(実FIRのFFT帯域平均)と格子に載せた MainHeatmapFor(窓カーネル畳み込み)が 0.2 dB 以内で一致
	const cols, rows = 11, 11
	modes := []string{
		spatial.DirectivityOmni,
		spatial.DirectivityHorn,
		spatial.DirectivityLineArray,
		spatial.DirectivityLineArrayDetailed,
	}
	base, err := venue.Apply(project.New(), "arena")
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := venue.Get("arena")
	gridPts := []struct {
		name string
		c, r int
	}{
		{"front-left", 1, 1},
		{"center", 5, 5},
		{"right", 9, 5},
		{"rear-off", 3, 9},
	}
	maxLevelDiff, maxInterfDiff, maxRefDiff := 0.0, 0.0, 0.0
	for _, mode := range modes {
		p := base.Clone()
		p.Spatial.PaDirectivity = mode
		for _, hz := range []float64{500, 2000, 8000} {
			for _, sig := range []string{MainSignalUncorrelated, MainSignalIdentical} {
				for _, idx := range []int{-1, 0} {
					hm, err := MainHeatmapFor(p, MainHeatmapRequest{
						Hz:           hz,
						Cols:         cols,
						Rows:         rows,
						SpeakerIndex: idx,
						Signal:       sig,
					})
					if err != nil {
						t.Fatal(err)
					}
					for _, pt := range gridPts {
						ps := p.Clone()
						ps.Listener.X = -pr.WidthM/2 + pr.WidthM*float64(pt.c)/float64(cols-1)
						ps.Listener.Y = pr.DepthM * float64(pt.r) / float64(rows-1)
						seat, err := MainSeatLevelFor(ps, MainHeatmapRequest{
							Hz:           hz,
							Cols:         999999, // 検証されないこと
							Rows:         -5,
							SpeakerIndex: idx,
							Signal:       sig,
						})
						if err != nil {
							t.Fatalf("mode=%s hz=%.0f sig=%s idx=%d pt=%s: %v", mode, hz, sig, idx, pt.name, err)
						}
						cell := pt.r*cols + pt.c
						dl := math.Abs(seat.LevelDb - hm.LevelDb[cell])
						di := math.Abs(seat.InterferenceDb - hm.InterferenceDb[cell])
						dr := math.Abs(seat.RefDb - hm.RefDb)
						if dl > maxLevelDiff {
							maxLevelDiff = dl
						}
						if di > maxInterfDiff {
							maxInterfDiff = di
						}
						if dr > maxRefDiff {
							maxRefDiff = dr
						}
						if dl > 0.2 || di > 0.2 || dr > 0.2 {
							t.Fatalf("mode=%s hz=%.0f sig=%s idx=%d pt=%s mismatch (>0.2 dB): seat=(%.3f,%.3f,%.3f) map=(%.3f,%.3f,%.3f)",
								mode, hz, sig, idx, pt.name, seat.LevelDb, seat.InterferenceDb, seat.RefDb,
								hm.LevelDb[cell], hm.InterferenceDb[cell], hm.RefDb)
						}
					}
				}
			}
		}
	}
	t.Logf("max |seat - map|: level=%.4f dB, interf=%.4f dB, ref=%.4f dB", maxLevelDiff, maxInterfDiff, maxRefDiff)

	// 3. 不正な入力とスピーカー0台
	badReqs := []MainHeatmapRequest{
		{Hz: 199.9, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 16000.1, SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.NaN(), SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: math.Inf(1), SpeakerIndex: -1, Signal: MainSignalUncorrelated},
		{Hz: 1000, SpeakerIndex: -2, Signal: MainSignalUncorrelated},
		{Hz: 1000, SpeakerIndex: 2, Signal: MainSignalUncorrelated},
		{Hz: 1000, SpeakerIndex: -1, Signal: "mono"},
		{Hz: 1000, SpeakerIndex: -1, Signal: ""},
	}
	for _, req := range badReqs {
		if _, err := MainSeatLevelFor(base, req); err == nil {
			t.Errorf("expected error for req=%+v", req)
		}
	}
	badVenue := base.Clone()
	badVenue.Venue.Preset = "no-such-venue"
	if _, err := MainSeatLevelFor(badVenue, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for unknown venue preset")
	}
	for _, badCoord := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		px := base.Clone()
		px.Listener.X = badCoord
		if _, err := MainSeatLevelFor(px, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
			t.Errorf("expected error for listener.X=%v", badCoord)
		}
		py := base.Clone()
		py.Listener.Y = badCoord
		if _, err := MainSeatLevelFor(py, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
			t.Errorf("expected error for listener.Y=%v", badCoord)
		}
		pz := base.Clone()
		pz.Listener.Z = badCoord
		if _, err := MainSeatLevelFor(pz, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated}); err == nil {
			t.Errorf("expected error for listener.Z=%v", badCoord)
		}
	}

	p0 := base.Clone()
	p0.Venue.Speakers = nil
	if _, err := MainSeatLevelFor(p0, MainHeatmapRequest{Hz: 1000, SpeakerIndex: 0, Signal: MainSignalUncorrelated}); err == nil {
		t.Error("expected error for SpeakerIndex=0 with 0 speakers")
	}
	seat0, err := MainSeatLevelFor(p0, MainHeatmapRequest{Hz: 1000, SpeakerIndex: -1, Signal: MainSignalUncorrelated})
	if err != nil {
		t.Fatal(err)
	}
	if seat0.LevelDb != MainHeatmapMinDb || seat0.InterferenceDb != 0 || seat0.RefDb != MainHeatmapMinDb {
		t.Fatalf("unexpected empty-speaker seat result: %+v", seat0)
	}
}

func BenchmarkMainHeatmapDetailed16(b *testing.B) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		b.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 16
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

func BenchmarkMainHeatmapDetailed16Grid97(b *testing.B) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		b.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 16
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

func BenchmarkMainHeatmapDetailed8Grid97(b *testing.B) {
	p, err := venue.Apply(project.New(), "arena")
	if err != nil {
		b.Fatal(err)
	}
	p.Spatial.PaDirectivity = spatial.DirectivityLineArrayDetailed
	p.Spatial.ArrayElements = 8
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
