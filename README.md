# Antigravity 残枠 Discord Bot

Discord のチャンネルに固定の操作パネルを1件置き、サーバーでログインした **1アカウントの残枠** を共有します。起動時とボタン操作時だけ公式 CLI の `agy usage --json` を実行します。定期実行はありません。

## 1. Discord を準備する

1. [Developer Portal](https://discord.com/developers/applications) で New Application を作り、Bot → Reset Token でトークンを控えます。トークンはパスワードと同じように扱ってください。
2. Installation の Guild Install で `bot` を選び、View Channels、Send Messages、Embed Links を許可します。インストールリンクからサーバーに追加し、投稿先のテキストチャンネルでも3つの権限を確認します。特権インテントは不要です。Interactions Endpoint URL は空欄にします。
3. Discord のユーザー設定 → 詳細設定 → 開発者モードをオンにし、チャンネルを右クリックして ID をコピーします。操作を制限する場合はユーザーの ID もコピーします。

**残枠を見せる相手はチャンネルの閲覧権限で制限してください。** `ALLOWED_USER_IDS` はボタン操作だけを制限します。

## 2. サーバーでログインする

以下は systemd が使える Linux 用です。Bot を動かす一般ユーザーで SSH ログインし、[Google 公式の手順](https://antigravity.google/docs/install/?tab=cli) で Antigravity CLI をインストールします。[usage 対応版](https://antigravity.google/docs/cli/commands/usage/)（1.5.22 以降）を使ってください。

```sh
agy login --no-browser
```

表示された URL を手元のブラウザで開き、Google アカウントでログインします。表示された認証コードを SSH の画面に貼り付けて Enter を押します。URL やコードを他の人に送らないでください。

```sh
agy login --status
agy usage --json
command -v agy
uname -m
```

JSON が表示されたら準備完了です。Gemini API キーでのログインには対応していません。最後の2行で表示された agy の絶対パスと CPU 名を控えます。

## 3. ファイルを置いて起動する

`x86_64` なら `agy-bot-linux-amd64`、`aarch64` なら `agy-bot-linux-arm64` を使います。配布された該当ファイルと `.env.example` をホームディレクトリに転送してから次を実行します。Go のインストールは不要です。

```sh
mkdir -p "$HOME/agy-bot"
cd "$HOME/agy-bot"
case "$(uname -m)" in
  x86_64) install -m 700 "$HOME/agy-bot-linux-amd64" agy-bot ;;
  aarch64|arm64) install -m 700 "$HOME/agy-bot-linux-arm64" agy-bot ;;
  *) echo "未対応の CPU です" ;;
esac
test -e .env || install -m 600 "$HOME/.env.example" .env
nano .env
```

`DISCORD_BOT_TOKEN` にトークン本体、`DISCORD_CHANNEL_ID` にチャンネル ID、`AGY_PATH` に先ほどの絶対パスを入力します。`~` は使わないでください。nano は Ctrl+O → Enter → Ctrl+X で保存して終了します。

| 任意設定 | 初期値 | 意味 |
| --- | --- | --- |
| ALLOWED_USER_IDS | 空欄 | 全員が操作可能。制限する場合は `123456789012345678,234567890123456789` の形式 |
| AGY_PATH | agy | 公式 CLI のパス。systemd では絶対パス推奨 |
| CACHE_TTL_SECONDS | 60 | 取得成功からキャッシュを使う秒数。1 以上の整数 |
| BOT_LANGUAGE | ja | 共有パネルと応答の言語。英語は `en` |

環境変数は同名の .env 設定より優先されます。まず手動で起動します。

```sh
./agy-bot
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
- モデルグループ内で共有する週次枠と5時間枠を別々に表示します。時刻不明は CLI が有効なリセット時刻を返さなかった場合です。表示は取得時点の値なので、リセット後は更新してください。
- 設定変更後は `sudo systemctl restart agy-bot`、ログは `sudo journalctl -u agy-bot -n 30 --no-pager`、停止と自動起動解除は `sudo systemctl disable --now agy-bot` です。
- 認証・取得エラーでは同じユーザーで `agy usage --json` を確認し、必要なら再ログインします。15秒でタイムアウトします。標準エラーは解析しないため、失敗理由を絞れない場合があります。
- パネルを削除したらサービスを再起動してください。実行ファイルの隣の `state.json` にチャンネル別のメッセージ ID を保存します。更新時もこのファイルを残し、同時に複数起動しないでください。ファイルを失うと再投稿されます。破損時はサービスを止め、既存パネルの ID を使って `{"チャンネルID":"メッセージID"}` に修復します。
- Discord エラー 50013 は投稿先の権限を確認してください。操作受信は Gateway、応答・投稿・編集は [Discord の HTTPS API](https://docs.discord.com/developers/interactions/receiving-and-responding) を使います。受信ポートの開放は不要です。Google との通信や認証は公式 CLI が担当します。

## 配布ファイルを作る人向け

Go 1.26 以上と GNU Make を用意し、リポジトリのルートで `make build` を実行します（Linux、macOS などの POSIX シェル）。片方だけなら `make amd64` または `make arm64`。配布するのは `dist/` 内の対象バイナリと `.env.example` です。個人の `.env` と `state.json` は渡さないでください。
