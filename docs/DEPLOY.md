---
title: "Install and deploy"
description: "Install Telegram Media Downloader with Docker Compose, a release binary or from source; set the first password, run behind a reverse proxy, and update."
nav_order: 2
---

# Install and deploy

Telegram Media Downloader is one `tgdl-server` process with the dashboard
embedded in the binary. For thumbnails, previews, copies of videos and speech to
text it calls ffmpeg; without it the rest still works. Pick one of these ways to run it:

| Option | Best for | Needs |
|---|---|---|
| [Docker Compose](#docker-compose) | Servers, NAS, most people | Docker with Compose |
| [Release binary](#release-binary) | A plain Linux, Windows or macOS machine | ffmpeg |
| [Scoop](#windows-with-scoop) | Windows, installed and updated by Scoop | Scoop (ffmpeg optional) |
| [From a git checkout](#from-a-git-checkout) | Upgraded 2.x checkouts, PM2 users | ffmpeg; Go only to build yourself |

All of them need a Telegram `apiId` and `apiHash` from
[my.telegram.org](https://my.telegram.org), which you paste into the dashboard
after the first sign-in.

## Docker Compose

```sh
mkdir telegram-media-downloader && cd telegram-media-downloader
mkdir -p data
curl -fsSLO https://raw.githubusercontent.com/botnick/telegram-media-downloader/main/docker-compose.yml
docker compose up -d
docker compose logs -f telegram-downloader
```

What you get:

- `telegram-downloader` runs the multi-arch image
  `ghcr.io/botnick/telegram-media-downloader:latest` (linux/amd64 and
  linux/arm64) on port `3000`. All state lives in `./data`, mounted at
  `/app/data`. Change the host port with `TGDL_PORT` in `.env`.
- `autoheal` restarts the container if `/health` stops answering.
- `watchtower` updates the containers carrying its label (itself
  included) when you press **Install update**, or automatically on a schedule
  when `WATCHTOWER_HTTP_API_PERIODIC_POLLS=true` is set in `.env`. It has no
  published port.

The entrypoint starts as root only to fix ownership of the data folder and to
join the group of a passed-through `/dev/dri`, then runs the server as the
unprivileged `node` user (uid 1000, as in 2.x). Both the image and the Compose
file allow 60 seconds for a clean shutdown.

Optional settings go in a `.env` file next to `docker-compose.yml`; start from
[`.env.example`](https://github.com/botnick/telegram-media-downloader/blob/main/.env.example)
and see [Configuration](CONFIGURATION.md). Only the variables named under
`environment:` in `docker-compose.yml` reach the container. For others, such as
`FFMPEG_HWACCEL`, `TGDL_METRICS_TOKEN` or `FACES_SERVICE_URL`, add a line there.

**Unraid:** install it from **Apps** (Community Applications): search for
*telegram-media-downloader* and click **Install**. The template is also in
[`unraid/telegram-media-downloader.xml`](https://github.com/botnick/telegram-media-downloader/blob/main/unraid/telegram-media-downloader.xml).
Media goes to `/mnt/user/media/telegram` by default. The app runs as
`nobody:users` (`PUID` 99, `PGID` 100), so its files open from your shares;
change both under *Show more settings*.

**Synology:** download `docker-compose.synology.yml` instead, adjust the data
volume paths (one in the app, one in `watchtower`), and start it the same way (Container Manager project or
`docker compose -f docker-compose.synology.yml up -d`). It passes the graphics
chip through; on a NAS without `/dev/dri`, delete the `devices:` lines.

To build the image from source, replace the `image:` and `pull_policy:` lines
in `docker-compose.yml` with `build: .` inside a git checkout.

### Optional AI sidecars

Seekbar previews, NSFW review and face recognition need nothing extra. To score
NSFW pictures with a larger model or a graphics card instead, both compose files
contain a commented `tgdl-nsfw` service: uncomment it and the `volumes:` block at
the end of the file, set `TGDL_NSFW_SIDECAR_URL=http://tgdl-nsfw:8012` in `.env`,
and run `docker compose up -d`. A `tgdl-faces` service for face recognition is not
in the files; [AI](AI.md#with-the-tgdl-faces-container) has the lines to add, and
the tokens and GPU images.

## First dashboard password

For safety, the first password can only be set from the machine itself.

- **Same machine, no Docker:** open `http://localhost:3000` and use the setup
  form.
- **Docker or a remote server:** put the password on one line in a private
  file (8 characters minimum, readable only by you) and run:

```sh
docker compose exec -T -u node telegram-downloader tgdl-server setup --password-stdin < /path/to/password-file
# Without Docker, next to the running server:
PORT=3000 ./tgdl-server setup --password-stdin < /path/to/password-file
```

Delete the file afterwards and sign in at `http://<host>:3000`. The command
talks to the running server over loopback. It never accepts a password as an
argument and cannot replace an existing password; change the password later
from the dashboard.

Then:

1. **Settings → Telegram API**: paste `apiId` and `apiHash`.
2. **Settings → Accounts → Add Account**: phone number and login code, or *Sign in with a QR code instead* and scan it from the Telegram app (Settings → Devices → Link Desktop Device); then the 2FA password if the account has one.
3. **Chats**: turn on monitoring for a chat and press **Start engine** at the top,
   run a backfill for older posts, or paste a `t.me/` link.

## Release binary

Each [release](https://github.com/botnick/telegram-media-downloader/releases/latest)
has `tgdl-server-v<version>-<os>-<arch>.tar.gz` archives for Linux (amd64,
arm64, arm, 386), Windows (amd64, arm64) and macOS (amd64, arm64), plus a
`SHA256SUMS` file.

```sh
VERSION=3.75.0
curl -fsSLO https://github.com/botnick/telegram-media-downloader/releases/download/v$VERSION/tgdl-server-v$VERSION-linux-amd64.tar.gz
curl -fsSLO https://github.com/botnick/telegram-media-downloader/releases/download/v$VERSION/SHA256SUMS
sha256sum --ignore-missing -c SHA256SUMS
tar -xzf tgdl-server-v$VERSION-linux-amd64.tar.gz
TGDL_DATA_DIR=./data PORT=3000 ./tgdl-server
```

Install ffmpeg from your package manager for thumbnails, or point
`FFMPEG_PATH` at it. `./tgdl-server help` lists the commands (`setup`,
`config`, `autostart`, `--tray`, `backup-restore`, `backup-decrypt`, `backup-oauth`,
`speech-server`, `version`).

### Windows with Scoop

On Windows, [Scoop](https://scoop.sh) installs and updates the release
binary. This repository is the Scoop bucket:

```powershell
scoop bucket add tgdl https://github.com/botnick/telegram-media-downloader
scoop install tgdl/tgdl-server
scoop install ffmpeg        # optional: thumbnails and video previews
tgdl-server                 # in a NEW terminal; then open http://localhost:3000
```

Open a new terminal after the first install so it sees `TGDL_DATA_DIR`.

- **Updating:** `scoop update tgdl-server` (or `scoop update *`) replaces
  only the program.
- **Where the data lives:** the manifest sets `TGDL_DATA_DIR` to
  `~\scoop\persist\tgdl-server\data` (settings, database, Telegram
  sessions and downloads). Updates and `scoop uninstall tgdl-server` leave
  it in place; only `scoop uninstall --purge` removes it.
- **Moving from a manual install:** set `TGDL_DATA_DIR` to your existing
  data folder instead, or copy that folder to the path above before the
  first start.
- **Other settings:** `PORT`, `TGDL_BIND_HOST` and the other variables in
  [Configuration](CONFIGURATION.md#environment-variables) work as usual.
  To keep them without a launcher script, use the
  [startup settings file](CONFIGURATION.md#startup-settings-file):
  `tgdl-server config set PORT=3100`. It is kept in `%APPDATA%`, so it
  survives updates.
- **In the background:** start **tgdl-server (tray)** from the Start menu,
  or `tgdl-server --tray`. The console window is hidden and an icon next to
  the clock shows the status and opens the dashboard, folders and log; tick
  **Start with Windows** in its menu to start it at sign-in
  ([details](CONFIGURATION.md#windows-notification-area-icon)). A service
  wrapper such as NSSM still works for running without anyone signed in.
- **Manifest:** `bucket/tgdl-server.json` is updated after each release
  (`scripts/update-scoop.py <version>`). Scoop may take a few minutes to see
  a new version.

### systemd

```ini
[Unit]
Description=Telegram Media Downloader
After=network-online.target
Wants=network-online.target

[Service]
User=tgdl
Group=tgdl
Environment=TGDL_DATA_DIR=/var/lib/telegram-media-downloader
Environment=PORT=3000
ExecStart=/opt/telegram-media-downloader/tgdl-server
Restart=on-failure
RestartSec=5
TimeoutStopSec=60

[Install]
WantedBy=multi-user.target
```

## From a git checkout

```sh
git clone https://github.com/botnick/telegram-media-downloader.git
cd telegram-media-downloader
./runner.sh            # Windows: run_safe.bat (or watchdog.ps1)
```

When `core-service/tgdl-server` is missing or older than the checkout, the
launcher downloads the matching release archive, verifies it against
`SHA256SUMS` and installs it, so no Go toolchain is needed. Data goes to
`./data` unless `TGDL_DATA_DIR` is set. `npm start` and
`pm2 start ecosystem.config.cjs` call the same launcher (they only need the
`node` command for the small wrapper script).

The launchers do not restart a crashed server; use systemd, PM2 or the Windows
task scheduler for that. Set `TGDL_SERVER_BIN` to run your own build.

### Build from source

Needs Go 1.26.

```sh
make build             # writes core-service/tgdl-server
./runner.sh            # or: TGDL_DATA_DIR=./data core-service/tgdl-server
```

## Reverse proxy and HTTPS

Put a reverse proxy in front when the dashboard is reachable from outside
your network. Forward the WebSocket upgrade headers and set:

- `TGDL_SECURE_COOKIES=1` once the dashboard is served over HTTPS;
- `TRUST_PROXY` to match your proxy (the Compose file uses `1`, one hop);
- `TGDL_BIND_HOST=127.0.0.1` for a native install with the proxy on the same
  host, so the port is not reachable directly.

Caddy:

```text
tgdl.example.com {
    reverse_proxy 127.0.0.1:3000
}
```

nginx:

```nginx
server {
    listen 443 ssl;
    server_name tgdl.example.com;
    # ssl_certificate / ssl_certificate_key ...
    client_max_body_size 0;
    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 1h;
    }
}
```

## Updating

- **Dashboard (Docker):** Settings → Tools → System → Updates → **Install update**. It
  checks the database, saves a verified snapshot to
  `data/backups/db-pre-update-*.sqlite`, then asks watchtower to recreate the
  container.
- **Docker, automatically:** put `WATCHTOWER_HTTP_API_PERIODIC_POLLS=true` in
  `.env` (and optionally `WATCHTOWER_SCHEDULE`, a 6-field cron; default
  `0 0 4 * * *`, daily at 04:00), then `docker compose up -d`. The app,
  autoheal and watchtower itself are kept current; the download queue survives
  the restart and the monitor resumes on its own if it was running. This way makes
  no database snapshot first.
- **Docker, by hand:** `docker compose pull && docker compose up -d`
- **Release binary:** replace `tgdl-server` with the new one and restart. With
  Scoop: `scoop update tgdl-server`.
- **Git checkout:** `git pull`, then restart; the launcher fetches the
  matching binary.

The dashboard shows when a newer release is out (it checks GitHub releases).
Migrations are idempotent and run before `/health` reports ready.
Coming from 2.x? Read [Upgrading from 2.x](UPGRADING.md).
