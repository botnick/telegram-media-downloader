---
title: "Configuration"
description: "Configure Telegram Media Downloader 3.x: dashboard settings, advanced keys, every environment variable tgdl-server reads, Compose options, data folder."
nav_order: 4
---

# Configuration

Almost everything is set in the dashboard and stored in SQLite
(`data/db.sqlite`); changes apply without a restart. Environment variables
cover only what the process needs before it starts: where data lives, which
port to listen on and how to sit behind a proxy.

## Dashboard settings

| Where | What |
|---|---|
| **Settings → Telegram API** | `apiId` and `apiHash` from [my.telegram.org](https://my.telegram.org) |
| **Settings → Accounts** | Telegram accounts (phone and login code, or a QR code scanned from the Telegram app; optional 2FA) |
| **Settings → Download** | Concurrent downloads (`download.concurrent`, 1–50, default 10, the starting point of the [adaptive concurrency](#advanced-settings)), attempts per file (`download.retries`, 1–20, default 5, counting the first), bandwidth limit (`download.maxSpeed` in bytes per second, 0 = unlimited), skip duplicates (`download.skipDuplicates`, off by default), [download order](#advanced-settings), [folders for forum topics](#folders-for-forum-topics) (`download.folderLayout`), [keep the computer awake](#keep-the-computer-awake) (`download.preventSleep`) |
| **Settings → Size Limits** | Library size cap (`maxTotalSize`) and **Auto-rotate when full**, see [disk rotation](#advanced-settings) |
| **Settings** (other sections) | Proxy (SOCKS5, SOCKS4, MTProxy), chats with one person in the chat list (**Allow DM downloads**, `allowDmDownloads`, off by default), dashboard and guest passwords, [people](#people) who see chosen chats, CSP and HTTPS policy, rescue mode, appearance |
| **Settings → Dashboard** | Start page (`dashboard.startPage`: `viewer`, `groups`, `queue` or `last`), open chats as media or conversation (`dashboard.chatView`; a chat can override it with `defaultView`), your own sidebar folders (`dashboard.folders`: `[{id, name, chats: [chat ids]}]`, in display order), and defaults for chats added from now on (`newChatDefaults: {filters: {photos, videos, …}, archiveMessages}`; existing chats are not changed), and the sidebar's [new-content badges](#new-content-badges) (`dashboard.unseenBadges`: `unified` (default), `separate`, `both` or `none`; `dashboard.openAt`: `unseen` (default), `newest` or `last`; `dashboard.markSeen`: `scroll` (default), `open` or `manual`) |
| **Settings → Advanced → Forward protection** | Protect forwarded copies by default (`forwarding.protect`); a chat can override it |
| **Chats → a chat** | Monitor on/off, media types, [rules](#download-rules) (`rules`), senders, forum topics and their folder layout (`folderLayout`), [Save all messages](#message-archive) (`archiveMessages`), **Comments…** on a channel (adds its discussion group as a chat with `commentsOf: "<channel id>"`, so the channel's posts copied into the group are skipped), [import an existing folder](#import-an-existing-collection), [archive by itself](BACKUP.md#archive-locations), which account reads it, **Forward to** (routes and destinations, captions, protection, direct forward, scan route, forward account, delete after forward; see [Auto-forward](#auto-forward)) |
| **Settings → Tools → Library health** | Duplicates and look-alikes, thumbnails, seekbar previews, video faststart |
| **Settings → Tools → Safety & AI** | NSFW review and face recognition, see [AI](AI.md) |
| **Settings → Tools → Backup & sync** | Backup destinations and schedules, see [Backup](BACKUP.md); cluster pairing and sweep, see [Cluster mode](CLUSTER.md). [Working together](CLUSTER.md#working-together): `cluster.skipOwned`, `cluster.standInHours` |
| **Settings → Tools → System** | Logs, updates, recovery |

Settings that 3.x does not act on (`rateLimits` and `pollingInterval`) are
kept as they are but have no effect. A few fields that the dashboard still shows
have none either, see [Advanced settings](#fields-without-effect).

### Folders for forum topics

Files are saved as `<chat>/<type>/<file>` by default (`images`, `videos`,
`documents`, `audio`, `stickers`, `gifs`). For forum groups,
**Settings → Download → Folders for forum topics** (`download.folderLayout`)
can add the topic to the path:

| Value | Path |
|---|---|
| `chat_type` (default) | `Group/images/photo_123_….jpg` |
| `chat_topic_type` | `Group/Cats (5)/images/photo_123_….jpg` |
| `chat_type_topic` | `Group/images/Cats (5)/photo_123_….jpg` |

- **Per chat:** a forum chat's settings page (Chats → the chat → Forum
  topics → *Folders for topics*) can override this; *Use the default*
  follows the global setting. The override is saved as `folderLayout` on
  the chat.
- **Where it applies:** the realtime monitor, history backfill, pasted
  links and the download fallback of auto-forward.
- **Chats without topics** always keep `<chat>/<type>/`.
- **General topic:** messages in a forum's General topic go to
  `General (1)`.
- **Folder names:**
  - A topic folder is named after the topic plus its ID. The ID keeps two
    topics with the same name apart.
  - A renamed topic keeps writing into the folder it already has.
  - When the topic name cannot be read from Telegram, the folder is
    `Topic (<id>)` until the name is known.
- **Topic names and Telegram traffic:** the list of a forum's topics is
  read through the account that reads the chat, only while a topic layout
  is selected. It is cached for 30 minutes per chat; a topic that is not in
  the list yet (a new one) triggers one extra lookup at most every 15
  seconds, and a failed lookup waits 2 minutes.
- **Catalog:** a download from a topic records the topic ID
  (`downloads.topic_id`), whatever the layout. The topic name
  (`downloads.topic_name`) and the General topic are recorded with a topic
  layout; without one, the name only when it is known already.
- **Existing files** stay where they are when the layout changes.
- **Archive locations** keep the relative path, so the topic folders carry
  over to the archive drive.

### File names

**Settings → Download → File names** (`download.nameTemplate`) decides what
new files are called. Pick a ready-made form or write your own; it is shown on
files of your library before anything is saved.

| Piece | Becomes |
|---|---|
| `{name}` | the name on Telegram, without its extension |
| `{caption}` | the first line of the caption, without links, up to 80 letters; the files of an album share it |
| `{date}`, `{time}` | when it was posted: `2026-12-27`, `14-05-06`, in the time zone of the server |
| `{year}`, `{month}`, `{day}` | the same in parts |
| `{chat}`, `{topic}`, `{type}`, `{id}` | chat, forum topic, `photo`/`video`/…, message ID |

- A `/` makes folders, up to four, inside the folders every file has
  (`<chat>/<type>/`, with the topic if [set so](#folders-for-forum-topics)):
  `{year}-{month}/{date} {caption}` gives
  `Trips/images/2026-12/2026-12-27 Beach.jpg`.
- What a file does not have is left out together with the space or dash before
  it. If nothing is left the name on Telegram is used.
- No file is ever replaced: the second one that would get a name gets ` (2)`.
- Empty (the default) keeps the names from before 3.40: the name on Telegram,
  the message ID and a random code.
- **Rename the files already here** gives them the chosen names too, archived
  ones as well while their drive is connected. Downloads pause meanwhile and
  the library follows each file. The old names are not kept. Files outside the
  folders the app makes are left alone.

### Info files for Jellyfin and Kodi

**Settings → Download → Info files for Jellyfin and Kodi** (`download.infoFiles`,
off by default) writes small files beside each video, which Jellyfin reads when
its library covers the downloads folder or an
[archive location](BACKUP.md#archive-locations). Kodi and Emby use the same
kind of files, but only Jellyfin was tried.

![A video from Telegram in Jellyfin with its caption, date, hashtags and chat](screenshots/jellyfin.webp)

- `<video>.nfo`: the first line of the caption as title (up to 120 letters;
  lines of only hashtags or links are passed over), the whole caption, the
  post date, the chat as studio, the topic as genre and the hashtags as tags.
  Without a caption the file name is the title.
- `<video>.en.srt`: subtitles, when the video was turned into text
  ([Speech to text](#speech-to-text)). `en` is the language that was spoken; it
  is left out when it is not known.
- The videos already here get theirs too. Every ten minutes the files are
  brought up to date: after renaming, archiving, an edited caption or a
  deletion.
- A file of that name that was not written by this program, or that you changed
  since, stays as it is.
  Switching this off removes the files it wrote.
- In Jellyfin, choose the content type **Movies** or **Home Videos and
  Photos**. The files tell it not to look the videos up as films.

### Keep the computer awake

*Since 3.14.0.* **Settings → Download → Keep the computer awake**
(`download.preventSleep`) stops the computer from going to sleep. The
server does it by itself, so the dashboard can be closed; the screen can
still turn off.

| Value | Effect |
|---|---|
| `off` (default) | The operating system's own sleep settings apply. |
| `jobs` | No sleep while downloads are queued or running, a history backfill, import, archive move, backup upload or another background job runs, and for two minutes after. |
| `always` | No sleep while the server runs. |

It uses `SetThreadExecutionState` on Windows, `caffeinate` on macOS and
`systemd-inhibit` (a logind *sleep* lock) on Linux. The hold ends when the
server stops, even if it is killed. A Docker container cannot keep its host
awake: set this on the host instead. A green cup in the dashboard header
shows while the computer is kept awake; `GET /api/power/status` reports
the mode, whether it is held, why, and any error.

### Download rules

**Chats → a chat → Content filters → Rules** narrows what a chat downloads. The
rules work on top of the media types, for new messages, backfills and
auto-forward. A message link or story you ask for yourself is always
downloaded.

| Field (`groups[].rules`) | Meaning |
|---|---|
| `words` | Only messages with at least one of these words. Up to 100. |
| `notWords` | Skip messages with one of these words, also when `words` matches. |
| `extensions`, `extensionMode` | File types such as `mp4`; `only` (default) or `skip` for all except these. |
| `minSize`, `maxSize` | Size in bytes (the page shows MB). |
| `minSeconds`, `maxSeconds` | Length of videos and sound in seconds (the page shows minutes). |
| `minReactions` | Posts with fewer reactions are skipped, once they are two days old. See [the best of a chat](#the-best-of-a-chat). |

- Words are looked for in the message and in the file name, as part of a word
  too, and upper or lower case does not matter. Thai needs no spaces.
- A word written as `/pattern/` is a regular expression
  ([RE2 syntax](https://github.com/google/re2/wiki/Syntax)), for example
  `/s\d{2}e\d{2}/`.
- **An album counts as one.** Telegram puts the caption on one of its messages;
  the words count for all of them. When the caption lies outside the part of
  the chat being read, it is read from Telegram, once per album. If that
  fails, the files are downloaded rather than missed.
- A photo has no length, so a length rule does not touch photos and documents.
- Files that wait in the queue are checked again before they start, so a new
  rule also applies to them.
- **Test on the last 200 messages** lists every file in them with the reason
  why it is skipped. Nothing is downloaded or saved.

### Download hours

**Queue → ⋮ → Only download during these hours** (`download.schedule.hours`)
keeps new downloads waiting outside the hours, for example
`{ "enabled": true, "from": "01:00", "to": "07:00", "timezone": "Asia/Bangkok" }`.
The hours may pass midnight and use the time zone of the browser that set them.
Chats are still read all day, so nothing is missed. Outside the hours these
start anyway: self-destructing media, message links and stories you ask for,
and files set to high priority. A file that is already downloading finishes.

### Message archive

**Chats → a chat → Messages → Save all messages** (`archiveMessages: true`
on the chat) keeps the text of every message of that chat in the database,
not only its media. It is off by default.

- **What is saved:** text with formatting, sender, date, replies,
  forwards (*Forwarded from*), forum topic, albums, service messages (joins,
  pins, title changes and so on) and the name of media that was not
  downloaded.
- **Edited messages:** the text from before an edit is kept, from version
  3.31 on. Tap *edited* on a message to read every version, with what each
  edit took away and added. A message that is edited all day keeps its
  first text and the latest 49.
- **Deleted messages:** when a message is deleted on Telegram it stays in
  the archive, marked *deleted on Telegram*.
- **When it is saved:** new and edited messages while the monitor runs, and
  every page a history backfill reads. Run a backfill to fill in older
  messages. Media still follows the chat's download filters; the archive
  does not download anything extra.
- **Reading it:** *Read saved messages* on the chat's settings page, the
  chat-history button in the gallery header (⋮ menu on phones), or
  `#/messages/<chat id>`. The page works offline: it reads only the local
  database and the downloaded files. It can search (any language, also
  Thai and Chinese without spaces), filter by forum topic, jump to the
  oldest or newest message or to a date, jump to the message a reply
  quotes (loaded even when it is far away) and open downloaded media in
  the viewer. *Show in conversation* in the media viewer opens the message
  a file came from.
- **Searching every chat:** *Search messages* in **Search or jump to…**
  (Ctrl+K) or `#/search` looks through the saved messages of all chats at
  once, newest first, with filters for chat and date. Words match in any
  order, in the text or the sender's name; `"quotes"` match a phrase
  exactly. The search inside a conversation follows the same rules.
  **Show → Edited** or **Deleted on Telegram** lists what changed, the
  newest change first, also without a search word. With *Edited* the
  search finds words that are no longer in the message.
- **Export:** HTML (one readable page) or JSON, oldest message first, with
  the earlier texts of edited messages.
- **Access:** admin only. Guests cannot read the archive.
- **Removing it:** turning the switch off stops saving; messages already
  saved stay. **Chats → a chat → Danger zone → Wipe all** removes them with
  the chat's other data.
- **Storage:** the text lives in the `tgdl_chat_messages` table with a
  full-text index. Plain text messages are small (a few hundred bytes
  each), but a very busy chat adds up; keep an eye on the size of
  `data/db.sqlite`.

### Import an existing collection

Files you downloaded earlier, with this app or another one, can be matched
to their messages so they join the library and are never downloaded again:
**Chats → a chat → Storage → Import a folder**.

1. **Folder:** the full path of that chat's folder as the server sees it
   (with Docker, a path inside the container, so mount it first).
   Subfolders are included; hidden files and `.part` files are skipped.
2. **Scan:** the app lists the files, then reads the chat's whole history
   through the account that reads the chat. Only message metadata is read;
   nothing is downloaded. A large chat takes a while (about one page of 100
   messages per second).
3. **Matching**, strongest first, always within this chat and always with
   the exact file size:
   - a number in the file name that is one of the chat's message IDs (this
     app's own names, and many other downloaders);
   - the original file name;
   - a similar name: case, separators, a ` (1)` copy tag and leading or
     trailing numbers such as dates or IDs are ignored; the extension must
     be the same;
   - size only, among media of the same kind (a photo for a `.jpg`):
     always shown for review, never imported on its own. Photos have no
     file name on Telegram, so they usually land here.
   A message claimed by two files is shown for review for both.
4. **Review:** *Matched* files are ticked (untick to leave one out). Files
   *to review* list the possible messages; pick one or leave *Skip*. *No
   match*, *Not in the folder* and *Already in library* are listed for
   information.
5. **Import**, choosing what happens to the files:
   - *Copy* into the downloads folder (`<chat>/<type>/<name>`; a different
     file with that name gets the message ID added) — the default;
   - *Move* into the downloads folder;
   - *Keep them where they are*, offered when the folder is inside the
     downloads folder;
   - *Register at an archive location*, offered when the folder is inside
     one (see Archive locations); the files are then never downloaded
     again.
   Every imported file is hashed and recorded with its chat, message and
   Telegram media ID.

Nothing missing is downloaded by the import itself. *Download the missing
media* starts a full history backfill (*rescan*): imported files are
recognised and skipped. A plain *older messages* backfill starts below the
oldest message in the library, so after an import use the full one.

One import runs at a time. The scan result is kept in memory until *New
scan* or a restart.

### Import a Telegram Desktop export

Chats exported by Telegram Desktop come in with their messages and files, also
chats that were deleted, that you left, or that no account here can read:
**Chats → Add chat or link → Telegram Desktop export**.

![The chats found in an export, ready to bring in](screenshots/telegram-export.webp)

1. In Telegram Desktop, open the chat and choose **Export chat history** in its
   **⋮** menu. An export of the whole account (**Settings → Advanced → Export
   Telegram data**) works too. Both formats can be read, web pages (HTML) and
   **JSON**; JSON says a little more.
2. Choose the folder it made (`ChatExport_…` or `DataExport_…`); your browser
   sends it to the server. If the folder is on the server already, enter its
   path instead (with Docker, a path inside the container).
3. The page lists the chats with their messages, files and years, and how much
   of it is new. Choose what to bring in, with or without the files.

#### Exports made of web pages

HTML is what Telegram Desktop suggests, but its pages do not say which chat they
are from. The chat is found by messages you have already, or by its name, and
the page shows where it goes. **Change** lets you choose another one of your
chats, or keep it as a chat of its own, for one that is gone from Telegram. A
chat whose messages are different ones is refused, so nothing gets mixed up.

![Choosing the chat an export belongs to](screenshots/telegram-export-which.webp)

The pages also leave out when messages were edited, the size of pictures, and
the exact time of notices such as *Ann joined* (they get that of the message
before). People are recognised by their name.

#### Good to know

- Afterwards the chat is read, searched and asked like any chat whose messages
  are saved here. A chat that was not here is added without monitoring it, and
  **Save all messages** is switched on for it.
- What you have already stays as it is, so the same export, or a newer one of
  the same chat, can be brought in again: only what is missing is added.
- Files get the date and words of their post. **Move them** takes the files out
  of an export folder on the server instead of copying them. Uploaded files
  never need room twice.
- Files that Telegram Desktop left out, because of its size limit for example,
  are counted. If an account can read the chat, a backfill gets them.
- Imported messages are not marked as new, and automations leave the files
  alone. Albums of several photos arrive as single photos: the export does not
  say what belongs together.

### Message links

*Re-index from disk* adds files it finds on disk to the library. When a
file's name has no message number (`…_<message id>.<ext>`), its message is
unknown and the entry gets a placeholder. Such a file has no *Show in
conversation*, and a backfill does not recognise it, so it would download
the file again.

**Settings → Tools → System → Recovery → Message links** repairs those entries:

1. Pick one chat, or all chats with unlinked files, and **Scan**. The chat
   history is read (metadata only, nothing is downloaded) and each file is
   matched like an import: a message number in the name, the same name and
   size, a similar name and the same size, or only the same size (always
   reviewed by you).
2. The result lists files that were **matched**, files **to review** (pick
   the message), **copies** of a file already in the library (its message
   already has an entry; left as they are), files **not found on Telegram**
   (deleted, no longer accessible, or from elsewhere) and chats whose history
   could not be read.
3. **Link** writes the message ID, Telegram media ID, size and forum topic
   into the catalog. Files, folders, download history and archive locations
   are not touched. The same scan also fills in Telegram details that older
   entries with a known message lack, so backfills recognise them.

Run it before a backfill of a chat that was reindexed. Ordinary backfills
and rescans do not repair these entries themselves.

### New-content badges

The sidebar can show what arrived in each chat since you last looked: messages
(from [Save all messages](#message-archive)), photos, videos, audio and other
files. **Settings → Dashboard → New content badges** shows one total, a count
per type, both, or nothing.

**A conversation opens at** (`dashboard.openAt`) the first new message, with the
line *New messages* above it, at the newest message, or where you left it in this
browser. When it opens somewhere else, **First new message** brings you there.

![A conversation opened at the first new message](screenshots/new-messages.webp)

**New becomes seen** (`dashboard.markSeen`):

- **As I scroll past it**: of 100 new messages the badge says 70 after you have
  read 30. A message on screen makes everything written before it seen, files
  included, so going straight to the newest one makes all of them seen, as in
  Telegram. A search or a single topic changes nothing. The media page counts as
  seen once its last new file came into view (newest first, without a filter).
- **When I open the chat**: at once. The media page does it for files only.
- **Only when I say so**.

The ⋮ menu of a message has **Seen up to here** and **New from here**. Right-click
a chat (long-press on Android) for **Mark as seen** or **Mark as new**; inside a
chat, **Mark as seen** is in the header (⋮ on phones). The sidebar header has **New only** and **Mark all as seen**. This is
kept by the server, so it survives restarts and is the same in every browser.
It never changes what is read in Telegram. After an upgrade, everything already
in the library counts as seen.

### Trash

What you delete in the library, the duplicate and look-alike finders or the
NSFW review goes to the trash for 30 days. Press **Undo** in the message that
follows, or open **Trash** in the sidebar (on a phone: the ⋮ menu); it is
there while something is in it. `#/trash` always opens it.

![The trash with three files selected](screenshots/trash.webp)

- Press a file to look at it, or its circle to select several, then
  **Restore** or **Delete for good**.
- A restored file goes back to its folder with everything that belonged to
  it: albums, pin, caption, transcript, text in the picture, faces and share
  links. If its name is taken by now, it gets a number.
- **Keep deleted files for** 7, 30, 90 or 365 days, or turn the trash off.
- The files are in `.trash` inside the downloads folder and still use disk
  space. **Empty trash** frees it. When free space falls below
  [`download.minFreeGB`](#advanced-settings), or the library is over its size
  cap, the oldest go first.
- If the post was downloaded again meanwhile, the file is not kept twice; its
  albums and pin go to the new one.

Not in the trash, but gone at once: a chat removed with **Wipe all** or **Delete
files** (its files in the trash go too), and what the server removes by rules
you set, such as disk rotation, rescue mode, cluster sweeps and *Delete after
forward*. For a file in an archive location only its entry moves to the trash;
the copy on that drive is not touched.

### Videos a browser cannot show

Some videos play with sound and a black picture, or not at all: the browser has
no decoder for them. That is common for old MPEG-4 (DivX, Xvid) and AVI files,
and for HEVC (H.265) on some devices.

When that happens in the viewer, the server makes a copy in the form current
browsers play (H.264 and AAC in an MP4 file) and the video goes on in it. A bar
shows how far it is. You can close the viewer and come back: a copy that was
begun is finished, one that was still waiting for its turn starts when you open
the video again.

- The original is only read. **Download** still gives you the original.
- Copies are made one at a time, at low priority, and only for videos somebody
  opened. If only the sound or the container is the problem, the picture is
  taken over as it is, which is much quicker.
- They are kept in `data/playable`, up to 10 GB; the one not watched for
  longest makes room. A copy goes when its file is deleted. The folder can be
  emptied at any time.
- Pictures larger than 1920 pixels are made smaller in the copy.
- No copy is made while the disk of the data folder has less room than twice the
  size of the video and 1 GB.
- It needs `ffmpeg` and `ffprobe`, which the Docker image has. The hardware
  decoder of the seekbar previews is used here too.
- [Shared albums](#sharing-an-album) do the same for their visitors. Videos
  opened by someone signed in are copied before those of visitors.
- Links to a single file and files on other servers of a cluster play the
  original only.

### Play before you download

Open **On Telegram** of a chat and press the play button on a video, song or
voice message. It starts at once, and you can jump to any point: only the parts
you watch are read from Telegram.

- Nothing is written to the disk. The last 32 MB stay in memory, shared by
  everybody who is watching.
- Playing takes turns with your downloads on the same connections. The speed
  limit of the downloads does not apply to it.
- The browser must know the format. If it does not, the page says so; the file
  can still be downloaded.
- Files you already have open from your library instead.

### The best of a chat

Reactions show which posts of a chat people liked most. There are three ways to
use them:

- **Before you download:** open **On Telegram** of a chat and press *Most liked
  first*. The newest thousand posts or so are compared; *Look further back*
  adds the next thousand. *Tick the first 50* takes the best of them.
- **While you backfill:** *At least this many reactions* in the chat's rules
  skips the others. Posts of the last two days always pass, because people are
  still reacting, so new posts are downloaded as before. In a chat with
  reactions switched off nothing older would pass.
- **In the library:** *Most liked* under **Sort & filter**. Views decide between
  posts with the same number of reactions.

![The most liked posts of a chat](screenshots/most-liked.webp)

An album has the reactions of its most liked message. Paid stars are not
counted. The numbers of your files are read when a post is downloaded and once
more when it is two days old. Files from before 3.51 get theirs little by
little, 100 posts per request, while an account is connected.

### On this day, and going to a month

**On this day** (`#/on-this-day`) shows the photos and videos that were posted
on this date in earlier years, twelve of each year, the best liked first. *See
the whole day* opens all files of that day. When you [save the messages](#message-archive)
of chats, a few of the messages people wrote that day are there too, for admins
only. The arrows and the date go to any other day.

![Photos, videos and messages of this day in earlier years](screenshots/on-this-day.webp)

- A line above the library says when there is something. Its **✕** hides it for
  today, and *Show it above the library* in the settings of the page for good.
- **Chats that may come up**: switch off those you do not want to be reminded of.
- Files the NSFW check has flagged never come up.
- The daily summary of [your bot](#telegram-alerts) counts them.

The calendar button of the library lists every year and month with its number
of files, for the chat, album, type or search you are in. Choose one and the
library goes on from there, by post date; with *Most liked* or *Largest file*
it shows that month only.

![Every month of the library with its number of files](screenshots/timeline.webp)

Dates are those of the posts on Telegram, in the time zone of your browser. A
file whose post date is not known yet counts by when it was downloaded; the
dates of older files are read little by little while an account is connected.

### Year in review

**Year in review** (`#/year`) sums up the files of one year: how many there are
and their size, every month, the busiest day, the chats with the most files, the
kinds, and the twelve most liked. Press a month, a day, a chat or a kind and the
library shows exactly those files. Open it with the calendar button of the
library; in January a line above the library offers the year that is over, until
you looked at it or hid it.

![The files of 2026 by month, chat and kind](screenshots/year.webp)

- It counts files that are in the library now, by the **date of the post**, not by
  when you downloaded them. Files you deleted are not in it, and files of paired
  servers are not either.
- *Saved messages* are those of the [message archive](#message-archive), for
  admins only.
- Chats you switched off under **Chats that may come up** are not named here, and
  their messages are not counted. Their files count in the totals.
- Files the NSFW check has flagged are counted, but not shown among the most liked.

### Sharing an album

Open an album and press **Share**, or choose *Share link* in its menu under
**Albums**. The link opens a page with the photos, videos, music and documents
of the album, for people without an account.

![The page a link to an album opens](screenshots/shared-album.webp)

- **Link expires in**: an hour to 90 days, or never. You can revoke a link at
  any time; it stops working at once.
- **New files too**: on, the page always shows the album as it is now. Off, it
  keeps to what was in it when you made the link. It starts on for albums you
  put together by hand, and off for a saved search, which could find files you
  have not looked at yet.
- **Password**: 4 letters or more, asked for before anything is shown, the name
  of the album included. It cannot be read again later; make a new link if it is
  lost.
- **Download all** gives one ZIP file. It is written while it is sent, so a
  large album needs no memory or disk space on the server.
- A video the visitor's browser cannot show is played from
  [a copy](#videos-a-browser-cannot-show) that your server makes when somebody
  opens it. Downloads are always the original.

  ![A visitor's browser waiting for the copy of an old video](screenshots/shared-album-copy.webp)
- Visitors see the name of the album and of its files. Chat names, captions
  and links to the posts are never sent to them.
- Your dashboard must be reachable for them, for example through
  [a reverse proxy](DEPLOY.md). The link starts with the address you have open
  while you make it.

![Making a link to an album](screenshots/share-album.webp)

**Share** on a file or album lists its links. All links together are under
**Settings → Dashboard security → Shared links**, where you can end them.

### Unsent messages

**Unsent messages** (`#/unsent`) shows what people took back: who, in which
chat, the words, the photo or voice message, and how long it was there. It is
off at first; turn it on there. It works for every chat of your accounts,
whether you added the chat to the dashboard or not.

![Messages that were taken back](screenshots/unsent.webp)

While it is on, the server remembers each new message for two days (1 to 30,
your choice), with files of up to 20 MB each and 2 GB together; beyond that it
remembers the words only. When one is deleted on Telegram in
that time it is kept until you delete it. All others are forgotten by
themselves. Private chats and groups are on, channels are off.

- **At once:** *Tell me through the bot* sends you who it was and what it said.
  [Other apps](#tell-other-apps) can do the same.
- An edited message shows its first words too.
- In the browser extension and in the menu of a chat in exteraGram and AyuGram,
  *Unsent messages* opens this page for that chat. It asks for your dashboard
  password: the key they hold may only save.
- **What it cannot do:** the server has to be running and see a message before it
  is deleted. A message sent and deleted during an outage is lost. Secret chats
  never reach the server. Your own messages, view-once media and messages with
  a timer are left alone on purpose.
- Telegram does not say who deleted a message. In a group it can have been an
  admin, and when you clear a chat yourself its latest messages show up here.
- These are other people's words. Follow the law where you live, and think twice
  before you pass them on.

### Deleted on Telegram

When a post is deleted on Telegram, its file here stays and gets a mark.
**Albums → Deleted on Telegram** (`#/deleted`) shows all of these files,
latest first; in the library they carry a small sign, and the viewer says
when the post was deleted.

![Files whose posts were deleted on Telegram](screenshots/deleted-on-telegram.webp)

- It works for every chat your accounts are in, without
  [rescue mode](FEATURES.md) and without saved messages.
- Telegram tells a deletion once, to accounts that are connected or come back
  within a few days. What was deleted while the server was off for long may be
  missing.
- In private chats and small groups Telegram does not say which chat a
  deletion belongs to. There the mark is set only when the server still knows
  which account downloaded the file.
- For a notice, switch on *Posts deleted on Telegram* for the
  [Telegram bot](#telegram-alerts) or for [another app](#tell-other-apps).
  Deletions that come together make one message. It is off at first, since
  some chats delete all their posts after a while.

### Browser and apps

**Settings → Browser and apps** gets posts into the library without opening
the dashboard.

![Browser button, phones and connections](screenshots/browser-and-apps.webp)

**The button in the browser.** Point at a post on `web.telegram.org` or
`t.me` and press the round button in its corner. The server downloads the
post, with the rest of its album, through its own Telegram account; that
account must be able to see the chat. A green tick means it is there already.

- *Chrome, Edge, Brave:* **Set up** gives you the extension and its
  connection. It also adds *Save to my Telegram downloader* to the
  right-click menu of Telegram links on any site. It is not in the web stores
  yet, so it is loaded from a folder, and after an update of the server you
  replace the files in that folder and press *Reload*.
- *Firefox, Safari and others:* the same button as a userscript for
  Tampermonkey, Violentmonkey or Userscripts, at `/save.user.js`.
- Chats with one person and old small groups have no address Telegram shares
  with other programs, so the button cannot save from them. Forward such a
  post to [your bot](#telegram-alerts) instead.

**exteraGram and AyuGram (Android).** **Set up** gives you a plugin for these
Telegram apps. It was written after their documentation and not tried in the
apps themselves yet. It puts *Save to my server* in the menu of a message. It
is made to work also in private chats, small groups and chats that do not allow
forwarding, as long as an account of your server is in them; for private
chats and small groups that must be the account you use on the phone. The
plugin is a single readable file at `/save.plugin`, and its connection can
only save posts. The official Telegram apps have no plugins.

**Phones.** On Android, install the dashboard as an app (this needs HTTPS)
and choose it in the share menu of Telegram. On an iPhone, send the post to
your bot.

**Bookmarks and other programs** can open `/save?url=<link to a post>`: a
small page with one button.

**Connections** are keys for programs. Each has a name and can do one of
three things:

| It may | Meaning |
|---|---|
| Save posts | Hand over links and ask which posts are here. Nothing else |
| Look at the library | What a guest sees, and the files |
| Everything but settings and passwords | The [API](API.md) without sign-in, passwords, `POST /api/config`, accounts being added, people, webhooks and connections. It can still change what has an address of its own, such as a chat, automations, backups, the bot, AI and speech to text |

The key is shown once and only its hash is stored. There can be up to 50.
**Remove** locks the program out at once. See [API tokens](API.md#api-tokens)
for how to use one.

### People

**Settings → People** lets someone else look at the files of chosen chats:
family, a client, a colleague. They see nothing of your other chats and cannot
change anything.

![A new person: name, chats, whether they may download, and an end date](screenshots/people.webp)

1. Press **Add**, enter a name and tick the chats.
2. Choose whether they may download files, and a last day if there is one.
3. Send them the link. They open it and press **Sign in**. It is shown once;
   only a hash of the code in it is stored.

- **Where the link leads:** to the address you have open at that moment. Make
  it at your public address for someone outside your network.
- **What they get:** the library with those chats, with search, dates, the
  players, transcripts and text in pictures. Albums, saved messages, the queue,
  the settings and AI are not part of it, and new files show after a reload.
- **Without downloading** there is no download button and the server refuses
  the download. A picture or video has to reach the browser to be seen, so
  someone determined can still keep it.
- **Changes** to chats, downloading or the last day apply at once, also where
  they are signed in. **New link** and **Remove** sign them out everywhere.
- Up to 200 people can be added.
- The link works on several devices and for whoever has it: treat it like a
  password. If it got around, make a new one.

The guest password (**Settings → Dashboard security**) is something else: one
password for looking at the *whole* library.

### Two-step sign-in

**Settings → Dashboard security → Two-step sign-in → Set up** makes the
dashboard ask for a code after the admin password. Someone who learns the
password still cannot get in.

1. Enter the dashboard password.
2. Scan the QR code with an authenticator app (Google Authenticator, Aegis,
   2FAS, Passwords on an iPhone; any app for 6-digit codes works). If the app
   is on the same device, tap *Open the app on this device*.
3. Enter the code it shows, and keep the ten recovery codes somewhere other
   than your phone. Each lets you in once.

![Setting up two-step sign-in with a QR code](screenshots/two-step.webp)

- Turning it on signs out every other browser.
- The phone and the server must agree on the time to within about 30 seconds.
- After 20 wrong codes in 15 minutes no code is accepted until the 15 minutes
  are over, from anywhere.
- The guest password is not affected.
- Scripts that sign in with the password must send the code too, see the
  [API](API.md#session-cookie).
- **Phone lost:** sign in with a recovery code, turn it off and set it up on
  the new phone. **Codes lost too:** use *Forgot password?* on the sign-in
  page, read the token from the server's log and tick the box that turns
  two-step sign-in off.

### Passkeys

A passkey signs you in with the fingerprint, face or PIN of your phone or
computer, or with a security key, instead of the password.

1. **Settings → Dashboard security → Passkeys → Add**.
2. Enter a name for the device and the dashboard password, and with two-step
   sign-in on also a code. The device then asks for your fingerprint, face or
   PIN.
3. From now on, press **Sign in with a passkey** on the sign-in page.

![Passkeys in the security settings](screenshots/passkeys.webp)

- **Address:** browsers offer passkeys over HTTPS at an address with a name
  (`https://media.example.com`), and on `localhost`. At a bare IP or over HTTP
  there is no button; use the password there.
- A passkey belongs to the address it was made at. If you open the dashboard
  at two addresses, make one for each.
- It counts for both steps of [two-step sign-in](#two-step-sign-in): the device
  is one, your fingerprint or PIN the other.
- Turning two-step sign-in on keeps the passkeys you have. If somebody else may
  have known the password, look at the list and remove what is not yours.
- The password keeps working. Changing it leaves passkeys alone; resetting it
  with a token from the server's log removes them all.
- **Device lost:** remove its passkey here. To sign out where it is signed in
  already, change the password: that ends every other session.
- Only a public key is stored on the server. There can be up to 20 passkeys.

### Telegram alerts

**Settings → Telegram bot** sends a Telegram message when something needs
you, even while no dashboard is open. The messages come from a bot of your
own: an account's messages to itself never ring, and an account that was
signed out cannot send any.

1. In Telegram, open [@BotFather](https://t.me/BotFather), send `/newbot`
   and follow its questions. It answers with a token.
2. Press **Connect Telegram**, paste the token, then open the bot with the
   button and press **Start**. The link works once, for 15 minutes, and only
   the chat that opens it receives alerts.

Use a bot made for this. A bot whose messages another program reads cannot
be connected.

| Alert | Sent when |
|---|---|
| Disk | Free space on the downloads disk falls below **Warn below** (default 5 GB, `0` turns this warning off), or downloads pause because the disk is full. |
| Account | A Telegram account was signed out, which stops monitoring for every account until you remove it and add it again. Checked at every start and every 15 minutes while monitoring runs. |
| Monitoring | Monitoring is switched on but has been down for more than 10 minutes. Not sent when an account alert already explains it. |
| Backup | Files were given up after all retries, grouped by destination, at most every 6 hours for each. |
| Deleted posts | Posts whose files are here were [deleted on Telegram](#deleted-on-telegram). Off at first. |
| Messages people take back | Who [unsent](#unsent-messages) what. Off at first. |
| Automations | What [automations](#automations) did, for those set to *Tell me*. |
| Daily summary | At **Summary time**, in the time zone of the browser that set it. Skipped when the server was off for the two hours after it. |
| Summaries of chats | At **Summary time**, one message for each chat you chose. See below. |

A problem is reported once when it starts. Disk problems are reported
once more when they are over, and so are account and monitoring problems
when monitoring runs again. Messages that cannot be
delivered are tried again for 24 hours. The token is stored encrypted.
Chat names, account names and error texts are part of the messages and pass
through Telegram's servers, like any bot message.

#### Summaries of chats

**Summaries of chats → Choose chats** lists the chats that save their messages;
*Send me this every day* in [Catch up](#ai) of a chat is the same switch. Every
day at **Summary time** the bot sends a few lines for each chosen chat, in the
**Message language**, and the number behind each point opens the message it
comes from.

- It needs a model under [AI](#ai). The messages of these chats go to that
  model, and the summary passes through Telegram's servers.
- Up to 50 chats can be chosen.
- Fewer than five new messages are not worth a summary. They count for the next
  day, for at most a week.
- When no model answers or Telegram cannot be reached, it is tried again every
  ten minutes, until six hours after the summary time.
- The button under a summary ends them for that chat. It is there while **Chat
  with the bot** is on.

![Two messages of the bot that sum up a chat, in English and in Thai, with links to the messages](screenshots/chat-summaries.webp)

#### Asking the bot

With **Chat with the bot** on, write a word to the bot and it answers with the
files of your library that match: name, caption, speech and text in pictures,
like the search of the dashboard. Small numbered pictures show what they are,
and the button with the number sends the file itself.

![A word sent to the bot, its answer with nine numbered pictures, and the chosen file](screenshots/ask-the-bot.webp)

- With a model connected under [AI](#ai), the bot answers questions from your
  saved messages. Like every answer of a model it can be wrong. To ask, end the
  text with a question mark, or write it after `/ask`. A sentence that matches
  no file is taken as a question, too, and **Ask AI** under the found files
  does the same. The answer lists the messages it comes from, up to eight, with
  a link where there is one and a button for each file. A model on a small
  server may need a few minutes.

  ![Two questions to the bot and its answers with links to the messages](screenshots/bot-answers.webp)

- `#tag` finds a hashtag, also together with words. `/new` shows what arrived
  in the last 24 hours.
- Under a file, **Open post** leads to the post on Telegram and **Open in
  dashboard** to the file here. The second one uses the **Dashboard address**
  in the same settings. It is filled in when you connect the bot or switch
  this on, except on the server's own computer (`localhost`). Telegram may
  refuse addresses that only work in your network; the button is left out then.
- Telegram lets a bot send up to 50 MB. For larger files you get the two
  buttons only. Pictures over 10 MB are sent as files.
- Only you get answers, in the private chat that was connected. What the bot
  sends passes through Telegram's servers.

#### The dashboard inside Telegram

**Open the dashboard in Telegram** puts a **Library** button beside the message
field of the chat with the bot. It opens the dashboard as a page of the Telegram
app, and your Telegram account signs you in.

![The Library button in the chat with the bot, and the library opened by it](screenshots/telegram-app.webp)

- **What it needs:** the bot connected to your own chat, not to a group, and a
  **Dashboard address** that starts with `https://` and has a valid
  certificate. The page is loaded by your phone or computer, which has to
  reach that address.
- **Who gets in:** only the Telegram account the bot is connected to. Telegram
  signs who opened the page with the token of the bot, and the server checks
  it. It stands for both steps of [two-step sign-in](#two-step-sign-in), so
  switching it on asks for the dashboard password, and for a code if that is
  on.
- Changing the **Dashboard address** switches this off; switch it on again for
  the new one.
- Whoever can use your Telegram account, or has the token of your bot, can open
  the dashboard. If the token got out, get a new one from @BotFather
  (`/revoke`) and connect the bot again.
- **Open in dashboard** under a file the bot sends opens that file in Telegram,
  too.
- Telegram saves no files from such a page. **Download** opens your browser,
  which saves the file. Exports and ZIP files need the dashboard in a browser.
- It works in Telegram for Android, iOS, Windows, macOS and Linux, not in
  Telegram Web.
- Disconnecting the bot or resetting the password with a token from the
  server's log switches it off.

#### Saving through the bot

With **Chat with the bot** on, forward a post to the bot or send it
a t.me link or a file. The connected accounts download it like a link pasted
in the dashboard: into the folder of the chat it comes from, a whole album for
one of its posts. The bot answers and edits its answer when the files are
there.

- A forwarded channel post is read from the channel when one of your accounts
  can open it. Otherwise, and for posts without a source and your own files,
  it is taken from your chat with the bot; that needs the sending account to
  be connected here. These files are filed under the bot's name.
- Only the chat that was connected is listened to, and only a private one.
- It is on for newly connected bots. For a bot connected before 3.38.0 it
  is off until you switch it on. A bot cannot be read by two programs.

### Automations

**Settings → Automations → Add** makes something happen by itself with the
files that fit.

![Four automations: an album, forwarding, a message and tidying up](screenshots/automations.webp)

**Which files.** All of these must be true; what you leave empty does not count:

- *From*: all chats, or the ones you tick.
- *Kind* and *Size (MB)*.
- *Only with one of these words* and *Skip with one of these words*: looked for
  in file names and captions, and in [speech](#speech-to-text) and
  [text in pictures](#text-in-pictures) where that is switched on. Those are read
  some time after the file arrived; the file is found when they are there. Parts
  of words count too: `cat` also finds `category`.
- *Who is in the picture*: people you gave a name under **Settings → Tools →
  Safety & AI → Faces** ([Face recognition](AI.md#face-recognition)). One of them
  is enough. When you rename somebody, the automation goes along, unless
  another person still has the old name or had the new one before. Otherwise it
  keeps the old name, and when nobody has that any more, the automation says so.
  Saved searches about a person do the same.
- *What the picture shows*, in your own words and language, like `a receipt on
  a table`: needs [Search by picture](#search-by-picture). *How well it must
  fit* is a trade. In a test with 1,700 photos and 39 kinds of things, of 10
  files taken this many were right, and of 10 that show the thing this many
  were taken:

  | | Right | Found |
  |---|---|---|
  | *Roughly* | 6 | 7 |
  | *Normal* | 8 | 5 |
  | *Very well* | 9 to 10 | 3 |

  Things that fill the picture do better, small ones in the back worse. Look at
  the preview in the form before you let it move files to the trash.

  ![An automation for portraits of one person](screenshots/automation-picture.webp)

**Do this.** At once, or up to a year after the download:

- *Put it into an album* (not a saved search), *Pin it*, or *Forward it* to a
  chat, your Saved Messages or the storage channel. Forwarding uses the forward
  account of the chat, and its queue and pauses. Files from a chat that
  automations forward to are not forwarded, so nothing goes round in circles.
- *Move it to the trash*, which cannot be combined with the ones above. Pinned
  files stay, and you can bring the others back
  for as long as the [trash](#trash) keeps them. While the trash is off, nothing
  is deleted.
- *Tell me*: one message for the files that arrived together, through your
  [bot](#telegram-alerts) and the [other apps](#tell-other-apps).

The form shows how many files of your library fit. An automation is for new
files unless you switch on *Also for the files that are here already*. If it
would start with files you have, it tells you how many and asks first.

![The form of an automation](screenshots/automation-edit.webp)

Each file is handled once. When you take one out of the album, unpin it or
bring it back from the trash, it is left alone from then on. If you change what
an automation does while *Also for the files that are here already* is on, it goes
over the files again, except those from the trash.

Files moved to an [archive location](BACKUP.md#archive-locations) are left out.
There can be up to 50 automations.

### Tell other apps

**Settings → Tell other apps → Add** sends word of what happens here to other
programs. It works without a Telegram bot.

![Discord, ntfy, Jellyfin and Home Assistant connected](screenshots/webhooks.webp)

| Where | The address | What arrives |
|---|---|---|
| Discord | Channel settings → Integrations → Webhooks → *Copy Webhook URL*. Add `?thread_id=…` for a thread | One message, with up to 4 small pictures if switched on. Those are then stored by Discord |
| ntfy | The topic, such as `https://ntfy.sh/my-topic` or on your own server; an access token for a protected topic | A notification on your phone. On ntfy.sh anyone who knows the topic can read along |
| Jellyfin | The address you open it with, and an API key (Dashboard → API Keys) | It scans its libraries when new files have arrived. Add the downloads folder to a library first |
| Home Assistant, n8n, scripts | Any `http://` or `https://` address | JSON, see [Webhooks](API.md#webhooks) |

- **New files** are told once the burst they came with is over (8 seconds of
  quiet, one minute at most; Jellyfin 30 seconds and 10 minutes), so an album
  or a backfill does not make a message for each file. You can choose the chats.
- **Problems** are the ones the [Telegram bot](#telegram-alerts) reports: disk
  almost full or downloads paused, an account signed out, monitoring down,
  files that could not be backed up. Each is told when it starts, and the first
  three when they are over. The limit for the disk and the time of the daily
  summary are those of the bot (5 GB and 09:00 while there is none).
- **Send a test** uses what is in the form, before you save it.
- When the other side does not answer, it is tried again after a minute, then
  less and less often, at most an hour apart. New files are not forgotten
  meanwhile; problems are dropped after a day. The list shows the last error.
- The server must be able to reach the address; it may be in your own network.
  Telegram proxies are not used for it, and redirects are not followed. Up to 20
  can be added.

In Home Assistant, an automation with the trigger *Webhook* gets the message
as `trigger.json`:

```yaml
triggers:
  - trigger: webhook
    webhook_id: tgdl
actions:
  - action: notify.notify
    data:
      message: "{{ trigger.json.text }}"
```

### Speech to text

**Settings → Speech to text** turns what is said in videos and voice
messages into text you can read beside the player and find with **Search
messages**. `ffmpeg` must be installed where the dashboard runs; the Docker
image has it.

The switch at the top starts the built-in engine. It runs on the processor of the
server, needs no graphics card and no other program, and no sound leaves the
machine. The first time it downloads its models into `data/speech`:

| What is spoken | Download | Models |
|---|---|---|
| Every language | 247 MB | the one below, and [Whisper](https://github.com/openai/whisper) small for the other languages |
| Thai and English | 57 MB | [Paxa PoopeyASR](https://huggingface.co/paxalabs/paxa-poopeyasr-50m) by Paxa Labs (CC BY-SA 4.0) |

With **Every language** each recording goes to the model that knows its
language. Thai is written in spoken form: numbers as words, no punctuation.
How good the text is depends on the language. On short read sentences this
version got this many of 100 letters wrong: Spanish 1, Russian 1, English 2,
Indonesian 2, Korean 4, Arabic 7, Thai 7, Vietnamese 9, Chinese 14, Japanese
17, Hindi 24 (seven sentences each, Thai twenty). Expect more on noisy
recordings. Lao and Burmese do not work.

The engine uses at most half of the processor's cores (never more than 8) and
up to about 800 MB of memory, only while there is work and less with Thai and
English alone. An hour of Thai takes a current desktop processor one or two
minutes and an hour in another language ten to twenty; a small NAS can need as
long as the recording. The 32-bit builds work but are much slower.

**Change** offers the two packs, the same engine on another
computer ([below](#speech-engine-on-another-computer)), and other engines
that have the OpenAI transcription API (`POST /v1/audio/transcriptions`):

| Engine | Address | Model |
|---|---|---|
| Your own [Speaches](https://github.com/speaches-ai/speaches) | `http://speaches:8000` | `Systran/faster-whisper-large-v3`, or any Whisper model in CTranslate2 format |
| OpenAI | `https://api.openai.com/v1` | `gpt-transcribe` |
| Groq | `https://api.groq.com/openai/v1` | `whisper-large-v3-turbo` |

With your own server the sound stays with you. A cloud service receives the
sound of every file that is sent and may charge for it.

To run Speaches beside the dashboard, add it to your Compose file:

```yaml
  speaches:
    image: ghcr.io/speaches-ai/speaches:latest-cpu
    restart: unless-stopped
    volumes:
      - speaches-models:/home/ubuntu/.cache/huggingface/hub
```

Add `speaches-models:` under `volumes:`, start it, and download a model once:

```bash
docker compose exec telegram-downloader \
  wget -qO- --post-data='' http://speaches:8000/v1/models/Systran/faster-whisper-large-v3
```

Large models are slow without a graphics card: expect a processor to need
about as long as the recording, or longer.

- **Language of the speech**: the built-in engine finds it out. Choose it for
  other engines when almost everything is in one language, or when the
  guesses are wrong.
- **Make text for new files as they arrive** starts with files that come
  after you switch it on. **Make text for them** does the files already
  here; **Stop** ends that at any time.
- **Skip files longer than** (default 120 minutes, `0` = no limit) applies
  to both. In the viewer, **Text → Make text from speech** does any file.
- **Captions:** the captions button in the player, or the **C** key, shows
  the spoken words over the video. Long lines are cut to fit two lines, also
  in the downloaded `.srt`. The choice is remembered in the browser.
- One file is worked on at a time. When the engine is down or busy the work
  waits, up to 30 minutes between tries.
- Some engines give no times. The text then comes in pieces of up to 20
  seconds, and a tap jumps to the start of the piece.
- Switching it off deletes the downloaded models, or the address and
  the key of another engine. Texts stay; delete one in
  the viewer. Deleting a file deletes its text.

### Speech engine on another computer

A NAS or a small server can leave the work to a faster computer. It runs the
same program, which then does nothing but speech to text. **Settings → Speech
to text → Change → Another computer** shows a command with a key
in it. Run it there, enter the address of that computer, and press **Try and
save**. The first start downloads the models; until they are here the
dashboard says so.

```bash
docker run -d --name tgdl-speech --restart unless-stopped -p 3100:3000 \
  -e TGDL_SPEECH_KEY=<a long random key> -v tgdl-speech:/app/data \
  ghcr.io/botnick/telegram-media-downloader:latest tgdl-server speech-server
```

Without Docker, download the [release](https://github.com/botnick/telegram-media-downloader/releases/latest)
for that computer and run `tgdl-server speech-server`. It prints the address
and a key, which stays the same from then on.

| Option | Variable | Default |
|---|---|---|
| `--port` | `PORT` | `3100` (in the Docker image `3000`) |
| `--languages` | `TGDL_SPEECH_LANGUAGES` | `all`; `th-en` for the small download |
| `--threads` | `TGDL_SPEECH_THREADS` | every thread of the processor, at most 16 |
| `--dir` | `TGDL_DATA_DIR` | models and key are in `speech-server` in this folder; without Docker the cache folder of the user |
| | `TGDL_SPEECH_KEY` | made up at the first start; at least 8 characters |
| | `TGDL_BIND_HOST` | every address |

- Every request needs the key. Sound and key are not encrypted on the way:
  use it in your own network or a VPN, or put a reverse proxy with HTTPS in
  front, with a read timeout of several minutes.
- Several dashboards can use the same computer. One recording is worked on at
  a time and the others wait in line.
- When it is off or restarting, files wait and the work goes on by itself.
- It needs up to about 1 GB of memory, which it gives back after five minutes
  without work.
- `GET /health` says whether it is `ready`.

Other programs can use it as an OpenAI transcription engine:
`POST /v1/audio/transcriptions` with `file` and optionally `language` and
`response_format` (`json`, `text`, `srt`, `vtt`, `verbose_json`). Any `model`
name is accepted. Everything ffmpeg can read is taken, up to 1 GB. The answer
comes when the whole file is done, so raise the client's timeout for long
recordings.

```bash
curl -H "Authorization: Bearer <key>" -F file=@talk.mp3 -F response_format=srt \
  http://192.168.1.20:3100/v1/audio/transcriptions
```

### AI

**Settings → AI** connects language models that answer questions about your
saved messages and files. Nothing is sent anywhere until you connect one.

- **Ask**: write a question in **Search messages** and press **Ask**, in any
  language. The answer comes in that language, also when the messages are in
  another one. Every number opens the message it comes from, and the messages
  used are listed below. With a chat chosen, only that chat is looked at.
- **Catch up**: the star button of a conversation sums up today, 24 hours, 7
  days or the last 200 messages, again with a number for each source. Spoken
  text and text in pictures count too, if you have those switched on. At most
  3,000 messages are read; if even those are too many, the newest.
- **Translate**: *Translate chat* in the menu of a conversation shows it in the
  language of the page, or in any of 36 you choose above the messages. Only
  what you scroll to is translated, up to 20 messages at a time, and each
  translation is kept until the message is edited. *original* under a message shows what
  was written. The menu of one message and the words under a file in the viewer
  have *Translate*, too. This browser remembers which chats you read translated.

  ![A chat in Thai and English, read in Spanish](screenshots/translate.webp)

*Ask* and *Catch up* work on [saved messages](#message-archive), and on captions,
file names, spoken text and text in pictures. All three are done by a language
model, which can leave things out, mix them up or translate wrongly.

**On this server.** The model is downloaded once (into `data/assistant`) and
runs on the processor. Nothing leaves the machine.

| Model | Download | Free memory | For |
|---|---|---|---|
| Gemma 4 E2B | 2.9 GB | about 4 GB | most computers; mixes up details now and then |
| Gemma 4 E4B | 5.2 GB | about 6.5 GB | better answers, about half as fast |

A question takes from ten seconds on a fast desktop processor to a few minutes
on a small one. The memory is free again ten minutes after the last question.
There are builds for Linux and Windows (x64 and ARM64) and for Macs with Apple
chips. On Linux without Docker the program needs `libssl3` and `libgomp1`. The
model is by Google, the program is [llama.cpp](https://github.com/ggml-org/llama.cpp).

**Services.** According to their own pages these had a free allowance in
December 2026. Free offers change every few months, and the connections were
made after the documentation of the services, not tried with a real key of each.
The app reads the lists of models of Google, OpenRouter and Groq again once a day
and picks from them by a built-in order; for Z.ai and Cloudflare it knows two
models each. When one does not answer or its allowance is used up, the next model
or service is asked, and the model on this server last. A question usually uses
two requests, a summary one or more.

| Service | Free | What happens to your text |
|---|---|---|
| [Google Gemini](https://aistudio.google.com/api-keys) | without a card; the limits are shown in AI Studio | may be used to improve Google's products and be read by people |
| [OpenRouter](https://openrouter.ai/settings/keys) | models marked `:free`, 50 requests a day, 1,000 once you have ever bought $10 of credit | depends on who runs the model; you can restrict it in your account there |
| [Groq](https://console.groq.com/keys) | without a card, small amounts of text at a time | normally not kept; up to 30 days for faults and misuse |
| [Z.ai](https://z.ai/manage-apikey/apikey-list) | GLM-4.7-Flash and GLM-4.5-Flash | may be used to improve its products, unless you use it as a business |
| [Cloudflare Workers AI](https://dash.cloudflare.com/profile/api-tokens) | 10,000 neurons a day | see its terms |

**Another server** takes any address that speaks the OpenAI chat form: Ollama
(`http://host:11434`), LM Studio, llama.cpp, or a paid service with its key.

If your key belongs to an account with billing, the service may charge for
requests; only the list of OpenRouter says which models are free. Keys are
stored encrypted and never shown again.

- **Only on this server** keeps questions, summaries and translations on the
  built-in model, also while services are connected.
- A question sends the messages that may answer it: up to about 100, with the
  names of their writers and chats. A summary sends the messages of that time.
- Models make mistakes. The numbers are there so that you can check.

### Search by picture

**Settings → Search by picture** looks at your photos and videos once and
remembers what they show. After that the search of the library also finds
files by a description: `dog on a beach`, `ถนนในป่า`, `secangkir kopi`. Files whose
name, caption or text has the words come first, the others follow under **By
what they show**, the closest first. A video opens at the moment that fits.

**More like this**, in the menu of a file and in the viewer, finds files that
show the same kind of thing.

It runs on the processor of the server, needs no graphics card, and no picture
leaves the machine. The model is downloaded once (286 MB, into
`data/picture-search`): [CLIP ViT-B/32 with XLM-RoBERTa](https://huggingface.co/laion/CLIP-ViT-B-32-xlm-roberta-base-laion5B-s13B-b90k)
by LAION (MIT), made smaller for this app. It knows about a hundred languages.
Among 3,600 photos the one described was in the first ten results this often:

| Thai | English | Indonesian | Chinese | Russian |
|---|---|---|---|---|
| 81% | 82% | 88% | 85% | 92% |

It knows things, places and scenes, and it can be wrong: a description always
gets the closest files, not proven ones. People are found by the names you give
them under **Settings → Tools → Safety & AI → Faces**, and both go together:
`Anna on a bike` looks among the pictures of Anna for a bike. Only the admin can
search by names.

![People with a name on the page of albums](screenshots/people-albums.webp)

- A photo takes about half a second on one core, less on several. It uses at
  most half of the cores (never more than 8), and about 200 MB of memory while
  it works. A search holds about 250 MB for ten minutes.
- **Look at new files as they arrive** starts with files that come after you
  switch it on. **Look at them** does the files already here; **Stop** ends
  that at any time.
- **Videos** need `ffmpeg`; up to 100 pictures of each are looked at, and up to
  24 different scenes are kept.
- Switching it off deletes the model. What is known about your files stays, so
  you can switch it on again without starting over.

### Text in pictures

**Settings → Text in pictures** reads the words in photos and videos: signs,
screenshots, memes, and captions that are part of the video. The search in
the library and **Search messages** then find a file by them, a video at the
second they appear. The switch at the top is all it takes. It runs on the processor of
the server, needs no graphics card and no other program, and no picture
leaves the machine. The first time it downloads its models into
`data/picture-text`:

| Languages | Download | Models |
|---|---|---|
| Thai, English and more | 94 MB | the ones below, [PP-OCRv6](https://github.com/PaddlePaddle/PaddleOCR) small for Chinese, Japanese and about fifty languages in Latin letters, and PP-OCRv5 for Korean, Arabic, Tamil, Telugu, Greek, and the languages in Cyrillic and Devanagari letters |
| Thai and English | 12 MB | PP-OCRv6 tiny and PP-OCRv5 for Thai by PaddlePaddle, and the reader for letters without loops of [OpenThai OCR](https://huggingface.co/iapp/OpenThai2.2-OCR-Text-20261127) by iApp (all Apache-2.0) |

Both Thai models read each line and the surer one is shown. In public test
pictures this version got this many of 100 Thai and English letters wrong:
printed documents 2 to 3, signs and lettering on photos 3, handwriting 15.
Small print on curved packages is often wrong. The search forgives missing or
wrong Thai vowel signs and tone marks.

Of the other languages, this many of 100 letters were wrong in ten pictures
each with clean printed text, made for the test: Russian, Greek and Telugu 1,
Ukrainian and Hindi 2, Bulgarian, Korean, Marathi and Tamil 3, Arabic 4,
Vietnamese and Japanese 9, Chinese 12, Persian 13. Expect more on photos. Numbers
and Latin words inside an Arabic line are often left out of the text, though the
search may still find them. Hebrew, Bengali, Khmer, Lao, Burmese and other
scripts that are not named here are not read.

Files read before 3.73.0 were read without Korean, Arabic, Cyrillic, Greek and
the scripts of India. **Read them** next to **Files already here** reads them
again; it says how many there are.

A photo takes about a third of a second on one core of a current desktop
processor and a full page of text two, a few times longer where a picture has text
in another script to look for; several cores are faster. The reader
uses at most half of the cores (never more than 8), one while the built-in
speech engine works, and up to about 450 MB of memory (650 MB with **Thai, English
and more**), only while there is work.

- **Read new files as they arrive** starts with files that come after you
  switch it on. **Read them** does the files already here; **Stop** ends that
  at any time.
- **Videos** need `ffmpeg`; the Docker image has it. Up to ten minutes are
  looked at every two seconds, longer videos at their key frames, at most 300
  pictures of each.
- **In the viewer**, **Text** lists the lines. In a photo a tap copies a line
  and shows where it is; in a video it jumps there, and **Spoken** and **On
  screen** switch between what is said and what is shown. For files that were
  not read yet, **Read the text** does it at once.
- Switching it off deletes the downloaded models. The text found so far stays and
  can be searched; delete one in the viewer. Deleting a file deletes its text.

### Recovering failed downloads

- The Queue page's **Failed** list holds every failed download, not only
  recent ones; **Retry all** queues them again.
- Every backfill mode queues the chat's failed downloads again. **Rescan**
  also re-checks downloads that completed.
- **Download processing history** (Settings → Tools → System → Logs) filters by
  outcome, searches by file name, chat or message ID, and retries one entry or
  a selection.
- On a file or message, **Download from Telegram**, **Redownload from
  Telegram** and **Verify local file** act on that one message. Redownload
  checks the file first and only fetches it again when it is missing,
  empty, the wrong size or fails its stored checksum.

## Advanced settings

These keys are stored in the same configuration. Most of the `advanced.*` ones
are edited under **Settings → Advanced** (for example Min workers, Max workers
and Scaler tick), the disk cap and rotation switch under **Settings → Size
Limits**; `diskManagement.sweepIntervalMin` keeps its 2.x value. Numbers of
`advanced.*` outside the range are clamped when saved.

| Key | Default | Meaning |
|---|---|---|
| `advanced.downloader.minConcurrency` | `3` (1–100) | Fewest files downloading at once when the queue is idle or after a Telegram FloodWait. |
| `advanced.downloader.maxConcurrency` | `20` (1–100) | Most files downloading at once while the queue is long. Starts at **Concurrent downloads** and grows by up to 3 per step. Set it equal to Concurrent downloads for a fixed number. |
| `advanced.downloader.scalerIntervalSec` | `5` (1–600) | Seconds between scaling steps. |
| `download.route` | `auto` | Where files are downloaded from, under **Settings → Download**. `auto` uses Telegram's file servers (media-only addresses), as the official apps do, and moves an account to the regular servers for 30 minutes when they stop answering, including downloads already running. `media` always uses the file servers and never switches. `regular` uses the regular servers, as before 3.21.1; Telegram limits those to a few MiB/s per account. Applies to downloads that start after saving. `TGDL_FILE_DC` overrides it. Since 3.21.3. |
| `download.schedule.policy` | `order` | **Download order**: which queued file starts next. `smallest`, `largest`, or `threshold` (files below `download.schedule.thresholdMB`, default 50, first). It applies within files of the same priority. A file that waited longer than `download.schedule.maxWaitMin` (default 120, 0–10080, 0 = no limit) goes first. The hours are in `download.schedule.hours`, see [Download hours](#download-hours). |
| `download.minFreeGB` | `1` (0 = off) | Minimum free space in GB on the downloads drive. Below it, no new download starts; queued jobs wait and continue by themselves once there is room again. A download that fails because the disk is full goes back to the queue without using up an attempt. Set under **Settings → Download**; the Queue page shows a banner with **Check again** and **Resume anyway**. Since 3.21.0. |
| `advanced.history.defaultMode` | `pull-older` | Mode preselected in the Backfill dialog: `pull-older`, `catch-up`, `rescan` or `from-first` (from the first message, since 3.22.0). A run can choose another mode without changing this. Since 3.21.0. |
| `advanced.history.autoRetries` | `5` (0–1000) | A backfill that stops on an error starts again where it stopped, after 1, 2, 4, 8, then 15 minutes. This many failures in a row without progress end it. |
| `advanced.history.backpressureCap` | `500` (10–10000) | A backfill waits while this many downloads are queued. |
| `advanced.history.backpressureMaxWaitMs` | `900000` (5000–3600000); `300000` where settings were saved before 3.72 | How long the full queue may make no progress before the backfill stops with an error. |
| `advanced.history.shortBreakEveryN`, `advanced.history.longBreakEveryN` | `100`, `1000` (0 = none) | Messages between two pauses of 2 seconds, and of 60 seconds. |
| `advanced.history.retentionDays` | `30` (1–3650) | Days finished backfills stay in the list. Not in the dashboard. |
| `trash.days` | `30` (0–3650) | Days deleted files stay in the [trash](#trash); `0` deletes at once. Set on the Trash page. Since 3.43.0. |
| `diskManagement.enabled` | `false` | **Auto-rotate when full.** When on, the oldest downloads **and their files are deleted** until the library is under `maxTotalSize`. Pinned and rescued items, files still downloading and files outside the downloads folder are never deleted. |
| `diskManagement.maxTotalSize` | `50GB` | Library cap, e.g. `500GB` or `1.5TB` (binary units). Measured as the sum of catalog file sizes plus the trash, not free disk space; the trash goes first. An unreadable value means no cap. |
| `diskManagement.maxVideoSize` | none | Largest video to download, e.g. `1GB`. Bigger videos (also videos sent as files) are skipped before they are queued, for live messages and history backfills. A message link you paste in *Download from link* still downloads. Enforced since 3.11.1. |
| `diskManagement.maxImageSize` | none | The same for photos and images sent as files, e.g. `10MB`. |
| `diskManagement.sizeLimitExemptGroups` | `[]` | Chat IDs (strings) that ignore `maxVideoSize` and `maxImageSize`. Set in Settings → Size Limits → *Chats exempt from per-file limits*; only chats in your download list are offered. The total cap (`maxTotalSize`) still applies, and an exemption follows a basic group to its supergroup. Since 3.12.0. |
| `diskManagement.sweepIntervalMin` | `10` (1–1440) | Minutes between rotation sweeps. The first sweep runs 5 s after start or a settings change. |
| `advanced.diskRotator.maxDeletesPerSweep` | `5000` (1–100000) | Most downloads one sweep may delete, `advanced.diskRotator.sweepBatch` (`50`, 1–1000) at a time. |
| `advanced.integrity.intervalMin` | `60` (at least 60 is used) | Minutes between integrity sweeps, which drop catalog rows whose file is missing. Never deletes files; skips pruning when more than half of the library looks missing. `advanced.integrity.batchSize` (`64`, 1–1024) files are checked at the same time. |
| `advanced.web.sessionTtlDays` | `7` (1–365) | **Session lifetime (days)** of a new sign-in. While it is 7, `TGDL_SESSION_TTL_DAYS` counts, if that is set. |
| `advanced.share.*` | | Share links, not in the dashboard: `ttlMinSec` (60), `ttlMaxSec` (7776000, 90 days) and `ttlDefaultSec` (604800, a week, for links made through the API without a time); `rateLimitMax` (60) requests to links of single files in `rateLimitWindowMs` (60000) for each address. |
| `advanced.thumbs.hwaccel` | empty (CPU) | Hardware decoding of videos for thumbnails, under **Settings → Tools → Library health → Thumbnails**. See [AI](AI.md#hardware-acceleration). |
| `advanced.forwarder.concurrency` | `1` (1–5) | Forward jobs running at once. Higher values send several files at once and make Telegram FloodWaits more likely. |
| `advanced.forwarder.queueSize` | `256` (1–10000) | Most pending and running forward jobs. A job added over it waits as pending and is picked up once the backlog drains. |
| `advanced.forwarder.intervalSec` | `1` (0–3600) | Smallest gap in seconds between two forward starts across all workers; `0` adds no delay. Also set from the Queue page. |
| `advanced.forwarder.floodWaitAttempts` | `3` (1–10) | Sends of one upload while Telegram keeps answering with a FloodWait, before the job is put back in the queue until the wait is over. |
| `advanced.seekbar.*`, `advanced.nsfw.*`, `advanced.ai.*` | | See [AI](AI.md#settings). |

**Use low-resource profile** sets 2 concurrent downloads (1 to 2 workers), a
backpressure cap of 100, seekbar previews one at a time and only when asked for,
and switches NSFW review, face recognition and the automatic part of speech to
text, text in pictures and search by picture off.

A chat you add is not backfilled by itself, and a thumbnail is made when it is
looked at first or with **Build all**.

## Auto-forward

Auto-forward is set per chat (**Chats → a chat → Forward to**) and stored in
the chat's `autoForward` block, plus `forwardAccount`, the account that
sends. How jobs are queued, retried and recovered is described in
[Forward queue](GO-FORWARD-QUEUE.md).

| Key | Default | Meaning |
|---|---|---|
| `enabled` | `false` | Forward this chat's new files. |
| `routes` | | List of destinations, at most 100 (see below). Saved by the dashboard; one message can go to several destinations. |
| `destination` / `destinationGroupId` | | Single destination of a rule saved without `routes` (older rules). A rule that names no destination and has no `routes` keeps forwarding to the "Telegram Downloader Storage" channel, as before. |
| `captionMode` | `source` | Caption for every route that does not set its own: `source` (the source caption as it is), `none` (no caption) or `custom`. `source_info` (source caption plus source info) and the older `override` and `regex` are saved as `custom`. A rule saved before captions were configurable keeps the 2.x caption: the source caption and a link to the source post. |
| `captionBase` | `source` | For `custom`: start from the source caption (`source`) or from `caption` (`custom`). |
| `caption` | | Custom caption text, at most 4096 bytes. Variables: `{{source_caption}}`, `{{source_name}}`, `{{source_id}}`, `{{message_id}}`, `{{source_info}}`, `{{source_link}}`. |
| `regexPattern`, `regexReplacement` | | Optional find-and-replace on a `custom` caption (Go regular expression; the replacement may use the variables). Only the matching text changes; the rest of the caption stays as it is. |
| `regexLiteral` | `false` | When `true`, `regexPattern` is plain text: every occurrence is replaced exactly as typed, with no pattern syntax and no `$1` expansion in the replacement. |
| `protect` | follows `forwarding.protect` | `true`/`false` (or `on`/`off`): protected copies cannot be forwarded or saved in the destination. Unset follows the global **Forward protection** setting. A protected copy is always uploaded, so it turns `directForward` off. |
| `directForward` | `false` | Try Telegram's native forward first. If Telegram rejects it, the local file is uploaded, or the source is downloaded and uploaded when there is no local file. |
| `scanRoute` | `download` | What the live monitor and backfills do with a new message: `download` (download it; auto-forward runs after the download), `direct` (queue it for forwarding without downloading it) or `both` (queue the direct forward and download it too; the download does not forward it a second time). Needs `enabled`. |
| `deleteAfterForward` | `false` | Delete the local copy after every destination received the file. Only the local file is removed, never anything on Telegram. |

Each entry of `routes` has:

| Key | Meaning |
|---|---|
| `sourceTopicId` | Forum topic of the source chat, or `0` for all topics. A route for the message's own topic wins; an all-topics route still applies to destinations that topic route does not cover. One destination per source topic. |
| `destinationGroupId` | `me` (Saved Messages), `storage` (the "Telegram Downloader Storage" channel), a chat ID, `@username` or `t.me` link. A route without it is dropped. |
| `destinationTopicId` | Forum topic to post into, `0` for none. |
| `mirrorTopics` | `true` copies the source's topics: each message goes to the destination topic with the same name as its source topic, created on the first message when the destination has none. Each pair is remembered, so renames and restarts keep using it. Messages from General go to General. Needs `sourceTopicId` `0`, `destinationTopicId` `0` and a destination group with Topics turned on. Since 3.13.0. |
| `captionMode` | `inherit` (use the chat's caption settings, the default) or one of the modes above, with the same `captionBase`, `caption`, `regexPattern`, `regexReplacement` and `regexLiteral` keys. A route sent with `captionModeOverride: false`, or with the chat's mode and no caption or find text of its own, is saved as `inherit`. |

Any caption other than `source` normally needs an upload. With
`directForward` or a direct scan route, the message is forwarded natively
instead, without its caption (`none`) or with the caption edited afterwards
(`custom`); protected copies are always uploaded. Changing a rule affects
only jobs queued after the change.

## Environment variables

Every variable below is read by the current code. Names not listed here are
ignored.

### Server (`tgdl-server`)

| Variable | Default | Meaning |
|---|---|---|
| `TGDL_DATA_DIR` | required; `/app/data` in Docker, `./data` with the launchers | Database, sessions, thumbnails, logs and backups. Created with mode 0700. |
| `TGDL_DOWNLOADS_DIR` | `<data>/downloads` | Put media on another disk. The database and thumbnails stay in the data folder. In Docker, also mount that path into the container. |
| `PORT` | `3000` | HTTP and WebSocket port. |
| `TGDL_BIND_HOST` | all interfaces | Literal IPv4/IPv6 address to listen on, e.g. `127.0.0.1` behind a reverse proxy on the same host. |
| `TGDL_CONFIG` | see [Startup settings file](#startup-settings-file) | Path of the startup settings file. Only read from the environment. |
| `TGDL_LOG_FILE` | unset (`<data>/logs/tgdl-server.log` with the tray icon) | Also append the server log to this file. Past 10 MB it is moved to `<file>.1` at the next start. |
| `TGDL_TRAY` | `0` | `1` shows the notification-area icon on Windows (same as starting with `--tray`). Ignored elsewhere, with a warning. |
| `TGDL_SESSION_TTL_DAYS` | `7` | Lifetime of a new dashboard sign-in, 1–3650 days. A value other than 7 under **Settings → Advanced → Session lifetime (days)** wins (`advanced.web.sessionTtlDays`, 1–365). |
| `TGDL_SECURE_COOKIES` | `0` | Set to `1` when the dashboard is served over HTTPS. |
| `TGDL_RESTART_ON_EXIT` | detected | `1` when a supervisor starts the server again after it exits with code 75 (needed for *Restart now and restore* after a whole-app restore); `0` turns the button off. Docker/Podman, systemd and PM2 are detected. |
| `TRUST_PROXY` | `loopback` when unset | Which proxies may set `X-Forwarded-*`: a hop count (`1`), a comma list of IPs, CIDRs or `loopback`, `linklocal`, `uniquelocal`, or empty to trust none. The Compose file sets `1`. |
| `TGDL_BOT_API_URL` | `https://api.telegram.org` | Bot API server used by [Telegram alerts](#telegram-alerts), e.g. a self-hosted one where Telegram's address is blocked. |
| `TGDL_CSP` | on | `off` disables the Content-Security-Policy header (emergency use only). |
| `COMPRESSION_LEVEL` | `6` | gzip/deflate response compression level, 0–9. |
| `TGDL_METRICS_TOKEN` | unset | When set, `GET /metrics` requires `?token=<value>`. |
| `FFMPEG_PATH` | `ffmpeg` | ffmpeg used for everything that needs it: thumbnails, seekbar previews, copies of videos, speech, text and faces in videos. |
| `FFPROBE_PATH` | `ffprobe` beside `FFMPEG_PATH`, then on `PATH` | ffprobe used to read video durations for seekbar previews. |
| `FFMPEG_HWACCEL` | unset | Hardware video decoding for thumbnails, seekbar previews and [copies of videos](#videos-a-browser-cannot-show): `vaapi`, `qsv`, `cuda`, `videotoolbox`, `d3d11va` or `dxva2`. Overrides `advanced.thumbs.hwaccel`; a backend chosen on the seekbar page (`advanced.seekbar.hwaccel`) still wins for previews and copies. A backend that fails on the host falls back to the CPU. |
| `TGDL_VAAPI_DEVICE` | ffmpeg's default render node | VA-API render node for `FFMPEG_HWACCEL=vaapi` seekbar sprites, e.g. `/dev/dri/renderD129` on a host with two GPUs. |
| `FASTSTART_CONCURRENCY` | `2` | Parallel MP4 faststart rewrites (max 8). |
| `TGDL_DOWNLOAD_THREADS` | `4`, not from the [startup settings file](#startup-settings-file) | Parts of one file fetched at the same time (1–16). An account that gets a `FLOOD_WAIT` during a file drops to half for its next files and climbs back by one after 8 files without one. `1` fetches one part at a time, as before 3.4.15. |
| `TGDL_FILE_DC` | unset, not from the startup settings file | `auto`, `media` or `regular`: overrides the **Download route** setting (`download.route`) for every account. |
| `TGDL_HEVC_HVC1` | `1` | Renames the HEVC sample entry of new MP4 downloads from `hev1` to `hvc1` when the parameter sets are in the `hvcC` box, so Safari and every iOS browser can play them. Lossless: the file size and every sample stay the same. The hash of Telegram's original bytes is kept as `source_hash`, so duplicate detection and the NSFW blocklist still match copies saved before the change. `0` keeps Telegram's bytes unchanged. |
| `TGDL_VERIFY_CHUNKS` | `0`, not from the startup settings file | `1` checks every part against Telegram's chunk hashes. It uses 128 KiB parts one at a time, so downloads are several times slower. |
| `TGDL_TELEGRAM_DEBUG` | unset | Writes the Telegram (MTProto) client's own log to standard error: connection drops, reconnects, RPC errors. Any value logs at info level; `debug` logs everything. For troubleshooting only. |
| `WATCHTOWER_URL` | unset (`http://watchtower:8080` in Compose) | Enables **Install update** through the watchtower sidecar. |
| `WATCHTOWER_HTTP_API_TOKEN` | generated | Token shared with watchtower. When unset, it is generated once in `data/watchtower/api-token`. |
| `PUBLIC_URL` | unset | This instance's own address as seen by cluster peers. See [Cluster mode](CLUSTER.md). |
| `TZ` | host | Time zone for logs and schedules. |
| `GOMEMLIMIT` | unset | Go runtime soft memory limit, e.g. `1GiB`. Not a hard cap. |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` | unset | Proxy for plain web requests: Bot API (unless a SOCKS proxy is set in the dashboard), update check, webhooks, downloads of models. The accounts use the proxy of the dashboard. |
| `FAST_BOOT` | `0` | Docker only: `1` skips setting owner and permissions of the data folder at each start. |

The variables of `tgdl-server speech-server` are under
[Speech engine on another computer](#speech-engine-on-another-computer).

Advanced update timings, rarely needed: `UPDATE_SNAPSHOT_TIMEOUT_MS` (900000,
15 minutes, for the pre-update database snapshot), `UPDATE_BACKUP_KEEP` (5
pre-update snapshots), `UPDATE_STALL_AFTER_MS` (600000) and
`UPDATE_OVERLAY_STALL_MS` (120000).

`BACKUP_DROPBOX_CHUNK_BYTES` sets the Dropbox upload chunk size (4–148 MiB,
default 8 MiB); see [Backup](BACKUP.md).

### AI sidecars

Read by `tgdl-server` to reach the optional companion containers. An empty
value counts as unset. Details in [AI](AI.md).

| Variable | Meaning |
|---|---|
| `TGDL_NSFW_SIDECAR_URL` | URL of the `tgdl-nsfw` container, e.g. `http://tgdl-nsfw:8012`. Wins over `advanced.nsfw.sidecarUrl`. |
| `TGDL_NSFW_API_TOKEN` | Token sent to the NSFW sidecar; must equal its `TGDL_NSFW_API_TOKEN`. |
| `TGDL_NSFW_PATH_MAP` | `appPath=sidecarPath` rules when the sidecar mounts the downloads elsewhere. |
| `TGDL_FACES_SIDECAR_URL` | URL of the `tgdl-faces` container, which then does the work of the built-in face recognition. Wins over the dashboard's address. |
| `FACES_SERVICE_URL` | Same, used only when neither `TGDL_FACES_SIDECAR_URL` nor a dashboard URL is set (the 2.x compose name). |
| `TGDL_FACES_SIDECAR_TOKEN` | Token sent to the faces sidecar; must equal its `TGDL_FACES_API_TOKEN`. |
| `TGDL_FACES_PATH_MAP` | Path rules for the faces sidecar, like `TGDL_NSFW_PATH_MAP`. |

Face tuning variables from 2.x that still work: `TGDL_FACES_MIN_DETECTION_SCORE`,
`TGDL_FACES_MIN_FACE_SIZE_PX`, `TGDL_FACES_MIN_POINTS`,
`TGDL_FACES_EXCLUDE_EXTENSIONS`, `TGDL_FACES_CPU_THROTTLE_RATIO` and
`TGDL_FACES_LABEL_MATCH_EPS`, and with the container also
`TGDL_FACES_EPSILON`, `TGDL_FACES_SIDECAR_WAIT_MS`,
`TGDL_FACES_REQUEST_TIMEOUT_MS`, `TGDL_FACES_MAX_RETRIES` and
`TGDL_FACES_MAX_CONCURRENCY`. `TGDL_FACES_FILE_TYPES` and
`TGDL_FACES_BATCH_SIZE` count unless `advanced.ai.faces` has its own values.
Normally the dashboard settings are enough.

### Launchers (`runner.sh`, `run_safe.bat`, `watchdog.ps1`, `npm start`)

| Variable | Default | Meaning |
|---|---|---|
| `TGDL_SERVER_BIN` | `core-service/tgdl-server` | Run your own binary; skips the release download. |
| `TGDL_RELEASE_REPO` | `botnick/telegram-media-downloader` | GitHub repository to download the release from. |
| `TGDL_RELEASE_BASE_URL` | GitHub release of the checkout's version | Mirror for the release archive and `SHA256SUMS` (`runner.sh` only). |

The launchers do not read `.env`. Export variables in the shell, the systemd
unit or the PM2 config instead.

### Docker Compose (`.env`)

Compose reads `.env` next to `docker-compose.yml`. Start from
[`.env.example`](https://github.com/botnick/telegram-media-downloader/blob/main/.env.example).

| Variable | Default | Meaning |
|---|---|---|
| `TGDL_PORT` | `3000` | Host port mapped to the container's port 3000. |
| `TGDL_MEM_LIMIT` | `8g` (`2g` in `docker-compose.synology.yml`) | Container memory limit. |
| `PUID`, `PGID` | empty (1000:1000) | Run the app as this user and group, so its files belong to them (Unraid: 99 and 100). On the first start after a change the container hands the data folder and `TGDL_DOWNLOADS_DIR` over to the new owner, even with `FAST_BOOT=1`. |
| `TZ`, `PUID`, `PGID`, `TGDL_DOWNLOADS_DIR`, `TRUST_PROXY`, `TGDL_SECURE_COOKIES`, `WATCHTOWER_URL`, `WATCHTOWER_HTTP_API_TOKEN`, `TGDL_NSFW_SIDECAR_URL`, `TGDL_NSFW_API_TOKEN`, `GOMEMLIMIT`, `TGDL_DOWNLOAD_THREADS`, `FASTSTART_CONCURRENCY` | see above | Passed to the server. The last three are not in `docker-compose.synology.yml`. |
| `WATCHTOWER_HTTP_API_PERIODIC_POLLS` | `false` | `true` lets watchtower update all containers on a schedule, not only on **Install update**. |
| `WATCHTOWER_SCHEDULE` | `0 0 4 * * *` | When to check, as a 6-field cron (seconds first) in the container's `TZ`; default daily at 04:00. |

Nothing else in `.env` reaches the server. To pass other server variables
(`TGDL_CSP`, `COMPRESSION_LEVEL`, `TGDL_METRICS_TOKEN`, `PUBLIC_URL`,
`FFMPEG_HWACCEL`, `FACES_SERVICE_URL`, ...) add them to the `environment:` list
of the `telegram-downloader` service.

### Ignored since 3.0

`NODE_ENV`, `NODE_OPTIONS`, `TGDL_HEAP_MB`, `TGDL_GO_CORE`,
`TGDL_GO_FEATURES`, `TGDL_CORE_BIN`, `TGDL_CORE_RELEASE_URL`,
`TGDL_UID`, `TGDL_GID`, `SEEKBAR_SIDECAR_URL` and
`BACKUP_WORKERS_PER_DEST` have no effect on the 3.x server. Leaving them in
`.env` is harmless.

## Startup settings file

Most of the server variables above can also be kept in a file, so `tgdl-server`
starts by double-click, from a shortcut or at sign-in without a launcher
script. Variables already set in the environment always win, so Docker,
systemd, Scoop's `TGDL_DATA_DIR` and existing scripts behave as before.

The first file found is used:

1. the path in `TGDL_CONFIG`;
2. `tgdl-server.env` next to the executable (portable folders);
3. `tgdl-server/tgdl-server.env` in the user config folder:
   `%APPDATA%` on Windows, `~/.config` on Linux,
   `~/Library/Application Support` on macOS.

Each line is `KEY=VALUE`; `#` starts a comment and values may be quoted.
Only `TGDL_…` keys and `PORT` are accepted; any other name stops the start
instead of being ignored. `TGDL_DOWNLOAD_THREADS`, `TGDL_FILE_DC` and
`TGDL_VERIFY_CHUNKS` are read before the file and have to be set in the
environment. Relative paths in `TGDL_DATA_DIR`,
`TGDL_DOWNLOADS_DIR` and `TGDL_LOG_FILE` are relative to the file.

```text
tgdl-server config                      # show the file and its values
tgdl-server config set TGDL_DATA_DIR=D:\tgdl\data PORT=3000 TGDL_TRAY=1
tgdl-server config unset TGDL_TRAY
tgdl-server config path
```

`config set` writes to the file in use, or creates the one in the user
config folder. Restart the server to apply a change.

## Windows notification-area icon

With `TGDL_TRAY=1` (or `tgdl-server --tray`) the server shows an icon next
to the clock. Its colour shows the state: green downloading, blue
background work (backfills, forwards, backups, maintenance or a waiting
queue), grey idle, orange paused, dark grey engine stopped, red engine
error. Hover for the counts; the menu shows active and queued downloads,
speed, backfills, forwards, backups, maintenance and keep-awake, and has:

- Open dashboard, Download queue, History backfills, Downloads folder, Logs;
- Pause / Resume downloads, Restart engine, Restart server;
- **Start with Windows**: starts `tgdl-server --tray` when you sign in
  (registry `HKCU\…\Run`; also `tgdl-server autostart on|off`);
- Quit, which shuts the server down cleanly.

When the server opened its own console window (double-click, shortcut,
sign-in), the window is hidden and the log goes to
`<data>/logs/tgdl-server.log` unless `TGDL_LOG_FILE` says otherwise. A
server started from an open terminal keeps printing there. Without
`TGDL_TRAY` nothing changes.

## Data folder

```text
data/
├── db.sqlite            # settings, catalog, jobs, sessions (WAL mode)
├── secret.key           # encrypts Telegram sessions: back it up
├── sessions/native/     # encrypted Telegram logins
├── downloads/<chat>/    # media (or TGDL_DOWNLOADS_DIR)
│   └── .trash/          # deleted files that can still be restored
├── thumbs/              # generated thumbnails
├── photos/              # cached chat and profile photos
├── seekbar/             # video preview sprites (<id>.webp + <id>.json)
├── playable/            # copies of videos a browser cannot show
├── unsent/              # files of messages people may take back
├── speech/, picture-text/, picture-search/, assistant/  # downloaded models
├── backups/             # database snapshots, incl. db-pre-update-*.sqlite
├── logs/                # 2.x log files, and the log with the tray icon
└── watchtower/api-token # generated update token
```

Back up at least `db.sqlite`, `secret.key` and `sessions/`. Losing
`secret.key` makes the saved Telegram logins unreadable; you would have to
sign in again.
