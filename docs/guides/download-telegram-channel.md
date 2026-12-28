---
title: "Download all videos from a Telegram channel"
description: "How to download the videos, photos and files of a Telegram channel or group, including private ones and old posts, with a free self-hosted web dashboard. No 20 MB bot limit."
parent: "Guides"
nav_order: 1
alternates:
  en: /guides/download-telegram-channel.html
  th: /th/download-telegram-channel/
howto:
  - name: Install the server
    text: Start the Docker image (or the single Go binary), set a dashboard password on the server, open port 3000, sign in and paste the apiId and apiHash from my.telegram.org.
    anchor: 1-install-5-minutes
  - name: Sign in with your Telegram account
    text: In Settings, Telegram Accounts, add an account by scanning the QR code with the Telegram app.
    anchor: 2-sign-in-with-your-telegram-account
  - name: Add the channel
    text: In Chats, pick the channel and turn on monitoring; choose media types and topics.
    anchor: 3-add-the-channel
  - name: Download the old posts
    text: Open the chat and press Backfill to queue every file in the history or a date range.
    anchor: 4-download-the-old-posts-backfill
  - name: Keep new posts coming
    text: Press Start engine so that new posts in the monitored chats are downloaded as they arrive.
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
so it can read what you can read in Telegram, nothing more.

## 1. Install (5 minutes)

With Docker:

```sh
mkdir telegram-media-downloader && cd telegram-media-downloader
mkdir -p data
curl -fsSLO https://raw.githubusercontent.com/botnick/telegram-media-downloader/main/docker-compose.yml
docker compose up -d
# first password, from a private file with one line (delete it afterwards):
docker compose exec -T -u node telegram-downloader \
  tgdl-server setup --password-stdin < password.txt
```

Open `http://<your-server>:3000`, sign in with that password, and under
**Settings → Telegram API** paste the `apiId` / `apiHash` from
[my.telegram.org](https://my.telegram.org). No Docker?
Download one binary for Linux, Windows or macOS, or use Scoop on Windows; see
[Install and deploy](../DEPLOY.md).

## 2. Sign in with your Telegram account

**Settings → Telegram Accounts → Add Account**, then scan the **QR code** with the
Telegram app (or use phone number and code). You can add several accounts
and choose for each chat which one reads it.

## 3. Add the channel

**Chats** lists every channel, group and private chat of your account. Pick the
channel and turn on **Monitoring**. Per chat you choose:

- media types: videos, photos, files, audio, voice, GIFs, stickers;
- forum topics to include or skip, with an optional folder per topic;
- [rules](../CONFIGURATION.md#download-rules): words, file types, size, length and
  number of reactions.

The largest video and image are set for all chats under **Settings → Downloads →
Size Limits**, where you can exempt single chats.

Not in your chat list? Paste a public `t.me/name` link, an invite link or a
message link in **Chats → Add chat or link**. To look before you download, open
the chat and choose **On Telegram**: tick the files you want.

## 4. Download the old posts (backfill)

Open the chat and press **Backfill**. It reads the last 100 messages unless
you choose more: a number, **All**, or a date range. It goes from the newest to the
oldest, or from the first message on, and queues the files that match. It resumes after
a restart and skips files you already have, also when the same file was
forwarded to several chats.

## 5. Keep new posts coming (live monitor)

Press **Start engine** in the header. From now on new posts in the chats you
monitor are downloaded as they arrive. The queue page shows speed, ETA and
failures; a failed file is tried again up to the number of attempts in the settings.

## Just one post?

Paste a message link (`https://t.me/channel/1234` or
`https://t.me/c/123456/789`) in **Download from Telegram Link** in the header.
**Download Telegram Stories** beside it lists the active Stories of a username.

## Where do the files go?

`data/downloads/<chat name>/` by default, named after the file on Telegram plus a
random code. [Names of your own form](../CONFIGURATION.md#file-names), with date and
caption for example, are a setting. The
**Library** shows them as a gallery with video seek previews, search, and
duplicate detection; the files are ordinary files you can copy anywhere.
Already downloaded a channel with another tool?
[Import the folder](../CONFIGURATION.md#import-an-existing-collection), so that
files matched to their messages are not downloaded again.

## Related

- [Back up Telegram channels, groups and chats](backup-telegram.md)
- [Choosing a Telegram downloader](choosing-a-telegram-downloader.md)
- [All features](../FEATURES.md) · [Troubleshooting](../TROUBLESHOOTING.md)
