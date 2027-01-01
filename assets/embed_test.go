package assets

import (
	"testing"

	"tottemolive/internal/project"
)

// 出荷時プリセットがすべて読め、範囲内の値で、別プロジェクトに適用できる。
func TestShippedPresets(t *testing.T) {
	s := &project.PresetStore{UserDir: t.TempDir(), Shipped: ShippedPresets()}
	list, err := s.List()
	if err != nil || len(list) == 0 {
		t.Fatalf("list: %v %v", list, err)
	}
	for _, info := range list {
		if !info.ReadOnly {
			t.Errorf("%s should be read-only", info.Name)
		}
		sp, err := s.Load(info.Name)
		if err != nil {
			t.Errorf("%s: %v", info.Name, err)
			continue
		}
		// 丸めても変わらない = 最初から範囲内
		again := project.New().ApplySoundPreset(sp)
		got := project.ExtractSoundPreset(again)
		got.KeepPA = sp.KeepPA
		if got != sp {
			t.Errorf("%s: values out of range", info.Name)
		}
		// 同梱プリセットはPAの種類を持たず(適用先の値を残す)、ほかの欠けた項目は新規既定値を使う
		if !sp.KeepPA || sp.Reverb.EarlyMix != 0.25 {
			t.Errorf("%s: unexpected shipped defaults spatial=%+v reverb=%+v", info.Name, sp.Spatial, sp.Reverb)
		}
		// 適用先の部屋属性は常に維持される
		club := project.New()
		club.Reverb.CeilingHeightM, club.Reverb.WallMaterial, club.Reverb.AudienceDensity = 3.5, "concrete", 0.7
		gotClub := club.ApplySoundPreset(sp)
		if gotClub.Reverb.CeilingHeightM != 3.5 || gotClub.Reverb.WallMaterial != "concrete" || gotClub.Reverb.AudienceDensity != 0.7 {
			t.Errorf("%s: overwrote club room attributes: %+v", info.Name, gotClub.Reverb)
		}
	}
}
