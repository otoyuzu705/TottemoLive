package dsp

import (
	"context"
	"math"
	"math/rand"
	"runtime"
	"testing"
)

// withProcs は GOMAXPROCS を n にして f を呼び、戻す。
func withProcs(t *testing.T, n int, f func()) {
	t.Helper()
	old := runtime.GOMAXPROCS(n)
	defer runtime.GOMAXPROCS(old)
	f()
}

var parallelProcs = []int{1, 2, 3, 16}

// distinctChunks は sizes から、長さ n の入力の分け方が同じになる重複を除く。
// n 以上の大きさはどれも「全体で1つ」で同じ計算になるので、最初の1つだけ残す。
func distinctChunks(n int, sizes []int) []int {
	var out []int
	whole := false
	for _, size := range sizes {
		if size < 1 || (size >= n && whole) {
			continue
		}
		whole = whole || size >= n
		out = append(out, size)
	}
	return out
}

func TestParallelForCoversRange(t *testing.T) {
	for _, procs := range parallelProcs {
		withProcs(t, procs, func() {
			for _, n := range []int{0, 1, 7, 1023, 1024, 2047, 2048, 2049, 5000, 65536} {
				hit := make([]int, n)
				parallelFor(n, 1024, func(lo, hi int) {
					for i := lo; i < hi; i++ {
						hit[i]++
					}
				})
				for i, h := range hit {
					if h != 1 {
						t.Fatalf("procs=%d n=%d: index %d visited %d times", procs, n, i, h)
					}
				}
			}
		})
	}
}

// コンプは、並列度・チャンク分け・しきい値をまたぐ長さに依らず、参照実装(元の1重ループ)とビット単位で一致する。
func TestCompressorParallelMatchesRef(t *testing.T) {
	rng := rand.New(rand.NewSource(41))
	p := CompParams{ThresholdDb: -24, Ratio: 4, AttackMs: 5, ReleaseMs: 80}
	for _, n := range []int{1, 1023, 2047, 2048, 2049, 4097, compBlock - 1, compBlock, compBlock + 1, 2*compBlock + 123} {
		buf := [][]float32{randSignal(rng, n), randSignal(rng, n)}
		for i := range buf[0] {
			buf[0][i] *= 1.3
			if (i/5000)%3 == 0 {
				buf[1][i] *= 0.02 // 静かな区間(リリースが効く)
			}
		}
		want := copyBuf(buf)
		refCompress(want, 48000, p)
		for _, procs := range parallelProcs {
			withProcs(t, procs, func() {
				for _, size := range []int{0, 1999, 2048, 4097, compBlock, 100000} {
					got := copyBuf(buf)
					c := NewCompressor(48000, p)
					for _, r := range chunkRanges(n, size) {
						c.Process([][]float32{got[0][r[0]:r[1]], got[1][r[0]:r[1]]})
					}
					for ch := range want {
						if i, ok := equalF32(got[ch], want[ch]); !ok {
							t.Fatalf("n=%d procs=%d chunk=%d ch%d: differs at %d", n, procs, size, ch, i)
						}
					}
				}
			})
		}
	}
}

func refSaturate(buf [][]float32, drive float64) {
	if drive <= 0 {
		return
	}
	k := 1 + drive*(driveMaxK-1)
	for _, ch := range buf {
		for i, v := range ch {
			ch[i] = float32(math.Tanh(k*float64(v)) / k)
		}
	}
}

func TestSaturateParallelMatchesRef(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	for _, n := range []int{0, 1, 4095, 2 * satMinPer, 2*satMinPer + 1, 100003} {
		buf := [][]float32{randSignal(rng, n), randSignal(rng, n)}
		want := copyBuf(buf)
		refSaturate(want, 0.6)
		for _, procs := range parallelProcs {
			withProcs(t, procs, func() {
				got := copyBuf(buf)
				Saturate(got, 0.6)
				for ch := range want {
					if i, ok := equalF32(got[ch], want[ch]); !ok {
						t.Fatalf("n=%d procs=%d ch%d: differs at %d", n, procs, ch, i)
					}
				}
			})
		}
	}
	Saturate(nil, 0.5)
}

// 長いIR(FDLを共有・ブロック並列)は、並列度・チャンク分け・入力の長さ・IRの組み合わせに依らず、
// 参照実装(元の逐次処理)とビット単位で一致する。
func TestStreamConvolverLongParallelMatchesRef(t *testing.T) {
	rng := rand.New(rand.NewSource(61))
	ctx := context.Background()
	cases := [][]int{
		{5000},                   // 1本
		{100000},                 // 会場IR相当 1本
		{100000, 100000},         // 左右(FDL共有)
		{100000, 90000},          // 分割数が違う(分割サイズは同じ、FDL共有)
		{513, 5000},              // 分割サイズが同じ最小
		{5000, 100000},           // 分割サイズが違う(別々)
		{200, 100000},            // 短いIRと長いIRの混在(別々)
		{130000, 130000, 120000}, // 3本
	}
	for _, lens := range cases {
		irs := make([][]float32, len(lens))
		for i, l := range lens {
			irs[i] = randSignal(rng, l)
		}
		B := partitionSize(lens[0])
		ns := []int{0, 1, B - 1, B, 2*B + 1, 100001, 400000}
		procsList, sizes := parallelProcs, []int{1000, B - 1, B, B + 1, 65536, 200000}
		if testing.Short() { // -race のCIなど。ブロック境界・並列度の代表だけに絞る
			ns, procsList, sizes = []int{0, 1, B - 1, B, 2*B + 1, 100001}, []int{1, 3}, []int{B - 1, 65536}
		}
		for _, n := range ns {
			procsList, sizes := procsList, sizes
			if n > 150000 { // 長い入力は、1回の Process に多数のブロックが入る大きいチャンクだけ。細かいチャンクは短い入力で確かめる
				procsList, sizes = []int{1, 16}, []int{65536, 200000}
			}
			x := randSignal(rng, n)
			want := make([][]float32, len(irs))
			for i, ir := range irs {
				w, err := refConvolve(ctx, x, ir)
				if err != nil {
					t.Fatal(err)
				}
				want[i] = w
			}
			for _, procs := range procsList {
				withProcs(t, procs, func() {
					for _, size := range distinctChunks(n, sizes) {
						outs := streamAll(NewStreamConvolver(irs...), x, size, len(irs))
						for i := range irs {
							if j, ok := equalF32(outs[i], want[i]); !ok {
								t.Fatalf("lens=%v n=%d procs=%d chunk=%d ir%d: differs at %d (len %d vs %d)", lens, n, procs, size, i, j, len(outs[i]), len(want[i]))
							}
						}
					}
				})
			}
		}
	}
}

// ConvolvePair の長いIR(FDL共有)の経路が、IRごとに別々に畳み込んだ結果と一致する。
func TestConvolvePairLongMatchesRef(t *testing.T) {
	rng := rand.New(rand.NewSource(62))
	ctx := context.Background()
	for _, c := range [][2]int{{100000, 100000}, {100000, 90000}, {5000, 100000}, {200, 100000}} {
		a, b := randSignal(rng, c[0]), randSignal(rng, c[1])
		for _, n := range []int{1, 70000, 250000} {
			x := randSignal(rng, n)
			wa, wb, err := refConvolvePair(ctx, x, a, b)
			if err != nil {
				t.Fatal(err)
			}
			ga, gb, err := ConvolvePair(ctx, x, a, b)
			if err != nil {
				t.Fatal(err)
			}
			if i, ok := equalF32(ga, wa); !ok {
				t.Fatalf("%v n=%d A differs at %d", c, n, i)
			}
			if i, ok := equalF32(gb, wb); !ok {
				t.Fatalf("%v n=%d B differs at %d", c, n, i)
			}
		}
	}
}

// 短いIR(HRIR。ブロック並列)は、並列度・チャンク分け・入力の長さ・IRの組み合わせに依らず、
// 参照実装とビット単位で一致する(1回の Process に入るブロック数が 0・1・多数 のどれでも)。
func TestStreamConvolverShortParallelMatchesRef(t *testing.T) {
	rng := rand.New(rand.NewSource(63))
	ctx := context.Background()
	for _, lens := range [][]int{{1}, {192}, {400}, {512}, {192, 192}, {400, 512}, {1, 512}} {
		irs := make([][]float32, len(lens))
		L := 0
		for i, l := range lens {
			irs[i] = randSignal(rng, l)
			L = max(L, l)
		}
		B := shortFFTSize - L + 1
		for _, n := range []int{0, 1, B - 1, B, B + 1, 3*B + 7, 65536, 200003} {
			x := randSignal(rng, n)
			want := make([][]float32, len(irs))
			for i, ir := range irs {
				w, err := refConvolve(ctx, x, ir)
				if err != nil {
					t.Fatal(err)
				}
				want[i] = w
			}
			if n == 0 {
				want = make([][]float32, len(irs))
				for i := range want {
					want[i] = []float32{}
				}
			}
			// 組(2本)の参照は、共有FFTの短IR用(refConvolveShort)と一致するはず
			if len(irs) > 1 && n > 0 { // 入力が0なら出力は空
				ws, err := refConvolveShort(ctx, x, irs...)
				if err != nil {
					t.Fatal(err)
				}
				want = ws
			}
			for _, procs := range parallelProcs {
				withProcs(t, procs, func() {
					for _, size := range distinctChunks(n, []int{1000, B - 1, B, B + 1, 65536, 200000}) {
						if size == 1000 && n > 70000 {
							continue
						}
						outs := streamAll(NewStreamConvolver(irs...), x, size, len(irs))
						for i := range irs {
							if j, ok := equalF32(outs[i], want[i]); !ok {
								t.Fatalf("lens=%v n=%d procs=%d chunk=%d ir%d: differs at %d (len %d vs %d)", lens, n, procs, size, i, j, len(outs[i]), len(want[i]))
							}
						}
					}
				})
			}
		}
	}
}
