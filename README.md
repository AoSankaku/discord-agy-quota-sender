# Antigravity 残枠 Discord Bot

Discord のチャンネルに固定の操作パネルを1件置き、サーバーでログインした **1アカウントの残枠** を共有します。起動時と、その後は既定で5分ごとに公式 CLI の `agy usage --json` を実行してパネルを更新します。ボタンでも更新できます。

## 1. Discord を準備する

1. [Developer Portal](https://discord.com/developers/applications) で New Application を作り、Bot → Reset Token でトークンを控えます。トークンはパスワードと同じように扱ってください。
2. Installation の Guild Install で `bot` を選び、View Channels、Send Messages、Embed Links を許可します。インストールリンクからサーバーに追加し、投稿先のテキストチャンネルでも3つの権限を確認します。特権インテントは不要です。Interactions Endpoint URL は空欄にします。
3. Discord のユーザー設定 → 詳細設定 → 開発者モードをオンにし、チャンネルを右クリックして ID をコピーします。操作を制限する場合はユーザーの ID もコピーします。

**残枠を見せる相手はチャンネルの閲覧権限で制限してください。** `ALLOWED_USER_IDS` はボタン操作だけを制限します。

## 2. サーバーでログインする

以下は systemd が使える Linux 用です。Bot を動かす一般ユーザーで SSH ログインし、[Google 公式の手順](https://antigravity.google/docs/install/?tab=cli) で Antigravity CLI をインストールします。[usage 対応版](https://antigravity.google/docs/cli/commands/usage/)（1.5.22 以降）を使ってください。

### キーリングのない Linux（Arch Linux のサーバーなど）

GNOME Keyring などの Secret Service が使えない場合は、**ログイン前に**次を実行し、同じ端末で下のログイン手順に進みます。すでにログイン済みでも、保存先を切り替える場合は再ログインしてください。通常のキーリングを使う場合はこの設定を飛ばします。

```sh
umask 077
export AGY_CLI_FORCE_FILE_TOKEN_STORAGE=true
```

この設定では agy 自身が認証情報をファイルに保存します。ホームディレクトリやバックアップの閲覧権限に注意してください。Bot に認証情報をコピーする必要はありません。[この環境変数](https://www.turboai.dev/docs/antigravity/env-vars/AGY_CLI_FORCE_FILE_TOKEN_STORAGE) は公式ドキュメント未掲載で、CLI の版によっては使えません。`1` ではなく `true` を指定し、別の端末で手動確認する際も上の設定を実行してください。

### ログインと動作確認

```sh
agy login --no-browser
```

表示された URL を手元のブラウザで開き、Google アカウントでログインします。表示された認証コードを SSH の画面に貼り付けて Enter を押します。URL やコードを他の人に送らないでください。

```sh
agy login --status
agy usage --json
command -v agy
```

JSON が表示されたら準備完了です。Gemini API キーでのログインには対応していません。最後に表示された agy の絶対パスを控えます。

**ファイル保存を使う場合は Bot にも同じ設定が必要です。** systemd には端末の `export` が引き継がれません。以下は配布済みの v0.1.0 でも使える設定です。新規導入時もサービス作成前に実行できます。

```sh
sudo mkdir -p /etc/systemd/system/agy-bot.service.d
printf '%s\n' '[Service]' 'Environment=AGY_CLI_FORCE_FILE_TOKEN_STORAGE=true' |
  sudo tee /etc/systemd/system/agy-bot.service.d/file-storage.conf >/dev/null
sudo systemctl daemon-reload
if systemctl cat agy-bot.service >/dev/null 2>&1; then
  sudo systemctl restart agy-bot.service
fi
```

## 3. 最新版をダウンロードして起動する

サーバーで次のブロックをまとめて実行します。CPU を自動判定し、[GitHub Releases の最新版](https://github.com/AoSankaku/discord-agy-quota-sender/releases/latest) を `~/agy-bot` に配置します。`curl` が必要です。Go のインストールは不要です。

```sh
(
  set -eu
  cpu=$(uname -m)
  case "$cpu" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "未対応の CPU です ($cpu)" >&2; exit 1 ;;
  esac

  mkdir -p "$HOME/agy-bot"
  cd "$HOME/agy-bot"
  tmp=$(mktemp -d .download.XXXXXXXX)
  trap 'rm -rf "$tmp"' EXIT
  url=https://github.com/AoSankaku/discord-agy-quota-sender/releases/latest/download
  curl -fSL "$url/agy-bot-linux-$arch" -o "$tmp/agy-bot"
  chmod 700 "$tmp/agy-bot"
  if [ ! -e .env ]; then
    curl -fSL "$url/default.env.example" -o "$tmp/.env.example"
    install -m 600 "$tmp/.env.example" .env
  fi
  mv -f "$tmp/agy-bot" ./agy-bot
  echo "配置完了 ($arch)"
)
```

**更新する場合**も同じブロックを使えます。既存の `.env` と `state.json` は保持されます。「配置完了」が表示されたら、systemd で運用中の場合は `sudo systemctl restart agy-bot` で更新完了です。以下の初回設定は不要です。

<details>
<summary>ファイルを手動で転送する場合</summary>

`uname -m` が `x86_64` なら `agy-bot-linux-amd64`、`aarch64` または `arm64` なら `agy-bot-linux-arm64` を使います。該当ファイルと設定例（`default.env.example` を `.env.example` に変更）をホームディレクトリに転送してから次を実行します。

```sh
mkdir -p "$HOME/agy-bot"
cd "$HOME/agy-bot"
case "$(uname -m)" in
  x86_64) install -m 700 "$HOME/agy-bot-linux-amd64" agy-bot ;;
  aarch64|arm64) install -m 700 "$HOME/agy-bot-linux-arm64" agy-bot ;;
  *) echo "未対応の CPU です" ;;
esac
test -e .env || install -m 600 "$HOME/.env.example" .env
```

</details>

初回は配置が完了したら設定ファイルを開きます。

```sh
cd "$HOME/agy-bot" && nano .env
```

`DISCORD_BOT_TOKEN` にトークン本体、`DISCORD_CHANNEL_ID` にチャンネル ID、`AGY_PATH` に先ほどの絶対パスを入力します。`~` は使わないでください。nano は Ctrl+O → Enter → Ctrl+X で保存して終了します。

| 任意設定 | 初期値 | 意味 |
| --- | --- | --- |
| ALLOWED_USER_IDS | 空欄 | 全員が操作可能。制限する場合は `123456789012345678,234567890123456789` の形式 |
| AGY_PATH | agy | 公式 CLI のパス。systemd では絶対パス推奨 |
| AGY_CLI_FORCE_FILE_TOKEN_STORAGE | 未指定 | `true` で agy のファイル保存を使用。v0.1.0 では .env から渡せないため、上記の systemd 設定を使用 |
| CACHE_TTL_SECONDS | 60 | 取得成功からキャッシュを使う秒数。1 以上の整数 |
| AUTO_REFRESH_SECONDS | 300 | 自動取得の間隔（秒）。0 で自動取得を停止 |
| BOT_LANGUAGE | ja | 共有パネルと応答の言語。英語は `en` |

環境変数は同名の .env 設定より優先されます。まず手動で起動します。

```sh
cd "$HOME/agy-bot" && ./agy-bot
```

Discord に残枠が表示され、端末に `Gateway connected` が出たらボタンを試し、**Ctrl+C で停止**してから次に進みます。

## 4. 自動起動を設定する

同じユーザーのまま、次のブロックをまとめて実行します。`$(id -un)` と `$HOME` は実行時に置き換わります。

```sh
sudo tee /etc/systemd/system/agy-bot.service >/dev/null <<EOF
[Unit]
Description=Antigravity Discord quota bot
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
User=$(id -un)
Environment="HOME=$HOME"
Environment="PATH=$HOME/.local/bin:/usr/local/bin:/usr/bin:/bin"
WorkingDirectory=$HOME/agy-bot
ExecStart=$HOME/agy-bot/agy-bot
Restart=on-failure
RestartSec=15
UMask=0077
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
sudo systemctl daemon-reload
sudo systemctl enable --now agy-bot.service
sudo systemctl status agy-bot.service --no-pager
```

`active (running)` なら SSH を閉じても動き続けます。

## 使い方とトラブル対応

- **🔄 更新** は有効なキャッシュを再表示します。最終取得は実際に取得した時刻です。**⚡ 強制更新** はキャッシュを無視します。全員共通で前回の強制更新開始から30秒間は再実行できません。処理中の操作には本人だけに通知します。
- 自動取得はキャッシュを使わず、強制更新の30秒制限には影響しません。手動更新と重なった場合はその回の自動取得をスキップします。
- 週次枠では Discord の相対時刻に加え、取得時点の残り時間を「3日と5時間」のように表示します。24時間未満は時間と分、1分未満は相対時刻のみです。括弧内の値は次の取得まで変わりません。5時間枠は相対時刻のみです。時刻不明は CLI が有効なリセット時刻を返さなかった場合です。
- 設定変更後は `sudo systemctl restart agy-bot`、ログは `sudo journalctl -u agy-bot -n 30 --no-pager`、停止と自動起動解除は `sudo systemctl disable --now agy-bot` です。
- 認証・取得エラーでは同じユーザーで `agy usage --json` を確認し、必要なら再ログインします。15秒でタイムアウトします。標準エラーは解析しないため、失敗理由を絞れない場合があります。
- パネルを削除したらサービスを再起動してください。実行ファイルの隣の `state.json` にチャンネル別のメッセージ ID を保存します。更新時もこのファイルを残し、同時に複数起動しないでください。ファイルを失うと再投稿されます。破損時はサービスを止め、既存パネルの ID を使って `{"チャンネルID":"メッセージID"}` に修復します。
- Discord エラー 50013 は投稿先の権限を確認してください。操作受信は Gateway、応答・投稿・編集は [Discord の HTTPS API](https://docs.discord.com/developers/interactions/receiving-and-responding) を使います。受信ポートの開放は不要です。Google との通信や認証は公式 CLI が担当します。

## 配布ファイルを作る人向け

### GitHub Releases に公開する

公開したいコミットで新しいバージョンタグを作り、GitHub に push します。以下の `v1.2.3` は例です。実際のバージョンに置き換えてください。

```sh
git tag v1.2.3
git push origin v1.2.3
```

[Release ワークフロー](https://github.com/AoSankaku/discord-agy-quota-sender/actions/workflows/release.yml) がテストとビルドを実行し、成功すると Linux 用の `agy-bot-linux-amd64`、`agy-bot-linux-arm64` と `.env.example`（配布名 `default.env.example`）を公開します。追加のトークン設定は不要です。

通常版は `vX.Y.Z` 形式です。`v1.2.3-rc.1` のように末尾にハイフンと識別子を付けるとプレリリースになり、上記の最新版ダウンロードコマンドの対象から外れます。

### 手元でビルドする

Go 1.26 以上と GNU Make を用意し、リポジトリのルートで `make build` を実行します（Linux、macOS などの POSIX シェル）。片方だけなら `make amd64` または `make arm64`。配布するのは `dist/` 内の対象バイナリと `.env.example` です。個人の `.env` と `state.json` は渡さないでください。
