---
title: "Features"
description: "What Telegram Media Downloader 3.x does: monitor, backfill, auto-forward, dedup, search in speech and pictures, automations, backups, cluster, and the remaining gaps."
nav_order: 5
has_children: true
---

# Features

Telegram Media Downloader signs in as **your own Telegram account** (MTProto,
through [gotd](https://gotd.dev/)), so it can save media from the channels,
groups, forum topics and private chats that account can read (not secret chats). Everything runs on
your machine in one `tgdl-server` process with the dashboard built in.

This page lists what the current release (3.77) does. Much of it is off until
you switch it on. Tools such as Faces or Backup are under **Settings → Tools**. Detailed guides:

| Guide | What it covers |
|---|---|
| [Configuration](CONFIGURATION.md) | How each feature is switched on, its settings and its limits |
| [Backup](BACKUP.md) | Local, S3, SFTP, FTP/FTPS, Google Drive and Dropbox destinations, encrypted archives, whole-app backup and restore in the dashboard, offline restore |
| [Cluster mode](CLUSTER.md) | Pairing several instances into one library |
| [Forward queue](GO-FORWARD-QUEUE.md) | How forwards are queued, retried, paced and recovered after a restart |
| [AI: faces, NSFW and previews](AI.md) | Seekbar previews, NSFW review and face recognition |
| [API reference](API.md) | HTTP and WebSocket endpoints of the dashboard |

## Downloading

- **Realtime monitor** for channels, supergroups, groups, forum topics and
  private chats. Turn it on per chat; it starts again after a restart if it was
  running before.
- **Self-healing monitor**: while monitoring is switched on, a monitor that
  stops on an error or a dropped connection restarts on its own (after 5 s,
  then 30 s, 1 min and every 5 min), and a watchdog checks every minute that
  it is still running. A channel whose missed updates are too old to replay
  is repaired in the background while the other chats keep downloading.
  Pressing **Stop all work** keeps it stopped.
- **Per-chat filters**: photos, videos, files, music, voice messages, GIFs and
  stickers; include or exclude forum topics. Filters by sender from 2.x still
  work, but have no form in the dashboard.
- **Rules per chat**: download only messages with certain words, skip others,
  choose file types, a size and a length. A test shows what the rules do with
  the last 200 messages before anything is downloaded. Older posts with few
  reactions can be skipped, too. See
  [Configuration](CONFIGURATION.md#download-rules).
- **Download hours**: let the queue work only at night, for example. Links you
  send yourself and files set to high priority still start at once.
- **[Info files for Jellyfin and Kodi](CONFIGURATION.md#info-files-for-jellyfin-and-kodi)** (optional):
  title, caption, date, chat, tags and subtitles beside each video. Off at
  first. Tried with Jellyfin; Kodi and Emby read the same files but were not
  tried.
- **[File names](CONFIGURATION.md#file-names) your way** (optional): date, caption,
  chat and more, with folders if you like; the files already here can be
  renamed too.
- **Folders per forum topic** (optional): save files from forum groups as
  `Group/Topic/images` or `Group/images/Topic`, globally or per chat; every
  download records its topic ID and name. See
  [Configuration](CONFIGURATION.md#folders-for-forum-topics).
- **History backfill**: pull older messages, catch up from the newest, or
  rescan, with a message limit (default 100, up to 50,000, or 0 for
  unlimited) and an optional date window (messages sent between two days).
  Jobs are saved in the database, survive restarts and can be
  cancelled. Backfill also works while the live monitor is off.
- **Pick from Telegram**: look through a chat's photos, videos and files as
  they are on Telegram, tick what you want and download it in one go. What the
  library already has is marked, also when it came from another chat. Search,
  jump to a date, hide what you have, or see the
  [most liked](CONFIGURATION.md#the-best-of-a-chat) of the newest thousand posts
  first. The chat need not be added first.
- **[Play from Telegram](CONFIGURATION.md#play-before-you-download)**: watch a
  video or listen to a song or voice message there without downloading it, and
  jump to any point, if your browser knows the format.
- **Telegram links**: paste `t.me/...` message links (channel, group, forum
  topic and private links) to download single messages. An album comes whole when
  it is saved through the bot, the browser button or a dropped link.
- **Stories**: list and download a user's Stories by username.
- **Self-destructing (TTL) media** jumps to the front of the queue so it is
  saved before it expires; its timer is stored with the download.
- **Auto-forward** (per chat, **Forward to** in the chat's page): new files
  go to one or more destinations, `me` (Saved Messages), a chat ID,
  `@username`, a `t.me` link or the "Telegram Downloader Storage" channel. A
  **Forward account** can be chosen per chat. Forwarding never holds up
  downloads. A destination that refuses posts is paused and checked again
  after 1 h, 6 h and 24 h. **Delete after forward** removes only the local
  copy, never anything on Telegram. Details in [Forward queue](GO-FORWARD-QUEUE.md)
  and [Configuration](CONFIGURATION.md#auto-forward).
  - **Durable forward queue**: jobs are saved in the database and survive
    restarts. The Queue page's Forward view shows each destination's state,
    with retry, retry all, reconcile and pause/resume. A failing job is tried
    5 times with growing gaps; 1–5 workers run with a minimum gap between starts.
  - **FloodWait protection**: a FloodWait closes a per-account gate that
    every forward worker respects and that persists across restarts; the job
    is retried after the wait instead of failing.
  - **Forum topics and several destinations**: routes from a source topic
    (or all topics) to a destination chat and topic, up to 100 per chat.
  - **Copy topics**: an all-topics route can copy the source's forum topics
    into the destination group, creating each topic by name on its first
    message and keeping every source topic paired with its copy.
  - **Direct forward**: Telegram's native forward is tried first, with an
    upload as fallback. The **direct scan route** forwards new and backfilled
    messages without downloading them, or forwards and downloads both.
  - **Protected copies** (no forwarding or saving in the destination) by
    default or per chat, and **custom captions** with variables and an
    optional find and replace (plain text or a regex), edited after a native
    forward.
  - **Uncertain deliveries are never resent automatically**: when Telegram's
    answer is lost, the job waits for an operator to confirm it was sent or
    to resend it knowingly. A job stopped before anything was sent goes back
    to the queue on its own.
  - **Forward download history** and manual forwards of library items use
    the same queue.
- **Several accounts**: add more than one Telegram account (phone and login
  code, or a QR code scanned from the Telegram app) and pin a chat to the
  account that should read it. A file is downloaded by the account that found it.
- **Proxies**: SOCKS5, SOCKS4, HTTP and MTProxy, used by sign-in, live updates
  and media downloads, with a built-in connection test.
- **Adaptive speed**: the number of files downloading at once starts at
  **Concurrent Downloads** (1–50) and, while the queue is long, grows by up to
  3 every `advanced.downloader.scalerIntervalSec` seconds (default 5) to
  `advanced.downloader.maxConcurrency` (default 20, at most 100). When the
  queue empties it shrinks toward `minConcurrency` (default 3). Set
  `maxConcurrency` equal to Concurrent Downloads for a fixed number. 1–20
  attempts per file and a shared bandwidth limit that applies immediately.
- **FloodWait protection**: every account's Telegram requests pass one flood
  gate and a request-rate limit. A wait of up to 60 s is slept through; a
  longer one pauses only that account's queue, reschedules the item without
  using up an attempt and drops the download concurrency to the minimum.
- **Durable queue**: downloads are written to a `.part` file and published
  atomically; queued work survives restarts. Pause, resume, retry or cancel any
  file, or the whole queue.
- **Rescue mode** (optional): keep new downloads for a retention window
  (48 hours by default) and keep for good only the ones whose source message
  was deleted on Telegram. The others are removed from your server, so it is not
  meant for a chat you want to back up.

## Duplicates and storage

- **Skip duplicates before downloading** by Telegram media identity, then
  confirm by SHA-256 after transfer. An identical forwarded copy is stored once.
- **Duplicate finder**: scan the library and bulk-delete the extra copies.
- **[Trash](CONFIGURATION.md#trash)**: deleted files stay 30 days (0 to 3650, your
  choice) and come back with their albums, pin, texts and faces. **Undo** shows
  right after deleting. The oldest go first when the disk runs short.
- **Look-alike finder**: the same photo or video saved again smaller, in worse
  quality or with a channel's name on it. It looks at pictures, so check a group
  before you delete. Compare the files, keep the best and
  delete the others; the pin and caption move to the kept file.
- **Media facts** (MIME type, size in pixels, duration, forward origin) are
  recorded for every download.
- **Split-disk installs**: keep media on another disk with
  `TGDL_DOWNLOADS_DIR` (see [Configuration](CONFIGURATION.md)).
- **Purge** one chat's files, or reset everything, from the dashboard.

## Chats

- Chat list and profile photos load without starting the monitor.
- **Deleted, restricted and inaccessible chats** have their own tab with
  Telegram's reason and a *Check again* button.
- **Leave dead chats in bulk** from one confirmed account, either keeping the
  downloaded files or deleting them with their history and settings. Chats
  already gone on Telegram count as left and are removed from the app.
- **Message archive** (per chat, off by default): saves the text of every
  message with senders, replies, forwards, topics and service messages,
  keeps messages deleted on Telegram and the texts from before an edit, and
  shows them as a conversation you
  can read offline, search and export to HTML or JSON. One search looks
  through the saved messages of every chat and the spoken words of their
  videos and voice messages.
- **[New-content badges](CONFIGURATION.md#new-content-badges)**: how much is new
  in each chat. A conversation opens at the first new message, and the number
  goes down as you scroll. Telegram's own read status is not touched.
- **Comments** of a channel: *Comments…* on the channel's page adds its
  discussion group, where Telegram keeps every comment, as a chat (joining
  it when needed). Live monitoring and backfills then download the files
  posted in comments under every post, skipping the channel's own posts
  that Telegram copies into the group.
- **Backup completed** (per chat): once a chat is fully backed up, mark it
  in its settings and nothing more is downloaded from it: monitoring turns
  off, running backfills stop, waiting downloads are cancelled, and new
  backfills, pasted links and retries are refused until you turn it off.
  Files, history and your Telegram membership stay. Completed chats move
  to a collapsed *Backup completed* section at the bottom of the sidebar.
- **[Import a Telegram Desktop export](CONFIGURATION.md#import-a-telegram-desktop-export)**:
  messages and files of chats you exported, even ones that are gone, become
  chats you can read, search and ask here. Both formats, JSON and web pages
  (HTML), can be read.
- **Import an existing collection**: match a folder of files downloaded
  earlier (by any app) to the chat's messages by message ID, name and size,
  review the uncertain ones, then copy, move, keep in place or register at
  an archive location. Imported files are recognised and not downloaded again.

## Dashboard

- Library with thumbnails, search in file names and captions, sorting by
  download, post date, reactions or size, type filters, pinning, bulk delete and bulk
  ZIP download.
- **[Unsent messages](CONFIGURATION.md#unsent-messages)**: keep only what people
  take back, with who and when, from the chats of your accounts, and a notice
  through your bot. The server must run and see a message before it is deleted;
  files up to 20 MB are kept. Off at first.
- **[On this day](CONFIGURATION.md#on-this-day-and-going-to-a-month)**: photos,
  videos and messages from this date in earlier years, and a calendar that takes
  you to any month.
- **[Year in review](CONFIGURATION.md#year-in-review)**: how much of the library is
  from a year, by month, chat and kind, the busiest day and the most liked. Press
  a number to see those files.
- **[Deleted on Telegram](CONFIGURATION.md#deleted-on-telegram)**: files whose post is gone from
  Telegram in one album, with a notice if you want one. Deletions while the
  server was off for days may be missing.
- Albums: put files together by hand, or save a search as an album that keeps
  itself up to date. Hashtags in captions are listed and open the same way.
- Continue watching: a video or long recording goes on from the same second in
  the other browsers you sign in with; the unfinished ones are listed above All
  Media. The place of a guest stays in their own browser.
- Full-screen viewer and video player. MP4 files that start slowly can be
  rewritten to start at once (Tools → Library health → Video faststart). Hover previews on the video scrub bar (seekbar
  sprites, built with ffmpeg in the server).
- **[Plugin for exteraGram and AyuGram](CONFIGURATION.md#browser-and-apps)**:
  *Save to my server* in the menu of a message on Android. It was not yet tried
  in the real apps.
- **[Videos a browser cannot show](CONFIGURATION.md#videos-a-browser-cannot-show)**
  (old MPEG-4, AVI, HEVC): the server makes a copy with ffmpeg that the browser
  can play. A long video can take a while. Copies use up to 10 GB; the original
  stays as it is.
- **Music player**: songs and voice messages play on while you browse, with a
  queue, shuffle, repeat, speed, a sleep timer, lyrics if the file has them, and
  the buttons on the lock screen and headphones where the browser supports them.
- **[Automations](CONFIGURATION.md#automations)**: put files that fit into an
  album, pin or forward them, get a message, or move them to the trash after
  some days. By chat, kind, size and words, also spoken ones, by who is in the
  picture and by what it shows. That last one is a trade: in a test with everyday
  photos the *Normal* setting was right for about 8 of 10 files it took and found
  about half of those that fit.
- Live queue with progress, speed and ETA.
- **[Share links](CONFIGURATION.md#sharing-an-album)**: signed links, which can
  expire and be revoked, that open without a login, to one file or to a whole album
  with a page of its own, *Download all* and an optional password. In shared
  albums, videos the visitor's browser cannot show are played from a copy.
- Installable **PWA** (needs HTTPS or `localhost`), dark and light theme, **English, Thai, Indonesian
  and Simplified Chinese**.
- **[Ask your bot](CONFIGURATION.md#asking-the-bot)**: write a word to your own
  bot and get the matching files from your library in Telegram, without opening a
  port. Files over 50 MB, more than a bot may send, come as links only.
- **[Send it to your bot](CONFIGURATION.md#saving-through-the-bot)**: forward a
  post, a t.me link or a file to your own bot and it is downloaded.
- **[Tell other apps](CONFIGURATION.md#tell-other-apps)**: new files, problems and a daily summary
  to Discord, ntfy, Jellyfin, Home Assistant, n8n or a script.
- **[Button in Telegram Web](CONFIGURATION.md#browser-and-apps)**: save a post to your server from the
  browser (extension or userscript), and from the share menu of Android. Chats
  with one person and old small groups have no address the button could use.
- **[Telegram alerts](CONFIGURATION.md#telegram-alerts)**: a message from your
  own bot when the disk is almost full, an account was signed out, monitoring
  is down or files could not be backed up, and a daily summary.
- Ctrl+K palette to jump to any page, setting or chat.

## AI (optional)

Details and setup: [AI: faces, NSFW and previews](AI.md) and the pages linked
below. All of it can be wrong: look before you delete or rely on it.

- **[Speech to text](CONFIGURATION.md#speech-to-text)**: text of videos and
  voice messages beside the player, as captions on the video, in the search and as subtitles. The
  built-in engine needs no graphics card and sends no sound anywhere; it
  downloads its models once (57 or 247 MB). How good the text is depends on the
  language and the recording. It can
  also run [on a faster computer](CONFIGURATION.md#speech-engine-on-another-computer)
  that several dashboards share. Any other server or cloud service with the
  OpenAI transcription API works too.
- **[AI](CONFIGURATION.md#ai)**: ask your saved messages and files a question
  and get an answer with links to where it comes from, catch up on a chat you
  missed, or read chats, messages and captions in one of 36 languages. This needs
  a language model: one that runs on your server (a download of 2.9 or 5.2 GB, about
  4 or 6.5 GB of memory), your own Ollama, or a service with a free allowance
  (Google, OpenRouter, Groq, Z.ai, Cloudflare), which then receives the text. The
  Telegram bot answers questions, too, and sums up the chats you choose every day.
  Answers can be wrong, so follow the links.
- **[Search by picture](CONFIGURATION.md#search-by-picture)**: describe a photo
  or a moment in a video in your own language, or open one and ask for more like
  it. You get the closest files, not proven ones. Built in, a download of 286 MB, no
  graphics card, no picture leaves the server.
- **[Text in pictures](CONFIGURATION.md#text-in-pictures)**: find photos and
  videos by the words in them, Thai included: signs, screenshots, memes and
  captions. Built in, a download of 12 or 94 MB, no graphics card, no picture
  leaves the server. Handwriting and small print are often misread.
- **Seekbar previews** built in the server, automatically after each video
  download (on by default) and from Tools → Library health → Seekbar previews.
- **[NSFW scanning and review](AI.md#nsfw-review)**, built in, no graphics card,
  no picture leaves the server: scan, auto-check of new downloads, review tiers,
  bulk delete and whitelist, hash blocklist. The score can miss or be mistaken.
- **[Face recognition](AI.md#face-recognition)**, built in, no graphics card, no
  picture leaves the server: scan, background
  detection of new downloads, people clustering with names kept. Search finds
  people by name, and everybody with a name has a place on the page of albums.
  Faces from the side, of children, or in photos many years apart can fail.
- **Hardware decoding** for thumbnails and previews with `FFMPEG_HWACCEL`
  (`vaapi`, `qsv`, `cuda`, …), falling back to the CPU.

## Backups and cluster

- [Backups](BACKUP.md) to a local disk, S3-compatible storage, SFTP, FTP/FTPS,
  Google Drive and Dropbox, as a continuous mirror or scheduled snapshots,
  optionally encrypted, with an offline restore command.
  `tgdl-server backup-oauth gdrive|dropbox` gets a refresh token on a headless
  server.
- [Whole-app backup and restore](BACKUP.md#whole-app-backup-and-restore) from
  the dashboard: one encrypted file with the database, settings and Telegram
  accounts (no media), restored with a verified, crash-safe swap at the next
  start.
- [Archive locations](BACKUP.md#archive-locations): move files to an external
  drive or NAS folder with a verified copy. They stay in the library with an
  *Archived* badge, are never downloaded again, and keep their entries while
  the drive is unplugged. Files can go there by themselves some days after the
  download, with one rule for all chats or a chat's own.
- [Cluster mode](CLUSTER.md): pair instances, browse and stream each other's
  files, peer thumbnails, and a cross-peer duplicate sweep with conflict
  resolution (Tools → Backup & sync → Cluster).

## Maintenance

- **One-click update** (Docker): checks the database, saves a verified
  snapshot to `data/backups/`, then asks the bundled watchtower service to
  recreate the container (Tools → System → Updates). The dashboard shows when a
  newer release is out.
- **Automatic updates** (Docker): with `WATCHTOWER_HTTP_API_PERIODIC_POLLS=true`
  in `.env`, watchtower updates the whole stack on a schedule
  (`WATCHTOWER_SCHEDULE`, default daily 04:00), without the database snapshot the
  button makes first. See [Deploy](DEPLOY.md#updating).
- Verify files and re-index from disk (Tools → Library health → Duplicates),
  thumbnail rebuild, the server log as it is written, and a recovery page for
  downloads that lost their chat or account.
- Database: look for damage and give free space back (Tools → System →
  Recovery). On-demand database snapshot through the [API](API.md).
- **Chat names** (Tools → Recovery): ask Telegram again for the name and
  photo of every chat, with progress and the chats that could not be named.
  A chat list Telegram cannot page to its end no longer stops it: chats
  missing from the lists are asked for one by one. Optionally takes the new
  names of chats renamed on Telegram.
- **Folder names** (Tools → Recovery): move a chat's files from folders
  named after its ID or an old name into the folder named after the chat,
  where new downloads go. A preview lists what moves; media-type and topic
  folders stay, files are never overwritten, folders other chats use are
  left alone, archived files move on their drive, and downloads pause while
  files move.
- **Keep the computer awake** (Settings → Download): no system sleep while
  jobs run, or while the server runs. See
  [Configuration](CONFIGURATION.md#keep-the-computer-awake).
- **Disk rotation**: with **Settings → Auto-rotate when full** on
  (`diskManagement.enabled`), every `diskManagement.sweepIntervalMin` minutes
  (default 10) the server compares the library size with `maxTotalSize` and,
  above it, **deletes the oldest downloads, files included,** until the
  library fits again, at most `advanced.diskRotator.maxDeletesPerSweep`
  (5000) per sweep. Pinned and rescued items, files still being downloaded and
  files outside the downloads folder are never deleted; a file shared by
  several downloads stays until its last one goes. The size is the sum of the
  catalog's file sizes plus the [trash](CONFIGURATION.md#trash), which is
  emptied before any file of the library goes; it is not free disk space. Status:
  `GET /api/maintenance/disk-rotator/status`. Leave it off unless you want
  old media to be removed.
- **Integrity sweep**: 30 s after start and then every
  `advanced.integrity.intervalMin` minutes (at least 60), rows whose file is
  missing or empty are dropped and wrong file sizes corrected. It never
  deletes files, and skips pruning when the downloads folder is unreadable or
  more than half of the library looks missing (an unmounted disk); Verify
  files still prunes on request.
- **Processing history** (Tools → System → Logs): every download attempt with
  its outcome, duplicate skips, the forward result and local cleanup, with
  totals and a per-chat filter. Kept for 30 days and at most 200,000
  attempts.
- **Prometheus metrics** at `/metrics`: loaded accounts, active downloads,
  queue size, workers and process memory (`TGDL_METRICS_TOKEN` protects it).
- Sign out every browser at once (Settings → Dashboard security → *Sign out
  everywhere*).

## Security

- Fail-closed dashboard: nothing is reachable until a password is set.
- scrypt password hashing; `HttpOnly`, `SameSite=Strict` session cookies
  that are revoked on the server; login is limited to 10 attempts per
  15 minutes per client.
- [Connections](CONFIGURATION.md#browser-and-apps): a key for each program, limited to saving, looking
  or everything but settings; removable one by one.
- [Two-step sign-in](CONFIGURATION.md#two-step-sign-in): a code from an authenticator app after the
  password, with ten recovery codes.
- [Passkeys](CONFIGURATION.md#passkeys): sign in with a fingerprint, face, PIN or security key.
- [The dashboard inside Telegram](CONFIGURATION.md#the-dashboard-inside-telegram): a button of your bot opens it, signed in with your Telegram account. Off at
  first; it needs an HTTPS address.
- Optional read-only **guest** password; changes are admin-only.
- **[People](CONFIGURATION.md#people)** who see the files of chosen chats only, each with a link of
  their own, with or without downloading, until a day you choose.
- Telegram sessions encrypted at rest with a key in `data/secret.key`.
- The dashboard loads nothing from other sites: icons, fonts and viewers come
  from your server, so its pages also work without internet access. (A font you
  choose under Settings → Appearance comes from Google Fonts.)
- Content Security Policy, security headers and forwarded-header trust
  (`TRUST_PROXY`) applied by the server.

See [SECURITY.md](https://github.com/botnick/telegram-media-downloader/blob/main/SECURITY.md)
for how to report a vulnerability.

## Not in 3.x

These existed in 2.x or appear in old settings, but the 3.x Go server does not
do them. Saved settings are kept, so nothing is lost if they return.

- **Auto-tags** (removed in 2.16). [Automations](CONFIGURATION.md#automations)
  can put pictures into albums by what they show.
- **Cluster**: LAN discovery, relay through a third peer, settings replication and the *direct* stream mode. See
  [Cluster mode](CLUSTER.md#limitations).
- **Backups**: in-dashboard restore of destination snapshots (those restore
  offline with `tgdl-server backup-restore`; whole-app backup files restore
  in the dashboard). See [Backup](BACKUP.md#limits-and-whats-not-in-3x).
- The `rateLimits` and `pollingInterval` settings are stored but have no
  effect.
