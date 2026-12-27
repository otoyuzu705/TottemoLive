package spatial

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"math/cmplx"
	"regexp"
	"sort"
	"strconv"
	"sync"

	"gonum.org/v1/gonum/dsp/fourier"

	"tottemolive/assets"
)

// MIT KEMAR compact.zip の読み込み。
// ZIP 内の elev-40/H-40e000a.wav 等(44.1 kHz, stereo, PCM16, 128 tap)を読み込み、
// 拡散音場補正(最小位相)と低域(200〜400 Hz 以下)の直流ゲイン 1 への接続を行ってから、
// ターゲットのサンプルレート(48 kHz)へ帯域制限リサンプリングする。
// 右側面(az >= 0)はそのまま、左側面(az < 0)は |az| を引いて左右の耳を反転する。
var kemarNameRe = regexp.MustCompile(`^elev(-?\d+)/H(-?\d+)e(\d+)a\.wav$`)

type kemarRing struct {
	elDeg int
	azDeg []int
	hrirs []HRIR // azDeg の昇順
}

type kemarSet struct {
	sr    int
	rings []kemarRing // elDeg の昇順
}

var (
	kemarMu    sync.Mutex
	kemarCache = map[int]*kemarSet{}
)

// loadKemar は埋め込まれた MIT KEMAR compact.zip を sr Hz に変換した Set を返す(sr ごとに1回だけ変換)。
func loadKemar(sr int) (*kemarSet, error) {
	kemarMu.Lock()
	defer kemarMu.Unlock()
	if s, ok := kemarCache[sr]; ok {
		return s, nil
	}
	data := assets.KemarCompactZip()
	if len(data) == 0 {
		return nil, fmt.Errorf("spatial: embedded KEMAR compact.zip is empty")
	}
	s, err := parseKemarZip(data, sr)
	if err != nil {
		return nil, err
	}
	kemarCache[sr] = s
	return s, nil
}

// parseKemarZip は compact.zip のバイト列を解析し、補正のうえで sr Hz の kemarSet を作る。
func parseKemarZip(data []byte, sr int) (*kemarSet, error) {
	rings, baseSR, err := parseKemarZipRaw(data)
	if err != nil {
		return nil, err
	}
	equalizeKemarRings(rings, baseSR)
	if baseSR != sr {
		for i := range rings {
			for j := range rings[i].hrirs {
				rings[i].hrirs[j].L = resampleHRIR(rings[i].hrirs[j].L, baseSR, sr)
				rings[i].hrirs[j].R = resampleHRIR(rings[i].hrirs[j].R, baseSR, sr)
			}
		}
	}
	return &kemarSet{sr: sr, rings: rings}, nil
}

// parseKemarZipRaw は compact.zip のバイト列を補正せずに読み込み、共通のサンプルレート baseSR にそろえたリング群を返す。
func parseKemarZipRaw(data []byte) ([]kemarRing, int, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, 0, fmt.Errorf("spatial: open KEMAR zip: %w", err)
	}
	type entry struct {
		az   int
		hrir HRIR
	}
	byElev := map[int][]entry{}
	baseSR := 0
	count := 0
	for _, f := range zr.File {
		m := kemarNameRe.FindStringSubmatch(f.Name)
		if m == nil {
			continue
		}
		elDir, err1 := strconv.Atoi(m[1])
		elFile, err2 := strconv.Atoi(m[2])
		az, err3 := strconv.Atoi(m[3])
		if err1 != nil || err2 != nil || err3 != nil || elDir != elFile {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, 0, fmt.Errorf("spatial: read %s: %w", f.Name, err)
		}
		raw, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, 0, fmt.Errorf("spatial: read %s: %w", f.Name, err)
		}
		l, r, srcSR, err := decodePCM16StereoWAV(raw)
		if err != nil {
			return nil, 0, fmt.Errorf("spatial: decode %s: %w", f.Name, err)
		}
		if baseSR == 0 {
			baseSR = srcSR
		} else if srcSR != baseSR {
			l = resampleHRIR(l, srcSR, baseSR)
			r = resampleHRIR(r, srcSR, baseSR)
		}
		byElev[elDir] = append(byElev[elDir], entry{
			az:   az,
			hrir: HRIR{L: l, R: r},
		})
		count++
	}
	if count == 0 {
		return nil, 0, fmt.Errorf("spatial: no KEMAR HRIR WAV files found in compact.zip")
	}
	elevs := make([]int, 0, len(byElev))
	for el := range byElev {
		elevs = append(elevs, el)
	}
	sort.Ints(elevs)
	rings := make([]kemarRing, len(elevs))
	for i, el := range elevs {
		es := byElev[el]
		sort.Slice(es, func(a, b int) bool { return es[a].az < es[b].az })
		ring := kemarRing{
			elDeg: el,
			azDeg: make([]int, len(es)),
			hrirs: make([]HRIR, len(es)),
		}
		for j, e := range es {
			ring.azDeg[j] = e.az
			ring.hrirs[j] = e.hrir
		}
		rings[i] = ring
	}
	return rings, baseSR, nil
}

const (
	kemarFFTSize      = 2048
	kemarRefLowHz     = 400.0
	kemarRefHighHz    = 1000.0
	kemarEQStartHz    = 300.0
	kemarEQFullHz     = 400.0
	kemarEQTaperLoHz  = 14000.0
	kemarEQTaperHiHz  = 20000.0
	kemarEQMaxGain    = 4.0  // +12 dB
	kemarEQMinGain    = 0.25 // -12 dB
	kemarLFLowHz      = 200.0
	kemarLFHighHz     = 400.0
	kemarMinMagFloor  = 1e-6
)

// equalizeKemarRings は KEMAR 実測 HRIR に以下の補正をその場で施す(タップ長と到達時間・ITD を保つ)。
//  1. 全方向の立体角重み付き RMS(拡散音場平均)から最小位相の拡散音場補正フィルタを作り、
//     1〜2.5 kHz 付近の共通の山(測定スピーカーと外耳道の共振)を抑えつつ、各方向の耳介ノッチや ILD を保つ。
//  2. 200〜400 Hz 以下を到達時刻(ピーク)の位相にそろえた振幅 1(0 dB)へ極座標で滑らかに接続し、
//     サブウーファー(HRIR を通らない低域経路)と LR4 クロスオーバーで平坦につながる低域にする。
func equalizeKemarRings(rings []kemarRing, sr int) {
	if len(rings) == 0 || sr <= 0 {
		return
	}
	fft := fourier.NewFFT(kemarFFTSize)
	half := kemarFFTSize / 2
	timeBuf := make([]float64, kemarFFTSize)
	var spec []complex128

	// 1. 拡散音場平均(立体角重み付き RMS)を求める
	diffPow := make([]float64, half+1)
	var wSum float64
	for _, ring := range rings {
		n := len(ring.hrirs)
		if n == 0 {
			continue
		}
		elW := math.Cos(float64(ring.elDeg)*math.Pi/180) / float64(n)
		for j, h := range ring.hrirs {
			w := elW
			if az := ring.azDeg[j]; az > 0 && az < 180 {
				w *= 2 // 左側面は右側面の鏡像なので2倍の重み
			}
			for _, ear := range [][]float32{h.L, h.R} {
				clear(timeBuf)
				for i, v := range ear {
					if i >= kemarFFTSize {
						break
					}
					timeBuf[i] = float64(v)
				}
				spec = fft.Coefficients(spec, timeBuf)
				for k := 0; k <= half; k++ {
					diffPow[k] += w * 0.5 * (real(spec[k])*real(spec[k]) + imag(spec[k])*imag(spec[k]))
				}
			}
			wSum += w
		}
	}
	if wSum <= 0 {
		return
	}
	diffMag := make([]float64, half+1)
	for k := range diffMag {
		diffMag[k] = math.Sqrt(diffPow[k] / wSum)
	}

	// 基準レベル(400〜1000 Hz の RMS)。ここを 0 dB にそろえる。
	var refPow float64
	var refN int
	for k := 0; k <= half; k++ {
		f := float64(k) * float64(sr) / kemarFFTSize
		if f >= kemarRefLowHz && f <= kemarRefHighHz {
			refPow += diffMag[k] * diffMag[k]
			refN++
		}
	}
	if refN == 0 {
		return
	}
	ref := math.Sqrt(refPow / float64(refN))
	if ref <= 0 {
		return
	}
	midScale := 1.0 / ref
	diffSmooth := smoothMagOctave(diffMag, sr, kemarFFTSize, 1.0/3.0)

	// 2. 最小位相の拡散音場補正フィルタを作る(300 Hz 以下は 1.0、14 kHz 以上は 1.0 へ戻す)
	eqMag := make([]float64, half+1)
	for k := range eqMag {
		f := float64(k) * float64(sr) / kemarFFTSize
		if f <= kemarEQStartHz {
			eqMag[k] = 1.0
			continue
		}
		g := ref / math.Max(diffSmooth[k], ref/kemarEQMaxGain)
		g = math.Min(math.Max(g, kemarEQMinGain), kemarEQMaxGain)
		if f < kemarEQFullHz {
			u := (f - kemarEQStartHz) / (kemarEQFullHz - kemarEQStartHz)
			w := 0.5 - 0.5*math.Cos(math.Pi*u)
			g = 1.0*(1-w) + g*w
		} else if f > kemarEQTaperLoHz {
			t := math.Min(1, (f-kemarEQTaperLoHz)/(kemarEQTaperHiHz-kemarEQTaperLoHz))
			g = g*(1-t) + 1.0*t
		}
		eqMag[k] = g
	}
	eqSpec := minPhaseSpectrum(fft, eqMag)

	// 3. 各 HRIR に拡散音場補正を掛け、200〜400 Hz 以下を到達時刻の位相を保ったまま振幅 1 へつなぐ
	eqTime := make([]float64, kemarFFTSize)
	for i := range rings {
		for j := range rings[i].hrirs {
			for _, ear := range [][]float32{rings[i].hrirs[j].L, rings[i].hrirs[j].R} {
				origLen := len(ear)
				if origLen == 0 {
					continue
				}
				clear(timeBuf)
				for n, v := range ear {
					if n >= kemarFFTSize {
						break
					}
					timeBuf[n] = float64(v) * midScale
				}
				spec = fft.Coefficients(spec, timeBuf)
				for k := 0; k <= half; k++ {
					spec[k] *= eqSpec[k]
				}
				eqTime = fft.Sequence(eqTime, spec)
				peakI, peakV := 0, 0.0
				limit := min(origLen, kemarFFTSize)
				for n := 0; n < limit; n++ {
					if a := math.Abs(eqTime[n]); a > peakV {
						peakV, peakI = a, n
					}
				}
				d := float64(peakI)
				for k := 0; k <= half; k++ {
					f := float64(k) * float64(sr) / kemarFFTSize
					if f >= kemarLFHighHz {
						break
					}
					w := 0.0
					if f > kemarLFLowHz {
						u := (f - kemarLFLowHz) / (kemarLFHighHz - kemarLFLowHz)
						w = 0.5 - 0.5*math.Cos(math.Pi*u)
					}
					tPhase := -2 * math.Pi * f * d / float64(sr)
					hMag := cmplx.Abs(spec[k])
					hPhase := cmplx.Phase(spec[k])
					dp := math.Remainder(hPhase-tPhase, 2*math.Pi)
					mag := math.Exp(w * math.Log(math.Max(hMag, kemarMinMagFloor)))
					spec[k] = cmplx.Rect(mag, tPhase+w*dp)
				}
				eqTime = fft.Sequence(eqTime, spec)
				for n := 0; n < limit; n++ {
					ear[n] = float32(eqTime[n] / kemarFFTSize)
				}
			}
		}
	}
}

// smoothMagOctave は振幅スペクトルを octFrac オクターブ幅の RMS で平滑化する。
func smoothMagOctave(mag []float64, sr, fftN int, octFrac float64) []float64 {
	out := make([]float64, len(mag))
	for k := range mag {
		if k == 0 {
			out[k] = mag[k]
			continue
		}
		f := float64(k) * float64(sr) / float64(fftN)
		lo := max(1, int(math.Floor(f*math.Pow(2, -octFrac/2)*float64(fftN)/float64(sr))))
		hi := min(len(mag)-1, int(math.Ceil(f*math.Pow(2, octFrac/2)*float64(fftN)/float64(sr))))
		var sum float64
		for j := lo; j <= hi; j++ {
			sum += mag[j] * mag[j]
		}
		out[k] = math.Sqrt(sum / float64(hi-lo+1))
	}
	return out
}

// minPhaseSpectrum は所望の片側振幅スペクトル mag(0〜ナイキスト)から、
// 実ケプストラム法で最小位相の複素周波数応答(0〜ナイキスト)を返す。
func minPhaseSpectrum(fft *fourier.FFT, mag []float64) []complex128 {
	n := (len(mag) - 1) * 2
	logSpec := make([]complex128, len(mag))
	for k, m := range mag {
		logSpec[k] = complex(math.Log(math.Max(m, kemarMinMagFloor)), 0)
	}
	cep := fft.Sequence(nil, logSpec)
	scale := 1.0 / float64(n)
	cep[0] *= scale
	for k := 1; k < n/2; k++ {
		cep[k] *= 2 * scale
	}
	cep[n/2] *= scale
	clear(cep[n/2+1:])
	logH := fft.Coefficients(nil, cep)
	spec := make([]complex128, len(logH))
	for k, v := range logH {
		spec[k] = cmplx.Exp(v)
	}
	return spec
}

func (k *kemarSet) Name() string { return KemarName }

// Lookup は (azDeg, elDeg) に最も近い実測 HRIR を返す。
// 方位角は正面0°・右が正(±180°へ折り返す)。左側面(azDeg < 0)は |azDeg| のHRIRの左右の耳を入れ替える。
func (k *kemarSet) Lookup(azDeg, elDeg float64) HRIR {
	azDeg = math.Mod(azDeg+540, 360) - 180 // -180〜180
	mirror := azDeg < 0
	absAz := math.Abs(azDeg)

	// 最も近い仰角のリングを選ぶ
	bestRing := &k.rings[0]
	bestElDiff := math.Abs(elDeg - float64(bestRing.elDeg))
	for i := 1; i < len(k.rings); i++ {
		if d := math.Abs(elDeg - float64(k.rings[i].elDeg)); d < bestElDiff {
			bestElDiff = d
			bestRing = &k.rings[i]
		}
	}

	// そのリング内で最も近い方位角を選ぶ
	bestIdx := 0
	bestAzDiff := math.Abs(absAz - float64(bestRing.azDeg[0]))
	for i := 1; i < len(bestRing.azDeg); i++ {
		if d := math.Abs(absAz - float64(bestRing.azDeg[i])); d < bestAzDiff {
			bestAzDiff = d
			bestIdx = i
		}
	}
	h := bestRing.hrirs[bestIdx]
	if mirror {
		return HRIR{L: h.R, R: h.L}
	}
	return h
}

// decodePCM16StereoWAV は PCM16 ステレオ WAV のチャンクを解析して左右チャンネル(-1〜+1)とサンプルレートを返す。
func decodePCM16StereoWAV(b []byte) (l, r []float32, sampleRate int, err error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, nil, 0, fmt.Errorf("not a RIFF/WAVE file")
	}
	var audioFmt, channels, bitsPerSample uint16
	var gotFmt bool
	var data []byte
	for off := 12; off+8 <= len(b); {
		tag := string(b[off : off+4])
		size := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		off += 8
		if size < 0 || off+size > len(b) {
			return nil, nil, 0, fmt.Errorf("truncated chunk %q", tag)
		}
		chunk := b[off : off+size]
		off += size
		if size&1 == 1 && off < len(b) {
			off++ // ワード境界パディング
		}
		switch tag {
		case "fmt ":
			if len(chunk) < 16 {
				return nil, nil, 0, fmt.Errorf("fmt chunk too short")
			}
			audioFmt = binary.LittleEndian.Uint16(chunk[0:2])
			channels = binary.LittleEndian.Uint16(chunk[2:4])
			sampleRate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			bitsPerSample = binary.LittleEndian.Uint16(chunk[14:16])
			gotFmt = true
		case "data":
			data = chunk
		}
	}
	if !gotFmt || data == nil {
		return nil, nil, 0, fmt.Errorf("missing fmt or data chunk")
	}
	if audioFmt != 1 || channels != 2 || bitsPerSample != 16 || sampleRate <= 0 {
		return nil, nil, 0, fmt.Errorf("unsupported WAV format (fmt=%d ch=%d bits=%d sr=%d)", audioFmt, channels, bitsPerSample, sampleRate)
	}
	frames := len(data) / 4
	l = make([]float32, frames)
	r = make([]float32, frames)
	const scale = 1.0 / 32768.0
	for i := 0; i < frames; i++ {
		l[i] = float32(float64(int16(binary.LittleEndian.Uint16(data[i*4:i*4+2]))) * scale)
		r[i] = float32(float64(int16(binary.LittleEndian.Uint16(data[i*4+2:i*4+4]))) * scale)
	}
	return l, r, sampleRate, nil
}

// resampleHRIR はインパルス応答 src(srcSR Hz)を dstSR Hz へ Blackman 窓付き sinc 補間で変換する。
// 周波数応答のゲイン(直流=0 dB など)を保つため、アップサンプリング時は srcSR/dstSR を掛ける。
func resampleHRIR(src []float32, srcSR, dstSR int) []float32 {
	if srcSR == dstSR || len(src) == 0 {
		return append([]float32(nil), src...)
	}
	step := float64(srcSR) / float64(dstSR)
	outLen := int(math.Ceil(float64(len(src)) * float64(dstSR) / float64(srcSR)))
	dst := make([]float32, outLen)
	const halfWidth = 16 // 窓の片側幅(入力サンプル換算)
	// ダウンサンプリング(step > 1)では出力ナイキストで帯域制限する
	fc := 1.0
	scale := step
	if step > 1 {
		fc = 1.0 / step
		scale = 1.0 // fc = 1/step の sinc 積分が step になるため打ち消し合う
	}
	r := float64(halfWidth) / fc
	for n := 0; n < outLen; n++ {
		pos := float64(n) * step
		lo := max(0, int(math.Floor(pos-r)))
		hi := min(len(src)-1, int(math.Ceil(pos+r)))
		var sum float64
		for k := lo; k <= hi; k++ {
			dt := pos - float64(k)
			u := dt / r // -1..1
			if math.Abs(u) >= 1 {
				continue
			}
			// Blackman 窓(0.42 + 0.5 cos(pi u) + 0.08 cos(2 pi u))
			w := 0.42 + 0.5*math.Cos(math.Pi*u) + 0.08*math.Cos(2*math.Pi*u)
			x := dt * fc
			s := 1.0
			if x != 0 {
				s = math.Sin(math.Pi*x) / (math.Pi * x)
			}
			sum += float64(src[k]) * s * w
		}
		dst[n] = float32(sum * scale)
	}
	return dst
}
