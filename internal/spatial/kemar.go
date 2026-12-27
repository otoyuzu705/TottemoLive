package spatial

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"sync"

	"tottemolive/assets"
)

// MIT KEMAR compact.zip の読み込み。
// ZIP 内の elev-40/H-40e000a.wav 等(44.1 kHz, stereo, PCM16, 128 tap)を読み込み、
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

// parseKemarZip は compact.zip のバイト列を解析して sr Hz の kemarSet を作る。
func parseKemarZip(data []byte, sr int) (*kemarSet, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("spatial: open KEMAR zip: %w", err)
	}
	type entry struct {
		az   int
		hrir HRIR
	}
	byElev := map[int][]entry{}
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
			return nil, fmt.Errorf("spatial: read %s: %w", f.Name, err)
		}
		raw, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("spatial: read %s: %w", f.Name, err)
		}
		l, r, srcSR, err := decodePCM16StereoWAV(raw)
		if err != nil {
			return nil, fmt.Errorf("spatial: decode %s: %w", f.Name, err)
		}
		byElev[elDir] = append(byElev[elDir], entry{
			az: az,
			hrir: HRIR{
				L: resampleHRIR(l, srcSR, sr),
				R: resampleHRIR(r, srcSR, sr),
			},
		})
		count++
	}
	if count == 0 {
		return nil, fmt.Errorf("spatial: no KEMAR HRIR WAV files found in compact.zip")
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
	return &kemarSet{sr: sr, rings: rings}, nil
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
