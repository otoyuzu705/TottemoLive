package spatial

import (
	"fmt"
	"math"

	"tottemolive/internal/dsp"
)

const (
	// SubHeatmap の入力・出力範囲と上限。
	SubHeatmapMinHz    = 20.0
	SubHeatmapMaxHz    = 150.0
	SubHeatmapMinDb    = -60.0
	SubHeatmapMaxDb    = 24.0
	SubHeatmapMaxDim   = 512
	SubHeatmapMaxCells = 262144 // 512*512

	// 低域軸モード(簡易定在波近似)の定数。
	subModeMinHz       = 18.0
	subModeMaxHz       = 180.0
	subMaxModesPerAxis = 256   // 全標準会場(最大軸120m=113個)は間引きなし、異常な巨大部屋のみ安全上限
	subModeRefVolumeM3 = 350.0 // クラブ相当(8×12.5×3.5m³)。これ以下は維持し、大きい部屋は 1/V で減衰
	subMaxModeRTSec    = 1.0
	subMinModeRTSec    = 0.12
	subModeRefRTSec    = 0.5
	subModeTailMargin  = 1.2
	subModeSyncBlock   = 2048 // 漸化式を厳密値へ再同期するブロック長(ドリフト防止)

	subPhysBlock = 65536

	// 極端な座標・ExtraDelaySamp による int オーバーフローや ring バッファ OOM を防ぐ遅延上限。
	subMaxDelaySec  = 10.0      // 音速 343 m/s で約 3.43 km 相当
	subHardMaxDelay = 4_000_000 // 高サンプルレート時の絶対上限(~16 MB/台)
)

// SubUnit はサブウーファー1台ぶんの物理パラメーター。
type SubUnit struct {
	X, Y, Z        float64
	ExtraDelaySamp int     // FOH自動遅延 + 個別subDelayMs(サンプル)
	Polarity       float64 // +1(正相) または -1(逆相)
	GainLin        float64 // 個別subGainDb(線形)
}

// SubRoom はサブ一次反射・低域軸モードに使う直方体空間と材質特性。
type SubRoom struct {
	WidthM    float64 // X方向の幅(x ∈ [X0, X0+WidthM])
	DepthM    float64 // Y方向の奥行(y ∈ [Y0, Y0+DepthM])
	HeightM   float64 // Z方向の高さ(z ∈ [0, HeightM])
	X0, Y0    float64 // 原点オフセット(-WidthM/2, -stageDepth)
	Outdoor   bool    // 野外(床一次反射のみ・定在波モード無効)
	WallRefl  float64 // 低域の壁・天井音圧反射率(0..1)
	FloorRefl float64 // 低域の床(地面)音圧反射率(0..1)
	ModeRTSec float64 // 軸モードの減衰時間(秒、0以下なら無効)
}

// SubModelParams はサブ再生・ヒートマップ共通の物理モデル設定。
type SubModelParams struct {
	SampleRate    int
	Physical      bool
	Rolloff       float64
	ReflectionMix float64 // 0..1
	ModeMix       float64 // 0..1
	Room          SubRoom
	Subs          []SubUnit
}

// SubTap は1つの遅延パス(直接音または一次反射)。
type SubTap struct {
	Delay int
	Gain  float32
}

// RoomMode は直方体空間の軸モード(1D cosine 固有関数)。
type RoomMode struct {
	Axis   int     // 0=X, 1=Y, 2=Z
	Order  int     // 1, 2, ...
	FreqHz float64 // 固有周波数(Hz)
	LenM   float64 // 対象軸の長さ(m)
	Origin float64 // 対象軸の最小座標(m)
	Sigma  float64 // 減衰係数(1/s)
	Amp    float64 // 振幅スケール
}

// Phi は座標 (x, y, z) でのモード関数値 cos(n*pi*u/L)。
func (m RoomMode) Phi(x, y, z float64) float64 {
	if !isFinite(m.LenM) || m.LenM <= 0 {
		return 0
	}
	var u float64
	switch m.Axis {
	case 0:
		u = x - m.Origin
	case 1:
		u = y - m.Origin
	case 2:
		u = z - m.Origin
	}
	if math.IsNaN(u) {
		return 0
	}
	if u < 0 {
		u = 0
	} else if u > m.LenM {
		u = m.LenM
	}
	return math.Cos(float64(m.Order) * math.Pi * u / m.LenM)
}

type subMirror struct {
	x, y, z float64
	refl    float64
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clampRange(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func subMaxDelaySamples(sr int) int {
	if sr <= 0 {
		return 0
	}
	v := float64(sr) * subMaxDelaySec
	if !isFinite(v) || v >= float64(subHardMaxDelay) {
		return subHardMaxDelay
	}
	if v < 0 {
		return 0
	}
	return int(math.Round(v))
}

func clampSubExtraDelay(extra, maxDelay int) int {
	if extra <= 0 {
		return 0
	}
	if extra > maxDelay {
		return maxDelay
	}
	return extra
}

func safeSubDelay(dist float64, sr, extra int) int {
	maxDelay := subMaxDelaySamples(sr)
	if maxDelay <= 0 {
		return 0
	}
	ex := clampSubExtraDelay(extra, maxDelay)
	if math.IsInf(dist, 1) {
		return maxDelay
	}
	if math.IsNaN(dist) || dist <= 0 {
		return ex
	}
	dSamp := math.Round(dist / SpeedOfSound * float64(sr))
	if !isFinite(dSamp) || dSamp >= float64(maxDelay) {
		return maxDelay
	}
	prop := int(dSamp)
	if prop >= maxDelay-ex {
		return maxDelay
	}
	return prop + ex
}

func tapGain(scale, d, rolloff float64) float32 {
	if !isFinite(scale) || math.IsNaN(d) || !isFinite(rolloff) {
		return 0
	}
	g := Gain(d, rolloff)
	if !isFinite(g) {
		return 0
	}
	return float32(scale * g)
}

func dist3(ax, ay, az, bx, by, bz float64) float64 {
	dx, dy, dz := ax-bx, ay-by, az-bz
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

// subReflectionsInto はサブ1台の一次反射鏡像を dst に書き込み、件数を返す(ヒープ確保なし)。
// 屋内は床・天井・左右壁・前後壁の6面、野外は床(地面)の1面のみ。
func subReflectionsInto(sx, sy, sz float64, room SubRoom, dst *[6]subMirror) int {
	if !isFinite(sx) || !isFinite(sy) || !isFinite(sz) {
		return 0
	}
	if room.Outdoor {
		if !isFinite(room.FloorRefl) || room.FloorRefl <= 0 {
			return 0
		}
		if sz < 0.05 {
			sz = 0.05
		}
		dst[0] = subMirror{x: sx, y: sy, z: -sz, refl: room.FloorRefl}
		return 1
	}
	if !isFinite(room.X0) || !isFinite(room.Y0) || !isFinite(room.WidthM) || !isFinite(room.DepthM) || !isFinite(room.HeightM) {
		return 0
	}
	x0, x1 := room.X0, room.X0+math.Max(room.WidthM, 0.5)
	y0, y1 := room.Y0, room.Y0+math.Max(room.DepthM, 0.5)
	z0, z1 := 0.0, math.Max(room.HeightM, 0.5)
	if !isFinite(x1) || !isFinite(y1) || !isFinite(z1) {
		return 0
	}
	sx = clampRange(sx, x0+0.05, x1-0.05)
	sy = clampRange(sy, y0+0.05, y1-0.05)
	sz = clampRange(sz, z0+0.05, z1-0.05)

	n := 0
	addMirror := func(x, y, z, refl float64) {
		if isFinite(x) && isFinite(y) && isFinite(z) {
			dst[n] = subMirror{x: x, y: y, z: z, refl: refl}
			n++
		}
	}
	if isFinite(room.FloorRefl) && room.FloorRefl > 0 {
		addMirror(sx, sy, -sz, room.FloorRefl)
	}
	if isFinite(room.WallRefl) && room.WallRefl > 0 {
		addMirror(sx, sy, 2*z1-sz, room.WallRefl)
		addMirror(2*x0-sx, sy, sz, room.WallRefl)
		addMirror(2*x1-sx, sy, sz, room.WallRefl)
		addMirror(sx, 2*y0-sy, sz, room.WallRefl)
		addMirror(sx, 2*y1-sy, sz, room.WallRefl)
	}
	return n
}

// buildSubTapsInto は直接音と一次反射のタップを dst に書き込み、件数を返す。
// dst[0] は常に直接音(伝搬遅延 + ExtraDelaySamp、上限ガード付き)。
func buildSubTapsInto(u SubUnit, mirrors []subMirror, lx, ly, lz, rolloff, reflMix float64, sr int, dst *[7]SubTap) int {
	dist := dist3(u.X, u.Y, u.Z, lx, ly, lz)
	dst[0] = SubTap{
		Delay: safeSubDelay(dist, sr, u.ExtraDelaySamp),
		Gain:  tapGain(u.Polarity*u.GainLin, dist, rolloff),
	}
	n := 1
	if reflMix <= 0 {
		return n
	}
	for _, m := range mirrors {
		d := dist3(m.x, m.y, m.z, lx, ly, lz)
		dst[n] = SubTap{
			Delay: safeSubDelay(d, sr, u.ExtraDelaySamp),
			Gain:  tapGain(u.Polarity*u.GainLin*reflMix*m.refl, d, rolloff),
		}
		n++
	}
	return n
}

// subModeVolumeScale は容積に応じた軸モード振幅スケールを返す。
// 基準容積(クラブ相当)以下は 1.0 を維持し、大きい部屋では物理的な 1/V で減衰させる。
func subModeVolumeScale(room SubRoom) float64 {
	if !isFinite(room.WidthM) || !isFinite(room.DepthM) || !isFinite(room.HeightM) {
		return 0
	}
	if room.WidthM <= 0 || room.DepthM <= 0 || room.HeightM <= 0 {
		return 0
	}
	vol := room.WidthM * room.DepthM * room.HeightM
	if !isFinite(vol) || vol <= 0 {
		return 0
	}
	if vol <= subModeRefVolumeM3 {
		return 1.0
	}
	return subModeRefVolumeM3 / vol
}

// BuildSubRoomModes は室内寸法から軸モード一覧を生成する。野外または modeRT <= 0 では空を返す。
func BuildSubRoomModes(room SubRoom, sr int) []RoomMode {
	if room.Outdoor || room.ModeRTSec <= 0 || sr <= 0 {
		return nil
	}
	volScale := subModeVolumeScale(room)
	if volScale <= 0 {
		return nil
	}
	modeRT := clampRange(room.ModeRTSec, subMinModeRTSec, subMaxModeRTSec)
	var out []RoomMode
	out = append(out, axisModes(0, room.WidthM, room.X0, modeRT, volScale, sr)...)
	out = append(out, axisModes(1, room.DepthM, room.Y0, modeRT, volScale, sr)...)
	out = append(out, axisModes(2, room.HeightM, 0, modeRT, volScale, sr)...)
	return out
}

func axisModes(axis int, lengthM, origin, modeRT, volScale float64, sr int) []RoomMode {
	if !isFinite(lengthM) || !isFinite(origin) || lengthM <= 0.1 || modeRT <= 0 || !isFinite(volScale) || volScale <= 0 {
		return nil
	}
	f1 := SpeedOfSound / (2 * lengthM)
	if !isFinite(f1) || f1 <= 0 {
		return nil
	}
	nMinF := math.Max(math.Ceil(subModeMinHz/f1), 1)
	nMaxF := math.Floor(subModeMaxHz / f1)
	if !isFinite(nMinF) || !isFinite(nMaxF) || nMaxF < nMinF || nMaxF > 1e9 {
		return nil
	}
	nMin := int(nMinF)
	nMax := int(nMaxF)
	count := nMax - nMin + 1
	var ns []int
	if count <= subMaxModesPerAxis {
		ns = make([]int, count)
		for i := range ns {
			ns[i] = nMin + i
		}
	} else {
		ns = make([]int, subMaxModesPerAxis)
		for i := range ns {
			ns[i] = nMin + int(math.Round(float64(i)*float64(count-1)/float64(subMaxModesPerAxis-1)))
		}
	}
	sigma := math.Log(1000) / modeRT
	sigmaRef := math.Log(1000) / subModeRefRTSec
	// 減衰時間に比例するピークを持ち、サンプルレートに依存せず容積(1/V)で減衰するスケール。
	amp := 2.0 * sigmaRef / float64(sr) * volScale
	modes := make([]RoomMode, len(ns))
	for i, n := range ns {
		modes[i] = RoomMode{
			Axis:   axis,
			Order:  n,
			FreqHz: float64(n) * f1,
			LenM:   lengthM,
			Origin: origin,
			Sigma:  sigma,
			Amp:    amp,
		}
	}
	return modes
}

// SubModeIRLength は軸モード減衰IRの長さ(サンプル数)。野外・無効時は 0。
func SubModeIRLength(room SubRoom, modeMix float64, sr int) int {
	if room.Outdoor || modeMix <= 0 || room.ModeRTSec <= 0 || sr <= 0 {
		return 0
	}
	modeRT := clampRange(room.ModeRTSec, subMinModeRTSec, subMaxModeRTSec)
	v := subModeTailMargin * modeRT * float64(sr)
	if !isFinite(v) || v >= float64(subHardMaxDelay) {
		return subHardMaxDelay
	}
	return max(int(math.Ceil(v)), 1)
}

// buildSubModeIR はサブ u とリスナー (lx, ly, lz) の合成軸モードIR(減衰正弦波和)を生成する。
// ブロック先頭で厳密値へ再同期する複素回転漸化式を使い、精度を保ちつつ計算時間を抑える。
func buildSubModeIR(u SubUnit, lx, ly, lz float64, modes []RoomMode, modeMix float64, sr, irLen int) []float32 {
	if irLen <= 0 || modeMix <= 0 || len(modes) == 0 {
		return nil
	}
	type activeMode struct {
		w, sigma, gain float64
		ar, ai         float64
	}
	var active []activeMode
	fs := float64(sr)
	for _, m := range modes {
		phi := m.Phi(u.X, u.Y, u.Z) * m.Phi(lx, ly, lz)
		g := modeMix * u.Polarity * u.GainLin * m.Amp * phi
		if !isFinite(g) || math.Abs(g) < 1e-12 {
			continue
		}
		w := 2 * math.Pi * m.FreqHz / fs
		sigma := m.Sigma / fs
		r := math.Exp(-sigma)
		sw, cw := math.Sincos(w)
		active = append(active, activeMode{
			w:     w,
			sigma: sigma,
			gain:  g,
			ar:    r * cw,
			ai:    r * sw,
		})
	}
	if len(active) == 0 {
		return nil
	}
	ir := make([]float32, irLen)
	block := make([]float64, min(irLen, subModeSyncBlock))
	for start := 0; start < irLen; start += subModeSyncBlock {
		n := min(subModeSyncBlock, irLen-start)
		clear(block[:n])
		fi0 := float64(start)
		for _, m := range active {
			env := m.gain * math.Exp(-m.sigma*fi0)
			ss, cs := math.Sincos(m.w * fi0)
			re := env * cs
			im := env * ss
			ar, ai := m.ar, m.ai
			for j := 0; j < n; j++ {
				block[j] += im
				nre := re*ar - im*ai
				im = re*ai + im*ar
				re = nre
			}
		}
		for j := 0; j < n; j++ {
			ir[start+j] = float32(block[j])
		}
	}
	return ir
}

// modeDTFT は有限長減衰正弦波 h[m] = exp(-sigma*m/fs)*sin(2*pi*f*m/fs) (0 <= m < irLen) の
// 厳密な離散時間フーリエ変換を O(1) で計算する。
func modeDTFT(m RoomMode, omega float64, sr, irLen int) complex128 {
	if irLen <= 0 || sr <= 0 {
		return 0
	}
	fs := float64(sr)
	r := math.Exp(-m.Sigma / fs)
	thetaK := 2 * math.Pi * m.FreqHz / fs
	sp, cp := math.Sincos(thetaK - omega)
	sm, cm := math.Sincos(-(thetaK + omega))
	zp := complex(r*cp, r*sp)
	zm := complex(r*cm, r*sm)

	n := float64(irLen)
	rL := math.Pow(r, n)
	spL, cpL := math.Sincos(n * (thetaK - omega))
	smL, cmL := math.Sincos(-n * (thetaK + omega))
	zpL := complex(rL*cpL, rL*spL)
	zmL := complex(rL*cmL, rL*smL)

	sumP := (1 - zpL) / (1 - zp)
	sumM := (1 - zmL) / (1 - zm)
	return (sumP - sumM) / 2i
}

// SubPhysicalMaxTailSamples は指定サブ群が物理モデルで持ちうる最大の尾長(サンプル数)。
func SubPhysicalMaxTailSamples(params SubModelParams, lx, ly, lz float64) int {
	if !params.Physical || len(params.Subs) == 0 || params.SampleRate <= 0 {
		return 0
	}
	modeLen := SubModeIRLength(params.Room, clampRange(params.ModeMix, 0, 1), params.SampleRate)
	reflMix := clampRange(params.ReflectionMix, 0, 1)
	maxTail := 0
	var mirrors [6]subMirror
	var taps [7]SubTap
	for _, u := range params.Subs {
		nm := 0
		if reflMix > 0 {
			nm = subReflectionsInto(u.X, u.Y, u.Z, params.Room, &mirrors)
		}
		nt := buildSubTapsInto(u, mirrors[:nm], lx, ly, lz, params.Rolloff, reflMix, params.SampleRate, &taps)
		for i := 0; i < nt; i++ {
			if taps[i].Delay > maxTail {
				maxTail = taps[i].Delay
			}
		}
		if modeLen > 0 {
			// モード音は各台の直接音到達時刻(taps[0].Delay = 伝搬 + extra)以降に開始する。
			if mt := taps[0].Delay + modeLen - 1; mt > maxTail {
				maxTail = mt
			}
		}
	}
	return maxTail
}

// SubPhysicalStream はサブ1台ぶんの物理モデル(遅延・極性・個別ゲイン・一次反射・軸モード減衰IR)の
// 流し処理器。結果は入力の区切り方に依らずビット単位で一致する。
type SubPhysicalStream struct {
	taps        []SubTap
	maxTapDelay int
	modeDelay   int
	modeConv    *dsp.StreamConvolver
	ring        []float32
	ringPos     int
	tapBuf      []float32
	modeIn      []float32
	out         []float32
	fed         int
	flushed     bool
}

// NewSubPhysicalStream はサブ u とリスナー (lx, ly, lz) に対する物理モデル処理器を返す。
func NewSubPhysicalStream(u SubUnit, lx, ly, lz float64, params SubModelParams) *SubPhysicalStream {
	sr := params.SampleRate
	reflMix := clampRange(params.ReflectionMix, 0, 1)
	modeMix := clampRange(params.ModeMix, 0, 1)

	var mirrors [6]subMirror
	nm := 0
	if reflMix > 0 {
		nm = subReflectionsInto(u.X, u.Y, u.Z, params.Room, &mirrors)
	}
	var tapsArr [7]SubTap
	nt := buildSubTapsInto(u, mirrors[:nm], lx, ly, lz, params.Rolloff, reflMix, sr, &tapsArr)
	taps := append([]SubTap(nil), tapsArr[:nt]...)

	maxTap := 0
	for _, t := range taps {
		if t.Delay > maxTap {
			maxTap = t.Delay
		}
	}
	// モード音は必ず直接音到達時刻(taps[0].Delay = 伝搬 + extra)以降に開始する。
	modeDelay := taps[0].Delay
	var modeConv *dsp.StreamConvolver
	if !params.Room.Outdoor && modeMix > 0 {
		modes := BuildSubRoomModes(params.Room, sr)
		irLen := SubModeIRLength(params.Room, modeMix, sr)
		if ir := buildSubModeIR(u, lx, ly, lz, modes, modeMix, sr, irLen); ir != nil {
			modeConv = dsp.NewStreamConvolver(ir)
		}
	}
	maxDelay := maxTap
	if modeConv != nil && modeDelay > maxDelay {
		maxDelay = modeDelay
	}
	return &SubPhysicalStream{
		taps:        taps,
		maxTapDelay: maxTap,
		modeDelay:   modeDelay,
		modeConv:    modeConv,
		ring:        make([]float32, maxDelay+1),
	}
}

func (s *SubPhysicalStream) readRing(delay int) float32 {
	idx := s.ringPos - delay
	if idx < 0 {
		idx += len(s.ring)
	}
	return s.ring[idx]
}

// Process は入力 in の続きを処理し、新しく確定した出力を返す。戻り値は次の Process / Flush まで有効。
func (s *SubPhysicalStream) Process(in []float32) []float32 {
	s.out = s.out[:0]
	for from := 0; from < len(in); from += subPhysBlock {
		part := in[from:min(from+subPhysBlock, len(in))]
		s.processBlock(part)
	}
	return s.out
}

func (s *SubPhysicalStream) processBlock(in []float32) {
	n := len(in)
	if n == 0 {
		return
	}
	if s.modeConv != nil && cap(s.modeIn) < n {
		s.modeIn = make([]float32, n)
	}
	tapStart := len(s.tapBuf)
	if cap(s.tapBuf) < tapStart+n {
		nb := make([]float32, tapStart+n)
		copy(nb, s.tapBuf)
		s.tapBuf = nb
	} else {
		s.tapBuf = s.tapBuf[:tapStart+n]
	}

	ringLen := len(s.ring)
	for i, x := range in {
		s.ring[s.ringPos] = x
		var acc float32
		for _, t := range s.taps {
			acc += s.readRing(t.Delay) * t.Gain
		}
		s.tapBuf[tapStart+i] = acc
		if s.modeConv != nil {
			s.modeIn[i] = s.readRing(s.modeDelay)
		}
		s.ringPos++
		if s.ringPos == ringLen {
			s.ringPos = 0
		}
	}
	s.fed += n

	if s.modeConv == nil {
		s.out = append(s.out, s.tapBuf...)
		s.tapBuf = s.tapBuf[:0]
		return
	}
	mc := s.modeConv.Process(s.modeIn[:n])[0]
	if m := len(mc); m > 0 {
		outOff := len(s.out)
		if cap(s.out) < outOff+m {
			no := make([]float32, outOff+m)
			copy(no, s.out)
			s.out = no
		} else {
			s.out = s.out[:outOff+m]
		}
		for i := 0; i < m; i++ {
			s.out[outOff+i] = s.tapBuf[i] + mc[i]
		}
		s.tapBuf = s.tapBuf[:copy(s.tapBuf, s.tapBuf[m:])]
	}
}

// Flush は入力の終わりを知らせ、残りの遅延・減衰尾を返す。
func (s *SubPhysicalStream) Flush() []float32 {
	if s.flushed {
		return nil
	}
	s.flushed = true
	if s.fed == 0 {
		return nil
	}
	drainLen := s.maxTapDelay
	if s.modeConv != nil && s.modeDelay > drainLen {
		drainLen = s.modeDelay
	}
	var modeRest []float32
	ringLen := len(s.ring)
	for done := 0; done < drainLen; done += subPhysBlock {
		n := min(subPhysBlock, drainLen-done)
		tapN := min(max(s.maxTapDelay-done, 0), n)
		modeN := 0
		if s.modeConv != nil {
			modeN = min(max(s.modeDelay-done, 0), n)
		}
		tapOff := len(s.tapBuf)
		if tapN > 0 {
			if cap(s.tapBuf) < tapOff+tapN {
				nb := make([]float32, tapOff+tapN)
				copy(nb, s.tapBuf)
				s.tapBuf = nb
			} else {
				s.tapBuf = s.tapBuf[:tapOff+tapN]
			}
		}
		if modeN > 0 && cap(s.modeIn) < modeN {
			s.modeIn = make([]float32, modeN)
		}
		for i := 0; i < n; i++ {
			s.ring[s.ringPos] = 0
			if i < tapN {
				var acc float32
				for _, t := range s.taps {
					acc += s.readRing(t.Delay) * t.Gain
				}
				s.tapBuf[tapOff+i] = acc
			}
			if i < modeN {
				s.modeIn[i] = s.readRing(s.modeDelay)
			}
			s.ringPos++
			if s.ringPos == ringLen {
				s.ringPos = 0
			}
		}
		if modeN > 0 {
			mc := s.modeConv.Process(s.modeIn[:modeN])[0]
			modeRest = append(modeRest, mc...)
		}
	}
	if s.modeConv == nil {
		out := append([]float32(nil), s.tapBuf...)
		s.tapBuf = s.tapBuf[:0]
		return out
	}
	modeRest = append(modeRest, s.modeConv.Flush()[0]...)
	total := max(len(s.tapBuf), len(modeRest))
	out := make([]float32, total)
	copy(out, s.tapBuf)
	for i, v := range modeRest {
		out[i] += v
	}
	s.tapBuf = s.tapBuf[:0]
	return out
}

// SubHeatmap は会場の水平面 (x ∈ [-width/2, width/2], y ∈ [0, depth], z = listenerZ) における
// サブの合成音圧レベル(dB、行優先、長さ cols*rows)を複素合成で計算する。
// 基準は距離 10m・単体・利得 0dB(サブ全体 LevelDb とクロスオーバー共通 LP は含めない)。
func SubHeatmap(params SubModelParams, width, depth, listenerZ, hz float64, cols, rows int) ([]float64, error) {
	if cols < 1 || rows < 1 {
		return nil, fmt.Errorf("spatial: heatmap grid must be positive (%dx%d)", cols, rows)
	}
	if cols > SubHeatmapMaxDim || rows > SubHeatmapMaxDim || int64(cols)*int64(rows) > SubHeatmapMaxCells {
		return nil, fmt.Errorf("spatial: heatmap grid too large (%dx%d)", cols, rows)
	}
	if math.IsNaN(hz) || math.IsInf(hz, 0) || hz <= 0 {
		return nil, fmt.Errorf("spatial: invalid heatmap frequency %v", hz)
	}
	if math.IsNaN(width) || math.IsInf(width, 0) || width < 0 {
		return nil, fmt.Errorf("spatial: invalid venue width %v", width)
	}
	if math.IsNaN(depth) || math.IsInf(depth, 0) || depth < 0 {
		return nil, fmt.Errorf("spatial: invalid venue depth %v", depth)
	}
	if math.IsNaN(listenerZ) || math.IsInf(listenerZ, 0) {
		listenerZ = 0
	}

	out := make([]float64, cols*rows)
	if len(params.Subs) == 0 || params.SampleRate <= 0 {
		for i := range out {
			out[i] = SubHeatmapMinDb
		}
		return out, nil
	}

	hz = clampRange(hz, SubHeatmapMinHz, SubHeatmapMaxHz)
	sr := params.SampleRate
	omega := 2 * math.Pi * hz / float64(sr)
	invN := 1.0 / float64(len(params.Subs))

	reflMix := 0.0
	modeMix := 0.0
	if params.Physical {
		reflMix = clampRange(params.ReflectionMix, 0, 1)
		modeMix = clampRange(params.ModeMix, 0, 1)
	}

	// サブごとの鏡像リストと定在波励起係数を事前計算
	type preSub struct {
		u       SubUnit
		mirrors [6]subMirror
		nm      int
	}
	subs := make([]preSub, len(params.Subs))
	for i, u := range params.Subs {
		if math.IsNaN(u.X) || math.IsInf(u.X, 0) || math.IsNaN(u.Y) || math.IsInf(u.Y, 0) || math.IsNaN(u.Z) || math.IsInf(u.Z, 0) {
			return nil, fmt.Errorf("spatial: invalid sub[%d] position", i)
		}
		ps := preSub{u: u}
		if reflMix > 0 {
			ps.nm = subReflectionsInto(u.X, u.Y, u.Z, params.Room, &ps.mirrors)
		}
		subs[i] = ps
	}

	// X / Y 座標配列(両端含む)
	xs := make([]float64, cols)
	if cols == 1 {
		xs[0] = 0
	} else {
		halfW := width / 2
		stepX := width / float64(cols-1)
		for c := 0; c < cols; c++ {
			xs[c] = -halfW + stepX*float64(c)
		}
	}
	ys := make([]float64, rows)
	if rows == 1 {
		ys[0] = depth / 2
	} else {
		stepY := depth / float64(rows-1)
		for r := 0; r < rows; r++ {
			ys[r] = stepY * float64(r)
		}
	}

	// 軸モード項はサブ毎に X, Y, Z を分離して事前計算し、
	// 各グリッド点では直接音遅延 taps[0].Delay 分の複素回転を掛けることで再生側と位相を一致させつつ効率を維持する。
	nSubs := len(subs)
	var modeX []complex128 // [sub*cols + c]
	var modeY []complex128 // [sub*rows + r]
	var modeZ []complex128 // [sub]
	if params.Physical && !params.Room.Outdoor && modeMix > 0 {
		modes := BuildSubRoomModes(params.Room, sr)
		irLen := SubModeIRLength(params.Room, modeMix, sr)
		if len(modes) > 0 && irLen > 0 {
			modeX = make([]complex128, nSubs*cols)
			modeY = make([]complex128, nSubs*rows)
			modeZ = make([]complex128, nSubs)
			subScale := make([]float64, nSubs)
			subModeW := make([]complex128, nSubs)
			for i, ps := range subs {
				sc := ps.u.Polarity * ps.u.GainLin * invN
				if !isFinite(sc) {
					sc = 0
				}
				subScale[i] = sc
			}
			for _, m := range modes {
				baseW := complex(modeMix*m.Amp, 0) * modeDTFT(m, omega, sr, irLen)
				for i, ps := range subs {
					subModeW[i] = baseW * complex(subScale[i]*m.Phi(ps.u.X, ps.u.Y, ps.u.Z), 0)
				}
				switch m.Axis {
				case 0:
					for c, x := range xs {
						phi := complex(m.Phi(x, 0, 0), 0)
						for i := 0; i < nSubs; i++ {
							modeX[i*cols+c] += subModeW[i] * phi
						}
					}
				case 1:
					for r, y := range ys {
						phi := complex(m.Phi(0, y, 0), 0)
						for i := 0; i < nSubs; i++ {
							modeY[i*rows+r] += subModeW[i] * phi
						}
					}
				case 2:
					phi := complex(m.Phi(0, 0, listenerZ), 0)
					for i := 0; i < nSubs; i++ {
						modeZ[i] += subModeW[i] * phi
					}
				}
			}
		}
	}

	var taps [7]SubTap
	for r, y := range ys {
		rowOff := r * cols
		for c, x := range xs {
			var acc complex128
			for i := range subs {
				ps := &subs[i]
				nt := buildSubTapsInto(ps.u, ps.mirrors[:ps.nm], x, y, listenerZ, params.Rolloff, reflMix, sr, &taps)
				if modeX != nil {
					s0, co0 := math.Sincos(-omega * float64(taps[0].Delay))
					dirPh := complex(co0, s0)
					g0 := float64(taps[0].Gain) * invN
					acc += complex(g0*co0, g0*s0)
					acc += dirPh * (modeX[i*cols+c] + modeY[i*rows+r] + modeZ[i])
					for k := 1; k < nt; k++ {
						g := float64(taps[k].Gain) * invN
						s, co := math.Sincos(-omega * float64(taps[k].Delay))
						acc += complex(g*co, g*s)
					}
				} else {
					for k := 0; k < nt; k++ {
						g := float64(taps[k].Gain) * invN
						s, co := math.Sincos(-omega * float64(taps[k].Delay))
						acc += complex(g*co, g*s)
					}
				}
			}
			mag := math.Hypot(real(acc), imag(acc))
			db := 20 * math.Log10(math.Max(mag, 1e-3))
			if math.IsNaN(db) || math.IsInf(db, 0) || db < SubHeatmapMinDb {
				db = SubHeatmapMinDb
			} else if db > SubHeatmapMaxDb {
				db = SubHeatmapMaxDb
			}
			out[rowOff+c] = db
		}
	}
	return out, nil
}
