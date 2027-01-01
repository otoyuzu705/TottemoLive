package project

import "testing"

// 反映の項目が無い保存済みJSONは、今までの残響のまま(0)で読む。
func TestPaCouplingLegacyDefault(t *testing.T) {
	for src, want := range map[string]float64{
		`{}`:                             1,
		`{"reverb":{"mix":0.2}}`:         0,
		`{"spatial":{"paHorizDeg":90}}`:  0,
		`{"reverb":{"paCoupling":0.4}}`:  0.4,
		`{"reverb":{"paCoupling":7}}`:    1,
		`{"reverb":{"paCoupling":null}}`: 0,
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

// 既定のPAをラインアレイに変える前のデータは、欠けた項目を無指向の頃の値で補う。
func TestLegacyPASetup(t *testing.T) {
	for _, src := range []string{
		`{"venue":{"preset":"arena"}}`,
		`{"reverb":{"earlyMix":0.5}}`,
		`{"spatial":{"airAbsorption":1}}`,
	} {
		p, err := Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Spatial.PASetup(); got != OmniPASetup() {
			t.Errorf("%s: %+v", src, got)
		}
	}
	p, err := Parse([]byte(`{"spatial":{"paDirectivity":"line-array-detailed"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Spatial.ArraySplayDeg != 4 || p.Spatial.ArrayCurve != 1 {
		t.Errorf("missing array angles should keep the old defaults: %+v", p.Spatial)
	}
}

// サブの反映も、項目の無い保存済みJSONは今までの残響のまま(0)で読む。
func TestSubCouplingLegacyDefault(t *testing.T) {
	for src, want := range map[string]float64{
		`{}`:                              1,
		`{"venue":{"preset":"arena"}}`:    0,
		`{"reverb":{"paCoupling":1}}`:     0,
		`{"reverb":{"subCoupling":0.4}}`:  0.4,
		`{"reverb":{"subCoupling":null}}`: 0,
		`{"sub":{"levelDb":3}}`:           0,
		`{"pa":{"drive":0.1}}`:            0,
		`{"reverb":{"subCoupling":7}}`:    1,
	} {
		p, err := Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if p.Reverb.SubCoupling != want {
			t.Errorf("%s: %v, want %v", src, p.Reverb.SubCoupling, want)
		}
	}
}

// 既定のサブをカーディオイドに変える前のデータは、欠けた項目を左右1台ずつの頃の値で補う。
func TestLegacySubSetup(t *testing.T) {
	for src, subs := range map[string]int{
		`{"venue":{"preset":"arena"}}`:                                      2,
		`{"reverb":{"earlyMix":0.5}}`:                                       2,
		`{"pa":{"drive":0.1}}`:                                              2,
		`{"venue":{"preset":"arena","subs":null}}`:                          0, // 全部消した状態
		`{"sub":{"model":"foo","alignment":""},"venue":{"preset":"arena"}}`: 2,
		`{"sub":{"levelDb":3}}`:                                             2,
		`{"venue":{"preset":"arena","subs":[{"id":"S","y":1}]}}`:            1,
	} {
		p, err := Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if p.Sub.Model != SubModelClassic || p.Sub.Alignment != SubAlignFOH || len(p.Venue.Subs) != subs {
			t.Errorf("%s: %+v, %d subs", src, p.Sub, len(p.Venue.Subs))
		}
	}
	p, err := Parse([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.Sub.Model != SubModelPhysical || p.Sub.Alignment != SubAlignManual || len(p.Venue.Subs) != 4 {
		t.Errorf("empty JSON should use the new default: %+v, %d subs", p.Sub, len(p.Venue.Subs))
	}
}
