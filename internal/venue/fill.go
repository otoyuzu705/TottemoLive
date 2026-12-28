package venue

import (
	"fmt"
	"math"

	"tottemolive/internal/project"
	"tottemolive/internal/spatial"
)

const (
	// DefaultFrontFillOffsetMs はフロントフィル初期配置・遅延提案で使う既定の時間差(メインより遅らせる ms)。
	DefaultFrontFillOffsetMs = 5.0
	// defaultFrontFillHeightM はフロントフィル初期配置の高さ(耳の高さ 1.2 m より少し上)。
	defaultFrontFillHeightM = 1.4
	// defaultFrontFillTiltDeg はフロントフィル初期配置の上下傾き(客席前方へわずかに下向き)。
	defaultFrontFillTiltDeg = -2.0
	// defaultFrontFillRefDepthFrac はフロントフィル代表席の奥行き割合(客席の前方 15%)。
	defaultFrontFillRefDepthFrac = 0.15
	// defaultFrontFillRefMaxDepthM はフロントフィル代表席の奥行き上限(m)。
	defaultFrontFillRefMaxDepthM = 5.0
	// defaultFrontFillRefHeightM はフロントフィル代表席の耳の高さ(m)。
	defaultFrontFillRefHeightM = 1.2
)

// FillDelaySuggestion はフィルの遅延提案の結果。
type FillDelaySuggestion struct {
	DelayMs     float64    `json:"delayMs"`     // 提案する delayMs (0..200)
	RawDelayMs  float64    `json:"rawDelayMs"`  // クランプ前の必要遅延(ms)
	ShortfallMs float64    `json:"shortfallMs"` // 必要な遅延が負のときの不足量(ms、>= 0)
	Negative    bool       `json:"negative"`    // 必要な遅延が負だった(フィルが既にメインより遅い)
	Capped      bool       `json:"capped"`      // 上限(200 ms)を超えた
	Point       [3]float64 `json:"point"`       // 計算に使った代表席
	OffsetMs    float64    `json:"offsetMs"`    // 指定されたオフセット(ms)
}

// DefaultFrontFillRefPoint はフロントフィルの遅延提案に使う既定の代表席を返す
// (そのフィルの x、奥行きは 5 m と客席奥行きの 15% の小さいほう、耳の高さ 1.2 m)。
func DefaultFrontFillRefPoint(pr Preset, f project.Fill) [3]float64 {
	y := math.Min(defaultFrontFillRefMaxDepthM, pr.DepthM*defaultFrontFillRefDepthFrac)
	return [3]float64{f.X, y, defaultFrontFillRefHeightM}
}

// SuggestFillDelay は代表席 point(メインとフィルが重なる位置)において、
// フィル(fillIndex)の直接音が最も早いメインの直接音より offsetMs だけ遅れて届く delayMs を返す。
// 結果はリスナー位置(p.Listener)に依らない。
// 必要な遅延が負なら DelayMs=0、Negative=true、ShortfallMs に不足量を返す。
// 必要な遅延が上限(project.FillDelayMaxMs)を超えるなら DelayMs=上限、Capped=true を返す。
func SuggestFillDelay(p project.Project, pr Preset, fillIndex int, point [3]float64, offsetMs float64) (FillDelaySuggestion, error) {
	if fillIndex < 0 || fillIndex >= len(p.Venue.Fills) {
		return FillDelaySuggestion{}, fmt.Errorf("venue: fill index %d out of range (%d)", fillIndex, len(p.Venue.Fills))
	}
	if len(p.Venue.Speakers) == 0 {
		return FillDelaySuggestion{}, fmt.Errorf("venue: no main speakers for fill delay suggestion")
	}
	if !isFiniteFloat(offsetMs) {
		return FillDelaySuggestion{}, fmt.Errorf("venue: invalid offsetMs %v", offsetMs)
	}
	_ = pr

	minMainDist := math.Inf(1)
	for _, s := range p.Venue.Speakers {
		d := subDist3([3]float64{s.X, s.Y, s.Z}, point)
		if d < minMainDist {
			minMainDist = d
		}
	}
	f := p.Venue.Fills[fillIndex]
	fillDist := subDist3([3]float64{f.X, f.Y, f.Z}, point)
	rawMs := (minMainDist-fillDist)/spatial.SpeedOfSound*1000.0 + offsetMs

	out := FillDelaySuggestion{
		RawDelayMs: rawMs,
		Point:      point,
		OffsetMs:   offsetMs,
	}
	switch {
	case rawMs < project.FillDelayMinMs:
		out.DelayMs = project.FillDelayMinMs
		out.Negative = true
		out.ShortfallMs = -rawMs
	case rawMs > project.FillDelayMaxMs:
		out.DelayMs = project.FillDelayMaxMs
		out.Capped = true
	default:
		out.DelayMs = rawMs
	}
	return out, nil
}

// defaultFrontFillCount は会場の幅からフロントフィルの台数(2〜6)を決める。
func defaultFrontFillCount(widthM float64) int {
	switch {
	case widthM <= 12:
		return 2
	case widthM <= 25:
		return 3
	case widthM <= 40:
		return 4
	case widthM <= 70:
		return 5
	default:
		return 6
	}
}

// DefaultFrontFillLayout は会場プリセット pr とメインスピーカー位置 mains に対する
// フロントフィルの初期配置と遅延を返す(音量は未設定の 0 dB。音量の提案込みの初期配置は
// render.DefaultFrontFills を使う)。
// ステージ前端(y=0)に左右対称・等間隔で並べ、耳の高さより少し上で客席前方(+y)を向ける。
// 会場の幅から台数を 2〜6 で決め、遅延は SuggestFillDelay(offsetMs=5) の提案値を入れる。
// mains が空なら pr.Speakers を使う。標準の会場プリセットには加えない。
func DefaultFrontFillLayout(pr Preset, mains []project.Speaker) []project.Fill {
	if len(mains) == 0 {
		mains = pr.Speakers
	}
	count := defaultFrontFillCount(pr.WidthM)
	mainHalfSpan := 0.0
	for _, s := range mains {
		if ax := math.Abs(s.X); ax > mainHalfSpan {
			mainHalfSpan = ax
		}
	}
	halfSpan := mainHalfSpan * 0.75
	if halfSpan <= 0 {
		halfSpan = pr.WidthM * 0.25
	}
	if maxSpan := pr.WidthM * 0.4; maxSpan > 0 && halfSpan > maxSpan {
		halfSpan = maxSpan
	}

	fills := make([]project.Fill, count)
	for i := range count {
		t := float64(i)/float64(count-1)*2 - 1
		fills[i] = project.Fill{
			ID:         fmt.Sprintf("FF%d", i+1),
			Kind:       project.FillKindFront,
			X:          halfSpan * t,
			Y:          0,
			Z:          defaultFrontFillHeightM,
			AimYawDeg:  0,
			AimTiltDeg: defaultFrontFillTiltDeg,
			Input:      project.FillInputMono,
			GainDb:     0,
			LowCutHz:   project.FillDefaultLowCut,
			HorizDeg:   project.FillDefaultHoriz,
			VertDeg:    project.FillDefaultVert,
		}
	}
	tmp := project.Project{
		Venue: project.Venue{
			Preset:   pr.ID,
			Speakers: mains,
			Fills:    fills,
		},
	}
	for i := range fills {
		pt := DefaultFrontFillRefPoint(pr, fills[i])
		if sug, err := SuggestFillDelay(tmp, pr, i, pt, DefaultFrontFillOffsetMs); err == nil {
			fills[i].DelayMs = sug.DelayMs
		}
	}
	return fills
}
