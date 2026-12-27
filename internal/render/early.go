package render

import (
	"context"
	"math"
	"sync"

	"tottemolive/internal/dsp"
	"tottemolive/internal/project"
	"tottemolive/internal/venue"
)

// earlyActive は初期反射が有効か(reverb.earlyMix > 0)。
func earlyActive(p project.Project) bool {
	return p.Reverb.EarlyMix > 0
}

// earlyOptsFor はスピーカー s の初期反射計算オプションを組み立てる。
func earlyOptsFor(pp *prepared, s project.Speaker) venue.EarlyOptions {
	p := pp.p
	return venue.EarlyOptions{
		Rolloff:       p.Spatial.DistanceRolloff,
		AirAbsorption: p.Spatial.AirAbsorption,
		AirComp:       airCompFor(p, pp.pr, s),
		Directivity:   paDirectivityFor(p.Spatial),
	}
}

// earlyMaxTail は、このプロジェクトの初期反射IRが持ちうる最大長(サンプル数)。無効なら 0。
func earlyMaxTail(pp *prepared) int {
	if !earlyActive(pp.p) {
		return 0
	}
	maxLen := 0
	for _, s := range pp.p.Venue.Speakers {
		n := venue.EarlyIRTailSamples(pp.pr, pp.p.Reverb, pp.p.Listener, []project.Speaker{s}, sampleRate, earlyOptsFor(pp, s))
		if n > maxLen {
			maxLen = n
		}
	}
	return maxLen
}

// earlyProc は鏡像音源法(ISM)による方向別初期反射を、バスから流し処理で作る処理器。
// スピーカーごとに初期反射のステレオIRを並列に畳み込み、スピーカーの順に合算する(順序固定)。
type earlyProc struct {
	pp     *prepared
	subOn  bool
	spk    []*dsp.StreamConvolver
	hp     []*dsp.LR4
	q      []*frameQueue
	out    *frameQueue
	feeds  [][]float32
	flushd bool
}

func newEarlyProc(pp *prepared) *earlyProc {
	p := pp.p
	ep := &earlyProc{
		pp:    pp,
		subOn: subsActive(p),
		out:   newFrameQueue(2),
	}
	for _, s := range p.Venue.Speakers {
		ir := venue.BuildSpeakerEarlyIR(pp.pr, p.Reverb, p.Listener, s, pp.set, sampleRate, earlyOptsFor(pp, s))
		ep.spk = append(ep.spk, dsp.NewStreamConvolver(ir[0], ir[1]))
		ep.q = append(ep.q, newFrameQueue(2))
		if ep.subOn {
			ep.hp = append(ep.hp, dsp.NewLR4HighPass(sampleRate, p.Sub.CrossoverHz))
		}
	}
	ep.feeds = make([][]float32, len(ep.spk))
	return ep
}

// Push はバスの続き(ステレオ)を与える。バスは Push の間だけ読む。
func (e *earlyProc) Push(bus [][]float32) {
	var wg sync.WaitGroup
	for i := range e.spk {
		wg.Add(1)
		go func() {
			defer wg.Done()
			feed := speakerFeed(bus, i, len(e.spk))
			if e.subOn {
				feed = append(e.feeds[i][:0], feed...)
				e.feeds[i] = feed
				e.hp[i].Process(feed)
			}
			out := e.spk[i].Process(feed)
			e.q[i].push(out)
		}()
	}
	wg.Wait()
	e.drain()
}

// Flush は入力の終わりを知らせ、残りの尾を出力する。
func (e *earlyProc) Flush() {
	if e.flushd {
		return
	}
	e.flushd = true
	for i, c := range e.spk {
		e.q[i].push(c.Flush())
		e.q[i].end()
	}
	e.drain()
}

func (e *earlyProc) drain() {
	limit, anyOpen, maxEnd := math.MaxInt, false, 0
	for _, q := range e.q {
		if !q.ended {
			anyOpen = true
			limit = min(limit, q.produced)
		}
		maxEnd = max(maxEnd, q.produced)
	}
	if !anyOpen {
		limit = maxEnd
	}
	from := e.out.produced
	if n := limit - from; n > 0 {
		sum := [][]float32{make([]float32, n), make([]float32, n)}
		for _, q := range e.q {
			for c := range sum {
				for i := 0; i < n; i++ {
					if j := from + i; j >= q.start && j < q.produced {
						sum[c][i] += q.ch[c][j-q.start]
					}
				}
			}
		}
		e.out.push(sum)
		for _, q := range e.q {
			q.discardBefore(limit)
		}
	}
	if !anyOpen {
		e.out.end()
	}
}

// earlyCompute は、バス in から初期反射を計算する。長さは total。
// 先行プレビューは曲の一部を切り出したバスに対して同じ計算を呼ぶ。
func earlyCompute(ctx context.Context, pp *prepared, in [][]float32, total int) ([][]float32, error) {
	ep := newEarlyProc(pp)
	for from := 0; from < len(in[0]); from += streamBlock {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(from+streamBlock, len(in[0]))
		ep.Push([][]float32{in[0][from:end], in[1][from:end]})
	}
	ep.Flush()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ep.out.collect(total), nil
}
