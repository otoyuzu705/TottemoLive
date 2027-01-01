// Package project はプロジェクトファイル(JSON)のデータモデルと読み書きを持つ。
// 座標はステージ中央を原点としたメートル単位。x は右、y は客席側(奥)、z は高さ。
package project

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	"tottemolive/internal/params"
)

const (
	Version = 1

	// 出力は48kHz / 24bit ステレオ固定。
	OutputSampleRate = 48000
	OutputBitDepth   = 24

	RoleVocal   = "vocal"
	RoleBacking = "backing"
	RoleMix     = "mix"

	SubModelClassic  = "classic"
	SubModelPhysical = "physical"

	SubAlignFOH    = "foh"
	SubAlignManual = "manual"

	SubPolarityNormal   = "normal"
	SubPolarityInverted = "inverted"

	SubDelayMinMs = 0.0
	SubDelayMaxMs = 50.0
	SubGainMinDb  = -24.0
	SubGainMaxDb  = 12.0

	FillKindFront = "front" // フロントフィル(ステージ前端から前方の席を補う)
	FillKindSide  = "side"  // サイドアレイ(メインの外側に吊り、左右端の席を補う)
	FillKindDelay = "delay" // ディレイスピーカー(客席の中ほどに吊り、後方の席を補う)

	FillInputMono  = "mono"
	FillInputLeft  = "left"
	FillInputRight = "right"

	SoloNone  = ""
	SoloMain  = "main"
	SoloSub   = "sub"
	SoloFill  = "fill"  // フロントフィル(サイドアレイを足す前のプロジェクトと同じ意味を保つ)
	SoloSide  = "side"  // サイドアレイ
	SoloDelay = "delay" // ディレイスピーカー

	FillGainMinDb     = -40.0
	FillGainMaxDb     = 12.0
	FillDelayMinMs    = 0.0
	FillDelayMaxMs    = 500.0
	FillLowCutMinHz   = 20.0
	FillLowCutMaxHz   = 500.0
	FillDefaultLowCut = 120.0
	FillHorizMinDeg   = 20.0
	FillHorizMaxDeg   = 180.0
	FillDefaultHoriz  = 100.0
	FillVertMinDeg    = 20.0
	FillVertMaxDeg    = 180.0
	FillDefaultVert   = 60.0
)

type Source struct {
	ID     string  `json:"id"`
	Path   string  `json:"path"`
	Role   string  `json:"role"`
	GainDb float64 `json:"gainDb"`
}

type Speaker struct {
	ID          string  `json:"id"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Z           float64 `json:"z"`
	AimYawDeg   float64 `json:"aimYawDeg,omitempty"`   // 水平の向き(度)。0 = 客席側(+y)、正で右回り
	AimTiltDeg  float64 `json:"aimTiltDeg,omitempty"`  // 上下の傾き(度)。0 = 水平、負で下向き、正で上向き
	SubDelayMs  float64 `json:"subDelayMs,omitempty"`  // サブ専用(physical時のみ): 追加遅延(ms, 0..50)
	SubPolarity string  `json:"subPolarity,omitempty"` // サブ専用(physical時のみ): "normal" / "inverted"(空="normal")
	SubGainDb   float64 `json:"subGainDb,omitempty"`   // サブ専用(physical時のみ): 個別ゲイン(dB, -24..12)
}

// Fill は補助スピーカー(フロントフィル・サイドアレイ・ディレイスピーカー)。メインPA(Speakers)・サブ(Subs)とは別リストで扱う。
type Fill struct {
	ID         string  `json:"id"`
	Kind       string  `json:"kind"` // "front" / "side" / "delay"(空・未知は "front")
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Z          float64 `json:"z"`
	AimYawDeg  float64 `json:"aimYawDeg,omitempty"`  // 水平の向き(度)。0 = 客席側(+y)、正で右回り
	AimTiltDeg float64 `json:"aimTiltDeg,omitempty"` // 上下の傾き(度)。0 = 水平、負で下向き、正で上向き
	Input      string  `json:"input"`                // "mono"(=(L+R)/2) / "left" / "right"(空・未知は "mono")
	GainDb     float64 `json:"gainDb"`               // -40..12
	DelayMs    float64 `json:"delayMs"`              // 0..200
	LowCutHz   float64 `json:"lowCutHz"`             // 20..500(0は未指定=既定120)
	HorizDeg   float64 `json:"horizDeg"`             // 20..180(0は未指定=既定100)
	VertDeg    float64 `json:"vertDeg"`              // 20..180(0は未指定=既定60)
	Muted      bool    `json:"muted,omitempty"`
}

// Venue は会場。Speakers はメインPA、Subs はサブウーファー(低域だけを受け持つ)、Fills は補助スピーカーの位置。
// Solo が空でないときは、指定された系統("main" / "sub" / "fill"(フロントフィル) / "side" / "delay")だけを鳴らす(ミュートより優先)。
type Venue struct {
	Preset    string    `json:"preset"`
	Speakers  []Speaker `json:"speakers"`
	Subs      []Speaker `json:"subs"`
	Fills     []Fill    `json:"fills,omitempty"`
	MainMuted bool      `json:"mainMuted,omitempty"`
	SubMuted  bool      `json:"subMuted,omitempty"`
	Solo      string    `json:"solo,omitempty"`
}

// Listener は座席。YawDeg は 0 でステージ(-y方向)を向き、正で右回り。
type Listener struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Z      float64 `json:"z"`
	YawDeg float64 `json:"yawDeg"`
}

type PA struct {
	// AutoLevel("off" / "on")が on のとき、音源ゲイン後の合計の統合ラウドネスを InputLufs にそろえてからPAを通す。
	AutoLevel       string  `json:"autoLevel"`
	InputLufs       float64 `json:"inputLufs"`
	LowCutHz        float64 `json:"lowCutHz"`
	LowShelfHz      float64 `json:"lowShelfHz"`
	LowShelfDb      float64 `json:"lowShelfDb"`
	PresenceHz      float64 `json:"presenceHz"`
	PresenceDb      float64 `json:"presenceDb"`
	PresenceQ       float64 `json:"presenceQ"`
	HighShelfHz     float64 `json:"highShelfHz"`
	HighShelfDb     float64 `json:"highShelfDb"`
	CompThresholdDb float64 `json:"compThresholdDb"`
	CompRatio       float64 `json:"compRatio"`
	CompAttackMs    float64 `json:"compAttackMs"`
	CompReleaseMs   float64 `json:"compReleaseMs"`
	Drive           float64 `json:"drive"`
}

// Sub はサブウーファー経路の設定。Enabled は "off" / "on"。
// 有効なとき、PA出力を CrossoverHz で分け、低域はサブへ、中高域はメインへ送る。
// LevelDb 0 で、中央に定位した低音について、サブ合計の低域がメインの低域と同じ大きさ。
// Model が "physical" のとき、各台設定(subDelayMs / subPolarity / subGainDb)・一次反射・低域軸モードが有効になる。
type Sub struct {
	Enabled       string  `json:"enabled"`
	LevelDb       float64 `json:"levelDb"`
	CrossoverHz   float64 `json:"crossoverHz"`
	Model         string  `json:"model"`         // "classic" / "physical"
	ReflectionMix float64 `json:"reflectionMix"` // 0..1
	ModeMix       float64 `json:"modeMix"`       // 0..1
	Alignment     string  `json:"alignment"`     // "foh" / "manual"
}

type Spatial struct {
	HrirSet         string  `json:"hrirSet"`
	HeadShadow      float64 `json:"headShadow"`
	DistanceRolloff float64 `json:"distanceRolloff"`
	AirAbsorption   float64 `json:"airAbsorption"`
	// 基準点(FOH)での空気吸収の損失を、PAのEQで補う割合(0〜1)と、持ち上げの上限(dB)。直接音と残響の励起に効く。
	AirCompensation      float64 `json:"airCompensation"`
	AirCompensationMaxDb float64 `json:"airCompensationMaxDb"`
	DirectLevelDb        float64 `json:"directLevelDb"`
	// PA指向性・簡易ラインアレイ(Phase 2)。
	PaDirectivity string  `json:"paDirectivity"`
	PaHorizDeg    float64 `json:"paHorizDeg"`
	PaVertDeg     float64 `json:"paVertDeg"`
	ArrayElements int     `json:"arrayElements"`
	ArrayLengthM  float64 `json:"arrayLengthM"`
	ArraySplayDeg float64 `json:"arraySplayDeg"`
	ArrayCurve    float64 `json:"arrayCurve"`
}

type Reverb struct {
	Mix        float64 `json:"mix"`
	PreDelayMs float64 `json:"preDelayMs"`
	DecayScale float64 `json:"decayScale"`
	HighDampHz float64 `json:"highDampHz"`
	// 低域の残響。LowCrossoverHz 以下について、左右の相関(1で左右同じ信号 = 自然な拡散音場)、
	// 残響の長さの倍率(実際の会場は低域ほど長く残る)、レベルを決める。
	LowCoherence   float64 `json:"lowCoherence"`
	LowDecayScale  float64 `json:"lowDecayScale"`
	LowLevelDb     float64 `json:"lowLevelDb"`
	LowCrossoverHz float64 `json:"lowCrossoverHz"`
	// 高域の残響。HighDecayHz 以上の帯域は、残響の長さが HighDecayScale 倍(1以下)になる。
	// 実際の会場は、空気や壁・客席の吸収で、高域ほど早く減衰する。
	HighDecayScale float64 `json:"highDecayScale"`
	HighDecayHz    float64 `json:"highDecayHz"`
	// 残響の立ち上がり(ms)。プリディレイの後、残響がこの時間をかけて0から積み上がる
	// (実際の会場は、まばらな初期反射から密な残響へ育つ)。BuildUpMs は中高域、LowBuildUpMs は低域
	// (LowCrossoverHz 以下)。立ち上がりの後の残響(尾)のレベルは変わらない。
	BuildUpMs    float64 `json:"buildUpMs"`
	LowBuildUpMs float64 `json:"lowBuildUpMs"`
	// Phase 1: 鏡像音源法による方向別初期反射と部屋音響(天井高・材質・観客密度)。
	EarlyMix        float64 `json:"earlyMix"`
	EarlyOrder      int     `json:"earlyOrder"`
	CeilingHeightM  float64 `json:"ceilingHeightM"`
	WallMaterial    string  `json:"wallMaterial"`
	AudienceDensity float64 `json:"audienceDensity"`
	// メインPAの指向性・補助スピーカーが放射するエネルギーを、後期残響の量に反映する割合(0で反映しない、1で計算値どおり)。
	PaCoupling   float64 `json:"paCoupling"`
	FillCoupling float64 `json:"fillCoupling"`
	// サブの配置・極性・遅延で変わる放射エネルギーを、低域の後期残響の量に反映する割合(0で反映しない、1で計算値どおり)。
	SubCoupling float64 `json:"subCoupling"`
}

type Output struct {
	SampleRate  int     `json:"sampleRate"`
	BitDepth    int     `json:"bitDepth"`
	TargetLufs  float64 `json:"targetLufs"`
	CeilingDbTp float64 `json:"ceilingDbTp"`
}

type Project struct {
	Version  int      `json:"version"`
	Sources  []Source `json:"sources"`
	Venue    Venue    `json:"venue"`
	Listener Listener `json:"listener"`
	PA       PA       `json:"pa"`
	Sub      Sub      `json:"sub"`
	Spatial  Spatial  `json:"spatial"`
	Reverb   Reverb   `json:"reverb"`
	Output   Output   `json:"output"`
}

// DefaultVenue は既定の会場(アリーナ)の設定。venueパッケージのアリーナプリセットと一致させる(テストで確認)。
// サブウーファーはステージ前端の左右に、カーディオイドの組で置く。
func DefaultVenue() Venue {
	return Venue{
		Preset: "arena",
		Speakers: []Speaker{
			{ID: "L", X: -12, Y: 0, Z: 8, AimYawDeg: -5, AimTiltDeg: -27},
			{ID: "R", X: 12, Y: 0, Z: 8, AimYawDeg: 5, AimTiltDeg: -27},
		},
		Subs: CardioidSubs(10, 2.89),
	}
}

// New は全パラメーターが既定値のプロジェクトを返す。
func New() Project {
	p := Project{
		Version:  Version,
		Sources:  []Source{},
		Venue:    DefaultVenue(),
		Listener: Listener{X: 0, Y: 19, Z: 1.2},
	}
	if err := params.SetDefaults(&p); err != nil {
		panic(err) // 表とProjectの不一致はテストで検出される
	}
	p.Normalize()
	return p
}

// Normalize は全パラメーターを範囲に丸め、出力形式を固定値にそろえる。
func (p *Project) Normalize() {
	// 不正な値は、新しい既定(各台の遅延を使う manual)ではなく、どの配置でも時間が合う組に丸める。
	if p.Sub.Model != SubModelClassic && p.Sub.Model != SubModelPhysical {
		p.Sub.Model = SubModelClassic
	}
	if p.Sub.Alignment != SubAlignFOH && p.Sub.Alignment != SubAlignManual {
		p.Sub.Alignment = SubAlignFOH
	}
	_ = params.Clamp(p)
	normalizeSubSpeakers(p.Venue.Subs)
	normalizeSubSpeakers(p.Venue.Speakers)
	normalizeFills(p.Venue.Fills)
	switch p.Venue.Solo {
	case SoloNone, SoloMain, SoloSub, SoloFill, SoloSide, SoloDelay:
	default:
		p.Venue.Solo = SoloNone
	}
	p.Output.SampleRate = OutputSampleRate
	p.Output.BitDepth = OutputBitDepth
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func clampFinite(v, lo, hi, def float64) float64 {
	if !isFinite(v) {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFiniteDefaultZero(v, lo, hi, def float64) float64 {
	if !isFinite(v) || v == 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// FillsOfKind は指定した種類の補助スピーカーだけを、元の順序で新しいスライスに入れて返す。
func FillsOfKind(fills []Fill, kind string) []Fill {
	var out []Fill
	for _, f := range fills {
		if f.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

func normalizeFills(fills []Fill) {
	seen := make(map[string]bool, len(fills))
	for i := range fills {
		f := &fills[i]
		base := strings.TrimSpace(f.ID)
		if base == "" {
			base = fmt.Sprintf("F%d", i+1)
		}
		id := base
		for n := 2; seen[id]; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		seen[id] = true
		f.ID = id

		if f.Kind != FillKindSide && f.Kind != FillKindDelay {
			f.Kind = FillKindFront
		}
		if !isFinite(f.X) {
			f.X = 0
		}
		if !isFinite(f.Y) {
			f.Y = 0
		}
		if !isFinite(f.Z) {
			f.Z = 0
		}
		if !isFinite(f.AimYawDeg) {
			f.AimYawDeg = 0
		}
		if !isFinite(f.AimTiltDeg) {
			f.AimTiltDeg = 0
		}
		switch f.Input {
		case FillInputMono, FillInputLeft, FillInputRight:
		default:
			f.Input = FillInputMono
		}
		f.GainDb = clampFinite(f.GainDb, FillGainMinDb, FillGainMaxDb, 0)
		f.DelayMs = clampFinite(f.DelayMs, FillDelayMinMs, FillDelayMaxMs, 0)
		f.LowCutHz = clampFiniteDefaultZero(f.LowCutHz, FillLowCutMinHz, FillLowCutMaxHz, FillDefaultLowCut)
		f.HorizDeg = clampFiniteDefaultZero(f.HorizDeg, FillHorizMinDeg, FillHorizMaxDeg, FillDefaultHoriz)
		f.VertDeg = clampFiniteDefaultZero(f.VertDeg, FillVertMinDeg, FillVertMaxDeg, FillDefaultVert)
	}
}

func normalizeSubSpeakers(list []Speaker) {
	for i := range list {
		s := &list[i]
		if s.SubDelayMs != s.SubDelayMs || s.SubDelayMs < SubDelayMinMs {
			s.SubDelayMs = SubDelayMinMs
		} else if s.SubDelayMs > SubDelayMaxMs {
			s.SubDelayMs = SubDelayMaxMs
		}
		if s.SubGainDb != s.SubGainDb {
			s.SubGainDb = 0
		} else if s.SubGainDb < SubGainMinDb {
			s.SubGainDb = SubGainMinDb
		} else if s.SubGainDb > SubGainMaxDb {
			s.SubGainDb = SubGainMaxDb
		}
		switch s.SubPolarity {
		case "", SubPolarityNormal, SubPolarityInverted:
		default:
			s.SubPolarity = SubPolarityNormal
		}
	}
}

// Clone はスライスも含めて複製する。
func (p Project) Clone() Project {
	p.Sources = append([]Source{}, p.Sources...)
	p.Venue.Speakers = append([]Speaker{}, p.Venue.Speakers...)
	p.Venue.Subs = append([]Speaker{}, p.Venue.Subs...)
	if p.Venue.Fills != nil {
		p.Venue.Fills = append([]Fill(nil), p.Venue.Fills...)
	}
	return p
}

// rawPhase12 は旧JSON(Phase 1/2 の新規項目を持たないJSON)を判定するための読み込み用構造体。
type rawPhase12 struct {
	PA    *struct{} `json:"pa"`
	Venue *struct {
		Speakers json.RawMessage `json:"speakers"`
		Subs     json.RawMessage `json:"subs"`
	} `json:"venue"`
	Sub     *struct{} `json:"sub"`
	Spatial *struct {
		PaDirectivity json.RawMessage `json:"paDirectivity"`
		PaHorizDeg    json.RawMessage `json:"paHorizDeg"`
		PaVertDeg     json.RawMessage `json:"paVertDeg"`
		ArrayElements json.RawMessage `json:"arrayElements"`
		ArrayLengthM  json.RawMessage `json:"arrayLengthM"`
		ArraySplayDeg json.RawMessage `json:"arraySplayDeg"`
	} `json:"spatial"`
	Reverb *struct {
		EarlyMix        json.RawMessage `json:"earlyMix"`
		EarlyOrder      json.RawMessage `json:"earlyOrder"`
		CeilingHeightM  json.RawMessage `json:"ceilingHeightM"`
		WallMaterial    json.RawMessage `json:"wallMaterial"`
		AudienceDensity json.RawMessage `json:"audienceDensity"`
		PaCoupling      json.RawMessage `json:"paCoupling"`
		SubCoupling     json.RawMessage `json:"subCoupling"`
	} `json:"reverb"`
}

// isAbsent は項目が無いか null か(null は既定値を上書きしないので、無いのと同じに扱う)。
func isAbsent(v json.RawMessage) bool { return len(v) == 0 || string(v) == "null" }

// hasContent は、会場か音作りの項目を持つJSONか(空なら新規の既定値をそのまま使う)。
func (r rawPhase12) hasContent() bool {
	return r.PA != nil || r.Venue != nil || r.Sub != nil || r.Spatial != nil || r.Reverb != nil
}

// isWithoutPaCoupling は、PAの放射を残響に反映する前に保存したJSONか。今までの音を保つため、反映0で読む。
func (r rawPhase12) isWithoutPaCoupling() bool {
	return (r.Spatial != nil || r.Reverb != nil) && (r.Reverb == nil || isAbsent(r.Reverb.PaCoupling))
}

// isWithoutSubCoupling は、サブの放射を残響に反映する前に保存したJSONか。今までの音を保つため、反映0で読む。
func (r rawPhase12) isWithoutSubCoupling() bool {
	return r.hasContent() && (r.Reverb == nil || isAbsent(r.Reverb.SubCoupling))
}

func (r rawPhase12) isLegacyWithoutPhase12() bool {
	if r.Spatial == nil && r.Reverb == nil {
		return false
	}
	hasPhase12 := (r.Spatial != nil && (len(r.Spatial.PaDirectivity) > 0 ||
		len(r.Spatial.PaHorizDeg) > 0 ||
		len(r.Spatial.PaVertDeg) > 0 ||
		len(r.Spatial.ArrayElements) > 0 ||
		len(r.Spatial.ArrayLengthM) > 0 ||
		len(r.Spatial.ArraySplayDeg) > 0)) ||
		(r.Reverb != nil && (len(r.Reverb.EarlyMix) > 0 ||
			len(r.Reverb.EarlyOrder) > 0 ||
			len(r.Reverb.CeilingHeightM) > 0 ||
			len(r.Reverb.WallMaterial) > 0 ||
			len(r.Reverb.AudienceDensity) > 0))
	return !hasPhase12
}

// Parse はJSONを読む。欠けた項目は既定値のままにし、範囲に丸める。
// spatial または reverb があり、Phase 1/2 の新規項目が一切ない旧プロジェクトJSONでは、
// 初期反射・観客吸音・天井高による容積変更・PA指向性を無効にして旧音響を維持する。
func Parse(data []byte) (Project, error) {
	p := New()
	var raw rawPhase12
	if err := json.Unmarshal(data, &raw); err != nil {
		return Project{}, fmt.Errorf("project: %w", err)
	}
	if raw.Venue != nil && len(raw.Venue.Speakers) > 0 {
		// DefaultVenue のスピーカー(新規 aim 値を含む)が json.Unmarshal のスライス再利用で残らないようにする。
		p.Venue.Speakers = nil
	}
	if raw.Venue != nil && len(raw.Venue.Subs) > 0 {
		p.Venue.Subs = nil
	} else if raw.hasContent() {
		p.Venue.Subs = legacyDefaultSubs()
	}
	if raw.hasContent() {
		// 既定のサブをカーディオイドに変える前に保存したデータで、欠けた項目に新しい既定値が入らないようにする。
		p.Sub.SetSubSetup(ClassicSubSetup())
	}
	if raw.isLegacyWithoutPhase12() {
		p.Spatial.PaDirectivity = "omni"
		p.Reverb.EarlyMix = 0
		p.Reverb.CeilingHeightM = 0
		p.Reverb.AudienceDensity = 0
	}
	if raw.Venue != nil || raw.Spatial != nil || raw.Reverb != nil {
		// 既定のPAをラインアレイに変える前に保存したデータで、欠けた項目に新しい既定値が入らないようにする。
		p.Spatial.SetPASetup(OmniPASetup())
	}
	if raw.isWithoutPaCoupling() {
		p.Reverb.PaCoupling = 0
	}
	if raw.isWithoutSubCoupling() {
		p.Reverb.SubCoupling = 0
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return Project{}, fmt.Errorf("project: %w", err)
	}
	if p.Version > Version {
		return Project{}, fmt.Errorf("project: version %d is newer than supported (%d)", p.Version, Version)
	}
	p.Version = Version
	p.Normalize()
	return p, nil
}

func Load(path string) (Project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Project{}, err
	}
	return Parse(data)
}

func Save(path string, p Project) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
