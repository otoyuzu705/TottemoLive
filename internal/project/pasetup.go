package project

// PASetup はメインPAの種類と開き方(spatial.pa* / array*)。スピーカーの向きと組で決まるので、会場プリセットが持つ。
type PASetup struct {
	PaDirectivity string  `json:"paDirectivity"`
	PaHorizDeg    float64 `json:"paHorizDeg"`
	PaVertDeg     float64 `json:"paVertDeg"`
	ArrayElements int     `json:"arrayElements"`
	ArrayLengthM  float64 `json:"arrayLengthM"`
	ArraySplayDeg float64 `json:"arraySplayDeg"`
	ArrayCurve    float64 `json:"arrayCurve"`
}

// OmniPASetup は無指向の設定。クラブ・ライブハウス・野外フェスの既定で、
// 新規プロジェクトの既定をラインアレイに変える前の値でもある(項目が欠けた保存済みデータを補う)。
func OmniPASetup() PASetup {
	return PASetup{PaDirectivity: "omni", PaHorizDeg: 90, PaVertDeg: 60,
		ArrayElements: 8, ArrayLengthM: 2.4, ArraySplayDeg: 4, ArrayCurve: 1}
}

// PASetup は今の設定を返す。
func (s Spatial) PASetup() PASetup {
	return PASetup{s.PaDirectivity, s.PaHorizDeg, s.PaVertDeg, s.ArrayElements, s.ArrayLengthM, s.ArraySplayDeg, s.ArrayCurve}
}

// SetPASetup は設定を反映する。
func (s *Spatial) SetPASetup(a PASetup) {
	s.PaDirectivity, s.PaHorizDeg, s.PaVertDeg = a.PaDirectivity, a.PaHorizDeg, a.PaVertDeg
	s.ArrayElements, s.ArrayLengthM, s.ArraySplayDeg, s.ArrayCurve = a.ArrayElements, a.ArrayLengthM, a.ArraySplayDeg, a.ArrayCurve
}
