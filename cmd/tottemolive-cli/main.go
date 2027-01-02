// tottemolive-cli は同じエンジン(internal/)をWailsなしで呼ぶCLI。動作確認・テスト・一括変換用。
//
//	tottemolive-cli render project.json -o out.wav --set pa.lowCutHz=80
//	tottemolive-cli params
//	tottemolive-cli new -o project.json [音源ファイル ...]
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"tottemolive/internal/params"
	"tottemolive/internal/project"
	"tottemolive/internal/render"
	"tottemolive/internal/settings"
	"tottemolive/internal/venue"
)

const usage = `使い方:
  tottemolive-cli render <project.json> -o <out.wav> [--set パス=値 ...] [--venue ID]
  tottemolive-cli params                       音作りパラメーターの一覧
  tottemolive-cli new -o <project.json> [音源 ...]   既定値のプロジェクトを作る

環境変数:
  TOTTEMOLIVE_CACHE_DIR  一時ファイル(使い捨てのスプール)の置き場所(絶対パス。未設定はOSの一時フォルダ)
  TOTTEMOLIVE_CACHE=off  キャッシュを使わない(renderは元々使わない)
`

type setFlags []string

func (s *setFlags) String() string     { return strings.Join(*s, ",") }
func (s *setFlags) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "render":
		err = cmdRender(os.Args[2:])
	case "params":
		cmdParams()
	case "new":
		err = cmdNew(os.Args[2:])
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "不明なコマンド: %s\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "エラー:", err)
		os.Exit(1)
	}
}

func cmdRender(args []string) error {
	// project.json を先頭の位置引数として受け、残りをフラグとして読む
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("プロジェクトファイルを指定してください\n" + usage)
	}
	projPath, rest := args[0], args[1:]
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	out := fs.String("o", "", "出力WAVのパス")
	venueID := fs.String("venue", "", "会場プリセットを切り替える(スピーカーとサブの配置、PAの種類と開き方、サブの方式、reverb.* を上書き)")
	var sets setFlags
	fs.Var(&sets, "set", "パラメーターの上書き。パス=値(複数可)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("-o で出力先を指定してください")
	}

	p, err := project.Load(projPath)
	if err != nil {
		return err
	}
	if *venueID != "" {
		if p, err = venue.Apply(p, *venueID); err != nil {
			return err
		}
	}
	for _, s := range sets {
		path, val, ok := strings.Cut(s, "=")
		if !ok {
			return fmt.Errorf("--set は パス=値 の形式です: %q", s)
		}
		if err := params.SetString(&p, path, val); err != nil {
			return err
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	start := time.Now()
	var mu sync.Mutex
	last := ""
	prog := func(stage string, ratio float64) {
		mu.Lock()
		defer mu.Unlock()
		line := fmt.Sprintf("\r%-8s %3.0f%%", stage, ratio*100)
		if line != last {
			fmt.Fprint(os.Stderr, line)
			last = line
		}
	}
	cfg, err := cacheFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	// render はキャッシュを使わない(TOTTEMOLIVE_CACHE=off と同じ)が、使い捨てのスプールの置き場所には TOTTEMOLIVE_CACHE_DIR が効く
	if err := render.ExportIn(ctx, cfg.CacheDir, p, *out, prog); err != nil {
		fmt.Fprintln(os.Stderr)
		return err
	}
	fmt.Fprintf(os.Stderr, "\n完了: %s (%.1f秒)\n", *out, time.Since(start).Seconds())
	return nil
}

// cacheFromEnv は環境変数から、アプリの設定と同じ形のキャッシュ設定を作る。
//
//	TOTTEMOLIVE_CACHE_DIR  一時ファイル(使い捨てのスプール)の置き場所。絶対パス。無ければ作る。未設定は OS の一時フォルダ
//	TOTTEMOLIVE_CACHE=off  キャッシュを使わない(off / 0 / false / no)。render は元々使わないので結果は変わらない
func cacheFromEnv(getenv func(string) string) (settings.Settings, error) {
	s := settings.Default()
	s.CacheDir = getenv("TOTTEMOLIVE_CACHE_DIR")
	switch strings.ToLower(strings.TrimSpace(getenv("TOTTEMOLIVE_CACHE"))) {
	case "off", "0", "false", "no":
		s.CacheEnabled = false
	}
	v, err := settings.Validate(s)
	if err != nil {
		return s, fmt.Errorf("TOTTEMOLIVE_CACHE_DIR: %w", err)
	}
	return v, nil
}

func cmdParams() {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "パス\t表示名\t範囲\t既定値\t単位")
	for _, s := range params.ListParams() {
		rng, def := fmt.Sprintf("%g〜%g", s.Min, s.Max), fmt.Sprint(s.DefaultValue())
		if s.Kind == params.KindEnum {
			rng = strings.Join(s.Options, "|")
		}
		label := s.Label
		if s.Advanced {
			label += "(詳細)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Path, label, rng, def, s.Unit)
	}
	w.Flush()
}

func cmdNew(args []string) error {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	out := fs.String("o", "project.json", "出力するプロジェクトファイル")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p := project.New()
	for i, path := range fs.Args() {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		p.Sources = append(p.Sources, project.Source{
			ID: fmt.Sprintf("src%d", i+1), Path: abs, Role: project.RoleMix,
		})
	}
	return project.Save(*out, p)
}
