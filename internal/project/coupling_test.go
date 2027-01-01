package project

import "testing"

// 反映の項目が無い保存済みJSONは、今までの残響のまま(0)で読む。
func TestPaCouplingLegacyDefault(t *testing.T) {
	for src, want := range map[string]float64{
		`{}`:                            1,
		`{"reverb":{"mix":0.2}}`:        0,
		`{"spatial":{"paHorizDeg":90}}`: 0,
		`{"reverb":{"paCoupling":0.4}}`: 0.4,
		`{"reverb":{"paCoupling":7}}`:   1,
	} {
		p, err := Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if p.Reverb.PaCoupling != want {
			t.Errorf("%s: %v, want %v", src, p.Reverb.PaCoupling, want)
		}
	}
}
