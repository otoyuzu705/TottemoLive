# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 現状

M1(エンジンとCLI)とM2(Wails骨格・音作りパネル・曲全体のプレビュー・A/B・書き出し)、M3(会場マップのドラッグ)、M5(ステム分離連携・プリセット追加)まで実装済み。初版のマイルストーンは一通り完了で、これからは音質の追い込み(会場IRの改善を含む)。実装は設計書 `TottemoLive-design.md` に従う。設計と違う実装をする場合は、設計書も同じ変更で更新する。音質の測定結果と次に試すことは `docs/SOUND-NOTES.md` に記録する(帯域バランスの測定は `scripts/band_balance.py`)。

作るもの: 楽曲音源を「指定した会場・座席で聴いているような」バイノーラル音源に変換して書き出すデスクトップアプリ(アプリ名は `TottemoLive`、Goモジュール名は `tottemolive`)。Go + Wails v2、フロントは Svelte + TypeScript。

アプリの設定(ディスクキャッシュの使用・置き場所)は `os.UserConfigDir()/TottemoLive/settings.json`。設定ダイアログ(ヘッダーの「設定…」)と `App` の `GetSettings` / `SetSettings` / `GetCacheInfo` / `ClearCache` / `PickCacheDir`、CLIの環境変数 `TOTTEMOLIVE_CACHE_DIR` / `TOTTEMOLIVE_CACHE=off` から使う。

HRIRは合成2種（既定は Brown–Duda）と MIT KEMAR の実測応答を `spatial.LoadSet` で選ぶ。会場の後期残響は `venue.BuildIR` で合成する。

## コマンド

```
go run ./cmd/tottemolive-cli new -o project.json a.wav b.wav                      # 既定値のプロジェクトを作る
go run ./cmd/tottemolive-cli render project.json -o out.wav --set pa.lowCutHz=80  # CLI(Wailsなし)。--venue ID で会場切替
go run ./cmd/tottemolive-cli params     # 音作りパラメーターの一覧
go test ./internal/...              # DSPエンジンのテスト(ffmpegがなければrenderのE2Eはスキップ)
go test ./internal/dsp -run TestXxx # 単一テスト
wails dev                           # GUIの開発起動(Node.js必須)。ブラウザからは http://localhost:34115
wails build                         # 配布ビルド(build/bin/TottemoLive.exe)
cd frontend && npx svelte-check   # フロントの型チェック
cd frontend && npm test             # フロントの純粋な計算(スペクトラムの帯域・補正など)のテスト(node:test)
```

実行時に `ffmpeg` / `ffprobe` がPATH上に必要(ステム分離を使うなら `demucs` も。無ければ分離ボタンが出ないだけ。`TOTTEMOLIVE_DEMUCS` で場所を指定可。テストは偽のdemucsで行う)(デコード・エンコードを子プロセスで行うため。環境変数 `TOTTEMOLIVE_FFMPEG` `TOTTEMOLIVE_FFPROBE` で場所を指定可)。Demucsは任意機能。

## 実装順序

M1ではエンジンをCLIで通すところまで(処理の正しさの確認)。音質の追い込みはM2で、UIの音作りパネルと曲全体のプレビューを使って行う。CLIで音質を詰めようとしない。

M1 エンジンとCLI(済) → M2 Wails骨格と音作りパネル・プレビュー(済。音質の追い込みはこれから) → M3 会場マップ(済) → M5 ステム分離連携(済)

初版の対象外: リアルタイム処理、ヘッドトラッキング、動画との合成。

## 音作りパラメーター

音に関わる数値はすべてUIから調整できるようにする、というのがこの設計の中心。

- DSPのコードに音に関わる定数を埋めない。Projectのパラメーターとして受け取る
- パラメーターを足すときは、Projectの構造体にフィールドを足し、`internal/params` の `ParamSpec` の表に1行足す。音作りパネルは `ListParams()` から自動生成されるので、フロントにパラメーターごとのコードを書かない
- `ParamSpec.Path`(例 `pa.lowCutHz`)はプロジェクトJSONのパスと一致させる。CLIの `--set` も同じPathを使う
- 値の範囲への丸めはGo側で行う(`LoadProject` とレンダリング開始時)
- リスナー・スピーカー位置は会場マップで編集し、`ParamSpec` の表には入れない
- 会場プリセットは `venue.speakers`・`venue.subs`・`reverb.*` と、メインPAの種類・開き方(`project.PASetup`)、サブの音響モデル・時間合わせ(`project.SubSetup`)を上書きする。音作りプリセットは素材・座席を含まない
- パラメーター一覧と範囲・既定値は設計書の「音作りパラメーター」節が正。範囲と既定値はM2で聴きながら見直す前提の仮の値

## アーキテクチャ上の決まり

**レイヤの境界**

- Wailsに依存してよいのは `main.go` と `app.go` だけ。`internal/` 以下はWailsをimportしない(同じエンジンを `cmd/tottemolive-cli` から呼ぶため)
- フロントは表示と操作だけ。デコードから書き出しまではすべてGo側の `internal/render` のジョブが実行する
- cgoとPythonをGoのビルドに持ち込まない。FFmpegとDemucsは子プロセスで呼ぶ。Go本体の依存はWailsとgonumに絞る
- 子プロセス(ffmpeg・ffprobe・demucs)は必ず `internal/procutil.HideConsole(cmd)` を通して起動する。GUIのリリースビルドはコンソールを持たないので、通さないと起動のたびにコンソール窓が一瞬出る(`wails dev` では出ないので、開発中に気づけない)。確認は `internal/procutil/testdata/windowcheck`。`HideConsole` は `cmd.WaitDelay` も設定する(ChocolateyやScoopの `ffmpeg.exe` は本物のffmpegを子プロセスで起動する shim で、Killで止まるのは shim だけ。本物がパイプを持ったまま残ると Wait が固まるため)。ffmpegを途中で止める処理(`Decoder.Close`・`WAVEncoder.Abort`)は、Killの前に自分側のパイプを閉じる(テストは `internal/audio/shim_test.go`)。ffprobeの結果は `audio.Probe` がファイルごとに保存する

**信号処理**

- 2系統を最後に1本にまとめる
  - 楽曲: PA入力のレベル合わせ(音源ゲイン後の合計を `pa.inputLufs` にそろえる共通ゲイン)→ PA質感(EQ(プレゼンスを含む)・コンプ・歪み)→ 仮想スピーカー(メインは距離減衰・遅延・空気吸収(ISO 9613-1。任意で基準点(FOH)での損失を補うEQ。補正は残響の励起にも掛かり、会場IRに畳み込む)。低域はクロスオーバーでサブウーファー経路へ分け、距離減衰と、基準点で決めた時間合わせの遅延だけでモノのまま両耳に足す)→ 直接音(HRIR畳み込み)+ 会場残響(会場IR畳み込み。残響のレベルは臨界距離から決める物理値で、最初の直達音から始まる。放射された音 = メインの高域 + サブの低域×レベル で駆動する。サブのレベルが残響の低域にも効く)
  - ミックス(直接音・残響をそれぞれのレベルで加算)→ マスター(ラウドネス調整 → トゥルーピークリミッタ → WAV)

**プレビュー**

- プレビューは書き出しと同じ処理を曲全体に対して行う。品質を落とした軽量版の経路を作らない(プレビューで決めた音が書き出しで変わるため)
- 例外は先行プレビュー(`Engine.PreviewWindow`、`internal/render/window.go`)。曲全体の処理が終わるまでの間に聴けるよう、再生位置の周辺の約30秒を同じ処理で先に作る。直接音・残響は `directCompute` / `reverbCompute` を窓に対して呼ぶだけで、計算は曲全体と同じ(窓の結果が曲全体の同じ範囲と一致することをテストしている)。違うのはラウドネス調整のゲインを推定する点だけ。直接音・残響の計算を変えるときは、窓も同じ関数を通ることを崩さない。窓の結果は段のキャッシュに入れない(PA段だけは曲全体を処理して共有する)
- `internal/render` はプレビューの各段の出力をキャッシュする(スロットは inputLevel / pa / paSpectrum / direct / reverb。pa・direct・reverb は一時ファイルのスプール、他はメモリ)。ディスクキャッシュを使うか・置き場所はアプリの設定(`internal/settings`、`cacheEnabled` / `cacheDir`。音作りパラメーターではないので `ParamSpec` には入れない)で決まり、`render.EngineConfig` で渡す。無効のときは段もメモリのmemoも保持せず毎回全段を計算し直す(使い捨てスプールは作って、終われば消す)。一時ファイルの置き場所に `os.TempDir()` を直書きしない(Engine・使い捨てスプール・`Store`・`CleanStaleTempIn` は設定の置き場所を使う。置き場所のフォルダ自体は消さず、その下の `tottemolive-*` だけ消す)。設定変更の反映(実行中のプレビュー系ジョブの中断、書き出しは中断しない)は設計書の「アプリの設定」節を参照。作業ディレクトリは使うたびに存在を確かめて作り直し(他から消されても動く)、キャッシュ当たりのスプールのファイルが消えていたらキャッシュから外して再計算する。書き出しは同じフォルダの一時名(`out.partial-N.wav`)へ書き、成功したときだけ置き換える(中断・失敗では既存の出力に触らない)
- 各段のキャッシュキーは「その段が読むパラメーターの値 + 上流の段のキー」(`render.go` の `*KeyFor`)。段が読むパラメーターを増やしたらキーにも含めること(漏れると値を変えても音が変わらないバグになる)
- 各段の出力は自然な長さ(直接音 = 曲 + 遅延 + HRIRの尾、残響 = 曲 + IRの長さ)で持ち、ミックスで曲の出力の長さに合わせる(足りない所は無音、超える所は捨てる)。IRの長さをキャッシュキーに入れない(残響を動かしても直接音は再計算しない)
- ラウドネスも曲全体で測るので、プレビューと書き出しは同じ音量になる
- 内部表現はfloat32のチャンネル別バッファ。畳み込みの分割単位は最小1024(下記)
- 畳み込みはFFT(overlap-save、入力を区切って与えられる `dsp.StreamConvolver`)。FFTは `gonum.org/v1/gonum/dsp/fourier`。長いIR(会場IR)は一様分割で、分割サイズはIR長/16(2のべき乗、1024〜8192)。オフラインで遅延の制約がないので、1024固定より大きいほうが速い(会場IRで約2.3倍)。短いIR(512タップ以下、HRIR)は1回のFFTで処理する(overlap-saveのブロックは完全に独立なので、1回の Process に入る16〜19ブロックもワーカーに分けて並列に処理する)。同じ入力を左右のIRで畳み込むときは、`dsp.NewStreamConvolver(irL, irR)`(`ConvolvePair`)で共有する: 短いIRは入力のFFT、長いIR(分割サイズが同じ。会場IRの左右)は周波数領域遅延線(入力のスペクトル)ごと共有し、IRごとに持つのはIRのスペクトルだけ。長いIRは1回の Process に入るブロックをワーカーに分けて並列に処理する(FFTインスタンスはワーカーごと。gonumのFFTはゴルーチン安全でない)。結果は並列度に依らずビット一致
- 流し処理(ストリーミング): 曲を65536フレームのチャンクに区切って流し、曲全体を一度にメモリに載せない。曲の長さに依らずヒープはほぼ一定(合成音源で2分も20分も、書き出し約60MB・プレビュー約100MB)。各段は状態を持つ処理器で、結果は曲全体を一度に処理した場合と、チャンクの大きさに依らずビット単位で一致する。この一致を保つため、(1) 状態を持つ処理のブロック分けは曲頭からの絶対位置で決める(畳み込みのブロック、LUFSの100ms区間、スペクトラムのフレーム位置)、(2) 加算の順序を変えない(バスは音源の順、直接音はスピーカー・サブの順、ミックスは直接音が先)、(3) 信号の端(範囲外)の扱いを変えない。曲全体を扱う従来の関数(`dsp.Convolve`・`TruePeakLimit`・`IntegratedLUFS` など)は、処理器に全体を流す薄い包みで、処理前の全体処理の写し(`reference_test.go`・`legacy_test.go`)とのビット一致をテストしている。処理を変えるときは、このテストが通ることを確かめる
- 性能・メモリ: デコード結果はキャッシュしない(音源はffmpegから少しずつ受ける)、バスは直接音・残響・帯域レベルのどれかを再計算するときだけ読む、キーが変わる段の古いスプールは先に捨てる。段の出力のスプールは参照カウントで管理し、読み手を閉じてから release する(Windowsは開いているファイルを消せない)。計算が失敗・中断したら書きかけを消す。段を足すときもこれらを崩さない。長い曲のメモリ測定は `TOTTEMOLIVE_LONG_TESTS=1 go test ./internal/render -run TestMemory`
- デコードはffmpegから生PCMをパイプで受ける(形式ごとの純Goデコーダは使わない)
- パス1は、次のチャンクのバス読み出し(デコード + PA)を、いまのチャンクの直接音・残響・スペクトラムの処理と重ねる(2段のパイプライン、先読みは常に1つ)。バスの置き場は2面で交互に使うので、`directProc.Push` / `reverbProc.Push` / `speakerFeed` はバスを Push の間だけ読むこと(返った後に触らない)。先読みの未回収の結果は、デコーダーを閉じる前に必ず受け取る(`renderTo` の defer の順序を崩さない)
- 音源ごとの処理はgoroutineで並列、ミックス段で合流。1本の中も、状態を持たない部分(コンプのサンプルごとの計算、歪み、左右チャンネルのフィルタ、残響入力のLR4)は並列に回す。並列度・区切り方で結果を変えない(ビット一致。`dsp.parallelFor`)。ジョブは `context.Context` でキャンセル可能にする
- 出力は48kHz / 24bit ステレオWAV

**Wails連携**

- 生PCMや大きな配列をバインディングの戻り値で返さない(JSONが巨大になる)。プレビューはGo側でWAVを一時ファイルへ少しずつ書いて(`render.PreviewWAV`)保持し、AssetServerの `Handler` で `/preview/{id}.wav` として配信、フロントは `<audio>` で再生する。シークのためRangeリクエスト対応が必須(`http.ServeContent`)。配信中のファイルは、保持の対象から外れても配信が終わるまで消さない。アプリ終了時(`OnShutdown` → `App.shutdown`)に一時ファイルを全部消す。Wails v2 のWindows版はハンドラの応答を全部メモリに貯めるので、WAVを1回のGETで取ると一時的にWAVの1〜2倍のメモリを使う(フロントのRange分割取得は未実装)
- 波形はmin/maxピーク列だけを返し、描画はフロントのcanvas
- 進捗は `runtime.EventsEmit` で通知: `render:progress`(`{jobId, stage, ratio}`、stageは decode / process / encode)、`render:done`、`render:error`
- TS側の型は手書きせず、Wailsのバインディング生成に任せる(Goの構造体が正)。`frontend/wailsjs` は生成物だがコミットする。Goの公開メソッドや構造体を変えたら `wails generate module`(`wails dev`/`wails build` でも自動)で再生成すること
- `App` の公開メソッド一覧は設計書の「Wails連携」節を参照

**データモデル**

- プロジェクトは1つのJSONファイル。音源は絶対パス参照でコピーしない
- 座標はステージ中央を原点としたメートル単位
- 音作りパラメーターは `pa` `sub` `spatial` `reverb` `output` の各グループに置く
- スキーマは設計書の「データモデル」節を参照。`version` フィールドあり

## 同梱アセットとライセンス

`assets/` に入れるIR・HRIRは素材ごとにライセンスが違う。同梱する前に個別に再配布条件を確認し、未確認の素材をコミットしない。

- MIT KEMAR は `assets/hrir/compact.zip` をそのまま埋め込む。出典と条件を `assets/hrir/NOTICE.md` に記録し、配布用 `docs/INSTALL.md` に著者名を明記する。
- アプリに組み込む部品の利用条件は `THIRD_PARTY_LICENSES.txt` にまとめ、配布ZIPに入れる。依存を変えたら `python scripts/third-party-licenses.py` で作り直す(CIが `--check` で確かめる)
- FFmpegを同梱する場合はLGPLビルドを使い、ライセンス表記を付ける

## git運用

- 基本的にはgitflowに沿う
- コミットメッセージは日本語
- 適切にブランチを切ること
- devにマージする際はPRを立て自己レビューすること

## CI/CD

GitHub Actionsの `CI` と `Release Build` は、両方とも `workflow_dispatch` で手動実行できる。
通常CIは `.github/workflows/ci.yml` でUbuntuだけを使って検証・GUIビルドする。
Windows x64、Mac Intel、Mac Apple Siliconのネイティブビルドは、リリース用の `.github/workflows/build.yml` に限定する。
リリース用ワークフローは、まずUbuntuのCIを再利用して実行し、成功後に各OSをビルドする。
タグ付けとGitHub Releasesの作成・公開はユーザーが行う。公開イベントではビルド・artifact保存後、ZIPとSHA256SUMSをそのリリースのAssetsへ添付する。
手動実行はartifact保存まで。タグのpushだけでは配布ビルドしない。Assets添付ジョブだけcontents: writeを持ち、リリースの公開状態や本文は変更しない。
操作と開発環境は `README.md`、配布物の導入とFFmpegの設定は `docs/INSTALL.md` を参照する。
