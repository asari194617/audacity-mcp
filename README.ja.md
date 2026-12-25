# Audacity Tools

[English](README.md) · 日本語

Audacity Tools は、GUI を使わずに音声を処理するための macOS 用 CLI とローカル MCP サーバーです。WAV ファイルを処理できるほか、同梱のワーカーで保存済みの Audacity プロジェクトを確認、編集、書き出しできます。どちらも独立したジョブを並列に実行でき、Audacity アプリの起動や macOS のアクセシビリティ権限は不要です。

CLI には `audacity-cli`、標準入出力（stdio）経由の MCP には `audacity-mcp` を使います。どちらも、Audacity の Classic Filters で使われている Butterworth フィルターの DSP を含む、共通の音声処理エンジンとプロジェクト処理エンジンを使用します。

このプロジェクトは Audacity、Muse Group、OpenAI から独立しています。

## 目次

- [インストール](#インストール)
- [Audacity プロジェクト 2 本を WAV に一括で書き出す](#audacity-プロジェクト-2-本を-wav-に一括で書き出す)
- [インストールの詳細](#インストールの詳細)
- [WAV ファイルを処理する](#gui-を使わずに-wav-ファイルを処理する)
- [録音する](#gui-を使わずに録音する)
- [Audacity プロジェクトを開く・編集する・書き出す](#gui-を使わずに-audacity-プロジェクトを開く編集する書き出す)
- [ヘッドレス再生](#ヘッドレス再生)
- [Codex とその他の MCP クライアント](#codex-とその他の-mcp-クライアント)
- [開発](#開発)
- [ライセンス](#ライセンス)

## インストール

### macOS に Homebrew でインストールする

Apple Silicon と Intel の両方に対応した cask で、2 つのコマンドと Audacity プロジェクト用のワーカーをまとめてインストールできます。配布中のバージョンは [プレリリース `v0.6.0`](https://github.com/asari194617/audacity-tools/releases/tag/v0.6.0) です。

```sh
brew tap asari194617/audacity-tools https://github.com/asari194617/audacity-tools.git
```

Homebrew 7 で承認が求められた場合は、`brew trust` を実行する前に [cask の内容](Casks/audacity-tools.rb)を確認してください。それ以前の Homebrew では `brew trust` の行を省略できます。

```sh
brew trust --cask asari194617/audacity-tools/audacity-tools
brew install --cask asari194617/audacity-tools/audacity-tools
audacity-cli --version
audacity-mcp --version
```

インストール済みのバージョンを更新する場合や、アーカイブを利用する場合、ソースからビルドする場合は、[インストールの詳細](#インストールの詳細)を参照してください。

## Audacity プロジェクト 2 本を WAV に一括で書き出す

macOS に `audacity-cli` を[インストール](#インストール)したら、以下をターミナルに貼り付けてください。合成音が入った短いサンプルをダウンロードし、コピーを作成します。Audacity を起動せず、2 本の `.aup3` を並列に WAV へ書き出します。

```sh
(
  set -e
  demo_dir=$(mktemp -d "${TMPDIR:-/tmp}/audacity-tools-demo.XXXXXX")
  cd "$demo_dir"

  curl -fsSL -o episode-01.aup3 \
    https://raw.githubusercontent.com/asari194617/audacity-tools/v0.5.0/testdata/projects/tone.aup3
  cp episode-01.aup3 episode-02.aup3

  cat > manifest.json <<'JSON'
{
  "workers": 2,
  "jobs": [
    {"input": "episode-01.aup3", "output_wav": "episode-01.wav"},
    {"input": "episode-02.aup3", "output_wav": "episode-02.wav"}
  ]
}
JSON
  audacity-cli projects manifest.json

  printf '\nWAV files written to %s\n' "$PWD"
)
```

表示されたディレクトリに `episode-01.wav` と `episode-02.wav`、サンプルプロジェクト 2 本、ジョブの内容を定義したマニフェストが入ります。実行するたびに新しい一時ディレクトリを使います。

## インストールの詳細

### インストール済みのバージョンを更新する

`v0.4.2` でソースリポジトリと cask のトークンが改名されました。この tap はリポジトリの URL を指定して追加するため、Homebrew が GitHub のリダイレクトに従っても旧 tap 名が残ることがあります。更新後に `brew tap` で名前を確認してください。

旧 tap の `asari194617/audacity-mcp` が残っている場合は、その tap を使って cask を移行し、更新できます。Homebrew 7 ではリポジトリのリダイレクト後に改めて cask の承認が必要です。

```sh
brew update
brew trust --cask asari194617/audacity-mcp/audacity-tools
brew migrate --cask asari194617/audacity-mcp/audacity-mcp
brew upgrade --cask asari194617/audacity-mcp/audacity-tools
```

現在の tap 名に切り替える場合は、新しい tap から同じリリースを再インストールし、旧 tap を削除します。

```sh
brew tap asari194617/audacity-tools https://github.com/asari194617/audacity-tools.git
brew trust --cask asari194617/audacity-tools/audacity-tools
brew reinstall --cask asari194617/audacity-tools/audacity-tools
brew untap asari194617/audacity-mcp
```

現在の tap を追加済みであれば、以降はそのまま更新できます。

```sh
brew update
brew upgrade --cask asari194617/audacity-tools/audacity-tools
audacity-cli -v
audacity-mcp -v
```

更新すると、旧実行ファイルの `audacity-desktop-mcp` は削除されます。[MCP の設定](docs/mcp-setup.md#codex-configuration)を新しい実行ファイルのパスに変更し、`serve` 引数を削除してください。`v0.5.0` 以降は、デスクトップ操作用の `status`、`menu`、`invoke` コマンドと対応する MCP ツールも削除されています。設定から `--enable-desktop-writes` を削除し、MCP クライアントを再起動してください。

### 使用中のビルドを確認する

CLI は `audacity-cli -v` または `audacity-cli --version`、MCP サーバーは `audacity-mcp --version` でビルドを確認できます。どちらも結果を 1 行で表示します。機械処理用のメタデータは `--json` を追加すると取得できます。いずれのコマンドもワーカーや MCP セッションを起動しません。

| ビルド | CLI と MCP の起動コマンド | バージョン確認用のフラグ |
| --- | --- | --- |
| `v0.6.0`、`v0.5.0`、`v0.4.2` | `audacity-cli COMMAND`、`audacity-mcp [OPTIONS]` | `-v`、`--version`、`--version --json` |
| [`v0.4.1`](https://github.com/asari194617/audacity-tools/releases/tag/v0.4.1)、`v0.4.0`、`v0.3.0` | `audacity-desktop-mcp COMMAND`、`audacity-desktop-mcp serve [OPTIONS]` | `--version`（JSON） |
| [`v0.2.0`](https://github.com/asari194617/audacity-tools/releases/tag/v0.2.0) | `audacity-desktop-mcp COMMAND`、`audacity-desktop-mcp serve [OPTIONS]` | なし |

バージョン情報の JSON には、`version`（リリースタグ、Go の開発用疑似バージョン、または `devel`）、`revision`（ソースのコミット、または `unknown`）、`project_runtime_bundled` が含まれます。ポータブルビルドにはプロジェクト用ランタイムが同梱されます。開発用ランチャーで保存済みプロジェクトを操作するには、別途ワーカーが必要です。開発用ランチャーにはライセンス表記も組み込まれていません。使用するワーカーを上書き指定しても、`project_runtime_bundled` の値は変わりません。

### アーカイブをダウンロードするか、ソースからビルドする

[`v0.6.0` のリリース](https://github.com/asari194617/audacity-tools/releases/tag/v0.6.0)から `audacity-tools-macos-universal.tar.gz` をダウンロードし、展開前に[検証](docs/release-provenance.md#verify-a-download)してください。アーカイブにはライセンス表記と、cask と同じアドホック署名済みのユニバーサル実行ファイルが含まれます。実行ファイルには [Audacity プロジェクト用ワーカー](docs/headless-projects.md)、Qt、ネイティブライブラリが同梱されています。

```sh
tar -xzf audacity-tools-macos-universal.tar.gz
./audacity-cli --version
./audacity-mcp --version
```

組み込みのライセンス表記は `./audacity-cli project-licenses` で確認できます。以下の例では、必要に応じてコマンド名を実行ファイルのパスに置き換えてください。

macOS 13 以降でソースからビルドする場合は、[ポータブルビルドの手順](docs/headless-projects.md#build-on-macos)に従ってください。リリースには対応する Go、Audacity、Qt のソースも含まれます。開発ビルドは、[GitHub Actions](https://github.com/asari194617/audacity-tools/actions/workflows/ci.yml) の `main` で成功した実行から取得できます。

## GUI を使わずに WAV ファイルを処理する

次の例は 2 本の WAV を出力し、`v0.2.0` から `v0.6.0` まで動作します。`v0.4.1` 以前では、`effects` と `batch` の実行に `audacity-cli` の代わりに `audacity-desktop-mcp` を使ってください。この README の他の手順は、特記がなければ現在のリリース向けです。

書き込み可能なディレクトリに、44.1 kHz または 48 kHz で 1 秒以上の PCM 16 ビットの `source.wav` を用意します。出力先の `voice.wav` と `low-band.wav` には、まだ存在しないパスを指定してください。

```sh
audacity-cli effects
audacity-cli batch - <<'JSON'
{
  "workers": 2,
  "jobs": [
    {
      "input": "source.wav",
      "output": "voice.wav",
      "effects": [
        {"type": "high_pass", "cutoff_hz": 80, "order": 4},
        {"type": "amplify", "db": -3}
      ]
    },
    {
      "input": "source.wav",
      "output": "low-band.wav",
      "start_seconds": 0,
      "effects": [
        {"type": "low_pass", "cutoff_hz": 1800},
        {"type": "fade_out", "seconds": 0.15}
      ]
    }
  ]
}
JSON
```

JSON を `manifest.json` として保存し、新しい出力先を指定して `audacity-cli batch manifest.json` を実行することもできます。

各ジョブは指定範囲を切り出し、エフェクトを順に適用します。入力は 1〜8 チャンネルの RIFF/WAVE PCM 16、24、32 ビット、または IEEE 浮動小数点 32 ビットに対応します。出力は元のサンプルレートとチャンネル順を保った浮動小数点 32 ビット WAV です。Butterworth ローパスとハイパス、増幅、反転、リニアフェード、ノッチフィルター、ピーキング EQ、コンプレッサー、リミッター、リバーブ、プロファイルを使ったノイズ低減を利用できます。型付きパラメーターと設定範囲は、`effects` コマンドと[ヘッドレス処理の破壊的エフェクト](docs/destructive-effects.md)で確認できます。

入力パスの代わりに `generator` オブジェクトを使うと、[トーン、ノイズ、無音を含む WAV を生成](docs/generation.md)できます。

### 圧縮音声形式を使う

FFmpeg を追加すると、MP3、FLAC、Ogg Vorbis/Opus、AAC/M4A の情報取得と処理、および Audacity プロジェクトのミックス書き出しができます。対応するコーデックの組み合わせは `audacity-cli formats`、または MCP の機能レポートの `audio_codecs` で確認できます。インストール、実行例、初期設定、形式ごとの制約は[音声形式のガイド](docs/audio-formats.md)を参照してください。

### WAV の確認と出力

`probe` は WAV ヘッダーの情報を取得します。WAV と[対応する圧縮音声](docs/audio-formats.md#inspect-audio-files)では、[レベル測定](docs/audio-analysis.md)、[無音区間の検出](docs/silence.md)、[波形エンベロープとスペクトログラムの取得](docs/waveform-spectrogram.md)ができます。WAV では[指定周波数の振幅と録音品質の測定](docs/frequency-measurement.md)もできます。音声ファイルや保存済みプロジェクト内の無音区間の削除、素材の移動やコピー、無音の挿入には、[範囲編集](docs/range-editing.md)を順に適用できます。

```sh
audacity-cli probe source.wav
audacity-cli analyze source.wav
audacity-cli measure-frequency --frequency-hz 1004 --channel 0 --frame-count 4096 source.wav
audacity-cli detect-silence --threshold-dbfs -40 --min-duration-seconds 0.5 source.wav
audacity-cli waveform --bins 256 source.wav
audacity-cli spectrogram --fft-size 1024 --hop-frames 512 source.wav
```

編集結果を全体に書き出す前に一部を試聴したい場合は、WAV ジョブに [`preview`](docs/preview.md) の範囲を指定します。[`normalization`](docs/normalization.md) のゲインは、切り出した区間全体にエフェクトを適用した結果から計算されます。次の例は −16 LUFS、サンプルピークの上限 −1 dBFS を目標とし、先頭の 1 秒を出力します。全体を書き出すには、`preview` を省略して新しい出力先を選んでください。

```sh
audacity-cli batch - <<'JSON'
{
  "jobs": [{
    "input": "source.wav",
    "output": "preview.wav",
    "normalization": {"mode": "lufs", "target": -16, "peak_ceiling_dbfs": -1},
    "preview": {"start_seconds": 0, "end_seconds": 1}
  }]
}
JSON
```

`probe` と `batch` は、最後の `data` チャンクが奇数バイトでパディングがなくても、音声データが欠けておらず RIFF の末尾でちょうど終わる場合は読み込めます。

従来形式のモノラルまたはステレオ入力では、従来形式の WAV ヘッダーを維持します。マルチチャンネルまたは WAVE_FORMAT_EXTENSIBLE 形式の入力からは、WAVE_FORMAT_EXTENSIBLE 形式の浮動小数点 WAV を出力します。入力のスピーカーマスクで各チャンネルが定義済みのスピーカー位置に割り当てられている場合は、そのマスクを維持します。マスクがないか無効な場合は、レイアウトが未指定になります。出力時にはヘッダーと音声データを新しく書き込み、キューポイント、放送用メタデータ、INFO タグなどの付加 RIFF チャンクは引き継ぎません。サンプルレート、チャンネルの割り当て、WAV の PCM エンコードを変更したり、メタデータを指定したりするには、[書き出し設定](docs/export-settings.md)を使います。

既定ではバッチごとに最大 4 ワーカーを使います。サーバーはリクエスト間でプロセス全体の上限を共有し、16 と Go の利用可能な CPU 並列数のうち、小さい方が上限になります。ジョブの結果は入力順に返り、ステータス、該当する場合はエラーコード、および書き出したファイルが含まれます。出力には未使用のパスを指定し、ハードリンクに対応したファイルシステムを使ってください。あるバッチの出力を次の処理に使う場合は、別のリクエストで実行してください。[バッチ処理の結果と再試行](docs/batch-outcomes.md)と[ヘッドレス処理の上限とタイムアウト](docs/headless-projects.md#headless-limits-and-timeouts)を参照してください。

WAV またはプロジェクトのバッチで `jobs` と同じ階層に `"dry_run": true` を指定すると、ファイルの書き出しやパスの予約をせずに[処理計画を検証](docs/dry-run.md)できます。

`probe` コマンドと MCP ツールの `audacity_probe_wav` は、バッチ処理と同じ WAV 形式に対応し、`frames`、`duration_seconds`、`sample_rate`、`channels`、`encoding`（`pcm` または `ieee_float`）、`bit_depth` を返します。WAVE_FORMAT_EXTENSIBLE のスピーカーマスクが 0 以外であれば、`channel_mask` も返します。全スピーカーを特定できるマスクの場合は、インターリーブされたチャンネル順で `channel_layout` を返します。サンプルデータは読み飛ばすため、書き込みを無効にした状態でも入力 WAV と出力済みの WAV を確認できます。スピーカーマスクの値は Microsoft の [WAVEFORMATEXTENSIBLE リファレンス](https://learn.microsoft.com/en-us/windows/win32/api/mmreg/ns-mmreg-waveformatextensible)を参照してください。

`start_seconds` と `end_seconds` は 0 以上 `duration_seconds` 以下に設定します。サンプルフレームに丸めた後の終了位置は、開始位置より 1 フレーム以上後にしてください。フレーム番号を秒に変換するには、`sample_rate` で割ります。ハイパスとローパスの `cutoff_hz` には、0 より大きく `sample_rate` の半分より小さい値を指定します。

同梱のプロジェクト用ワーカーは Audacity 内蔵のリアルタイムエフェクトに対応します。インストール済みの対応プラグインは、[単体の Audio Unit 処理](docs/plugins.md)で使えます。

## GUI を使わずに録音する

`record-devices` で macOS の音声入力を確認し、`record` で Audacity を起動せず新しい WAV に録音できます。MCP では `audacity_list_audio_inputs`、`audacity_recording_status`、およびファイル出力を有効にした `audacity_record_audio` を使って、録音、モニタリング、一時停止と再開、停止、キャンセルを操作できます。詳しくは[ヘッドレス録音ガイド](docs/headless-recording.md)を参照してください。

`measurement-ledger` を使うと、[周波数を段階的に変える測定](docs/measurement-ledger.md)を複数のセッションにわたって管理できます。試行ごとの WAV と計測器の値を保存し、集計を CSV に書き出せます。

## GUI を使わずに Audacity プロジェクトを開く・編集する・書き出す

`projects` コマンドと対応する MCP ツールは、同梱の [Audacity 4.0.2 プロジェクト用ワーカー](docs/headless-projects.md)を使います。`.aup3` と `.aup4` を読み込み、編集済みのコピーを `.aup4` に保存できます。対応する内蔵リアルタイムエフェクトを反映したミックスを PCM WAV に書き出せます。ジョブごとに音声トラックの名前、ゲイン、パン、ミュートを設定したり、クリップを分割したりできます。読み取り専用ジョブは、音声トラック、ラベル数、書き出し可否を返し、ワーカーが対応していればクリップの時間範囲も取得できます。

保存済みプロジェクトを確認するには、次の `project.aup3` を対象のパスに置き換えてください。

```sh
audacity-cli projects - <<'JSON'
{"jobs":[{"input":"project.aup3"}]}
JSON
```

プロジェクトのミックスで、元のタイムライン上の範囲、サンプルレート、チャンネル、エンコード、メタデータを指定できます。[書き出し設定](docs/export-settings.md)を参照してください。

時間位置を揃えたトラック別の WAV を出すには、[`stems`](docs/stems.md) を使い、選んだトラックごとに未使用の出力パスを指定します。保存済みプロジェクトの編集を CLI や MCP のリクエストをまたいで安全に取り消す、またはやり直すには、[`project-history`](docs/project-history.md) を使います。

ランチャーは初めて必要になった時点で、署名済みワーカーとライブラリを専用の一時ディレクトリへ展開します。プロジェクトジョブごとにワーカーを起動し、ランチャー終了時にランタイムのディレクトリを削除します。

## ヘッドレス再生

[ヘッドレス再生機能](docs/headless-transport.md)は、WAV または保存済みプロジェクトのミックスを読み込み、タイムライン上で再生、一時停止、シーク、ループ再生できます。macOS の既定の出力先か、CoreAudio UID で選んだ出力先を使えます。出力デバイスは `audacity-cli playback-devices` で確認し、再生は `audacity-cli transport` で操作します。[音声の再生と収録を組み合わせる手順](docs/headless-duplex.md)では、指定した刺激音の WAV を再生し、各ステップで所定の待ち時間が経過してから応答を録音します。MCP で再生や再生・収録を操作するには、`--enable-file-output` を指定します。

## Codex とその他の MCP クライアント

Homebrew が提供する固定パスを使い、ローカルの stdio サーバーとして登録します。この例では、WAV とプロジェクトの出力、再生、録音を有効にします。手動でインストールした場合は、実行ファイルの絶対パスに置き換えてください。

```sh
codex mcp add audacity-files -- "$(brew --prefix)/bin/audacity-mcp" --enable-file-output
```

サーバーの既定の設定では読み取りによる確認だけが有効です。ファイル出力を有効にする場合は、`--enable-file-output` を指定してください。旧フラグの `--enable-writes` も互換用の別名として使えます。CLI コマンドは直接実行できます。以前の設定に `--enable-desktop-writes` がある場合は削除してください。

`v0.4.1` 以前から更新する場合は、旧実行ファイルのパスを置き換え、`serve` 引数を取り除いてください。`codex mcp remove <name>` で古い登録を削除し、新しいパスを登録する際に独自の引数や環境変数を引き継いでください。

新しい Codex セッションを開始し、`/mcp` で登録を確認します。以下は現在のソースで使えるツールです。操作を選ぶ前に `audacity_capabilities` を呼び出してください。バッチのスキーマ、WAV エフェクトのパラメーター、プロジェクト編集の制約は `tools/list` で確認できます。クライアントがジョブのネストしたフィールドを表示しない場合は、`v0.5.0` 以降で使える `audacity_describe_batch` から[スキーマと実行例](docs/mcp-setup.md#discover-batch-arguments)を取得できます。

ファイルを扱うツールには絶対パスを指定してください。設定例、ワーカーの環境変数、各操作のリクエスト例は [MCP のセットアップガイド](docs/mcp-setup.md)を参照してください。

| ツール | 用途 |
| --- | --- |
| `audacity_capabilities` | 利用できる操作、対応形式、上限、ワーカーの互換性、現在のファイルアクセス範囲を報告 |
| `audacity_describe_batch` | [バッチ引数のスキーマと実行例](docs/mcp-setup.md#discover-batch-arguments)を取得 |
| `audacity_list_effects` | ヘッドレス処理で使える WAV エフェクトを一覧表示 |
| `audacity_list_plugins` | [VST3 と Audio Unit プラグイン](docs/plugins.md)を一覧表示 |
| `audacity_audio_unit_info` | 指定したインストール済みの Audio Unit のパラメーターと付属プリセットを取得 |
| `audacity_apply_audio_unit` | ファイル出力が有効なとき、指定したインストール済みの Audio Unit を適用して新しい WAV を作成 |
| `audacity_probe_wav` | 絶対パスの `path` を指定し、WAV ヘッダーのメタデータを取得 |
| `audacity_analyze_audio` | 統合ラウドネス、RMS、サンプルピーク、クリッピングを測定 |
| `audacity_measure_frequency` | 指定周波数の振幅を測定し、WAV の解析区間ごとの録音品質を比較 |
| `audacity_detect_silence` | しきい値と最短時間に従って無音区間を検出 |
| `audacity_waveform` | チャンネルごとに間引いた波形エンベロープを取得 |
| `audacity_spectrogram` | チャンネルごとの時間周波数スペクトルを、件数に上限のあるページ単位で取得 |
| `audacity_process_batch` | ファイル出力が有効なとき、独立した WAV ジョブを処理 |
| `audacity_inspect_projects` | 保存済みプロジェクトのスナップショットを確認し、音声トラック、ラベル、取得可能な詳細を報告 |
| `audacity_list_project_realtime_effects` | [プロジェクト用のネイティブエフェクトのファクトリーと編集可能なパラメーター](docs/realtime-effects.md#discover-native-effects)を取得 |
| `audacity_process_projects` | ファイル出力が有効なとき、独立したプロジェクトのスナップショットを編集・書き出し |
| `audacity_export_stems` | ファイル出力が有効なとき、選択したトラックを[時間位置の揃った WAV](docs/stems.md) に書き出し |
| `audacity_project_history` | ファイル出力が有効なとき、保存済みプロジェクトの編集履歴を管理 |
| `audacity_transport_status` | 独立したヘッドレス再生のカーソル位置、選択範囲、ループ範囲を確認 |
| `audacity_transport` | ファイル出力が有効なとき、WAV または保存済みプロジェクトのヘッドレス再生を制御 |
| `audacity_list_audio_outputs` | 利用可能な音声出力デバイスを一覧表示 |
| `audacity_list_audio_inputs` | 利用可能な音声入力デバイスを一覧表示 |
| `audacity_run_duplex` | ファイル出力が有効なとき、[刺激音を再生し、各ステップの応答を録音](docs/headless-duplex.md) |
| `audacity_recording_status` | 録音またはモニタリングの現在の状態を確認 |
| `audacity_record_audio` | ファイル出力が有効なとき、ヘッドレス録音とモニタリングを制御 |

クライアントはヘッドレスバッチの[進捗通知とキャンセル](docs/architecture.md#mcp-batch-progress-and-cancellation)を利用できます。プライバシーの制御や戻り値に含まれるパスと名前の扱いは、[テキストと可視性](docs/architecture.md#text-and-visibility)を参照してください。

### ヘッドレス MCP のファイルアクセスを制限する

起動時に `--read-root` と `--output-root` を指定します。どちらも複数回指定できます。次の例で使う録音と書き出しのディレクトリは、事前に作成しておいてください。

```sh
codex mcp add audacity-scoped -- "$(brew --prefix)/bin/audacity-mcp" \
  --enable-file-output --read-root /audio/recordings --output-root /audio/exports
```

いずれかのオプションを指定すると制限モードになります。読み取りまたは出力のルートを一つも指定しなかった種類のアクセスは拒否されます。ルートとジョブのパスは絶対パスで指定し、`..` を含めないでください。相対シンボリックリンクは、参照先がルート内に収まる場合に使えます。絶対シンボリックリンクとルート外を指すリンクは使えません。制限モードでプロジェクトへのパスを指定する場合は、サーバーが SQLite の付随ファイルを確認できるよう、データベースファイルを直接指定してください。

出力先の親ディレクトリは事前に作成し、ハードリンクに対応するファイルシステムを使ってください。機能レポートには、有効なポリシーと設定済みのルートが表示されます。制限を設定していない MCP サーバーと、直接実行した CLI コマンドは、ホストの通常のファイルアクセス権限で動きます。[プロジェクトファイルの取り扱いとアクセス範囲](docs/headless-projects.md#file-handling-and-scope)と[ローカル MCP のファイルアクセス範囲](SECURITY.md#local-mcp-filesystem-scope)を参照してください。

## 開発

```sh
gofmt -l cmd internal
go vet ./...
go test -race -covermode=atomic -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
scripts/build-macos.sh
```

このローカルビルドでは、開発用のユニバーサルランチャーが生成されます。ヘッドレスプロジェクト用ワーカーを同梱するには、[ポータブルビルドの手順](docs/headless-projects.md#build-on-macos)を参照してください。

PR では必須の `Quality` ジョブが lint、フォーマットチェック、競合検出付きのテスト、カバレッジ計測、ユニバーサルビルド、E2E テストを実行します。`main` へのマージには、Go コード全体のステートメントカバレッジが 80% 以上必要です。カバレッジは実行結果のサマリーに掲載され、HTML レポートと生のプロファイルは成果物としてアップロードされます。

| E2E テスト | ビルド済みの CLI と MCP stdio で検証する内容 |
| --- | --- |
| CLI、MCP、WAV | CLI の終了コード、不正なマニフェスト、MCP の初期化、機能情報の取得、ファイル出力権限、引数エラー、フィルター処理、バッチの一部が失敗した場合の挙動、プロセス間での出力の上書き防止 |
| Audacity プロジェクトエンジン | `.aup3` と `.aup4` の入力、編集、WAV 書き出し、`.aup4` の保存と再読み込み、SQLite WAL のスナップショット、不正な入力と編集、ファイルアクセス範囲、進捗、安全でない出力パス |

```sh
go run ./devtools/test-cli-mcp --cli dist/audacity-cli
go run ./devtools/test-mcp-workflows --cli dist/audacity-cli \
  --project testdata/projects/tone.aup3
```

[アーキテクチャ](docs/architecture.md)、[macOS での手動スモークテスト](docs/manual-smoke-test.md)、[ランタイムのベンチマーク](docs/benchmark.md)も参照してください。

## ライセンス

実行ファイル全体と、それを構成するソースコードは GPLv3 で配布します。[配布に関する表記](LICENSES/Distribution.txt)、[上流のライセンス](LICENSES/Audacity.txt)、[同梱したフィルターの由来](internal/filters/UPSTREAM.md)を参照してください。独自の Go コードは [MIT ライセンス](LICENSE)でも利用できます。ネイティブのプロジェクト用ワーカーは、ソースコードに記載のとおり GPLv3 で利用できます。
