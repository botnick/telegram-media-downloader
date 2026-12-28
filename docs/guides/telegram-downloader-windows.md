---
title: "Telegram downloader for Windows"
description: "Download Telegram videos, photos and files on Windows 10 and 11 with a free, open-source program: one tgdl-server.exe with a browser dashboard, installed by Scoop or by hand."
parent: "Guides"
nav_order: 5
---

# Telegram downloader for Windows

Telegram Media Downloader runs natively on **Windows 10 and 11** (x64 and
ARM64). It is one program, `tgdl-server.exe`; you use it from your browser at
`http://localhost:3000`, and other devices on your network (phone, tablet) can
use it too, if the Windows firewall lets them in.

## Install with Scoop (recommended)

[Scoop](https://scoop.sh) installs and updates it from PowerShell:

```powershell
scoop bucket add tgdl https://github.com/botnick/telegram-media-downloader
scoop install tgdl/tgdl-server
scoop install ffmpeg        # optional: thumbnails and video previews
tgdl-server                 # in a NEW terminal; then open http://localhost:3000
```

Update later with `scoop update tgdl-server`. Settings, the database and
downloads stay in `~\scoop\persist\tgdl-server\data`.

## Install by hand

1. Download `tgdl-server-v<version>-windows-amd64.tar.gz` (or `-arm64`) from the
   [latest release](https://github.com/botnick/telegram-media-downloader/releases/latest).
2. Extract it (Windows 11 opens `.tar.gz` in Explorer; on Windows 10 run
   `tar -xzf <file>` in PowerShell).
3. In that folder run:

   ```powershell
   $env:TGDL_DATA_DIR = "$PWD\data"; .\tgdl-server.exe
   ```

4. Open `http://localhost:3000`, set a password and paste your `apiId` /
   `apiHash` from [my.telegram.org](https://my.telegram.org).

## Then

[Sign in with a QR code and pick the channels to download](download-telegram-channel.md#2-sign-in-with-your-telegram-account).
To have it start by itself when you sign in to Windows, run `tgdl-server --tray` (with Scoop:
**tgdl-server (tray)** in the Start menu) and tick **Start with Windows** in the
menu of its [icon beside the clock](../CONFIGURATION.md#windows-notification-area-icon).
