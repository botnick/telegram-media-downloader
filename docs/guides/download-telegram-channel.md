---
title: "Download all videos from a Telegram channel"
description: "How to download every video, photo and file from a Telegram channel or group, including private ones and old posts, with a free self-hosted web dashboard. No 20 MB bot limit."
parent: "Guides"
nav_order: 1
alternates:
  en: /guides/download-telegram-channel.html
  th: /th/download-telegram-channel/
howto:
  - name: Install the server
    text: Start the Docker image (or the single Go binary), open port 3000, choose a dashboard password and paste the apiId and apiHash from my.telegram.org.
    anchor: 1-install-5-minutes
  - name: Sign in with your Telegram account
    text: In Settings, Telegram Accounts, add an account by scanning the QR code with the Telegram app.
    anchor: 2-sign-in-with-your-telegram-account
  - name: Add the channel
    text: In Chats, pick the channel and turn on downloading; choose media types, topics and senders.
    anchor: 3-add-the-channel
  - name: Download the old posts
    text: Open the chat and press Backfill to queue every file in the history or a date range.
    anchor: 4-download-the-old-posts-backfill
  - name: Keep new posts coming
    text: Press Start so every new post in the enabled chats is downloaded within seconds.
    anchor: 5-keep-new-posts-coming-live-monitor
---

# Download all videos and files from a Telegram channel

Telegram Media Downloader saves the media of whole channels and groups to your
own disk: **old posts** (history backfill) and **new posts as they arrive**
(live monitor). It signs in as your own Telegram account, so it works for
**private channels, groups and DMs** you can read, and it is not limited to the
20 MB file size of Telegram bots: files up to Telegram's own 2 GB / 4 GB
(Premium) limit download in parallel parts.

{: .note }
Only download content you have the right to keep. The app uses your account,
so it can read exactly what you can read in Telegram, nothing more.

## 1. Install (5 minutes)

With Docker:

```sh
mkdir telegram-media-downloader && cd telegram-media-downloader
mkdir -p data
curl -fsSLO https://raw.githubusercontent.com/botnick/telegram-media-downloader/main/docker-compose.yml
docker compose up -d
```

Open `http://<your-server>:3000`, choose a dashboard password, and paste the
`apiId` / `apiHash` from [my.telegram.org](https://my.telegram.org). No Docker?
Download one binary for Linux, Windows or macOS, or use Scoop on Windows; see
[Install and deploy](../DEPLOY.md).

## 2. Sign in with your Telegram account

**Settings → Telegram Accounts → Add**, then scan the **QR code** with the
Telegram app (or use phone number and code). You can add several accounts;
downloads are spread across them.

## 3. Add the channel

**Chats** lists every channel, group and private chat of your account. Pick the
channel and turn on downloading. Per chat you choose:

- media types: videos, photos, files, audio, voice, GIFs, stickers;
- forum topics to include or skip, with an optional folder per topic;
- which senders to keep (whitelist / blacklist);
- the maximum video and image size (Settings → Downloads).

Not in your chat list? Paste a public `t.me/name` link, an invite link or a
message link in **Chats → Add**.

## 4. Download the old posts (backfill)

Open the chat and press **Backfill**. It walks the whole history, newest to
oldest, or a date range you set, and queues every matching file. It resumes after
a restart and skips files you already have, also when the same file was
forwarded to several chats.

## 5. Keep new posts coming (live monitor)

Press **Start** in the header. From now on every new post in the chats you
enabled is downloaded within seconds. The queue page shows speed, ETA and
failures; failed files retry automatically.

## Just one post?

Paste a message link (`https://t.me/channel/1234` or
`https://t.me/c/123456/789`) in **Download from link**. Stories work too.

## Where do the files go?

`data/downloads/<chat name>/` by default, with real file names. The
**Library** shows them as a gallery with video seek previews, search, and
duplicate detection; the files are ordinary files you can copy anywhere.
Already downloaded a channel with another tool?
[Import the folder](../CONFIGURATION.md#import-an-existing-collection) so it is
never downloaded again.

## Related

- [Back up Telegram channels, groups and chats](backup-telegram.md)
- [Choosing a Telegram downloader](choosing-a-telegram-downloader.md)
- [All features](../FEATURES.md) · [Troubleshooting](../TROUBLESHOOTING.md)
