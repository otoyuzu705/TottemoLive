// Package assets は同梱アセットを埋め込む。
// IR・HRIR・客席SEは素材ごとに再配布条件を確認してから追加する(未確認の素材はコミットしない)。
package assets

import (
	"embed"
	"io/fs"
)

//go:embed presets/*.json
var presets embed.FS

//go:embed hrir/compact.zip
var kemarCompactZip []byte

// KemarCompactZip は同梱の MIT KEMAR compact.zip のバイト列を返す。
func KemarCompactZip() []byte {
	return kemarCompactZip
}

// ShippedPresets は出荷時の音作りプリセット(ルート直下に *.json)。
func ShippedPresets() fs.FS {
	sub, err := fs.Sub(presets, "presets")
	if err != nil {
		panic(err)
	}
	return sub
}
