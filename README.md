<p align="center">
  <a href="https://github.com/botnick/telegram-media-downloader/releases/latest"><img src="https://img.shields.io/github/v/release/botnick/telegram-media-downloader?label=Version&color=blue&style=for-the-badge" alt="Latest release"></a>
  <img src="https://img.shields.io/badge/License-MIT-green?style=for-the-badge" alt="MIT License">
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.26">
  <a href="https://github.com/botnick/telegram-media-downloader/pkgs/container/telegram-media-downloader"><img src="https://img.shields.io/badge/Docker-ghcr.io-2496ED?style=for-the-badge&logo=docker&logoColor=white" alt="Docker image on ghcr.io"></a>
  <a href="https://github.com/botnick/telegram-media-downloader/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/botnick/telegram-media-downloader/ci.yml?branch=main&label=CI&style=for-the-badge" alt="CI status"></a>
</p>

<h1 align="center">Telegram Media Downloader</h1>

<p align="center">
  <b>Self-hosted Telegram media downloader with a web dashboard.</b><br>
  Download and archive photos, videos, files, voice messages and Stories from Telegram channels, groups and chats<br>
  you belong to, with your own account. One Go binary or Docker image. No bot and no cloud service needed.
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> &bull;
  <a href="#features">Features</a> &bull;
  <a href="#dashboard">Dashboard</a> &bull;
  <a href="#faq">FAQ</a> &bull;
  <a href="https://botnick.github.io/telegram-media-downloader/">Website</a> &bull;
  <a href="https://botnick.github.io/telegram-media-downloader/th/">ภาษาไทย</a> &bull;
  <a href="docs/README.md">Docs</a>
</p>

> **3.x is a native Go server.** Node.js is gone: one `tgdl-server` binary
> (or the Docker image) runs everything. 2.x installs upgrade in place with the
> same image, port, data folder and logins, and since 3.4 the 2.x background
> features are back too: auto-forward, self-destructing media, disk rotation,
> Google Drive and Dropbox backups and seekbar previews. The check for adult
> content and face recognition are built into the server and need no container.
> See [Upgrading from 2.x](docs/UPGRADING.md).

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/library-light.webp">
    <img src="docs/screenshots/library.webp" alt="Library: every downloaded photo and video, grouped by date, with the chat list on the left" width="100%">
  </picture>
</p>

## Why this tool?

| Problem | What it does |
|---------|--------------|
| Bots only see chats they were added to, with file-size limits | Signs in as **your account** over MTProto and saves media from the chats you can read |
| No easy way to archive a whole channel | **History backfill** that survives restarts, plus a **realtime monitor** |
| The same video forwarded everywhere | **Skips duplicates before downloading**, then confirms by SHA-256 |
| Files scattered across devices | **Web dashboard and PWA** in the browser of any device in your network |
| Sharing files with someone without an account | **Signed links** to a file or a whole album, with an expiry if you like, which you can revoke |
| Copying new media to another chat or topic | **Auto-forward** through a durable queue that survives restarts and respects FloodWaits |
| Keeping a copy somewhere else | **Backups** to a local disk, S3, SFTP, FTP/FTPS, Google Drive or Dropbox, optionally encrypted |

## Quick start

You need a Telegram `apiId` and `apiHash` from [my.telegram.org](https://my.telegram.org).

### Docker (recommended)

```bash
mkdir telegram-media-downloader && cd telegram-media-downloader
mkdir -p data
curl -fsSLO https://raw.githubusercontent.com/botnick/telegram-media-downloader/main/docker-compose.yml
docker compose up -d
```

Set the first dashboard password from a private file containing one line
(at least 8 characters), then delete the file:

```bash
docker compose exec -T -u node telegram-downloader tgdl-server setup --password-stdin < /path/to/password-file
```

Open `http://localhost:3000` and:

1. **Sign in** with that password.
2. **Settings → Telegram API**: paste `apiId` and `apiHash`.
3. **Settings → Accounts → Add Account**: phone and login code, or scan a QR code from the Telegram app; then the 2FA password if the account has one.
4. **Chats**: turn on monitoring for a chat and press **Start engine** at the top, run a backfill for older posts, or paste a `t.me/` link.

The image is multi-arch (amd64, arm64). Synology users can start from
[`docker-compose.synology.yml`](docker-compose.synology.yml). Unraid users can install it from **Apps** (Community
Applications): search for *telegram-media-downloader*.

### Native binary (no Docker)

Download `tgdl-server-v<version>-<os>-<arch>.tar.gz` for Linux, Windows or
macOS from the [latest release](https://github.com/botnick/telegram-media-downloader/releases/latest),
then:

```bash
tar -xzf tgdl-server-v*-linux-amd64.tar.gz
TGDL_DATA_DIR=./data ./tgdl-server
```

On the same machine, `http://localhost:3000` shows the setup form for the
first password. Install ffmpeg for thumbnails and video previews.

On Windows, [Scoop](https://scoop.sh) installs and updates it, keeping your
data across updates ([details](docs/DEPLOY.md#windows-with-scoop)):

```powershell
scoop bucket add tgdl https://github.com/botnick/telegram-media-downloader
scoop install tgdl/tgdl-server
```

Prefer a git checkout? `./runner.sh` (Windows: `run_safe.bat`) downloads and
verifies the matching release for you. Details, systemd and reverse-proxy
examples: [Install and deploy](docs/DEPLOY.md).

## Features

**Downloading**
- Realtime monitor for channels, groups, forum topics and private chats, with
  per-chat filters for media types and topics
- Monitor that restarts itself after errors, with a per-minute watchdog
- History backfill (pull older, catch up, rescan, from the first message, optional date window) that
  resumes after a restart
- Pick from Telegram: look through a chat before downloading, tick what you
  want, with everything you already have marked; most liked posts first if you
  like. Videos, songs and voice messages play there before you download them
- Rules per chat: words that must or must not be there, file types, size and
  length; download only at the hours you choose
- Info files and subtitles beside the videos for a media server (off at first;
  tried with Jellyfin, not yet with Kodi and Emby, which read the same files)
- File names of your own from date, caption, chat and more, also for the files
  you already have
- Send a post, a link or a file to your own bot and it is in your library;
  write a word to it and it sends you the files that match
- A button on posts in Telegram Web (extension or userscript), the share menu of
  Android, and a plugin for exteraGram and AyuGram (not yet tried in the real apps)
- `t.me/` message links, Telegram Stories and self-destructing (TTL) media
- Auto-forward new files to Saved Messages, channels, chats and forum topics,
  several destinations per chat, through a durable queue that survives
  restarts, waits out FloodWaits and never resends an uncertain delivery on
  its own
- Direct forwarding without downloading, protected copies and custom
  captions
- Several Telegram accounts; pin each chat to the account that reads it
- SOCKS5, SOCKS4, HTTP and MTProxy proxies
- Adaptive parallel downloads (scale between a minimum and maximum with the
  queue), FloodWait protection, retries and a live bandwidth limit
- Unsent messages: see what people take back in the chats of your accounts while
  the server runs; everything else is forgotten after two days (off at first)
- Deleted on Telegram: files whose post is gone in one place, with a notice if
  you want one
- Rescue mode: keep only media whose source message was deleted; the rest is
  removed from your server again after 48 hours
- Optional folders per forum topic (`Group/Topic/images`), globally or per chat

**Library**
- On this day: photos, videos and messages from this date in earlier years, and
  a jump to any month
- Year in review: how much of the library is from a year, by month, chat and kind; press a number to see the files
- Duplicates skipped by Telegram media identity, confirmed by SHA-256, plus a
  duplicate finder with bulk delete that also finds the same photo or video in
  another size or quality
- Gallery with thumbnails, search, pins, bulk delete and ZIP download
- **Speech to text** and **text in pictures**, built in and computed on your
  own server without a graphics card: search what is said and what is shown,
  Thai included, with captions over the video. Both can misread
- **Search by picture**: describe a photo or a moment in a video, or ask for more
  like one; you get the closest files, which can be wrong ones
- **People**: photos of one person together, on your own server; give them a name
  and search for it
- Albums, hashtags and search by caption; continue watching on another device
- **Automations**: put new files into an album, pin, forward or delete them, or
  get a message, by chat, kind, size, words, person or what a picture shows
- Video player with seekbar hover previews; a copy is made with
  ffmpeg of videos your browser cannot show
- Music player that goes on while you browse: queue, shuffle, sleep timer, lyrics
  if the file has them
- Signed links to a file or a whole album, with an expiry if you like
- Separate tab for deleted or inaccessible chats; leave dead chats in bulk
- Edited messages keep their earlier text
- Message archive (per chat): save the text of every message, read the chat
  offline as a conversation, search it and export to HTML or JSON
- Import chats from a Telegram Desktop export (HTML or JSON), or a folder another
  app downloaded: files matched to their messages are not downloaded again
- Installable PWA, dark and light theme, English, Thai, Indonesian and Simplified Chinese

**Operations**
- One-click update from the dashboard (Docker + bundled watchtower), with a
  verified database snapshot first, or scheduled automatic updates
- Backups to local disk, S3-compatible storage, SFTP, FTP/FTPS, Google Drive
  and Dropbox, with encrypted archives and offline restore
- Trash with Undo: files you delete can be brought back for 30 days, with their
  albums, captions and texts
- Archive locations: move older files to an external drive or NAS folder
  and keep them in the library, verified by SHA-256
- Whole-app backup and restore in the dashboard: one encrypted file with the
  database, settings and Telegram accounts
- Cluster mode: pair instances, browse each other's files, cross-peer
  duplicate sweep
- Optional disk rotation (deletes the oldest downloads over a size cap),
  periodic integrity sweep, file verification, recovery tools
- Processing history of every download attempt and forward (30 days)
- Your own Telegram bot warns you about problems and sends a daily summary; new
  files, problems and the summary can also go to Discord, ntfy, Jellyfin, Home
  Assistant or another address that takes JSON
- Prometheus `/metrics`; `FFMPEG_HWACCEL` hardware decoding for thumbnails

**Security**
- Fail-closed: nothing is reachable until a password is set
- scrypt password hashes, `HttpOnly` + `SameSite=Strict` cookies revoked on
  the server, login limited to 10 attempts per 15 minutes
- Two-step sign-in with an authenticator app, and recovery codes
- Passkeys: sign in with a fingerprint, face, PIN or security key
- Open the dashboard inside Telegram, signed in with your Telegram account (off
  at first, needs an HTTPS address)
- A key of its own for each program, limited to what it needs
- Let someone see the files of chosen chats only, with a link of their own, until a day you choose
- Read-only guest password; Telegram sessions encrypted at rest
- Icons, fonts and viewers come from your own server, not from public sites
- CSP and security headers; `TRUST_PROXY` for reverse proxies

**AI (optional):** the check for adult content, face recognition, speech to text,
text in pictures and search by picture run on your server without a graphics card
(the last three download their models once). To ask your messages a question, sum up
a chat or translate it, connect a language model: one on your own server (a download of
2.9 or 5.2 GB), Ollama, or a cloud service with a free allowance, which then receives
the text. All of these can be wrong. See [Configuration](docs/CONFIGURATION.md#ai) and
[AI: faces, NSFW and previews](docs/AI.md).

## Dashboard

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/chats.webp" alt="Chats: pick which channels and groups to monitor"></td>
    <td width="50%"><img src="docs/screenshots/chat-details.webp" alt="Chat details: monitoring, backup completed, content filters, saved messages"></td>
  </tr>
  <tr>
    <td align="center"><b>Chats</b> — monitor channels, groups and DMs; see new content at a glance</td>
    <td align="center"><b>Chat details</b> — what to download, saved messages and forwarding, in one page</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/ask.webp" alt="A question about saved messages, its answer and the two messages it comes from"></td>
    <td><img src="docs/screenshots/catch-up.webp" alt="A summary of seven days of a chat, each point linked to its messages"></td>
  </tr>
  <tr>
    <td align="center"><b>Ask</b> — a question, answered from your saved messages by a model you connect</td>
    <td align="center"><b>Catch up</b> — a summary of a chat, with links so that you can check it</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/translate.webp" alt="A chat in Thai and English, read in Spanish"></td>
    <td><img src="docs/screenshots/bot-answers.webp" alt="Questions to the bot and its answers with links to the messages"></td>
  </tr>
  <tr>
    <td align="center"><b>Translate</b> — read a saved chat in your own language, the original one tap away</td>
    <td align="center"><b>Ask the bot a question</b> — the same answers, in Telegram</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/chat-summaries.webp" alt="Two messages of the bot that sum up a chat, in English and in Thai, with links to the messages"></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><b>Summaries of chats</b> — once a day from your bot, in your language, with links to what was said</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/search-by-picture.webp" alt="The search a road through the forest and the photos it finds"></td>
    <td><img src="docs/screenshots/more-like-this.webp" alt="Photos that show the same kind of thing as one of them"></td>
  </tr>
  <tr>
    <td align="center"><b>Search by picture</b> — describe a photo and get the closest ones</td>
    <td align="center"><b>More like this</b> — other files that show the same kind of thing</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/nsfw-review.webp" alt="NSFW review: how many files were checked, their scores in five groups and the files of one group"></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><b>Check for adult content</b> — a score to look at before you delete; built in, and no picture leaves your server</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/faces.webp" alt="People found in a library: portraits of Frederick Douglass and Abraham Lincoln, each put together"></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><b>People</b> — photos of one person put together on your own server; mistakes can be corrected</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/pick-from-telegram.webp" alt="Pick from Telegram: thumbnails of a chat with several ticked for download"></td>
    <td><img src="docs/screenshots/text-viewer.webp" alt="A screenshot of a chat with its words listed beside it"></td>
  </tr>
  <tr>
    <td align="center"><b>Pick from Telegram</b> — look first, download only what you tick</td>
    <td align="center"><b>Text in pictures</b> — find a photo or video by the words in it</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/ask-the-bot.webp" alt="A word sent to the bot, its answer with nine numbered pictures, and the chosen file"></td>
    <td><img src="docs/screenshots/telegram-bot.webp" alt="Settings of the Telegram bot: chat, dashboard address and alerts"></td>
  </tr>
  <tr>
    <td align="center"><b>Ask your bot</b> — write a word, press a number, get the file</td>
    <td align="center"><b>Telegram bot</b> — finds, saves and warns, in your private chat</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/telegram-app.webp" alt="The Library button in the chat with the bot, and the library opened by it"></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><b>Inside Telegram</b> — a button of your bot opens the dashboard (needs an HTTPS address)</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/music-player.webp" alt="Player with cover, lyrics that follow the song and the queue"></td>
    <td><img src="docs/screenshots/music-bar.webp" alt="Audio of a chat with the player bar below it"></td>
  </tr>
  <tr>
    <td align="center"><b>Music player</b> — title, artist, cover and lyrics, if the file has them</td>
    <td align="center"><b>Plays on</b> — browse, open photos, change pages</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/automations.webp" alt="Four automations: an album, forwarding, a message and tidying up"></td>
    <td><img src="docs/screenshots/automation-edit.webp" alt="Form of an automation: which files, and what to do"></td>
  </tr>
  <tr>
    <td align="center"><b>Automations</b> — collect, forward, tell you, or tidy up</td>
    <td align="center"><b>You decide</b> — by chat, kind, size and words, and you see what fits</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/people-albums.webp" alt="Page of albums with the people who have a name"></td>
    <td><img src="docs/screenshots/automation-picture.webp" alt="Form of an automation: a person and a description of the picture"></td>
  </tr>
  <tr>
    <td align="center"><b>People in the library</b> — find them by name, alone or with what the picture shows</td>
    <td align="center"><b>Automations that look</b> — collect or forward pictures by who and what is in them</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/webhooks.webp" alt="Settings with Discord, ntfy, Jellyfin and Home Assistant connected"></td>
    <td><img src="docs/screenshots/deleted-on-telegram.webp" alt="Files whose posts were deleted on Telegram"></td>
  </tr>
  <tr>
    <td align="center"><b>Tell other apps</b> — Discord, ntfy, Jellyfin, Home Assistant and others</td>
    <td align="center"><b>Deleted on Telegram</b> — the post is gone, the file is still here</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/continue-watching.webp" alt="Library with a row of videos that were not finished"></td>
    <td><img src="docs/screenshots/albums.webp" alt="Albums and hashtags"></td>
  </tr>
  <tr>
    <td align="center"><b>Continue watching</b> — go on where you stopped, on another device too</td>
    <td align="center"><b>Albums and hashtags</b> — a file can be in many, nothing is copied</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/unsent.webp" alt="Messages that people took back, with who, where and when"></td>
    <td><img src="docs/screenshots/unsent-settings.webp" alt="Settings for keeping unsent messages"></td>
  </tr>
  <tr>
    <td align="center"><b>Unsent messages</b> — what people took back, in the chats of your accounts</td>
    <td align="center"><b>You choose</b> — which chats, how long, and whether your bot tells you</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/most-liked.webp" alt="The most liked of the newest thousand posts of a chat, each with its number of reactions"></td>
    <td><img src="docs/screenshots/most-liked-library.webp" alt="The library sorted by reactions"></td>
  </tr>
  <tr>
    <td align="center"><b>The best of a chat</b> — most liked first, before you download</td>
    <td align="center"><b>Most liked</b> — the same order for what you already have</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/on-this-day.webp" alt="Photos, videos and messages of this day in earlier years"></td>
    <td><img src="docs/screenshots/timeline.webp" alt="Every month of the library with its number of files"></td>
  </tr>
  <tr>
    <td align="center"><b>On this day</b> — what was posted on this date in earlier years</td>
    <td align="center"><b>Go to a month</b> — in the library, a chat, an album or a search</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/year.webp" alt="The files of 2026 by month, chat and kind"></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><b>Year in review</b> — every month, chat and kind opens its files</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/playable-copy.webp" alt="The viewer making a playable copy of an old video, at 44 percent"></td>
    <td><img src="docs/screenshots/playable-copy-done.webp" alt="The same video playing"></td>
  </tr>
  <tr>
    <td align="center"><b>Videos your browser cannot show</b> — the server makes a copy of old MPEG-4, AVI and HEVC</td>
    <td align="center"><b>When the copy is ready</b> — it plays, and the original is untouched</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/play-from-telegram.webp" alt="A video of a chat playing in the dashboard before it is downloaded"></td>
    <td><img src="docs/screenshots/play-music-from-telegram.webp" alt="The songs of a chat, each with a play button"></td>
  </tr>
  <tr>
    <td align="center"><b>Play from Telegram</b> — watch first, download only if it is worth it</td>
    <td align="center"><b>Listen first</b> — songs and voice messages too</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/shared-album.webp" alt="The page a link to an album opens: photos, videos and a button to download all"></td>
    <td><img src="docs/screenshots/share-album.webp" alt="Making a link to an album with an expiry, a password and a note"></td>
  </tr>
  <tr>
    <td align="center"><b>Shared album</b> — what others see: no account, no app, no Telegram</td>
    <td align="center"><b>Share an album</b> — one link, with an expiry and a password if you like</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/telegram-export.webp" alt="The chats found in a Telegram Desktop export, with messages, files and years"></td>
    <td><img src="docs/screenshots/telegram-export-chat.webp" alt="An imported chat as a conversation with photos"></td>
  </tr>
  <tr>
    <td align="center"><b>Telegram Desktop export</b> — bring in old chats, even ones that are gone</td>
    <td align="center"><b>Read them here</b> — search, ask and translate like any other chat</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/look-alikes.webp" alt="Photos that look alike, grouped, with the best one marked"></td>
    <td><img src="docs/screenshots/file-names.webp" alt="File names built from date and caption, shown on real files"></td>
  </tr>
  <tr>
    <td align="center"><b>Look-alikes</b> — the same picture in other sizes; keep the best one</td>
    <td align="center"><b>File names</b> — your own form, for new and existing files</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/screenshots/jellyfin.webp" alt="A video from Telegram in Jellyfin with its caption, date, hashtags and chat"></td>
  </tr>
  <tr>
    <td colspan="2" align="center"><b>In your media server</b> — caption, date, chat and subtitles, here in Jellyfin</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/browser-and-apps.webp" alt="Settings for the browser button, phones and connections"></td>
    <td><img src="docs/screenshots/two-step.webp" alt="Setting up two-step sign-in with a QR code"></td>
  </tr>
  <tr>
    <td align="center"><b>Browser and apps</b> — a button in Telegram Web, sharing from a phone, keys for programs</td>
    <td align="center"><b>Two-step sign-in</b> — a code from your phone after the password</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/trash.webp" alt="The trash with three files selected and the Restore button"></td>
    <td><img src="docs/screenshots/text-in-pictures.webp" alt="Settings for finding pictures by the words in them"></td>
  </tr>
  <tr>
    <td align="center"><b>Trash</b> — deleted files come back with their albums, captions and texts</td>
    <td align="center"><b>Text in pictures</b> — find a photo or video by the words in it</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/conversation.webp" alt="Saved conversation: messages with their photos and replies, read offline"></td>
    <td><img src="docs/screenshots/backfill.webp" alt="Backfill options: pull older, catch up, rescan or start from the first message"></td>
  </tr>
  <tr>
    <td align="center"><b>Saved conversation</b> — read, search and export a chat offline, with its media in place</td>
    <td align="center"><b>Backfill</b> — older posts, catch up, rescan, or from the very first message</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/queue.webp" alt="Download queue with live progress, speed, ETA and priorities"></td>
    <td><img src="docs/screenshots/forward-queue.webp" alt="Forward queue with pending, failed and forwarded jobs"></td>
  </tr>
  <tr>
    <td align="center"><b>Queue</b> — live progress and speed; filters, priorities and download order</td>
    <td align="center"><b>Forward queue</b> — survives restarts, waits out FloodWaits, retries what failed</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/forward.webp" alt="Auto-forward: custom caption, find and replace, and routes between forum topics"></td>
    <td><img src="docs/screenshots/history.webp" alt="Processing history: every download attempt with its result"></td>
  </tr>
  <tr>
    <td align="center"><b>Auto-forward</b> — custom captions, find and replace, topic-to-topic routes</td>
    <td align="center"><b>Processing history</b> — what happened to each download in the last 30 days, with filters and retry</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/chat-folders.webp" alt="Dashboard settings: start page, new content badges and chat folders"></td>
    <td><img src="docs/screenshots/backup.webp" alt="Backup page: whole-app backup and archive locations"></td>
  </tr>
  <tr>
    <td align="center"><b>Chat folders</b> — group chats your way and choose how new content is counted</td>
    <td align="center"><b>Backup and archive</b> — one-file app backup; move old files to a drive or NAS</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/file-menu.webp" alt="Menu on a gallery file: show in conversation, open in Telegram, verify, download again"></td>
    <td><img src="docs/screenshots/viewer.webp" alt="Full-screen media viewer"></td>
  </tr>
  <tr>
    <td align="center"><b>File menu</b> — jump to the message, open in Telegram, verify or download again</td>
    <td align="center"><b>Viewer</b> — swipe / arrow keys, pin, share link, download</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/palette.webp" alt="Go-anywhere palette (Ctrl+K)"></td>
    <td><img src="docs/screenshots/tools.webp" alt="Tools: library health, backup and sync, system"></td>
  </tr>
  <tr>
    <td align="center"><b>Ctrl+K</b> — jump to any page, tool, setting or chat</td>
    <td align="center"><b>Tools</b> — duplicates, thumbnails, backups, cluster, maintenance</td>
  </tr>
</table>

<p align="center">
  <img src="docs/screenshots/mobile-library.webp" alt="Library on a phone" width="19%">
  <img src="docs/screenshots/mobile-conversation.webp" alt="Saved conversation on a phone" width="19%">
  <img src="docs/screenshots/mobile-viewer.webp" alt="Viewer on a phone" width="19%">
  <img src="docs/screenshots/mobile-queue.webp" alt="Queue on a phone" width="19%">
  <img src="docs/screenshots/mobile-chats-light.webp" alt="Chats on a phone, light theme" width="19%">
</p>
<p align="center"><sub>The same dashboard on a phone, in dark or light theme. Screenshots use generated demo images and fictional chat names.</sub></p>

## How it works

```mermaid
flowchart LR
    browser[Browser / PWA] <-- HTTP + WebSocket --> server[tgdl-server]
    server <-- MTProto via gotd --> telegram[(Telegram)]
    server --> queue[Durable queue]
    queue --> files[(downloads/)]
    server <--> db[(SQLite)]
    server -- thumbnails, previews --> ffmpeg[ffmpeg]
    server -. optional .-> sidecars[tgdl-faces / tgdl-nsfw containers]
```

`tgdl-server` is a single Go program. It serves the embedded dashboard, owns
the SQLite database and the Telegram connections, and runs downloads, dedup,
backups and maintenance. Downloads are written to a `.part` file and published
atomically, so an interrupted transfer does not leave half a file in the library.
More in [Architecture](docs/ARCHITECTURE.md).

## Updating

- **In the dashboard (Docker):** Settings → Tools → System → Updates → **Install update**.
- **Automatically (Docker):** `WATCHTOWER_HTTP_API_PERIODIC_POLLS=true` in `.env` updates all containers on a schedule (default daily 04:00), without the database snapshot the button makes first.
- **Docker, by hand:** `docker compose pull && docker compose up -d`
- **Native:** replace the binary, or `git pull` and restart `./runner.sh`.

Migrations run automatically. Coming from 2.x: nothing to change, see
[Upgrading from 2.x](docs/UPGRADING.md).

## Configuration

Settings live in the dashboard and are stored in SQLite. Environment
variables cover start-up only:

| Variable | Default | Purpose |
|----------|---------|---------|
| `TGDL_PORT` | `3000` | Host port in `docker-compose.yml` |
| `TGDL_DATA_DIR` | `/app/data` (Docker), `./data` (launchers) | Data folder (required for a bare binary) |
| `TGDL_DOWNLOADS_DIR` | `<data>/downloads` | Keep media on another disk |
| `TRUST_PROXY` | `1` in Compose | Reverse-proxy trust |
| `TGDL_SECURE_COOKIES` | `0` | Set `1` behind HTTPS |
| `TGDL_BIND_HOST` | all interfaces | Listen address, e.g. `127.0.0.1` |

Full list: [Configuration](docs/CONFIGURATION.md).

```text
data/
├── db.sqlite          # settings, catalog, jobs, sessions
├── secret.key         # BACK THIS UP: decrypts the Telegram sessions
├── sessions/native/   # encrypted Telegram logins
├── downloads/<chat>/  # your media
├── thumbs/            # generated thumbnails
├── seekbar/           # video preview sprites
├── playable/          # copies of videos a browser cannot show (10 GB at most)
├── speech/ …          # models of features you switched on
└── backups/           # database snapshots (incl. pre-update)
```

## FAQ

### How do I download all media from a Telegram channel?

Add your Telegram account (Settings → Accounts), open **Chats**, pick the
channel and start a **backfill**. Choose how many messages to read, or 0 for
all of them. The queue shows each file with progress, speed and ETA. Turn on
monitoring for that chat, with the engine started, to keep the archive current.

### Can it download from private channels and groups?

Yes, if the Telegram account you sign in with is a member. The tool acts as
that account over the Telegram user API (MTProto), so it reads what you can
read in the Telegram app.

### How is this different from a Telegram bot?

Bots use the Bot API, which limits file sizes and only sees chats the bot was
added to. This tool logs in as your user account through MTProto, so it has no
bot-style file-size cap and sees your own chats.

### Is my Telegram session safe?

Sessions are encrypted at rest in `data/sessions/`, with the key in
`data/secret.key`. Nothing is sent to a service run by this project. The
dashboard fails closed: without a password nobody gets in. Put it behind HTTPS
if you expose it, and back up `secret.key`. See [SECURITY.md](SECURITY.md).

### Will my account get banned?

It uses the normal user API like a Telegram app, but heavy automated
downloading always carries some risk. Failed downloads retry with growing
delays; keep parallel downloads and the bandwidth limit moderate, and avoid
running many accounts from one IP. Telegram's FloodWait limits are respected
automatically: short waits are slept through and long ones pause only that
account. No tool can promise zero risk.

### Does it run on a Raspberry Pi or a Synology NAS?

Yes. The Docker image is built for amd64 and arm64, and release binaries also
cover 32-bit ARM (`linux-arm`). Synology has its own compose file. See
[Install and deploy](docs/DEPLOY.md).

### Can I download Stories or single messages?

Yes. Look up a user's Stories by username and pick what to save, or paste
`t.me/...` message links (channel, group, forum topic and private links).

### Do I need Node.js?

No. Since 3.0 the server is a single Go binary. `npm start` and PM2 still work
for old setups; they only call the launcher, which downloads that binary.

### Where are the files stored, and can I back them up?

Under `data/downloads/<chat>/`, or `TGDL_DOWNLOADS_DIR` on another disk.
Backups go to a local folder, S3-compatible storage (AWS, R2, B2, Wasabi,
MinIO), SFTP, FTP/FTPS, Google Drive or Dropbox, with optional encryption and
an offline restore command. Settings → Tools → Backup & sync → Backup → **Whole-app backup**
downloads the database, settings and Telegram accounts as one encrypted file
and restores it from the dashboard. See
[Backup](docs/BACKUP.md).

## ภาษาไทย

**Telegram Media Downloader** คือโปรแกรมโหลดรูป วิดีโอ และไฟล์จากช่อง กลุ่ม และแชต Telegram
ฟรีและโอเพนซอร์ส ติดตั้งบนเครื่องหรือ NAS ของคุณเองด้วย Docker หรือไฟล์ Go ไฟล์เดียว
ล็อกอินด้วยบัญชี Telegram ของคุณ จึงโหลดจากช่องส่วนตัวที่เป็นสมาชิกได้ เฝ้าแชตแบบเรียลไทม์
ดึงข้อความย้อนหลังทั้งช่อง ข้ามไฟล์ซ้ำ และสำรองข้อมูลไป S3, Google Drive หรือ Dropbox ได้
ส่งต่อไฟล์ใหม่ไปหลายแชตหรือหลาย topic ผ่านคิวที่ไม่หายเมื่อรีสตาร์ท
แยกโฟลเดอร์ตาม topic ได้ เก็บข้อความแชตไว้อ่านและค้นหาแบบออฟไลน์ และนำเข้าไฟล์เก่าที่เคยโหลดด้วยโปรแกรมอื่นโดยไม่ต้องโหลดซ้ำ
เลือกดูไฟล์ในแชตก่อนโหลด ค้นจากคำพูดในวิดีโอหรือคำในรูป แยกรูปตามใบหน้า และตั้งงานอัตโนมัติได้
หน้าเว็บจัดการมีภาษาไทย อ่านต่อที่[หน้าเว็บภาษาไทย](https://botnick.github.io/telegram-media-downloader/th/)

## Documentation

| Page | Contents |
|------|----------|
| [Guides](docs/guides/index.md) | Download a whole channel, back up Telegram, compare downloaders |
| [Install and deploy](docs/DEPLOY.md) | Docker, release binaries, systemd, reverse proxy, updating |
| [Upgrading from 2.x](docs/UPGRADING.md) | What carries over, what changed, rolling back |
| [Configuration](docs/CONFIGURATION.md) | Dashboard settings, environment variables, data folder |
| [Features](docs/FEATURES.md) | What 3.x does and what is still missing |
| [Backup](docs/BACKUP.md) | Local, S3, SFTP, FTP/FTPS, Google Drive, Dropbox, encryption, restore |
| [Cluster mode](docs/CLUSTER.md) | Pairing several instances |
| [Forward queue](docs/GO-FORWARD-QUEUE.md) | Auto-forward jobs, retries, FloodWait, restart recovery |
| [Small hosts](docs/LOW-MEMORY-BUILDS.md) | Raspberry Pi and other 1 GiB hosts, building the image with little memory |
| [AI: faces, NSFW and previews](docs/AI.md) | Seekbar previews, NSFW review and face recognition |
| [API reference](docs/API.md) | HTTP and WebSocket endpoints |
| [Troubleshooting](docs/TROUBLESHOOTING.md) | Common problems and fixes |
| [Architecture](docs/ARCHITECTURE.md) | How the server is built |
| [Changelog](CHANGELOG.md) | Release notes |

The docs are also published as a searchable site at
[botnick.github.io/telegram-media-downloader](https://botnick.github.io/telegram-media-downloader/),
and [`llms.txt`](llms.txt) gives AI assistants a curated index.

## Contributing

```bash
make build   # core-service/tgdl-server
make test    # Go tests
make check   # gofmt, go vet, race tests
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## Acknowledgements

Thanks to **Zacky Achmad ([@zckyachmd](https://github.com/zckyachmd))** for
the forwarding work in 3.5.0: the durable forward queue, FloodWait
protection, forum topic routes, processing history and the Indonesian
translation, and for the small-host build and Raspberry Pi guidance in 3.5.1.

Thanks to **[@eason102](https://github.com/eason102)** for Safari and iOS
playback of HEVC downloads and GPU seekbar previews with VA-API in 3.5.2.

Thanks to **[@sampotter123](https://github.com/sampotter123)** for asking
for QR-code sign-in (3.6.0), for the careful diagnosis of the chat-list
failure fixed in 3.7.1, and for archive locations (3.8.0), forum-topic
folders (3.9.0), the message archive (3.10.0), importing an
existing collection (3.11.0), chat names, folder names and keeping the
computer awake (3.14.0), the diagnosis of the frozen Queue page fixed in
3.14.1, download order, priorities and queue filters (3.15.0), and the Windows
notification-area icon and startup settings file (3.16.0), the Windows
data-folder fix (3.18.0) and the dashboard start page, chat folders, new-chat
defaults and conversation navigation (3.19.0), and consistent chat headers,
media navigation from conversations and message links (3.20.0), and the
Queue toolbar flicker report (3.20.1), and download recovery, backfill
options, Telegram actions on files and new-content badges (3.21.0), and
conversations that open where you stopped reading (3.74.0), archiving by itself (3.75.0) and servers that share the work (3.76.0). Thanks to
[@Eternal998](https://github.com/Eternal998) for downloading from channel comments (3.17.0), and to [@M2MTek](https://github.com/M2MTek)
for automatic backfill retries (3.18.0), and to [@jwzong](https://github.com/jwzong) for
tracing the failed downloads on NAS storage (3.20.2), and to
[@kyseong00](https://github.com/kyseong00) for the connection-failure report and logs (3.21.1).

Thanks to **[@M2MTek](https://github.com/M2MTek)** for asking for copied
forum topics when forwarding (3.13.0).

Thanks to **[@chengnas](https://github.com/chengnas)** for the Simplified
Chinese translation of the dashboard in 3.7.1, and for reporting that the
maximum video size was not enforced (fixed in 3.11.1) and that the
queue's cancel dialog had two identical buttons (fixed in 3.11.2), and for
contributing per-chat exceptions to the size limits (3.12.0).

Thanks to **[@vibe-coder-swaroop](https://github.com/vibe-coder-swaroop)** for
fixing Google Drive backups that deleted good uploads (3.14.2).

## License

[MIT](LICENSE). Not affiliated with Telegram. Uses the MTProto user API via
[gotd](https://gotd.dev/).
