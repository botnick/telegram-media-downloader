# Changelog

All notable changes to this project are documented here. The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [3.77.1] — 2027-01-01
### Changed
- The program and the Docker image are built with Go 1.27.5. SQLite (`modernc.org/sqlite` 1.64.0), the AWS SDK, `golang.org/x/crypto` and `golang.org/x/net` are updated.
- Service worker cache version `v377001`.
### Fixed
- On Windows, a playable copy of a video could fail at the last step, or leave its temporary file behind, when another program such as a virus scanner had the new file open. It is tried again for two seconds.

## [3.77.0] — 2027-01-01
### Added
- **Year in review**: how many files of the library are from a year and how large they are, every month, the busiest day, the chats with the most files, the kinds and the most liked. Press a month, a day, a chat or a kind and the library shows those files. Open it with the calendar button of the library; in January a line above the library offers the year that is over. It goes by the date of the posts and counts what is in the library now.
- `GET /api/year`.
### Changed
- Service worker cache version `v377000`.
### Fixed
- The link *On this day* under the calendar button of the library led nowhere.
- The numbers in *Catch up* led nowhere when they were pressed. They open the message they stand for.

## [3.76.1] — 2026-12-28
### Changed
- A new installation no longer gets a warning about Telegram every time a page is opened. The banner says what to do next. The texts of the first steps say *Chats*, as the menu does.
- Service worker cache version `v376001`.
### Fixed
- The dashboard open in two windows could say that the browser had reloaded the page, although nothing had happened.

## [3.76.0] — 2026-12-28
### Added
- **Your servers know what the others have archived.** Files at an archive location stay in the lists of paired servers, and play from there while the drive is connected. Before, they disappeared when they were archived. (#159)
- **Do not download what another server has**, under **Settings → Tools → Backup & sync → Cluster → Working together**: monitoring and backfills leave out a file that a paired server has from the same message. After a start, the lists of the others are read first, so a computer that was off does not fetch everything again.
- **Stand in for an owner that is away**: after the hours you choose, this server downloads the chats another one is the owner of, until that is back.
- The search for duplicates between servers counts archived copies and marks them.
### Changed
- Both choices are off at first and belong to one server. Paired servers read each other's lists once from the start after the update.
- Service worker cache version `v376000`.

## [3.75.0] — 2026-12-28
### Added
- **Archive by itself.** Files move to an archive location some days after the download, with one rule for all chats and, where you want it, a rule of a chat's own: where to, after how long, which types, and at which hours. While the drive is not connected they wait, and go on when it is back. Set it under **Settings → Tools → Backup & sync → Backup → Archive locations** or on the page of a chat. It is off until you choose a location. (#159)
- The card shows what is waiting, what was moved and when, what could not be moved and why, and the free space of each location. *Choose chats* sets a rule for several at once.
- **Archive the files of this chat** in the menu of a chat and of its conversation, and *Archive now* on its page.
### Changed
- A location that a rule sends files to cannot be removed.
- Files you restore stay in the downloads folder until you archive them yourself.
- `GET /api/archive-locations` has `free`; new: `/api/archive-rules`, `/api/archive-job/stop`.
- Service worker cache version `v375000`.
### Fixed
- Archiving a large chat frees the space as it goes, not only at the end.

## [3.74.0] — 2026-12-28
### Added
- **A conversation opens at the first new message**, with the line *New messages* above it, and the badge goes down as you scroll: of 100 new messages it says 70 after 30. Under **Settings → Dashboard** you choose where a conversation opens (first new message, newest, where you left it) and when new becomes seen (as you scroll, when you open the chat, only when you say so). Until now every chat opened at the newest message and was seen at once; *The newest message* and *When I open the chat* bring that back. (#159)
- **Seen up to here** and **New from here** in the menu of a message, **Mark as new** for a chat, and a button to the first new message.
- Messages that arrive while the end of a conversation is open appear there.
### Changed
- The media page of a chat takes its badge away once the last new file came into view, not on opening.
- `GET /api/chats/{id}/messages` has `unseen=1`, `firstUnseen` and `cursor`; `POST /api/chats/{id}/seen` takes `message`; new: `POST /api/chats/{id}/unseen`.
- Service worker cache version `v374000`.

## [3.73.0] — 2026-12-28
### Added
- **Text in pictures reads Russian and other languages in Cyrillic, Korean, Arabic, Hindi, Marathi, Tamil, Telugu and Greek**, with the choice *Thai, English and more*. Before, these came out as wrong letters. The download grows from 33 to 94 MB, the memory while reading from about 450 to 650 MB, and the server fetches the new part by itself after the update.
- Files read by an earlier version can be read again: **Settings → Text in pictures → Files already here** says how many there are. If a file cannot be read again, its text from before stays.
### Changed
- The page **Seekbar previews** shows what is there and makes or deletes previews. Its form for an external service is gone, because nothing used it, and with it `/api/maintenance/seekbar/health`, `/sidecar-test` and `/sidecar/restart`.
- Service worker cache version `v373000`.
### Fixed
- **Chinese and Japanese lines in pictures were often kept as Thai letters** with the larger choice of languages.

## [3.72.0] — 2026-12-28
### Added
- **Shared links** and **Sign out everywhere** under **Settings → Dashboard security**: see every link that still works and end it, and have every browser and phone sign in again. Both existed without a button.
- **Look for damage** and **Give free space back** for the database under **Settings → Tools → System → Recovery**.
- **Server logs show the server's log**: the last 2,000 lines since the start and new ones as they come. The page was empty, and the page of tools said "No errors in the last hour" whatever happened.
- Deletes meant for a cluster peer that was offline are sent when it is back within 7 days. Before, they were noted and forgotten.
- Faces are looked for in new videos as they arrive, when **Videos, too** is on.
### Changed
- **Settings without effect are gone**: the card *Federation*, *Backup peer*, *Stream mode*, *Idle sleep*, *Auto-backfill on first add*, *Auto catch-up after restart*, *Batch insert size*, *Auto-generate on download*, *Warn about thumb misses* and the card *Auto-optimise on download* of the videos.
- The check for adult content says how many files look like it. It used to warn about ordinary photos that "may not be 18+".
- Resolving a duplicate between cluster peers, and a delete a peer asks for, go to the trash.
- **Use low-resource profile** also stops speech to text, text in pictures and search by picture for new files.
- The README and every guide were compared with the program and corrected. The guides for backups recommended Rescue mode, which deletes files whose post still exists.
- `POST /api/config` answers `415` to anything but JSON. Gone, because they never answered anything real: `/api/system/health`, `/api/maintenance/session/export` and `/api/maintenance/faststart/auto-stats`.
- Service worker cache version `v372000`.
### Fixed
- Windows: files uploaded for an import stayed on the disk. The tests now run on Windows for every change.
- **Delete after forward** left the file when a backup had not copied it yet. It is deleted once the backup is done.
- A link to a file, and the ZIP of a selection, include files moved to an archive location.
- Bringing one of two entries of the same archived file back no longer deletes the archive copy the other one needs.
- *Retry all* for forwards gives every job its five attempts again.
- `TGDL_DOWNLOAD_THREADS`, `TGDL_FILE_DC` and `TGDL_VERIFY_CHUNKS` work from the startup settings file, `TGDL_SESSION_TTL_DAYS` after settings were saved, `TGDL_FACES_FILE_TYPES` and `TGDL_FACES_BATCH_SIZE` at all, and `FFMPEG_PATH` for thumbnails and the check for adult content.
- A backfill that waits for the queue gave up after 5 minutes instead of 15 once settings had been saved.
- Cats, hands and drawings are no longer taken for faces so easily.
- With search by picture on, pictures that clearly show it come before screenshots that only have the words somewhere, and a search of several words does not find those letters inside other words: `a cat` found texts about education.
- Speech to text wrote "Thank you." and worse under music, wind and silence. It now writes nothing when it is not clear that somebody speaks. In 55 clips of public chats that emptied 20 texts nobody had said; 52 recordings of people reading in 13 languages kept theirs.
- The small built-in AI model summed up chats in the language of the messages instead of yours.
- A wrong key for Google AI is called that.
- White text on blue buttons was dark in the light theme, and warnings in the log were yellow on white. In the check for adult content red now stands for adult content, not for its absence.

## [3.71.0] — 2026-12-28
### Added
- **Find people by name.** Give somebody a name under **Maintenance → Faces**, and the search of the library finds their photos and videos. With search by picture on, both go together: `Anna on a bike`. Everybody with a name has a place on the page **Albums**, and their files can be saved as an album, which keeps itself up to date.
- **Automations look at the picture.** *Who is in the picture* and *What the picture shows* join chat, kind, size and words: collect every photo of a person in an album, or forward pictures of receipts. A description is written in your own words and language, and you choose how well it must fit. The form shows what fits before you save.
### Changed
- A new photo of somebody known goes to them as soon as it was looked at. Before, it waited for the next scan.
- `GET /api/downloads/all?person=<name>`; `people` in `GET /api/albums`; `people`, `shows` and `alike` in automations; `person` in saved searches. Only the admin gets names.
- An older version started with this database leaves automations about people and pictures alone.
- Service worker cache version `v371000`.
### Fixed
- A long name in Thai or Chinese was cut in the middle of a letter.
- The size fields of an automation ran out of the form on narrow phones.

## [3.70.0] — 2026-12-28
### Added
- **Face recognition is built in.** **Maintenance → Faces** needs no container, no download and no graphics card any more: switch on **Recognise people** and press **Scan now**. The models ([YuNet](https://github.com/ShiqiYu/libfacedetection), MIT, and [SFace](https://github.com/zhongyy/SFace), Apache 2.0) are 10 MB and part of the program, and no picture leaves the server. Videos are looked through as well, and the best view of each person is kept. A server that has the address of a `tgdl-faces` container keeps using it.
- **Names stay when the model changes.** After changing between the container and the built-in models, a scan looks again at the files with faces, and every new face takes over the person of the old one.
### Changed
- The settings of Faces are one plain list below the people, saved as you change them. **How alike faces must be** and **Photos that make a person** replace the sliders. Gone are the fields that only concerned the container's own setup (model, graphics card, installer): set `TGDL_FACES_DETECTOR_MODEL` and `TGDL_FACES_PROVIDERS` on the container.
- `GET /api/ai/status` has `models.faces.builtIn`. Scans no longer answer `503 SIDECAR_NOT_CONFIGURED`.
- If face recognition was switched on without a container, new photos are looked at from now on.
- Service worker cache version `v370000`.
### Fixed
- Pictures of faces from WebP and HEIC files, from videos and from photos taken with the phone upright were blank or showed the wrong place.

## [3.69.0] — 2026-12-28
### Added
- **The check for adult content is built in.** **Maintenance → NSFW review** needs no container, no download and no graphics card any more: switch on **Check for adult content** and press **Scan**. The model ([nsfw-image-detection-384](https://huggingface.co/Marqo/nsfw-image-detection-384) by Marqo, Apache 2.0) is 6 MB and part of the program, and no picture leaves the server. Long pictures are looked at from end to end, and videos also when they have no hover preview yet. A server that has the address of a `tgdl-nsfw` container keeps using it, and scores made earlier stay.
### Changed
- The settings of NSFW review are one plain list below the files, saved as you change them. Gone are the fields without effect in 3.x: model name, precision, preload and wiping the cache.
- `GET /api/maintenance/nsfw/status` and `/model-status` have `builtIn`. Scan, preload and cache no longer answer `503 NSFW_SIDECAR_REQUIRED`.
- If NSFW review was switched on without a container, new downloads are scored from now on.
- Service worker cache version `v369000`.

## [3.68.0] — 2026-12-28
### Added
- **Info files for Jellyfin and Kodi.** **Settings → Download → Info files for Jellyfin and Kodi** (`download.infoFiles`, off by default) puts a small `.nfo` file beside each video with its title, caption, post date, chat and hashtags, and an `.srt` with subtitles when its speech was turned into text. Your media server then shows the videos by what they are instead of by file name. The files follow a video that is renamed, archived, edited on Telegram or deleted, also for the videos already here; files you put there yourself are never touched, and switching it off removes ours.
### Changed
- Service worker cache version `v368000`.

## [3.67.0] — 2026-12-28
### Added
- **The dashboard inside Telegram.** Switch on **Settings → Telegram bot → Open the dashboard in Telegram** and the chat with your bot gets a **Library** button that opens the dashboard as a page of the Telegram app, for phones and computers. Your Telegram account signs you in, without the password: only the account the bot is connected to, checked by the signature Telegram puts on it. The button under a file the bot sends opens that file the same way. Telegram's Back leads through the pages, and downloads and links open in the browser or in Telegram. It is off at first, asks for the password (and code) when switched on, and needs a dashboard address with HTTPS.
### Changed
- Resetting the admin password with a token from the server's log also switches this off.
- The **Dashboard address** is shown even while **Chat with the bot** is off.
- Service worker cache version `v367000`.

## [3.66.0] — 2026-12-28
### Added
- **Sign in with a passkey.** The fingerprint, face or PIN of your phone or computer, or a security key, opens the dashboard without typing the password. Add one under **Settings → Dashboard security → Passkeys**; the sign-in page then has a button for it. It stands for both steps of two-step sign-in, so adding one asks for the password and, if that is on, a code. Browsers offer passkeys over HTTPS at an address with a name, and on `localhost`; the password keeps working everywhere.
### Changed
- Resetting the admin password with a token from the server's log also removes all passkeys.
- Service worker cache version `v366000`.

## [3.65.0] — 2026-12-28
### Added
- **Let other people look at chosen chats.** Under **Settings → People**, give someone a name, tick the chats whose files they may see, and send them the link you get. They open it, press **Sign in** and have the library with those chats only: lists, search, pictures, players and totals know nothing of the rest. You choose whether they may download files and until which day, and can change it, make a new link or remove them at any time; it applies at once, also where they are signed in.
### Changed
- *Revoke all sessions* and resetting the admin password sign these people out as well.
- The read-only guest is no longer shown the tip about selecting files, nor *Admin only* when opening the settings.
- Service worker cache version `v365000`.

## [3.64.0] — 2026-12-28
### Added
- **Bring in chats exported by Telegram Desktop.** Under **Chats → Add chat or link → Telegram Desktop export**, choose the folder of an export, of one chat or of the whole account. You see which chats are in it and how much is new, then their messages and files come in, also for chats that were deleted or that you left. They can be read, searched and asked like any other chat. What you have already is not changed, so a newer export of the same chat only adds what is missing. An export that another account made of a chat you have too becomes a chat of its own.
- **Both formats work, JSON and HTML.** The web pages do not say which chat they are from: the chat is found by messages you have already or by its name, the page shows where it goes, and **Change** lets you choose another chat or keep it as one of its own. A chat whose messages are different ones is refused, so nothing gets mixed up.
### Changed
- Service worker cache version `v364000`.

## [3.62.0] — 2026-12-28
### Added
- **Videos on shared album pages play in every browser.** When a visitor's browser cannot show a video (a black picture with sound, or nothing at all), your server makes a copy that it can, as the viewer has done since 3.54.0, and the page plays it. **Download** still gives the original. Videos you open yourself are copied before those of visitors.
### Changed
- Service worker cache version `v362000`.

## [3.61.0] — 2026-12-28
### Added
- **The bot sums up your chats every day.** Choose chats under **Settings → Telegram bot → Summaries of chats**, or switch on *Send me this every day* in *Catch up* of a chat. At the summary time the bot sends a few lines for each, in its message language, with a link to the message behind every point. A chat with fewer than five new messages sends nothing; they count for the next day. The button under a summary ends them for that chat. Off until you choose a chat; needs a model under **Settings → AI** and chats that save their messages.
### Changed
- Service worker cache version `v361000`.
### Fixed
- **Windows: backups of the database and of the whole app failed** with "Access is denied".

## [3.60.0] — 2026-12-28
### Added
- **Translate a chat.** Open the menu of a conversation and choose *Translate chat*: what is on the screen is translated into the language of the page, or any other of 36, while you scroll. *original* under a message shows what was written. The menu of a single message has *Translate*, too, and so have the words under a photo or video in the viewer. Uses the model under **Settings → AI**, also the one that runs on your own server.
- Every translation is kept, so it is made and paid for once. An edited message is translated again; when a message is deleted from the library its translations go with it.
### Changed
- Service worker cache version `v360000`.

## [3.59.0] — 2026-12-28
### Added
- **The bot answers questions.** End a text to the bot with a question mark, or write it after `/ask`, and it answers from your saved messages, with a link to each message and a button for each file. Needs a model under **Settings → AI**. **Ask AI** under the files the bot found does the same.
- The bot also finds files by what they show, when search by picture is on.
### Changed
- **Ask** finds more: it looks for the words in every language your messages are written in, and reads what was said last in the chats that fit. Answers keep to the language of the question.
- Service worker cache version `v359000`.

## [3.58.0] — 2026-12-28
### Added
- **Search by picture.** Describe what you remember, like “dog on a beach” or “ถนนในป่า”, and the search of the library finds the photo, or the moment in a video. It works in about a hundred languages, on your own server, without a graphics card. Switch it on under **Settings → Search by picture**; the model (286 MB) is downloaded once.
- **More like this** in the menu of a file and in the viewer.
### Changed
- The search box of the library has room for a sentence.
- Service worker cache version `v358000`.
### Fixed
- The button *Find similar photos* on every file led to an error. It is now *More like this* and shows once search by picture is on.

## [3.57.0] — 2026-12-28
### Added
- **Ask your messages.** Write a question in **Search messages** and press **Ask**: the answer comes in the language you asked in, with a link to every message it uses. It looks at saved messages, captions, file names, spoken text and text in pictures.
- **Catch up.** The star button of a conversation sums up what was said today, in 24 hours, in 7 days or in the last 200 messages.
- **Settings → AI.** Choose who answers: a model that runs on your server (Gemma 4 in two sizes, no account and no graphics card needed), services with a free allowance (Google Gemini, OpenRouter, Groq, Z.ai, Cloudflare), or your own Ollama or LM Studio. When one is out of its allowance the next one answers. Off until you connect one, and the page says what each service does with your text.
### Changed
- The Docker image has two more small libraries (`libssl3`, `libgomp1`) for the built-in model.
- Service worker cache version `v357000`.
### Fixed
- **Import a folder with *Move*:** a file whose import was cancelled at the wrong moment ended up in the downloads folder without showing in the library. It now stays where it was until it is registered. On Windows, moving works at all.

## [3.56.0] — 2026-12-28
### Added
- **Automations.** Say which files you mean and what should happen with them: put them into an album, pin them, forward them to another chat, tell you, or move them to the trash some days after the download. Files are found by chat, kind, size and words, also words that are spoken or shown in a picture. The form shows how many files of your library fit, with pictures, and asks before it touches files you have already. Find it under **Settings → Automations**.
- Your bot and webhooks can tell you what an automation did (event `automation`).
### Changed
- Service worker cache version `v356000`.

## [3.55.0] — 2026-12-28
### Added
- **On this day.** Photos and videos posted on this date in earlier years, the best liked first, with a few of the messages people wrote that day if you save messages. A line above the library tells you when there are any, and the daily summary of your bot too. You can go to any other day, leave chats out, or switch the line off. Files flagged by the NSFW check never come up.
- **Go to a month.** The calendar button of the library shows every year and month with its number of files, for the chat, album or search you are in, and takes you there.
### Changed
- The library has a heading for every month as you scroll, not only for this week.
- Pinned files listed first have a heading of their own.
- *Deleted on Telegram* is headed by when the posts were deleted.
- Service worker cache version `v355000`.
### Fixed
- The headings of the library stayed in English until the first refresh in other languages.

## [3.54.0] — 2026-12-28
### Added
- **Every video plays (#158).** A video with sound but a black picture, or one the browser refuses, now gets a copy that every browser shows: old MPEG-4 (DivX, Xvid), AVI, HEVC and 10-bit files. The server makes it with ffmpeg when you open the video, shows how far it is, and plays it at once. The original is not changed. Copies take 10 GB at most and go when their file goes.
### Changed
- When a video cannot be played, the viewer says what to do instead of only an error number.
- Service worker cache version `v354000`.

## [3.53.0] — 2026-12-28
### Added
- **Play from Telegram.** Watch a video or listen to a song or voice message in **On Telegram** before you download it. It starts at once and you can jump to any point; only what you watch is read, and nothing is written to the disk.
### Changed
- A closer look at a post in **On Telegram** opens larger on big screens.
- Service worker cache version `v353000`.

## [3.52.0] — 2026-12-28
### Added
- **Unsent messages.** See what people take back: who, in which chat, the words, the photo or voice message, and how long it was there. It works for every chat of your accounts, added to the dashboard or not. Your server remembers new messages for two days, keeps the ones that are deleted and forgets all others. Off at first; turn it on under **Unsent messages** in the library.
- Your bot and webhooks can tell you at once who took back what.
- *Unsent messages* in the browser extension and in the chat menu of exteraGram and AyuGram opens them for the chat you are in.
### Changed
- Service worker cache version `v352000`.

## [3.51.0] — 2026-12-28
### Added
- **The best of a chat, by reactions.** *Most liked first* in **On Telegram** compares the newest thousand posts, and further back if you want, before you download anything. *Most liked* sorts your library the same way, and a chat rule skips older posts with fewer reactions than you say.
- Reactions and views are kept with every file and shown in the viewer. They are read once more when a post is two days old; files you already have get theirs little by little.
### Changed
- The options of **On Telegram** moved next to the counts, so that all kinds of files fit in one line.
- Service worker cache version `v351000`.

## [3.50.0] — 2026-12-28
### Added
- **Share an album with one link.** People without an account get a page with the photos, videos, music and documents of the album, and *Download all*. A link can expire, have a password and be revoked. You choose whether files that come later are shown too. Chat names and captions are never shown. Press **Share** in an album.
### Changed
- The sheet for sharing a file and the list of all share links are tidier, and show links to albums as well.
- ZIP downloads are written while they are sent. A large selection no longer has to fit into the memory of the server.
- Service worker cache version `v350000`.

## [3.49.0] — 2026-12-28
### Added
- **Plugin for exteraGram and AyuGram on Android.** *Save to my server* in the menu of every message downloads the post, with its album, on your server. It works in private chats and in chats that do not allow forwarding too, if an account of your server is in them. Set it up under **Settings → Browser and apps**.
- `/api/save` takes the `date` of a message, so that a number which means something else in another account is never saved by mistake.
### Changed
- Service worker cache version `v349000`.

## [3.48.0] — 2026-12-28
### Added
- **A music player.** Audio goes on playing when you close the viewer, open photos or change pages, in a bar at the bottom of the page. Press the bar for the full player:
  - title, artist, album and cover from the file instead of its name;
  - the queue of every audio file in the chat, album or search you started from, and the next one starts by itself;
  - shuffle, repeat all or one, speed, and a sleep timer;
  - lyrics when the file has them, following the song if they carry times.
- **Play** on the **Audio** tab starts all of it.
- Buttons on the lock screen, on headphones and media keys work where the browser supports them.
### Changed
- Service worker cache version `v348000`.

## [3.47.0] — 2026-12-27
### Added
- **Ask your bot.** Write a word to the bot you connected and it looks in your library: names, captions, speech and text in pictures. The answer shows small numbered pictures; press a number and the bot sends that file. `#tag` finds a hashtag and `/new` shows what arrived in the last 24 hours. This works in every Telegram app, away from home too, without opening a port.
- Every file comes with **Open post** and **Open in dashboard**. The second needs the new **Dashboard address** in **Settings → Telegram bot**. Files over 50 MB, more than a bot may send, come as these buttons only.
- An address for each file, `#/file/<id>`, opens it in the dashboard.
### Changed
- **Save what I send to the bot** is now **Chat with the bot** and covers both. If it was on, the bot answers right away.
- Service worker cache version `v347000`.

## [3.46.0] — 2026-12-27
### Changed
- **The dashboard no longer needs the internet for itself.** Icons, the default font and the viewers for text, code and animated stickers now come from your server instead of public sites. Icons cannot go missing any more when such a site is slow or blocked, and nobody outside sees who opens the dashboard. Only another font chosen under **Settings → Appearance** is still loaded from Google Fonts.
- The Content Security Policy no longer allows scripts and styles from public sites, except that font.
- Service worker cache version `v346000`.

## [3.45.0] — 2026-12-27
### Added
- **Deleted on Telegram.** When a post is deleted on Telegram and its file is here, the file gets a mark, and **Albums → Deleted on Telegram** shows all of them, latest first. This works for every chat, without rescue mode or saved messages.
- Files whose post was found deleted before, by rescue mode or in saved messages, are in it from the start.
- A notice when it happens, if you want one: **Settings → Telegram bot** and **Tell other apps** can report deleted posts. A wave of deletions makes one message. Off at first.
### Changed
- Service worker cache version `v345000`.

## [3.44.0] — 2026-12-27
### Added
- **Tell other apps.** Under **Settings → Tell other apps**, send word of new files, problems and the daily summary to:
  - **Discord**: a message in a channel, with small pictures if you like;
  - **ntfy**: a notification on your phone, through ntfy.sh or your own server;
  - **Jellyfin**: it looks for new videos as soon as some arrive;
  - **Home Assistant, n8n, a script and others**: the details of each file as JSON, signed if you give a key.
- **Send a test** before saving shows at once whether it works, and why not.
- Choose the chats whose new files are told. Files that arrive together make one message.
- While the other side is down nothing is lost: it is tried again, and after a restart it goes on where it stopped.
- `/api/webhooks`. Addresses and keys are stored encrypted and never shown again.
### Changed
- Problems and the daily summary no longer need a Telegram bot.
- Service worker cache version `v344000`.

## [3.43.0] — 2026-12-27
### Added
- **A trash with Undo.** Files you delete stay for 30 days. **Undo** shows right after deleting, and the **Trash** page brings back any of them, one by one or all at once.
  - A file returns to its folder with everything that belonged to it: albums, pin, caption, transcript, text in the picture, faces and share links.
  - It works for the library, the duplicate and look-alike finders and the NSFW review.
  - Keep files for 7 to 365 days, or turn it off to delete at once, as before.
  - When the disk runs short or the library is over its size cap, the oldest files in the trash go first, so downloads do not wait and nothing of your library is rotated out for them.
- `/api/trash`, and `trash.days` in the settings.
### Changed
- Deleted files no longer free disk space at once. **Empty trash** does.
- Deleting many files from a large library is faster.
- Service worker cache version `v343000`.

## [3.42.0] — 2026-12-27
### Added
- **A button in Telegram Web.** Point at a post on web.telegram.org or t.me and press the round button: your own server downloads it, with the rest of its album. A green tick shows what you already have. Links to posts have it in the right-click menu too.
  - Chrome, Edge and Brave: an extension that your dashboard hands out. Firefox, Safari and others: the same button as a userscript.
  - It asks for access to Telegram's pages and to your server only, and reads nothing but the numbers of the post.
- **Share from Android.** With the dashboard installed as an app (HTTPS), it is in the share menu. `/save?url=…` does the same for bookmarks and other programs.
- **Connections** under **Settings → Browser and apps**: a key for each program, which may only save posts, only look, or do everything except settings and passwords. Take one back at any time; the dashboard password is never handed out.
- `/api/save`, `/api/save/have`, `/api/tokens` and `Authorization: Bearer`.
### Fixed
- Dropping a link on the dashboard said "Queued" even when the link could not be downloaded.
### Changed
- Dropping a link of an album takes the whole album.
- Service worker cache version `v342000`.

## [3.41.0] — 2026-12-27
### Added
- **Two-step sign-in.** After the password, the dashboard asks for a code from an authenticator app (Google Authenticator, Aegis, 2FAS, Passwords on an iPhone and others). Set it up under **Settings → Dashboard security**: scan a QR code, enter one code, done.
  - Ten recovery codes let you in once each if the phone is lost.
  - Turning it on signs out every other browser. A code works once, and wrong codes are limited for all callers together.
  - Lost the phone and the codes? The password reset through the server's log can switch it off.
  - The guest password stays as it is.
- The sign-in page speaks Thai, Indonesian and Simplified Chinese too.
- `/api/auth/two-step`, and `code` in `POST /api/login`.
### Changed
- **Dashboard security** is tidier: one line for each setting, shorter explanations.
- Service worker cache version `v341000`.

## [3.40.0] — 2026-12-27
### Added
- **File names your way.** Files can be called `2026-12-27 Sunset at the beach.jpg` instead of the name on Telegram with a random code. Choose a ready-made form under **Settings → Download → File names**, or put your own together from date, caption, chat, topic and more; a `/` makes folders. You see it on files of your library before it is saved.
  - Two files never get the same name: the second gets a (2).
  - **Rename the files already here** does the same for your whole library. Downloads pause meanwhile and nothing is lost from the library.
  - Nothing changes until you choose a form.
- `download.nameTemplate` and `/api/maintenance/file-names`.
### Changed
- **Calmer settings** for text in pictures, speech to text and the Telegram bot: one line for each choice with its switch on the right, and one switch at the top for the whole feature.
- The round + button no longer covers the settings on a phone.
- New screenshots in the README and on the website.
- Service worker cache version `v340000`.

## [3.39.0] — 2026-12-27
### Added
- **Text in pictures.** Search for a word and find the photo or video that shows it: signs, screenshots, memes, captions that are part of a video. Thai, English, Chinese, Japanese and about fifty languages in Latin letters.
  - Switch it on under **Settings → Text in pictures**. It is built in: a download of 12 or 33 MB, no graphics card, and no picture leaves your server. New files are read as they arrive, the ones already here with one press.
  - The search box of the library and **Search messages** both find it. Videos open at the second the words appear.
  - Thai is found even when a vowel sign or tone mark was misread.
  - **Text** in the viewer lists the lines. Tap one in a photo to copy it and see where it is; in a video, tap to jump there.
- The search of the library also finds what is said in videos and voice messages that have their text.
- `/api/picture-text` and `/api/downloads/{id}/picture-text`.
### Changed
- Copying from the viewer's text panel works without HTTPS too.
- Service worker cache version `v339000`.

## [3.38.0] — 2026-12-27
### Added
- **Send it to your bot.** Forward a post to the bot that sends your alerts, or send it a t.me link or a file, and it is in your library a moment later. Nothing to open but Telegram.
  - Your connected accounts do the downloading, so files larger than a bot may handle work too. One post or link of an album brings the whole album.
  - The bot answers with the number of files and the chat, and changes the answer when they are saved. What you already have is not downloaded again.
  - Posts from chats your accounts are not in, or without a source, are taken from your own message to the bot. For that, send them from an account that is connected to the dashboard.
  - Only the chat the bot was connected to is listened to. Messages sent while the server was off are handled when it is back, for as long as Telegram keeps them (24 hours).
  - Switch it on under **Settings → Telegram bot → Save what I send to the bot**. It is on for bots connected from now on, and off for one connected before, in case another program reads its messages. It does not work in groups.
### Changed
- **Settings → Telegram alerts** is now **Telegram bot**.
- `/api/alerts` has `save`, `canSave` and `saveError`.
- Service worker cache version `v338000`.

## [3.37.0] — 2026-12-27
### Added
- **Albums.** Select files in the library and press **Album** to put them in one, or use **Add to album** in a file's ⋮ menu. A file can be in several albums; nothing is copied or moved. Albums are in the sidebar, on a phone under **⋮ → Albums**.
  - **A search can be an album.** Search for something and press the bookmark in the search box: the album always shows what the search finds, files that arrive later too. It remembers the chat and the type as well.
  - An album opens like the rest of the library, with the type tabs, the order and a search inside it. **Take out** removes files from it, and deleting an album keeps its files.
- **Hashtags.** The Albums page lists the hashtags in the captions of your files with their number, so a library is sorted by topic without doing anything. Tap one to see its files. The hashtags in the viewer's caption can be tapped too.
- When look-alikes are deleted, the kept file takes over their albums.
- `/api/albums` endpoints; `album` and `tag` for the library lists. Guests can look at albums, not change them.
### Changed
- Service worker cache version `v337000`.
### Fixed
- The bar with the actions for selected files was partly under the sidebar on many computer screens, and on phones some of its buttons could not be reached. It now stays in the page and every action is visible.

## [3.36.0] — 2026-12-27
### Added
- **Continue where you left off, on every device.** Stop a video on the computer and it goes on from the same second on the phone. Until now each browser only knew its own place. Closing the tab in the middle is fine too.
  - **Continue watching** above All Media lists the videos and recordings of 5 minutes or more you have not finished, with the time left. The **✕** takes one off the list; it still opens where you left it, and playing it again brings it back. The row is only there when there is something in it.
  - A thin bar on the thumbnail shows how far a video was played, a full one that you have seen it to the end.
  - Recordings of 10 minutes or more (podcasts, audiobooks) continue as well; songs start from the beginning.
  - **Settings → Video Player → Remember Position** turns all of it off for a browser. Guests share one password, so their place stays in their own browser.
- `/api/watch` endpoints, `watched` on files.
### Changed
- The last 5 % of a video, at most 3 minutes, count as the end. In a long film the last 9 minutes used to.
- Service worker cache version `v336000`.
### Fixed
- Opening the mini player again after the page had changed could show another file.

## [3.35.0] — 2026-12-27
### Added
- **Pick from Telegram.** Open a chat and choose **On Telegram** in the switch at the top (on a phone: **⋮ → Pick from Telegram**), or **Pick from Telegram** on the chat's page. You see the chat's photos and videos as they are on Telegram, before anything is downloaded. Tick what you want and press **Download** once.
  - **What you already have is marked**, also when the same file came from another chat. **Hide what I have** leaves only the rest; tap a marked one to open your copy. Files that were downloaded and are gone from the disk can be fetched again.
  - Photos, videos, files, music, voice messages and GIFs, with a search in captions and file names and a jump to a date. Tick single files, a whole day, a range (Shift) or everything shown.
  - The magnifier shows a larger picture with the caption and details; the arrow keys go on to the next.
  - The chat need not be monitored or added first. Nothing is stored until you download, and nothing runs while the page is closed.
- `/api/telegram/{id}/media`, `/picture/{message}`, `/download` and `/have` endpoints.
### Changed
- Service worker cache version `v335000`.

## [3.34.0] — 2026-12-27
### Added
- **Photos and videos that look alike.** **Settings → Tools → Library health → Duplicates** has a second list, **Look alike**: the same photo or video saved again smaller, in worse quality or with a channel's name on it. Until now only copies that were the same to the byte were found.
  - Press **Check** once; later checks only look at new files. It runs in the background at low priority and can be stopped and continued.
  - Each group shows the files side by side with their size in pixels and bytes, best one first. The best is kept and the others are marked for deletion; change that with a tap. Tap a picture to compare the files in the same place, videos too.
  - **Not the same** keeps a group from coming back. **Nearly the same too** also finds small crops, big watermarks and the same picture in other colours.
  - The kept file takes over the pin and the caption of the deleted ones. Nothing is deleted when the file to keep is missing from the disk.
- `/api/maintenance/similar` endpoints, `similar_progress` and `similar_done` events.
### Changed
- Service worker cache version `v334000`.
### Fixed
- Deleting more than about 1,000 duplicates, or 2,000 selected files, at once failed.
- After the last duplicates were deleted, the list still showed them.

## [3.33.0] — 2026-12-27
### Added
- **The library finds captions.** The search box looks at what was written with a file on Telegram, in any language, next to file and chat names. An album's caption finds every file of the album.
- **Sort by when it was posted.** **Sort & filter** has a new choice: *Latest download* (as before), *Newest post*, *Oldest post* and *Largest file*. It works in a chat, in All Media, with the type tabs and with a search, and is remembered.
- **The caption in the viewer.** Photos and videos show their words under the name, two lines at first; tap to read all of it. The list layout shows them too, and the date in the viewer is now the date of the post.
- Files you already have get their dates and captions by themselves: from saved messages at once, the rest from Telegram, 100 messages every few seconds while an account is connected. Nothing is downloaded again. Files whose message is gone keep the download date.
- An edited caption is updated in the library as well.
- `sort` for the library lists, `postedAt` and `caption` on files, `GET /api/downloads/undated`.
### Changed
- A search with several words finds files where every word is in the name, the caption or the chat name; they no longer have to be in the same place.
- Service worker cache version `v333000`.
### Fixed
- On very narrow phones the last button of the viewer was cut off.

## [3.32.0] — 2026-12-27
### Added
- **Rules for what a chat downloads.** Open a chat's settings, then **Rules** under the content filters: only messages with certain words, skip messages with others, only (or all except) some file types, a size range and a length range. They work for new messages, backfills and forwarding. See [Download rules](https://github.com/botnick/telegram-media-downloader/blob/main/docs/CONFIGURATION.md#download-rules).
  - An album counts as one: the caption is on one of its messages, and the words count for all of them.
  - Words are found in the message and the file name, in Thai too. `/…/` is a regular expression.
  - **Test on the last 200 messages** shows for every file whether it would be downloaded, and why not. Nothing is downloaded.
- **Download hours.** **Queue → ⋮ → Only download during these hours** lets the queue work at night, for example. Chats are still read all day. Links you send yourself, self-destructing media and files set to high priority start at once.
- `POST /api/groups/{id}/rules/test`, `rules` for a chat, `download.schedule.hours`.
### Changed
- Service worker cache version `v332000`.

## [3.31.0] — 2026-12-27
### Added
- **Captions over the video.** Videos with [text from speech](https://github.com/botnick/telegram-media-downloader/blob/main/docs/CONFIGURATION.md#speech-to-text) show the spoken words on the picture: the captions button in the player, or the **C** key. Long lines are cut to fit two lines, also in Thai, Chinese and Japanese. The player remembers the choice.
- **Earlier texts of edited messages.** In chats with **Save all messages** on, the text from before an edit on Telegram is now kept. Tap **edited** on a message to read every version, with what was taken away and added marked. Edits from before this version cannot be recovered.
- **What was edited or deleted, across every chat.** **Search messages** has a new filter, **Show**: *Edited* and *Deleted on Telegram* list the changes, the latest first, also without a search word. The search among edited messages finds words that are gone from the message now. A chat's **⋮** menu opens the list for that chat.
- `GET /api/chats/{id}/messages/{message}/edits`, `show` for `GET /api/messages/search`; exports contain the earlier texts.
### Changed
- Subtitles downloaded as `.srt` have shorter lines.
- Service worker cache version `v331000`.
### Fixed
- A history backfill that read a message just before it was edited could put the old text back.

## [3.30.0] — 2026-12-27
### Added
- **The speech engine can run on another computer.** A NAS or a small server leaves speech to text to a faster machine. **Settings → Speech to text → Choose the engine → Another computer** shows one Docker command with a key in it; run it there and enter the address. Without Docker, run `tgdl-server speech-server`. It is the same program and the same engine, so nothing else has to be installed.
  - Several dashboards can share one computer. Recordings wait in line, and when the computer is off the files wait and the work goes on by itself.
  - Every request needs the key. The models are downloaded on the first start and leave the memory when there is no work.
  - Other programs can use it too: it answers the OpenAI transcription API (`POST /v1/audio/transcriptions`) with text, JSON, SRT or VTT. See [Speech engine on another computer](https://github.com/botnick/telegram-media-downloader/blob/main/docs/CONFIGURATION.md#speech-engine-on-another-computer).
### Changed
- **Own server** under **Choose the engine** is now called **Other engine**.
- A speech engine that answers "not ready yet" is asked again later, and the file is not counted as failed.
- Service worker cache version `v330000`.

## [3.29.1] — 2026-12-26
The first 3.29 with files to install. 3.29.0 was only published as a Docker image, because a test in its release build needed ffmpeg. The program works the same.

New in 3.29: **a built-in engine for speech to text.** Press **Turn on** under **Settings → Speech to text**; no server, graphics card or account is needed, and the sound never leaves your server. Details are under 3.29.0 in the changelog.
### Fixed
- The tests for the built-in engine also run where ffmpeg is not installed.
### Changed
- Service worker cache version `v329001`.

## [3.29.0] — 2026-12-26
### Added
- **A built-in engine for speech to text.** One press on **Turn on** under **Settings → Speech to text**, and nothing else to install: no server, no graphics card, no account. The sound never leaves your machine.
  - Thai and English use [Paxa PoopeyASR](https://huggingface.co/paxalabs/paxa-poopeyasr-50m) by Paxa Labs, a 57 MB download. On our test sentences it got about 7 of 100 Thai letters wrong, and it reads an hour in one or two minutes on a desktop processor.
  - Every other language uses Whisper small by OpenAI (another 190 MB). The language is found out for each recording. Choose **Thai and English** if you want only the small download.
  - The models are downloaded once, continue after an interruption and are checked before use. They take memory (up to about 800 MB) only while there is work, and at most half of the processor's cores.
  - Lines end at pauses and between words, also in Thai.
- `PUT /api/speech/local`.
### Changed
- The card for speech to text offers the built-in engine first; your own server, OpenAI and Groq are under **Choose the engine**. An engine that is connected stays connected.
- Service worker cache version `v329000`.

## [3.28.0] — 2026-12-26
### Added
- **Speech to text.** Read and search what is said in videos and voice messages. Connect an engine under **Settings → Speech to text**: any server with the OpenAI transcription API, your own (such as Speaches) or a cloud service (OpenAI, Groq and others). It is tried before it is saved. Nothing is sent anywhere until you connect one.
  - New files can get their text as they arrive; **Make text for them** does the files already in the library, with progress and a **Stop** button. The work goes on after a restart. Identical files are sent once, and files over a length you choose are skipped.
  - In the viewer, **Text** opens the spoken words beside the player. The line being spoken is marked and a tap on a line jumps to it. Copy the text, or download it as subtitles (.srt). Guests can read finished texts.
  - **Search messages** also finds spoken words, in the same list. A result opens the file at that second.
  - Long recordings are cut in quiet moments. Loud stretches an engine skipped are asked again, and models that give no times get short pieces, which also keeps them from dropping words in fast or Thai speech.
  - An engine that is down or busy is tried again later and no file is lost; a file it refuses is marked and can be tried again. The API key is stored encrypted and is never sent to another server.
- `GET`/`PUT`/`DELETE /api/speech`, `PUT /api/speech/engine`, `POST /api/speech/existing` and `GET`/`POST`/`DELETE /api/downloads/{id}/transcript`. Results of `GET /api/messages/search` have `speech` and `at` for spoken words.
### Changed
- Service worker cache version `v328000`.
### Fixed
- In the light theme the viewer showed dark text and icons on its black background.
- On narrow phones the last button of the viewer could be cut off.

## [3.27.0] — 2026-12-26
### Added
- **Search messages across every chat.** One page finds text and sender names in all saved messages, newest first, with the words highlighted. Filter by chat (each shows how many messages match) and by date. A result opens its conversation at that message, and Back returns to the same place in the results. Open it from **Search or jump to…** (Ctrl+K): type anything and choose *Search messages*, or from the ⋮ menu of a conversation. It covers chats with *Save all messages* on; admin only.
- `GET /api/messages/search`.
### Changed
- Searching inside one conversation also matches words in any order. Put a phrase in "quotes" to match it exactly.
- Service worker cache version `v327000`.
### Fixed
- Five buttons and labels showed an empty space instead of their icon (backfill target, share-link cleanup, thumbnail errors, seek-bar activity and the mini player's expand button).

## [3.26.0] — 2026-12-26
### Added
- **Telegram alerts.** Get a message in Telegram when something needs you, even with the dashboard closed. Set it up under **Settings → Telegram alerts**: make a bot with @BotFather, paste its token and press Start. It tells you about:
  - a disk that is almost full (you choose the limit) and downloads that are paused because the disk is full;
  - a Telegram account that was signed out;
  - monitoring that has been down for more than 10 minutes;
  - files that could not be backed up, grouped by destination;
  - a daily summary: new files and size, the busiest chats, failures, the queue and free disk space, at the time you choose in your own time zone.
- Each problem is reported once when it starts. Disk, account and monitoring problems are reported once more when they are over. Messages that cannot be delivered are kept for 24 hours, also across a restart. Every kind can be switched off, and messages come in English, Thai, Indonesian or Simplified Chinese.
- The bot token is stored encrypted and never sent back to the browser. Only the person who opens the one-time link becomes the receiver. Alerts use the SOCKS proxy from **Settings → Proxy** when one is set.
- `TGDL_BOT_API_URL`: address of a self-hosted Bot API server, for networks where `api.telegram.org` is blocked.
### Changed
- Service worker cache version `v326000`.

## [3.25.0] — 2026-12-23
### Changed
- **New look for the saved conversation.** The page now reads like a chat app, on phones and computers, in the dark and light themes:
  - One slim bar holds the search, with the calendar inside it. *Go to the first message* and the HTML / JSON exports are in its ⋮ menu. On phones it used to take two rows of boxes.
  - Messages by one person sit together under one name with an avatar, and every person has a clearly different colour. The time shares the last line of the text.
  - Photos and videos fill their bubble and albums are a tidy grid. A file that was not downloaded shows its full name above its state.
  - The date stays in view while you scroll, and a round button takes you back to the newest message.
- **Phone header:** a chat's name has room again. Its avatar and subtitle are shown, and a running engine is a green dot instead of a label (the status bar below still spells it out).
### Fixed
- **Tablets: the page title or chat name was missing from the header** because the buttons took all the space. The engine buttons are under the status dot there.
- A poll in the saved conversation shows as one instead of an empty bubble.
- Service worker cache version `v325000`.

## [3.24.1] — 2026-12-23
### Fixed
- **File dates in the library were off by your time zone.** The server stores download times in UTC, and the gallery, the viewer and the duplicate finder read them as local time. In Bangkok, for example, a file downloaded at 12:35 showed 05:35, and files could be listed under the wrong day in *Today* / *Yesterday*. Stored times were always correct; only the display changes.
- **Viewer: the file name was squeezed to one letter on computers** by the buttons added next to it. It keeps a readable width now, and the buttons move to their own line when both do not fit. On phones the Download button was cut off at the edge when a chat name was shown.
- **Queue → Forward: the toolbar ran off the page on wide screens** and hid the search field. The forward controls have their own line now. On tablets the Queue search field no longer shrinks to a few characters.
### Changed
- New screenshots of every page on the website and in the README, including the saved conversation, backfill options, forward routes and queue, processing history, chat folders, archive locations and the file menu.
- Service worker cache version `v324100`.

## [3.24.0] — 2026-12-22
Thanks to **[@vibe-coder-swaroop](https://github.com/vibe-coder-swaroop)** for #157.
### Added
- **Plain-text find and replace in forward captions** (#157). Under **Customize caption**, a new **Plain text** checkbox below the find field replaces every occurrence of the typed text exactly as written, so `[HD]` or `(1080p)` work without knowing regular expressions. The rest of the caption stays as it is, and `$` in the replacement is kept as typed. Unchecked (the default), the find field is a regular expression as before. Routes that inherit the chat's caption inherit it too. API: `autoForward.regexLiteral` (`true`/`false`).
### Fixed
- **Forward routes ignored the chat's custom caption.** Saving a chat's forward settings stored each route with a fixed caption mode instead of "use the chat's caption", so a **Customize caption** text and its find and replace were not applied to forwarded posts, and later caption changes did not reach the routes. Routes now keep following the chat. Routes saved wrongly by earlier versions are repaired when they are forwarded and the next time the chat is saved. A route that still keeps its own caption mode shows a note with a **Use the chat caption** button.
- A blank find text is skipped as before, but in plain-text mode a find text made only of spaces is now replaced as typed.
- A chat's settings page opened by a reload or a direct link now shows in the dashboard language. Before, the whole page could stay in English.
### Changed
- Service worker cache version `v324000`.

## [3.23.0] — 2026-12-21
Thanks to **[@kyseong00](https://github.com/kyseong00)** for #156.
### Added
- **Backup completed** (#156). A new switch on each chat's settings page, under **Monitoring**, for chats you have finished backing up:
  - Marking a chat turns monitoring off, stops its running backfills and cancels its waiting downloads (after asking first).
  - While it is on, nothing more is downloaded from the chat: live posts, backfills, pasted links, stories and retries are all refused, and so are downloads that were already queued when their turn comes.
  - Starting a backfill on a completed chat asks whether to turn it off first.
  - Your files, catalog, history and Telegram membership stay as they are, so files you moved elsewhere are not downloaded again.
  - Completed chats move from their usual sidebar section to a **Backup completed** section at the bottom, collapsed until you open it. The Chats list shows them with a *Completed* badge.
  - The setting is saved with the chat and kept across restarts. API: `PUT /api/groups/{id}` with `{"completed": true}`; refused requests return `409` with code `CHAT_COMPLETED`.
### Fixed
- The sidebar's section names and file counts now follow the dashboard language. Before, they could stay in English after the page loaded.
### Changed
- Service worker cache version `v323000`.

## [3.22.1] — 2026-12-21
### Added
- **`PUID` and `PGID`** for the Docker image (#153). Set them to run the app as the host user and group that should own its files, e.g. 99 and 100 (`nobody:users`) on Unraid. Unset, the app keeps running as 1000:1000. On the first start after a change, the container hands the data folder and `TGDL_DOWNLOADS_DIR` to the new owner, also with `FAST_BOOT=1`; a share that refuses ownership changes is left as it is.
- **Unraid Community Applications** (#153): the repository now has the `ca_profile.xml` Community Applications asks for. The Unraid template uses `PUID` 99 / `PGID` 100, a 512 px icon, and lists what the app needs.
### Changed
- Service worker cache version `v322100`.

## [3.22.0] — 2026-12-19
Thanks to **[@vibe-coder-swaroop](https://github.com/vibe-coder-swaroop)** for #150 and #151.
### Added
- **Backfill from the first message** (#151). A new backfill mode, **From the first message**, starts at the chat's first message and moves forward, so files are queued (and forwarded) in the order they were posted. It sits next to Pull older, Catch up and Rescan in the backfill sheet and on the Backfill page, and can be the default under **Settings → Advanced → Default backfill mode**. With **Start from message** it begins at that message and goes newer. It takes no date window; when it is only the saved default, a run with dates goes the usual way. API: `mode: "from-first"`.
### Changed
- **Forward retries** (#150). A failing forward is now tried 5 times instead of 3, after 2 s, 10 s, 45 s and 3 min, so a short network or Telegram outage no longer uses up every try within seconds. A `FLOOD_WAIT` still waits the time Telegram asks for and does not use up a try.
- **Forwarding with a single account** (#150). When only one Telegram account is connected and a chat has no forward account chosen, that account forwards. Manual forwards no longer stop with "select a forward account" in that case.
### Security
- **Wrong passwords are also capped for all clients together** (#151): 100 per 15 minutes, on top of 10 attempts per client. A client that forges `X-Forwarded-For` or rotates addresses can no longer get around the password limit. Successful logins and password reset do not count toward it.
- **Stronger password hashing** (#151). New passwords use scrypt N=2^15, r=8, p=3 (OWASP's guidance) instead of N=2^14, p=1. The admin password hash is upgraded the next time the admin logs in; nothing to do. Stored hashes keep working as before.
- **Docker: private files stay private** (#151). On start the container makes `secret.key`, `config.json`, the database files, `sessions/` and `backups/` readable by the app user only. Media folders keep their wider permissions, and `data/watchtower/` stays readable for the updater.
- GitHub Actions are pinned to commit SHAs, and a weekly `govulncheck` report runs on the Go dependencies (#151).
- seekbar-service: go-chi/chi updated to v5.4.0.
### Changed
- Service worker cache version `v322000`.

## [3.21.3] — 2026-12-18
### Added
- **Download route setting** (#149), under **Settings → Downloads** (`download.route`):
  - *Automatic* (default) uses Telegram's file servers and moves an account to the regular servers for 30 minutes when they stop answering.
  - *Telegram file servers only* never switches.
  - *Regular servers* downloads as before 3.21.1.

  It applies on save to downloads that start afterwards, so Docker and Portainer users no longer need an environment variable. `TGDL_FILE_DC` now accepts `auto`, `media` or `regular` and overrides the setting.
### Changed
- Service worker cache version `v321300`.

## [3.21.2] — 2026-12-18
Follow-up to #149.
### Fixed
- **A network or proxy that blocks Telegram's media-only addresses could hold downloads for a long time** (3.21.1). The library opens those connections only when a request goes out, so the fallback to the regular addresses never triggered. tgdl now watches the media-only route per account and datacenter. A request gets two minutes for the route's first answer. When two requests in a row get no answer while nothing else comes back on that route either, that account downloads from that datacenter through the regular addresses for 30 minutes, including the files already running, and then tries the media-only route again. A network that resets every media-only connection counts the same way. A slow line that keeps answering other parts, and connections the media servers close now and then under load, do not count.
- **A part whose connection was closed more than 6 times in a row failed its whole download.** It is now asked again up to 20 times, as gotd's own downloader does.
- **A request could be dropped as stalled while it was only waiting** (3.21.1). The stall limit (now 5 minutes, a last resort: the library detects dead connections itself) starts when the request goes out. Waiting for a free connection or for a `FLOOD_WAIT` to pass, even one that starts during the request, no longer counts, so slow connections and busy queues are not cut off.
### Changed
- Service worker cache version `v321200`.

## [3.21.1] — 2026-12-18
Thanks to **[@kyseong00](https://github.com/kyseong00)** for the detailed report and logs in #149.
### Fixed
- **Downloads sat at 0% and backfills stopped with "wait for reconnect: context deadline exceeded"** (#149). Files were fetched through Telegram's regular addresses, where downloads of one account are held to a few MiB/s and answered with `FLOOD_WAIT`, on 12 connections that Telegram's servers closed under load. Files now come from Telegram's media-only addresses for files, as the official apps do, on 4 connections carrying 4 part requests each. Where those addresses cannot be opened, downloads use the regular ones. A request that dies with its connection, including one whose answer was lost after Telegram acknowledged it, is sent again on another connection.
- **A part that got no answer held its download forever** (#149). A try that gets no answer is now dropped and the part asked again.
- **A backfill stopped for minutes when one page was lost with its connection** (#149). The page is now asked again up to 6 times over about two minutes before the run stops and its automatic retry takes over.
### Changed
- Telegram client library gotd/td updated from v0.166.1 to v0.180.0.
- New environment variable `TGDL_FILE_DC=regular` downloads through the regular addresses as before, in case a network or proxy cannot reach the media-only ones.
- Service worker cache version `v321100`.

## [3.21.0] — 2026-12-17
Requested by **[@sampotter123](https://github.com/sampotter123)** in #147 and #148. Thank you!
### Fixed
- **Failed downloads disappeared from the Queue** (#147). The Queue page only kept the 100 most recently finished jobs, so an older failure dropped out of the **Failed** list although it was still in the database. The Failed list now holds every failed job (older ones load as you scroll), and the chip counts are the real totals.
- **A full disk used up a download's attempts in seconds** (#147). A download that fails because the disk is full now goes back to the queue without spending an attempt, and the queue pauses until there is room.
- **A backfill did not retry downloads that had failed** (#147). Every backfill mode now queues the chat's failed downloads again; **Rescan** also re-checks completed ones.
### Added
- **Low-disk pause** (#147): new setting *Minimum free disk space* (`download.minFreeGB`, default 1 GB, 0 = off). Below it no new download starts; the queue continues by itself once space is back. The Queue page shows a banner with the free space, **Check again** and **Resume anyway**.
- **Download order on the Queue page** (#147): queue order, smallest first, largest first or small files first, changing which file the downloader starts next, separate from *Sort by*, which only sorts the list.
- **Backfill options** (#147), the same in a chat's Backfill dialog and on the Backfill page: mode (*Pull older*, *Catch up*, *Rescan*), count or all, a date range, and *Start from message* (a message ID or t.me link). Settings → Advanced has the default mode (`advanced.history.defaultMode`); a run can pick another without changing it.
- **Download processing history** (#147): filters by result, search by file, chat or message ID, dates, **Retry** per entry and **Retry selected**, and links to the chat and to the message.
- **Telegram actions on files and messages** (#147), in the gallery menu, the viewer and the conversation view: **Open in Telegram**, **Copy Telegram link**, **Verify local file**, **Download from Telegram** and **Redownload from Telegram**. The conversation view shows a download button on media that isn't saved. Downloads land on the message's existing entry (pins and tags stay, no duplicates). Redownload checks the file first and only fetches it again when it is missing, empty, the wrong size or fails its stored checksum. *Download original* still saves the local file through the browser.
- **New-content badges in the sidebar** (#148): counts of messages, photos, videos, audio and files that arrived since you last opened a chat. Settings → Dashboard chooses one total, a count per type, both, or off. **New only** filters the sidebar; **Mark as seen** and **Mark all as seen** clear them. Kept by the server, so they survive restarts and match across browsers; Telegram's read status is never touched. After the upgrade, everything already in the library counts as seen.
- API: `GET /api/queue/finished`, `GET /api/queue/disk`, `POST /api/queue/disk/recheck`, `GET /api/history/defaults`, `POST /api/maintenance/processing-history/retry`, `POST /api/messages/download`, `POST /api/downloads/{id}/verify`, `GET /api/chats/unseen`, `POST /api/chats/{id}/seen`, `POST /api/chats/seen-all`; WebSocket `queue_disk_status` and `unseen_changed`; `telegramLink` on gallery items and archived messages. See [docs/API.md](docs/API.md).
### Changed
- `POST /api/history` rejects an unknown `mode` with 400 instead of treating it as *Pull older*, and accepts `startFrom` (message ID or t.me link).
- Service worker cache version `v321000`.

## [3.20.2] — 2026-12-15
Thanks to **[@jwzong](https://github.com/jwzong)** for the detailed diagnosis in #146.
### Fixed
- **Every download failed with "publish media file: invalid argument" on some NAS storage** (#146). Since 3.0.0 a finished file is moved into place with a Linux option that refuses to overwrite an existing file. Some filesystems (older ZFS, as on ZSpace NAS, and some FUSE and network mounts) reject that option itself, so every download was thrown away at the last step. When the option is rejected, a file is now published with a hard link, which refuses an existing name just as safely, and the temporary name is then removed. Storage without hard links falls back to checking that the name is free and then a plain move. Backup restores use the same path. macOS volumes that reject the equivalent option get the same fallback.
### Changed
- Service worker cache version `v320200`.

## [3.20.1] — 2026-12-15
Thanks to **[@sampotter123](https://github.com/sampotter123)** for the report in #145.
### Fixed
- **Queue page: the toolbar flickered during live updates** (#145). On the plain Queue address the page stored "not the Forward view" as an empty value instead of *no*. Every live update then switched the Forward chip's highlight on or off, and showed or hid the download controls (Pause, Resume), which moved the search box and the buttons beside it. Only the numbers change now.
- Busy forwarding no longer reloads the whole Queue page several times a second. A change in the forward queue now re-reads the queue at most every 5 seconds. When the download rows still match, it only updates them in place, so the list, scroll position, selection and open menus stay put.
### Changed
- Service worker cache version `v320100`.

## [3.20.0] — 2026-12-15
Requested by **[@sampotter123](https://github.com/sampotter123)** in #144. Thank you!
### Added
- **Media from a conversation can be stepped through.** A photo or video opened in a chat's conversation now has previous / next like the gallery, in message order. Past the loaded page it reads more of the archive by itself, keeping the conversation's topic and search; documents and audio step through each other. Closing the viewer leaves the conversation where it was.
- **Menu on gallery files:** right-click on a computer, or the ⋮ button on a tile on a touch screen (long-press still selects). It offers Open, **Show in conversation**, Pin / Unpin, Download original and Share link. It works with the keyboard too (Shift+F10 or the menu key; arrows, Escape).
- **Tools → Recovery → Message links** finds the Telegram message of files that lost it, such as files added by *Re-index from disk* whose name has no message number. It reads the chat history (nothing is downloaded), matches the files like an import does, and lists files that were matched, files to review, copies of a file already in the library, files not found on Telegram, and chats whose history could not be read. **Link** writes only catalog fields (message, Telegram media ID, topic); files, folders, history and archive locations stay as they are. The same scan fills in Telegram details older entries lack, so backfills recognise them. One chat or every chat with unlinked files.
- API: `/api/maintenance/relink` (scan, apply, cancel, clear; `relink_progress` event). Gallery items carry `messageLink` (`linked` or `unlinked`).
### Changed
- **The chat header is the same in Media and Conversation view.** The chat name, settings and **Backfill** stay in both, and a **Media | Conversation** switch replaces the old *Read saved messages* and *Gallery* buttons (Conversation is offered only for chats that save messages). On phones they are in the header menu.
- **Grid / Compact / List** moved from the header into the media toolbar, next to Filter.
- The sidebar highlights the open chat in both views and on its settings page, and no chat on All media, Settings, Queue and other pages.
- *Show in conversation* in the viewer is shown disabled with the reason when a file is not linked to a message, instead of missing. Photos opened from **People** now offer it too.
- Service worker cache version `v320000`.

## [3.19.0] — 2026-12-15
Requested by **[@sampotter123](https://github.com/sampotter123)** in #143. Thank you!
### Added
- **Settings → Dashboard.**
  - **Open on start:** All media (as before), Chats, Queue, or the last page you had open. It applies when you open the dashboard address without a page. Guests always start on All media.
  - **Open chats in:** Media or Conversation. Conversation is used only for chats with *Save all messages* on. Each chat can choose for itself on its page (*In the dashboard → Open this chat in*).
- **Your own chat folders.** Create, rename, reorder and delete them under **Settings → Dashboard → Chat folders**, and tick folders on a chat's page. They appear at the top of the sidebar, can be collapsed, and a chat can be in several. They only arrange the sidebar: download folders and monitoring are not touched. An option hides foldered chats from the type sections. The old sidebar section for chats that only have files is now called **Other**.
- **Defaults for new chats** (Settings → Dashboard): media types and *Save all messages* for chats you add from now on, including chats added by a backfill. Existing chats keep their settings.
- **Conversation navigation:**
  - **Oldest**, **Newest** and **jump to a date**. The page loads that part of the archive directly; there is no need to load older messages again and again.
  - After a jump, newer messages load when you scroll down.
  - Clicking a quoted reply loads the original message even when it is far away, or says it is not in the archive.
- **Show in conversation** in the media viewer opens the saved message a file came from, highlighted with the messages around it. It reads the local archive, so it works even after the message is gone from Telegram.
- API: `GET /api/chats/{id}/messages` accepts `around=<message id>`, `date=<unix seconds>` and `oldest=1`, and returns `jump: {anchor, found}`. Gallery items carry `messageId`.
### Changed
- Service worker cache version `v319000`.

## [3.18.0] — 2026-12-15
Thanks to **[@sampotter123](https://github.com/sampotter123)** (#142, #137) and **[@M2MTek](https://github.com/M2MTek)** (#134).
### Fixed
- **Windows: the server would not start with a data folder on a drive**, e.g. `TGDL_DATA_DIR=D:\AppData\Telegram Media Downloader` failed with `invalid uri authority: D:` (#142). The database address was built as `file://D:/…`, which SQLite reads as a host. Every place that opens a database now builds it the same way (`file:///D:/…`), including the dashboard sessions, read-only views, restore checks and update snapshots. Spaces, `%`, `#` and network shares (`\\server\share`) work too.
  - CI now starts the Windows server from the settings file with a data folder on another drive.
- **Queue page on a computer: speed, time left and size stood still** between full redraws (#137). Each row has separate labels for phones and for wider screens, and live updates only changed the first one, which is hidden on a computer. All of them are updated now. While a file downloads, the progress column also shows how much has arrived.
### Added
- **Backfills start again by themselves** after they stop on an error (#134). A long backfill that forwards files used to stop with "history queue made no progress before the stall deadline" every 20–30k messages while Telegram held the forwards back, and needed *Run again*.
  - It now continues from where it stopped after 1, 2, 4, 8, then 15 minutes, and the Backfill page shows when and which retry.
  - **Settings → Advanced → Automatic backfill retries** sets how many failures in a row without progress end it (default 5, 0 turns it off). A run that makes progress starts the count again.
### Changed
- Service worker cache version `v318000`.

## [3.17.0] — 2026-12-12
Requested by **[@Eternal998](https://github.com/Eternal998)** in #141. Thank you!
### Added
- **Download files from a channel's comments.** A channel's page has a new **Comments…** button. Telegram keeps every comment under every post in the channel's discussion group, and the button finds that group and adds it as a chat named "<channel> · Comments". It uses the channel's file types plus documents, and you can change them on the group's page. If the account is not a member yet, it joins the group after you confirm: new comments only reach members, and a private group can only be read by them.
  - Live monitoring then downloads files from new comments, and **Backfill** on the comments chat fetches older ones, without opening each post.
  - The channel's own posts, which Telegram copies into the group, are skipped (`commentsOf`), so the channel's files are not downloaded twice.
- API: `GET /api/dialogs/{id}/comments`, `POST /api/dialogs/{id}/comments/join`.
### Changed
- Service worker cache version `v317000`.

## [3.16.0] — 2026-12-11
Requested by **[@sampotter123](https://github.com/sampotter123)** in #139. Thank you!
### Added
- **Windows notification-area icon** (`tgdl-server --tray`, or `TGDL_TRAY=1`). The icon's colour shows the state: downloading, background work, idle, paused, engine stopped or engine error. Hover over it for the counts. The menu shows active and queued downloads, speed, history backfills, forwards, backups, maintenance and keep-awake. It opens the dashboard, the Queue and backfill pages, the downloads folder and the log, and has Pause / Resume downloads, Restart engine, Restart server and Quit (a clean shutdown).
  - When the server opened its own console window, the window is hidden and the log goes to `<data>/logs/tgdl-server.log`. Started from an open terminal, it keeps printing there.
- **Start with Windows**, a tick box in the icon's menu (or `tgdl-server autostart on|off`). It starts `tgdl-server --tray` when you sign in.
- **Startup settings file** (`tgdl-server.env`) on every platform, so the server starts by double-click or from a shortcut without a launcher script. It is found through `TGDL_CONFIG`, next to the executable (portable folders), or in the user config folder (`%APPDATA%\tgdl-server` on Windows).
  - Use `tgdl-server config set KEY=VALUE`, `config unset`, `config` (show) and `config path`.
  - Environment variables always win, so Docker, systemd, Scoop and existing scripts are unchanged. Unknown keys stop the start instead of being ignored.
- `TGDL_LOG_FILE` also writes the server log to a file, keeping one previous file past 10 MB.
- Scoop adds a **tgdl-server (tray)** Start menu shortcut.
### Changed
- Service worker cache version `v316000`.

## [3.15.0] — 2026-12-11
Requested by **[@sampotter123](https://github.com/sampotter123)** in #140. Thank you!
### Added
- **Download order** (Settings → Download): queue order (the default, unchanged), smallest files first, largest files first, or files below a size first (50 MB by default). With a size order, a file that has waited longer than a set time (120 minutes by default, 0 = no limit) starts first, so a steady stream of small files cannot hold a large one back for ever. A change applies to files already queued without a new backfill; running downloads continue.
- **Download priority per file.** Select rows on the Queue page and set High, Normal or Low priority. High-priority files start before everything except self-destructing media; low-priority files wait until the rest of the queue is done. Priorities can be set while the engine is stopped. Rows show their priority.
- **Queue filters**: media type (photos, videos, documents, audio, voice, GIFs, stickers), chat, and a size range in MB. Several types or chats can be chosen at once, and the filters combine with the status chips and search.
- **More sorting**: download order (the order the engine will start files), remaining size, speed and time left, and priority, next to the existing ones. A button switches between ascending and descending. The Queue page remembers its sort and filters.
- `POST /api/queue/{key}/priority`, the `priority` batch action, and `queuePos` / `priority` on queued rows of `/api/queue/snapshot`; see docs/API.md.
### Fixed
- The Queue page's toasts and selection count showed `{2}` instead of the number (for example "{2} updated"), in every language.
### Changed
- The pending part of `/api/queue/snapshot` now lists the next 1000 jobs in download order instead of the oldest 1000.
- Service worker cache version `v315000`.

## [3.14.2] — 2026-12-08
Contributed by **[@vibe-coder-swaroop](https://github.com/vibe-coder-swaroop)** in #138. Thank you!
### Fixed
- **Google Drive backups deleted every file they had just uploaded** (#138). When a resumable upload finishes, Drive answers with only the file's id, name and type unless the request asks for more. The server then saw no size or checksum, decided the upload was corrupt, deleted the new file and reported "unexpected size or checksum". The upload now asks Drive for the size and checksums. If an answer still arrives without them, the server reads the file's details back once before it decides.
### Changed
- Service worker cache version `v314200`.

## [3.14.1] — 2026-12-08
Reported by **[@sampotter123](https://github.com/sampotter123)** in #137, with a detailed WebSocket diagnostic. Thank you!
### Fixed
- **The Queue page froze while downloads kept running** (#137). Since the move to the Go server, the server never sent the dashboard a download's start, progress, retry or failure. Only finished files arrived, so progress bars and speeds stood still until the page was reloaded. The server now sends `download_start`, `download_progress` (every running job once a second, in one frame so a busy tab cannot lose a single job's updates), `download_requeued`, `download_finished`, `download_skipped` and `download_error`.
- **The Queue page catches up by itself.** It re-reads the server's queue after every WebSocket reconnect, when the tab becomes visible again, every 30 seconds while it is open, and soon after an event names a job it does not have. When nothing but the numbers changed, only the numbers are updated, so scrolling and selection stay where they were.
- A progress sample that arrives after a download finished no longer reopens the row, and a paused job's row stays paused while its last bytes are counted.
- Percentages are shown as whole numbers (`45%` rather than `45.6789%`), and the second label of the mobile row layout is updated too.
### Changed
- WebSocket events `download_start`, `download_progress`, `download_requeued`, `download_finished`, `download_skipped` and `download_error`; see docs/API.md.
- Service worker cache version `v314100`.

## [3.14.0] — 2026-12-07
Requested by **[@sampotter123](https://github.com/sampotter123)** in #135 and #136. Thank you!
### Added
- **Keep the computer awake** (#135). Settings → Download → *Keep the computer awake*: *Off*, *While downloads and other jobs run* (queued or running downloads, history backfill, imports, archive moves, backup uploads and other background jobs, plus two minutes after) or *While the server runs*. The server holds sleep itself (Windows `SetThreadExecutionState`, macOS `caffeinate`, Linux `systemd-inhibit`), so the dashboard can be closed; the screen may still turn off and the hold ends with the server. A green cup in the header shows while it is held; `GET /api/power/status`.
- **Refresh chat names** (#136). Tools → Recovery → *Chat names* asks Telegram again for every chat's name and photo, with a progress bar, the chat lists Telegram could not read in full and each chat that could not be named with the reason. *Also take the new names of chats renamed on Telegram* replaces names that are not placeholders.
- **Folder names** (#136). Tools → Recovery → *Folder names* moves a chat's files from folders named after its ID or an old name into the folder named after the chat, where its new downloads go. *Check folders* lists what would move; media-type and topic folders stay, files are never overwritten (a taken name is reported and the file stays), folders other chats also use are left alone, archived files move on a connected archive drive, the catalog follows each file, and downloads pause while files move.
### Fixed
- **Unknown chat names stayed after a refresh** (#136). One chat list Telegram could not page to its end (often *Archived chats*: "Telegram dialogs page is missing its last message") failed the whole name refresh. The refresh now uses the lists that did load, asks for missing groups and channels by ID, and a chat that fails (a photo, an ambiguous ID) no longer stops the others. A list whose last page lacks a cursor is now complete once Telegram's own chat count is reached.
### Changed
- Config: `download.preventSleep` (`off`, `jobs`, `always`). `POST /api/maintenance/resync-dialogs` takes `{"renamed": true}` and its result lists `failed` and `warnings`. New `GET`/`POST /api/maintenance/folder-names`. See docs/CONFIGURATION.md.
- Service worker cache version `v314000`.

## [3.13.0] — 2026-12-07
Requested by **[@M2MTek](https://github.com/M2MTek)** in #134. Thank you!
### Added
- **Copy forum topics when forwarding** (#134). A forward route with source topic *All topics* and a group destination has a new *Copy topics* option. Each message then goes to the destination topic with the same name as its source topic; a topic the destination does not have yet is created on its first message. Every pair is remembered, so renamed topics, restarts and later backfills keep using the same destination topic, and two source topics with the same name get two destination topics. Messages from General go to General. It works for live messages and history backfills, with native forwards and uploads. The destination must be a group with Topics turned on, and the forwarding account must be allowed to create topics there. If a copied topic is deleted in the destination, the next retry creates it again.
### Changed
- Config: `autoForward.routes[].mirrorTopics`. See docs/CONFIGURATION.md.
- Service worker cache version `v313000`.
## [3.12.0] — 2026-12-06
Contributed by **[@chengnas](https://github.com/chengnas)** in #133. Thank you!
### Added
- **Chats exempt from the per-file size limits** (#133). Settings → Downloads has a new list under *Max video size* / *Max image size*: pick any number of chats from your download list, and their live and history downloads ignore both limits. The total disk cap still applies. Queued items are re-checked, so adding or removing an exception also affects work already in the queue. When a basic group is upgraded to a supergroup, its exception moves with it.
- A limit saved with a value that is not one of the presets (from an older version or an edited config) is now shown as its own option and kept on save instead of being cleared.
### Changed
- Config: `diskManagement.sizeLimitExemptGroups` (list of chat IDs). See docs/CONFIGURATION.md.
- The size-limit selects stack on narrow screens.
- Service worker cache version `v312000`.
## [3.11.2] — 2026-12-05
Reported by **[@chengnas](https://github.com/chengnas)** in #132. Thank you!
### Fixed
- **The queue's cancel dialog had two buttons with the same label** (#132): *Cancel* (close the dialog) and *Cancel* (stop the download and discard the partial file), in every language. The buttons are now *Stop download* (*Stop downloads* for a selection) and *Keep downloading*, translated into Thai, Indonesian and Simplified Chinese (停止下载 / 继续下载).
### Changed
- Service worker cache version `v311200`.
## [3.11.1] — 2026-12-05
Reported by **[@chengnas](https://github.com/chengnas)** in #131. Thank you!
### Fixed
- **Maximum video size and maximum image size are enforced** (#131). Settings → Downloads → *Max video size* / *Max image size* were saved but never checked, so a 1.6 GB video still downloaded with a 1 GB limit. Bigger media is now skipped before it is queued, for live messages and history backfills, and queued items are checked again before the transfer starts. Videos and images sent as files count too. A message link pasted in *Download from link* still downloads, because you asked for that file. See docs/CONFIGURATION.md.
### Changed
- Service worker cache version `v311100`.
## [3.11.0] — 2026-12-04
Requested by **[@sampotter123](https://github.com/sampotter123)** in #129. Thank you!
### Added
- **Import an existing collection** (#129). Chats → a chat → Storage → *Import a folder* matches files you downloaded earlier (with this app or another one) to the chat's messages, so they join the library and are never downloaded again. The scan reads the chat's history metadata only; nothing is downloaded. Matching, always within the chat and with the exact size: a message ID in the file name, the original name, a similar name (case, separators, copy tags and number prefixes or suffixes ignored), then same size only (always reviewed). The review screen shows matched files (untick to leave out), files to review with their possible messages, files with no match, media the folder does not have and files already in the library. Matched files can be copied or moved into the downloads folder, kept in place when the folder is inside it, or registered at an archive location (#127). Each file is hashed and recorded with its chat, message and Telegram media ID; *Download the missing media* starts a full backfill that skips them. See docs/CONFIGURATION.md#import-an-existing-collection.
- API: `POST /api/import/scan`, `GET /api/import`, `POST /api/import/apply`, `POST /api/import/cancel`, `DELETE /api/import` (admin only) and the `import_progress` WebSocket event.
### Fixed
- The saved-messages page (3.10.0) and the new import page are admin-only in the dashboard router too; a guest opening the link lands on the gallery.
- A chat gallery that finished loading after you had moved to another page overwrote that page's subtitle with “N files”.
### Changed
- Service worker cache version `v311000`.
## [3.10.0] — 2026-12-04
Requested by **[@sampotter123](https://github.com/sampotter123)** in #126. Thank you!
### Added
- **Message archive** (#126). A chat's settings page has a new *Messages* section with **Save all messages** (off by default). When it is on, the text of every message is kept in the database: formatting, sender, date, replies, forwards, forum topic, albums, service messages (joins, pins, title changes…) and the name of media that was not downloaded. Edits update the text; messages deleted on Telegram stay in the archive, marked *deleted on Telegram*. New messages are saved while the monitor runs, and every page a history backfill reads is saved too, so a backfill fills in older messages. Media still follows the download filters.
- **Saved conversation page** (`#/messages/<chat>`): reads the archive as a chat, offline, with day separators, sender names, reply quotes you can jump to, forwarded-from lines, topic badges, album thumbnails that open in the viewer, and *Load older*. Search works in any language, also Thai and Chinese without spaces, and forum chats can be filtered by topic. Open it from the chat's settings (*Read saved messages*) or the new chat-history button in the gallery header (⋮ menu on phones).
- **Export a chat's messages** as one HTML page or as JSON, oldest first.
- API: `GET /api/chats/{id}/messages` and `GET /api/chats/{id}/messages/export?format=json|html` (admin only). See docs/API.md#message-archive and docs/CONFIGURATION.md#message-archive.
### Changed
- Config: per-chat `archiveMessages` (boolean; anything else is refused with `400`). It moves with the chat when a basic group is upgraded to a supergroup.
- Database: new `tgdl_chat_messages` table with a trigram full-text index (`tgdl_chat_messages_fts`), created automatically on start. *Delete chat* (purge) removes a chat's saved messages too.
- Service worker cache version `v310000`.
## [3.9.0] — 2026-12-04
Requested by **[@sampotter123](https://github.com/sampotter123)** in #128. Thank you!
### Added
- **Folders per forum topic** (#128). Settings → Download → *Folders for forum topics* chooses where files from forum groups are saved: *Chat / type* (default, unchanged), *Chat / topic / type* (`Group/Cats (5)/images/`) or *Chat / type / topic* (`Group/images/Cats (5)/`). A forum chat's settings page can override it (Forum topics → *Folders for topics*). It applies to the realtime monitor, history backfill, pasted links and the auto-forward download fallback; chats without topics keep `<chat>/<type>/`, and General-topic messages go to `General (1)`. Topic folders carry the topic ID, so a renamed topic keeps its folder and two topics with the same name never mix. Topic names are read from Telegram only while a topic layout is selected, cached for 30 minutes per chat. Archive locations keep these paths. Existing files stay where they are. See docs/CONFIGURATION.md#folders-for-forum-topics.
- **The catalog records each download's forum topic**: `downloads.topic_id` and the topic name at download time (`topic_name`), with any layout.
### Changed
- Config: `download.folderLayout` (`chat_type`, `chat_topic_type`, `chat_type_topic`) and a per-chat `folderLayout`; invalid values are refused with `400`.
- Database: new nullable `downloads.topic_id` and `topic_name` columns and the `idx_downloads_topic` index, added automatically on start.
- Service worker cache version `v39000`.

### Packaging (after the release)
- **Scoop for Windows** (#130, requested by [@sampotter123](https://github.com/sampotter123)): `scoop bucket add tgdl https://github.com/botnick/telegram-media-downloader` then `scoop install tgdl/tgdl-server`. The data folder lives in Scoop's persist folder and survives updates. See docs/DEPLOY.md#windows-with-scoop.

## [3.8.0] — 2026-12-04
Requested by **[@sampotter123](https://github.com/sampotter123)** in #127. Thank you!
### Added
- **Archive locations: move downloads to another drive and keep them in the library** (#127). Settings → Tools → Backup & sync → Backup has a new *Archive locations* card. Add a folder on the server (an external drive, a second disk or a NAS mount; in Docker, mount it into the container first), then select files or a whole chat in the library and choose *Archive*. Each file is copied to the same relative path on the archive, flushed, read back and compared by SHA-256 before the original is deleted; an existing different file is never overwritten, and a file a backup destination still has to copy waits for the backup. Archived files keep their library entry and thumbnail, show an *Archived* badge, open from the drive while it is connected, and are never downloaded again. *Restore* copies them back. Each location holds a `.tgdl-archive` marker so the app knows whether the drive is plugged in: while one is unplugged its files show *Archived · offline*, and the file check (Verify files and the hourly sweep) removes nothing. Files moved to the drive by hand are matched by *Scan* (same relative path and size), and the file check adopts them instead of forgetting them. See docs/BACKUP.md#archive-locations.
### Changed
- Chat totals in the sidebar count archived files.
- Database: new nullable `downloads.archive_location`, `archive_path` and `archived_at` columns and an `archive_locations` table, added automatically on start.
- API: `GET/POST /api/archive-locations`, `DELETE /api/archive-locations/{id}`, `POST /api/archive-locations/{id}/move|scan`, `POST /api/archived/restore`, WebSocket event `archive_job`; library items of archived files carry `storage: "archived"|"offline"` and `archiveLocation` (see docs/API.md).
- Service worker cache version `v38000`.

## [3.7.1] — 2026-12-04
Simplified Chinese contributed by **[@chengnas](https://github.com/chengnas)** in #124, and the chat-list bug reported with a precise diagnosis by **[@sampotter123](https://github.com/sampotter123)** in #125. Thank you!
### Added
- **Simplified Chinese dashboard (简体中文).** All 2,600 strings are translated. The language is picked automatically for Chinese browsers (`zh`, `zh-CN`, `zh-SG`, `zh-Hans`) and offered in Settings → Language. Switching languages now always loads English as the base, so switching back to English no longer leaves text in the previous language, and a slow language load can no longer overwrite a newer choice.
### Fixed
- **The chat list loads when Telegram leaves out a chat's last message** (#125). Telegram omits the top message of some dialogs, for example a channel that became private (`CHANNEL_PRIVATE`), most often in the Archived folder. The whole listing then failed with *Telegram dialogs page is missing its last message*. Paging now continues from the nearest earlier chat whose message is known, as other Telegram clients do. If a folder still cannot be read to the end, the chats that did load are shown with a warning, an unreadable Archived folder no longer hides the main list, and chat access states are not updated from the partial view.
- **Updating outside Docker is explained** (#121). *Install update* only works with Docker and watchtower; the dashboard now tells native-server users to download the archive for their system, replace `tgdl-server`/`tgdl-server.exe` and restart. The same steps are in docs/UPGRADING.md.
### Changed
- `GET /api/dialogs` returns `"incomplete": true` when some chats could not be listed.
- Service worker cache version `v37100`.

## [3.7.0] — 2026-11-28
### Added
- **Back up and restore the whole app from the dashboard.** Settings → Maintenance → Backup has a new *Whole-app backup* card. *Download a backup* makes one encrypted `.tgdl-backup` file holding the database, settings, encryption key and Telegram sign-ins (no media), protected by a password you choose. *Restore* uploads such a file: the server checks the password, every file's SHA-256, the database integrity, that the backup is not from a newer database version, and that there is free disk space, then offers *Restart to apply*. The swap happens at the next start before the database opens, survives a crash or power loss half-way, keeps the replaced data in `data/restore/previous-<time>/`, and on any failure puts the previous data back and still starts. Both steps ask for the dashboard password again. The restart needs a supervisor: the button appears inside Docker/Podman (`restart: unless-stopped` as in our compose files), under systemd or PM2, or with `TGDL_RESTART_ON_EXIT=1`; otherwise the page asks you to restart by hand. API: `POST /api/backup/full`, `GET /api/backup/full/{id}` and `/api/backup/full/restore/*` (see docs/API.md and docs/BACKUP.md).
### Changed
- Destination snapshots and the new whole-app backup share one archive writer; snapshot contents are unchanged.
- Service worker cache version `v37000`.

## [3.6.0] — 2026-11-28
Requested by **[@sampotter123](https://github.com/sampotter123)** in #118. Thank you!
### Added
- **Sign in with a QR code.** Settings → Accounts → Add has *Sign in with a QR code instead*: scan the code from a phone where the account is already logged in (Telegram → Settings → Devices → Link Desktop Device). No SMS or login code is needed, which helps when the code never arrives. The code refreshes by itself before it expires, accounts with two-step verification are asked for their cloud password after the scan, and accounts on another Telegram data centre are handled. API: `POST /api/accounts/auth/qr`, then poll `GET /api/accounts/auth/{sessionId}` (see docs/API.md).
### Changed
- Service worker cache version `v36000`.

## [3.5.3] — 2026-11-24

### Fixed
- **Re-posts of videos saved before 3.5.2 are recognised as duplicates again.** 3.5.2 relabels HEVC `hev1` videos on download, which changes their SHA-256. A re-post of a video already in the library from an earlier version no longer matched it and was saved a second time. Each relabelled download now also records the hash of Telegram's original bytes (`source_hash`), and duplicate detection checks both. It also matches when `TGDL_HEVC_HVC1=0` is set later.
- **The NSFW hash blocklist covers relabelled videos.** Entries saved before 3.5.2 hold the original hash; a relabelled re-post is now still removed. Blocking a relabelled file adds both its hashes.

### Changed
- **The Docker image ships the same VA-API tools as 2.x**: `i965-va-driver` for older Intel iGPUs (amd64) next to `intel-media-va-driver`, and `vainfo` to check the driver with `docker exec <container> vainfo`. Suggested by [@eason102](https://github.com/eason102) in #120.
- Database: new nullable `downloads.source_hash` column with a partial index, added automatically on start.
- Service worker cache version `v35300`.

## [3.5.2] — 2026-11-24

Contributed by **[@eason102](https://github.com/eason102)** in #119 and #120. Thank you!

### Fixed
- **HEVC videos play in Safari and on iPhone/iPad.** Many HEVC uploads on Telegram label their video track `hev1`. Safari and every iOS browser (all of them use WebKit) refuse that label with *Error 4: playback failed*, while Chrome and VLC play the same file. New downloads now have the label renamed to `hvc1` when the stream's parameter sets are in its `hvcC` box. Only four bytes of metadata change: the size and every video and audio sample stay identical, the catalog SHA-256 describes the published file, and re-uploads of the same original are still recognised as duplicates. `TGDL_HEVC_HVC1=0` keeps Telegram's bytes untouched. Files downloaded before this release are not changed.

### Changed
- **Seekbar previews use the GPU end to end with VA-API.** With `FFMPEG_HWACCEL=vaapi` (or `vaapi` in Settings → Advanced) each decoded frame used to be copied back to system memory and scaled on the CPU, which on an Intel N100 was no faster than software decoding. Frames now stay on the GPU through `scale_vaapi`, and only the small tiles are copied back. A 1080p HEVC clip on an N100 went from 141.8 s to 53.4 s. Other backends are unchanged, and a GPU failure still falls back to the CPU.
- **The Docker image ships the Intel VA-API driver** (`intel-media-va-driver`, amd64), so VA-API can start inside the container once `/dev/dri` is passed through (QSV still fails on recent Intel GPUs because Debian's ffmpeg links the legacy Media SDK).
- **Run hardware probe tests the device.** Settings → Advanced → *Run hardware probe* used to list nothing as available on every host. It now opens each backend ffmpeg was built with (`-init_hw_device`, honouring `TGDL_VAAPI_DEVICE`) and lists only the ones that work, with the first as the recommendation. It also uses `FFMPEG_PATH` like the encoders do.
- Service worker cache version `v35200`.

## [3.5.1] — 2026-11-18

### Fixed
- **A full forward queue no longer drops jobs.** An auto-forward or manual forward added while `advanced.forwarder.queueSize` jobs were waiting was recorded as failed; it now waits as pending and is picked up once the backlog drains, the way direct scan jobs already did.
- **No resend after a restart in the middle of a send.** When the server stopped while a destination was being sent, the job became "interrupted", and Retry could send that destination a second time. That destination is now marked uncertain, so an operator confirms or resends it on purpose.

### Added
- **Building on small hosts.** The Dockerfile accepts optional `GO_BUILD_JOBS`, `GO_BUILD_MAXPROCS` and `GO_BUILD_MEMLIMIT` build arguments so the image can be compiled on a 1–2 GiB Raspberry Pi, and caches Go modules and build output between builds. Defaults are unchanged. `docker-compose.yml` now passes `GOMEMLIMIT`, `TGDL_DOWNLOAD_THREADS` and `FASTSTART_CONCURRENCY` from `.env` (empty keeps the built-in defaults), and `.env.example` has a small-host block. See `docs/LOW-MEMORY-BUILDS.md`. Contributed by Zacky Achmad ([@zckyachmd](https://github.com/zckyachmd)).

### Documentation
- New forward queue guide (`docs/GO-FORWARD-QUEUE.md`); auto-forward settings, `advanced.forwarder` keys and the forward queue API are documented in CONFIGURATION.md and API.md; README, FEATURES and the project site describe forwarding, processing history and Indonesian, and thank the contributor.
- Service worker cache version `v35100`.

## [3.5.0] — 2026-11-18

Forwarding work contributed by **Zacky Achmad ([@zckyachmd](https://github.com/zckyachmd))** in #116 and #117, ported onto 3.4.19 and finished here. Thank you!

### Added
- **Durable forward queue.** Auto-forward and manual forwards now go through a queue saved in the database instead of memory, so work survives restarts. The Queue page has a Forward view with per-destination state, retry, retry-all, reconcile and pause/resume.
- **FloodWait protection for forwarding.** A Telegram FloodWait closes a per-account gate that every forward worker respects and that persists across restarts, and the job is retried after the requested wait instead of failing.
- **Forum topics and several destinations per rule**, with topic-to-topic routes, a direct scan route that forwards without downloading, protected (no-forward) copies and custom captions edited after a native forward.
- **Processing history** on the Logs page: each download attempt with its outcome, duplicate skips, forward result and local cleanup. It keeps 30 days and at most 200,000 attempts.
- **Indonesian** interface language.
- Concurrent Telegram dialog listings are coalesced on the server and in the browser.

### Safety
- A forward whose Telegram response was lost, or an upload cancelled while sending, is marked *uncertain* and never resent automatically; an operator confirms it. A job stopped before anything was sent goes back to the queue on its own.
- A download retried after a failure does not forward the message again.
- Rules saved before destinations became explicit keep forwarding to the storage channel.
- The forward queue (destinations, caption rules) is visible to admins only.

### Not included from the contributor's fork
- MCP agent control, complete instance backup/restore, Google-Drive-only media with local deletion, and the development asset mode. They are larger security and data-safety surfaces and can come in separate reviews.

### Service worker
- `VERSION = 'v35000'`

## [3.4.19] — 2026-11-04

### Fixed
- **iPhone gallery reloading itself during long scrolls.** Safari kept every gallery thumbnail it had decoded in memory, so a long scroll used up the tab's memory and iOS reloaded the page. Touch devices now request thumbnails that the browser does not keep (`/api/thumbs/{id}?lean=1` answers `Cache-Control: no-store`). In an iPhone WebKit test the page's peak memory over a comparable scroll fell from about 1.25 GB to about 0.98 GB. Desktop browsers keep caching thumbnails as before.

### Added
- The dashboard notices when the browser reloaded a page that was still in use, and shows how many gallery items and minutes it had been open, so the problem can be reported.

### Service worker
- `VERSION = 'v34190'`

## [3.4.18] — 2026-11-01

### Changed
- Go dependencies updated: the SQLite engine moves to 3.54.1 (`modernc.org/sqlite` 1.61.0), `gotd/td` moves to 0.163.0 (Telegram API layer 232), and the AWS SDK, `pkg/sftp`, `brotli` and `golang.org/x/net` get routine updates. The Go container image moves to 1.27.3.
- Cancelled database work now stops sooner: a statement waiting for a lock ends as soon as its request is cancelled instead of waiting out the busy timeout.

### Service worker
- `VERSION = 'v34180'`

## [3.4.17] — 2026-10-26

### Fixed
- FTPS uploads complete the TLS shutdown handshake before closing the data socket, preventing intermittent truncation with asynchronous FTP servers. Remote byte verification remains mandatory.
- **seekbar-service 0.4.1:** workers publish completed job results atomically after upload cleanup. Job polling, list responses and queued-job cancellation use synchronized snapshots instead of racing with generation.
- Disk-rotation test cleanup now waits for background workers before restoring shared settings, eliminating an intermittent race-test failure.
- Password recovery inputs now have accessible labels and new-password autocomplete. Login errors and reset results expose alert/status semantics for assistive technology.
- Security support guidance links to the latest stable release instead of naming an obsolete version series.

### Added
- Independent FTP/FTPS end-to-end tests launch the production executable, mirror and decrypt real files, verify same-size edits, and restore a database snapshot. CI rejects unexpected transfer retries.
- Opt-in large-file acceptance testing with a separately authorized Telegram test account, original-file SHA-256 comparison, and disk readback verification. Credentials remain outside the repository.
- Browser regression checks for keyboard password recovery and forum routing now run in main CI.
- Faces, NSFW and seekbar release publishers wait for automated sidecar tests. AI contract tests do not require downloaded model weights or a GPU.

### Service worker
- `VERSION = 'v34170'`

## [3.4.16] — 2026-10-26

### Added
- **Forum-topic forwarding routes.** Send downloaded files to selected topics in destination groups, with searchable selectors and configurable captions. Includes Thai labels.

### Changed
- **Searchable topic routing.** Route selectors now search inside their dropdown menus. Source topic choices respect the group's only/ignore filter, and topic-specific routes override the catch-all route only for the same destination.

### Fixed
- Topic route validation preserves distinct source topics and rejects malformed IDs. Removing the last route stops forwarding instead of reviving a legacy destination.
- Topic lookup failures preserve saved IDs and per-route captions instead of silently broadening the route.

### Service worker
- `VERSION = 'v34160'`

## [3.4.15] — 2026-10-18

### Changed
- **A large file downloads several parts at once** ([#111](https://github.com/botnick/telegram-media-downloader/issues/111)). Each file was fetched one 1 MiB part at a time, waiting for each part before asking for the next, so a single file's speed was set by the round trip to Telegram's datacenter rather than by bandwidth: about 1.3 MB/s far from the datacenter, whatever the plan. A file larger than one part now keeps up to 4 part requests in flight and still writes the parts in order, so the bandwidth limit, duplicate check and `.part` file behave as before; at most 4 MiB per file waits in memory. If Telegram answers an account with `FLOOD_WAIT` during a file, that account's next files use half as many parts at once, and it climbs back by one after 8 files without one. `TGDL_DOWNLOAD_THREADS` sets the ceiling (1–16); `1` restores one part at a time. Downloads with `TGDL_VERIFY_CHUNKS=1` still fetch one part at a time.
- **Telegram library updated to gotd v0.162.0** (from v0.115.0): the current Telegram API layer and the library's downloader timeout and reconnect fixes. Saved Telegram sessions keep working; no new sign-in is needed. `TGDL_TELEGRAM_DEBUG` logs are now JSON lines from Go's standard logger.
- **Built with Go 1.27.2** (server binaries and Docker image).

### Service worker
- `VERSION = 'v34150'`

## [3.4.14] — 2026-10-14

### Added
- **Settings → Download → Skip duplicates** (`download.skipDuplicates`, off by default). A photo or video that is reposted, or forwarded to another monitored chat, was never downloaded twice, but each message still got its own library entry pointing at the same file, so the gallery filled with repeats. With the option on, media already in the library under another message is not catalogued again: a forward of the same Telegram media is skipped before any download, and a re-upload with the same bytes is downloaded once to learn its hash and then dropped. A message that already has an entry is still updated normally, links you paste are always added, and an entry whose file is missing never causes a skip.

### Service worker
- `VERSION = 'v34140'`

## [3.4.13] — 2026-10-14

### Fixed
- **Find duplicates stopped part-way on large libraries.** The scan hashed every unhashed file inside the request that started it; behind a proxy that ends requests after about 100 s (Cloudflare), the rest of the scan could no longer save its hashes. It now runs in the background — the page follows its progress as before — and Stop actually stops it. A second scan is not started while one runs.

### Service worker
- `VERSION = 'v34130'`

## [3.4.12] — 2026-10-14

### Fixed
- **The disk cap deleted downloads while the disk was well under it.** Library size was the sum of every row's size, but rows for the same media (reposts, forwards, deduplicated downloads) share one file, so a shared file was counted once per row. On a library of about 3.75 TB of files this read as more than 5 TB, and the disk cap (`diskManagement.maxTotalSize`) kept deleting the oldest downloads. Library size now counts each file on disk once, and a rotated row whose file another row still uses no longer counts as space freed.
- **The dashboard showed the library larger than it is,** for the same reason. Total size and disk usage now match the files on disk.

### Service worker
- `VERSION = 'v34120'`

## [3.4.11] — 2026-10-13

### Added
- **Stickers show as pictures and animated stickers play.** Sticker tiles were a document icon and opened as "no preview". Static stickers now show their thumbnail and open as images, video stickers play in the video player, and animated stickers (`.tgs`) are drawn in the browser — still in the gallery until hovered, playing in the viewer. This includes the animated stickers 2.x saved under a `.webp` name, which are recognised by content; no file is renamed. The player (lottie-web, light build) is loaded from cdnjs the first time an animated sticker is shown.

### Fixed
- **A file with no possible thumbnail ran ffmpeg on every view.** A damaged video or an animated sticker was handed to ffmpeg again each time its tile appeared. The failure is now remembered until the file changes, so the tile's request returns at once.

### Service worker
- `VERSION = 'v34110'`

## [3.4.10] — 2026-10-13

### Fixed
- **Queued items failed when the main Telegram connection dropped.** Each item's message is refreshed on the main connection before its download; a drop failed that request ("broken pipe", "engine forcibly closed") and, during a burst, used up the item's five attempts in seconds. The refresh is now asked again once the connection is back (six tries, about 16 s).

### Service worker
- `VERSION = 'v34100'`

## [3.4.9] — 2026-10-13

### Fixed
- **A dropped download connection failed every file using it.** Under load Telegram closes download connections ("engine forcibly closed", "broken pipe", "connection dead"); each file in flight lost an attempt and, during a burst, ran out of attempts within seconds. A part whose connection died is now requested again on another pooled connection (up to six times, with a short backoff) before the file's attempt fails.

### Service worker
- `VERSION = 'v3490'`

## [3.4.8] — 2026-10-13

### Fixed
- **One refused file throttled the whole account.** Telegram can answer `FLOOD_WAIT` for a single file on every request. The download was retried forever, and every refusal closed the account's flood gate, so all other downloads got one request per wait and the worker count stayed at its minimum. A file still refused after the inline retries now fails its attempt like any other error (and ends as failed after the usual retries); waits longer than a minute remain account-wide and are rescheduled as before.

### Service worker
- `VERSION = 'v3480'`

## [3.4.7] — 2026-10-13

### Fixed
- **Downloads were about eight times slower than 2.x.** Per-chunk hash verification made every request fetch a 128 KiB hash-sized part instead of 1 MiB, and Telegram limits download requests by count (on the affected account: about five requests, then a 3–9 s `FLOOD_WAIT`). Verification is now off by default, so each request carries 1 MiB again. MTProto already authenticates every response. Set `TGDL_VERIFY_CHUNKS=1` to turn it back on.
- **A file could sit at 0 bytes for its whole attempt.** With verification on, the library re-requested chunk hashes in a loop under flood waits without fetching any data. This no longer happens with the default setting.

### Service worker
- `VERSION = 'v3470'`

## [3.4.6] — 2026-10-13

### Fixed
- **Photo thumbnails were blank in the gallery.** The thumbnail renderer seeked to 1 s before grabbing a frame, as it does for videos; on a still image ffmpeg exits successfully with an 8-byte non-WebP file, which was cached and served. Stills are no longer seeked, and a cached thumbnail that is not a real WebP is rendered again on its next request — no maintenance step is needed.

### Service worker
- `VERSION = 'v3460'`

## [3.4.5] — 2026-10-13

### Fixed
- **Downloads failed in bursts with "engine forcibly closed".** Every file opened and closed its own Telegram connection pool (a new connection, and for other datacenters a new authorization export, per file). Downloads now share one long-lived pool per datacenter, which removes the bursts and the per-file connection setup.
- **Chats whose files have no chunk hashes no longer download twice.** After the first `VOLUME_LOC_NOT_FOUND`, later files of that chat skip per-chunk verification straight away.

### Added
- `TGDL_TELEGRAM_DEBUG=1` (or `debug`) writes the MTProto client's own log to stderr for troubleshooting.

### Service worker
- `VERSION = 'v3450'`

## [3.4.4] — 2026-10-13

Same changes as 3.4.3, which had no release archives (a timing-sensitive test failed in the release build).

### Fixed
- **Some videos always failed with `VOLUME_LOC_NOT_FOUND`.** Telegram keeps no per-chunk hashes for certain files and refuses them partway through a transfer. Such a file is now remembered and its next attempt downloads without per-chunk verification; the whole file's SHA-256 is still checked afterwards. Press **Retry all** on the Queue page for items that already failed.
- **A dropped connection during a background channel repair restarted the whole monitor.** The repair now retries on its own (after 30 s, 2 min, then every 5 min).

### Changed
- Downloads request 1 MiB parts (Telegram's maximum) instead of 512 KiB, halving the round trips per file.

### Service worker
- `VERSION = 'v3440'`

## [3.4.2] — 2026-10-13

### Fixed
- **The monitor could sit in "starting" for a long time after a restart.** Channels with recorded gaps were all repaired before any download began. They are now repaired in the background (one repair at a time) while monitoring and downloads start immediately.

### Service worker
- `VERSION = 'v3420'`

## [3.4.1] — 2026-10-13

### Fixed
- **The monitor still stopped on channel gaps found while catching up.** 3.2.1 covered gaps reported by live updates; a gap found by the catch-up request itself ("Telegram history recovery required for channel …") still stopped the account. Both paths now record the gap, repair the channel in the background and keep downloading.

### Service worker
- `VERSION = 'v3410'`

## [3.4.0] — 2026-10-13

Everything 2.x did in the background is back.

### Added
- **Auto-forward** (`autoForward` per chat) re-uploads each newly downloaded file to its destination (`me`, an id, `@username`, a t.me link, or the "Telegram Downloader Storage" channel), paced through the flood guard; destinations that refuse posts pause and retry after 1 h, 6 h and 24 h. `deleteAfterForward` removes only the local copy, never anything on Telegram.
- **Self-destructing media** jumps to the front of the queue and its timer is stored, as in 2.x.
- **Disk rotation** (`diskManagement.enabled` + `maxTotalSize`): when the library is over the cap, the oldest downloads are deleted until it fits — never pinned or rescued files, files still downloading, or files shared with another chat. Status under Settings and `GET /api/maintenance/disk-rotator/status`.
- **Periodic integrity sweep** (`advanced.integrity.intervalMin`, minimum 60 min) removes catalog rows whose files are gone, and refuses to prune when more than half the library looks missing.
- **Google Drive and Dropbox backup destinations**, reusing destinations configured in 2.x; resumable uploads and checksum verification. `tgdl-server backup-oauth gdrive|dropbox` prints a refresh token on a headless server.
- **Cluster dedup sweep and conflict resolution** (Maintenance → Cluster), peer-side delete and peer thumbnails.
- **Backfill date window**: optional From/To dates on the backfill sheet (`offsetDate` / `minDate` on `POST /api/history`).

### Fixed
- `FFMPEG_HWACCEL` (vaapi/qsv/cuda) is honoured again for thumbnails and seekbars, falling back to the CPU when hardware decoding fails.
- `/metrics` reports the real accounts, active downloads, queue size and workers instead of zeros.

### Service worker
- `VERSION = 'v3400'`

## [3.3.0] — 2026-10-13

### Added
- **Face recognition works again** with an external `tgdl-faces` sidecar (`FACES_SERVICE_URL`, `TGDL_FACES_SIDECAR_URL` or the dashboard's External URL): sidecar status and doctor, Scan / Cancel, background detection of new downloads, auto-scan, re-clustering (names carry over), health/provider/detect tests, model preload and quality backfill. Faces and people from 2.x are reused as they are. Local mode (auto-downloading a sidecar binary) is not available in 3.x; run the `tgdl-faces` container instead.

### Service worker
- `VERSION = 'v3300'`

## [3.2.1] — 2026-10-13

### Fixed
- **A channel gap no longer stops all monitoring.** When Telegram reports that a channel's missed updates are too old to replay ("requires history recovery"), the server records the gap durably and repairs that channel's history in the background while every other chat keeps downloading. Before, the whole monitor stopped and restarted once per affected channel, which after a restart could cycle through many channels.

### Service worker
- `VERSION = 'v3210'`

## [3.2.0] — 2026-10-12

### Added
- **Video seekbar previews are generated again**, now with ffmpeg inside the server (no sidecar needed): automatically after each video download when `advanced.seekbar.enabled`/`autoOnDownload` are on, plus a backlog builder, rebuild, per-video regenerate, stats and health under Maintenance → Seekbar. Sprites use the same files and rows as 2.x, so existing previews keep working.
- **NSFW scanning and review work again** through the `nsfw-service` sidecar (`ghcr.io/botnick/tgdl-nsfw`): set `TGDL_NSFW_SIDECAR_URL` (or `advanced.nsfw.sidecarUrl`). Scan/cancel, auto-check of new downloads, model preload, the hash blocklist, and the review tiers with bulk delete/whitelist are all back. Without a sidecar the NSFW tab says so instead of failing; 2.x scores stay reviewable.

### Fixed
- A cancelled seekbar build reports "done (cancelled)" instead of an error.

### Service worker
- `VERSION = 'v3200'`

## [3.1.0] — 2026-10-12

### Changed
- **Downloads scale up again, as in 2.x.** The number of files downloading at once starts at **Concurrent Downloads** and, while the queue is long, grows by up to 3 every few seconds to `advanced.downloader.maxConcurrency` (default 20); when the queue empties it shrinks back toward `minConcurrency` (default 3), and a Telegram FloodWait drops it to the minimum at once. The status bar's worker count shows the current number. Set `maxConcurrency` to the same value as Concurrent Downloads to keep a fixed number.

### Service worker
- `VERSION = 'v3100'`

## [3.0.10] — 2026-10-10

### Fixed
- **Monitoring could stay off after an update.** A watchdog now checks every minute: while monitoring is switched on (it is, until you press Stop), a monitor found stopped for any reason — a start interrupted during a restart, a run that ended without an error, a maintenance action — is started again. It never interrupts a purge, an account change or a start already in progress. Monitor state changes are now written to the server log.

### Service worker
- `VERSION = 'v30100'`

## [3.0.9] — 2026-10-10

### Fixed
- **Starting the monitor could silently fall back to "stopped".** A start that first repairs missed channel history can take many minutes, and it was tied to the dashboard request: when the request timed out (60 s in the dashboard) or the tab closed, the whole start was cancelled. Start and Restart now run on the server and continue on their own; the dashboard gets the current state (usually "starting") and follows the live status. Resuming after Recovery no longer has a 30 s limit either.

### Service worker
- `VERSION = 'v3090'`

## [3.0.8] — 2026-10-10

### Fixed
- **Backfills stopped with "history queue made no progress before the stall deadline" while downloads were running.** With several backfills feeding one queue and large videos, the queue could stay full for longer than the stall window. Bytes still arriving now count as progress, so only a queue that really stopped moving is aborted.

### Service worker
- `VERSION = 'v3080'`

## [3.0.7] — 2026-10-10

### Fixed
- **Leaving chats that are already gone on Telegram failed.** Chats left, removed or deleted earlier stay in the app's list but no longer appear in the account's dialogs; leaving them reported "dialog is not in the selected account's current dialogs", and the bulk dialog skipped chats no account holds. Such chats now count as left and are removed from the app (and their files deleted when chosen), one at a time or in bulk with any connected account.

### Service worker
- `VERSION = 'v3070'`

## [3.0.6] — 2026-10-09

### Fixed
- **Install update could fail on large libraries.** The pre-update database snapshot had 60 s; a 2.3 GB database took 57 s on a NAS. The default is now 15 minutes (`UPDATE_SNAPSHOT_TIMEOUT_MS` still overrides it).

### Service worker
- `VERSION = 'v3060'`

## [3.0.5] — 2026-10-09

### Added
- **Automatic updates for the whole stack.** In the bundled compose files, autoheal and watchtower now track `:latest` and carry the watchtower label, so watchtower keeps all four containers current, itself included. Set `WATCHTOWER_HTTP_API_PERIODIC_POLLS=true` in `.env` to update on a schedule (`WATCHTOWER_SCHEDULE`, default daily 04:00); **Install update** keeps working either way.

### Fixed
- **"New version available" never appeared.** The update check asks GitHub releases again (newest stable `vX.Y.Z`, cached 10 minutes) instead of always reporting the check as unreachable.

### Service worker
- `VERSION = 'v3050'`

## [3.0.4] — 2026-10-09

### Fixed
- **The monitor stayed stopped after an error.** When Telegram reports a gap in a channel ("requires history recovery") or a connection drops, the monitor now restarts on its own while monitoring is switched on — after 5 s, then 30 s, 1 min and every 5 min if it keeps failing. The restart repairs the channel's missed messages first. Stopping the monitor by hand still keeps it stopped.

### Service worker
- `VERSION = 'v3040'`

## [3.0.3] — 2026-10-09

### Fixed
- **Settings → Tools → Recovery said "N chats can't be reached" but Open showed an empty page.** Those chats are reviewed on **Chats → Deleted / unavailable** (where they can be left in bulk); Open now goes there whenever the card reports unreachable chats. The Recovery page itself still hides entries you chose to ignore.

### Service worker
- `VERSION = 'v3030'`

## [3.0.2] — 2026-10-09

Upgrades from long-running 2.x installs.

### Fixed
- **Downloads failed with `no such column: d.telegram_media_kind` on databases first created by early 2.x releases.** On start the server now adds every column, table and index of the current schema that an older database lacks (columns are only added, never changed or removed). Use **Retry all** on the Queue page for items that failed on 3.0.0/3.0.1.
- **The status bar showed `dev` instead of the build commit.** `/api/version` now reports the Docker build's commit and time, or the commit a binary was built from.

### Service worker
- `VERSION = 'v3020'`

## [3.0.1] — 2026-10-09

Telegram FloodWait protection for downloads and every other Telegram request.

### Fixed
- **FloodWait is respected again.** Each account's requests (including the per-datacenter download connections) pass one flood gate and a request-rate limit. A wait of up to 60 s is slept through and retried, as 2.x did; a longer wait pauses only that account's queue until Telegram allows it again, and the affected item is rescheduled for that moment without using up one of its retry attempts.
- **Add-account wizard:** a cancellation racing a submitted step could leave the flow in an error state without a message.

### Service worker
- `VERSION = 'v3010'`

## [3.0.0] — 2026-10-09

One native Go server replaces the Node backend: a single `tgdl-server` binary (or the Docker image) runs the dashboard, Telegram accounts, downloads, backups and maintenance. Existing data folders and Telegram sessions are reused in place.

### Upgrading from 2.x
- **Nothing to change.** `docker compose pull && docker compose up -d`, the dashboard's *Install update* button, or `git pull` + restart keep the same image name, port, `./data` folder, container user (`node`, uid 1000), `.env`, dashboard password, signed-in browsers, share links and Telegram logins. Saved gramJS logins are converted once to `data/sessions/native/`; the originals stay in place.
- **2.x compose files keep working.** Their `node scripts/healthcheck.js` healthcheck and Synology's `node src/web/server.js` command are mapped to the Go server, and the entrypoint again fixes data ownership and joins the `/dev/dri` group before dropping privileges.
- **Split-disk installs:** `TGDL_DOWNLOADS_DIR` is honoured for serving, backups, purge and reset.
- **Without Docker:** `./runner.sh`, `run_safe.bat`, `npm start` and `pm2 start ecosystem.config.cjs` download and verify the matching `tgdl-server` release on first start; no Node or Go toolchain is needed.
- **Not yet in 3.0:** Google Drive and Dropbox backup destinations; hardware-accelerated thumbnails (`FFMPEG_HWACCEL` is ignored, thumbnails use the CPU); new face detection, NSFW scoring and seekbar previews (results from 2.x stay visible). Roll back by restoring `data/backups/db-pre-update-*.sqlite` with 2.32.1.

### Changed — runtime
- **Node.js is gone.** No `npm install`, Node runtime, gramJS or proxy process is shipped. Native archives for Linux, Windows and macOS (amd64/arm64, plus Linux arm and 386) and the Docker image (now also arm64) each contain one executable with the dashboard embedded.
- **Telegram runs on gotd (MTProto in Go).**

### Added
- **Leave dead chats in bulk.** The Chats page's *Deleted / unavailable* tab has *Select* and *Select all*. Leave the selected chats from one confirmed account, either keeping downloaded files or deleting their files, download history and settings (typed count required). Removals run one at a time, stop if Telegram asks to wait, and only chats Telegram confirms are cleaned up. Chats that still work are never removed in bulk.
- **Deleted, restricted and inaccessible chats are separated** into their own tab with Telegram's reason, *Check again*, and a per-chat *Leave / remove from Telegram* for the selected account. Dead rows no longer show Backfill or an idle Monitor switch.
- **Media facts for duplicate detection.** Each download records MIME type, width × height, duration, forward origin and Telegram's stripped thumbnail, so re-uploaded copies can be matched later. Existing Telegram-ID and SHA-256 deduplication is unchanged.
- **Native backups:** local, S3, SFTP, FTP/FTPS and TGDB encrypted archives with verified publication, crash recovery and offline restore.
- **Native cluster peers:** pairing, durable catalog sync and ranged media transport.
- **Native Stories, URL downloads, history backfill and jobs-only account runs** on a durable work queue that survives restarts.
- **Live aggregate bandwidth limit** across all downloads, and Telegram connections through configured proxies.

### Changed
- **Duplicates are skipped before download** by Telegram media identity, then confirmed by SHA-256 after transfer.
- **Chat list and profile photos load without starting the monitor**; photos download lazily and are cached.
- **Dashboard sessions are revoked server-side** and their WebSockets closed; HTTP security headers and bounded compression are applied natively.
- Thumbnails, faststart, purge and recovery cleanup run in Go.

### Removed
- Unused settings, the Node development toolchain and the contract-only test harness.

### Fixed
- **One-click update** works on the Go server: watchtower ping, DB integrity check, verified pre-update snapshot, trigger and update history, including the update that came from 2.x.
- **An old single-account `session.enc` left beside migrated accounts** is ignored as 2.x did, instead of stopping the monitor with a duplicated-key error.
- **Release notes show the newest versions right after an update.** The in-app viewer could show a copy of the changelog the browser kept for up to an hour, so a freshly updated dashboard listed older releases only. It now revalidates the file on every open.

### Service worker
- `VERSION = 'v3000'`
## [2.32.1] — 2026-09-30

One-click update works again on the watchtower sidecar; LOCATION_INVALID downloads recover.

### Fixed
- **One-click update no longer reports "ping timed out" while it is actually updating.** The pre-flight ping sent `HEAD /v1/update`, which watchtower treats as a real update request: it started pulling the new image and held the reply past the 5 s cap, so the dashboard showed a failure although the update then went through. The ping now asks `/` (any reply means the sidecar is up), and a trigger that is still pulling after 15 s counts as started.
- **`LOCATION_INVALID` downloads recover or fail cleanly.** Like an expired file reference, it now re-fetches the message and retries with the fresh media. If the message or its media was deleted, the job fails at once with "Media no longer available on Telegram" instead of retrying the stale location five times.
- **No more `TimeoutNegativeWarning` in the log during history scans.** gramJS computes the pause between message chunks as a negative number; the pause is now floored at zero.
- **Synology: the watchtower sidecar starts when the update token is set in `.env`.** The app now always creates `data/watchtower/` at boot; before, it only did when it generated the token itself, and Synology's Docker refuses a bind mount whose source folder is missing.

### Documentation
- **Docs refresh.** README has a FAQ and a clearer overview; every guide has front matter and an intro line, and stale flags (the removed `faces-openvino` profile, `TGDL_GO_CORE` and `TGDL_GO_FEATURES`) are gone. The docs are published with GitHub Pages from `/docs`; `llms.txt` (root and `docs/`) indexes them for AI assistants. CONTRIBUTING and SECURITY list the Go toolchain (`npm run build:core`), the contract suite (`npm run test:contract`) and the supported version.

### Service worker
- `VERSION = 'v2321'`
## [2.32.0] — 2026-09-30

tgdl-core serves every media byte; Node no longer serves files itself.

### Changed
- **tgdl-core 0.4.0 serves every media byte; Node's own file serving is gone.** tgdl-core now also answers what it used to hand back to Node: `412` (`If-Match` / `If-Unmodified-Since`, which used to be a 500), `416`, ranges, symlinks inside the allowed roots, a missing file (`404`) and a session in its renewal window. It never writes the database: it tells Node afterwards (a session to extend, a missing file to prune and broadcast). A media response in the renewal window carries no `Set-Cookie`; the next dashboard request renews the cookie. Inline HEIC stays a Node transform (sharp) that tgdl-core proxies. Removed from Node: the local `/files` branch, `/photos` serving, thumbnail cache-hit fast path and the `X-Tgdl-Accel` hand-back. A dotfile or a directory under `/files` is now a plain `404 File not found`.

### Service worker
- `VERSION = 'v2320'`
## [2.31.0] — 2026-09-30

Videos, photos and thumbnails are served by tgdl-core (Go) and keep playing while the server is busy; one-click updates work out of the box on Docker; cluster peers must be paired.

### Security
- **The shared cluster token no longer authenticates a peer that was never paired.** A cluster API request signed with the token was accepted for any `X-Peer-Id`. The legacy fallback now applies only when the id is an already-paired peer; anything else gets 401. Paired peers and the pairing handshake are unchanged.

### Changed
- **The Install update button works without a compose profile.** The `watchtower` service is now part of the default `docker-compose.yml` (already so in the Synology file). It is idle: HTTP-API-only, no periodic polling unless `WATCHTOWER_HTTP_API_PERIODIC_POLLS=true`, no published ports, label-scoped. Existing users re-download the compose file once; old files keep working unchanged.
- **README has an "Updating" section** (Install update button, or `docker compose pull && docker compose up -d`); the Docker docs link to it.

### Changed
- **The Install update button works without a compose profile.** The `watchtower` service is now part of the default `docker-compose.yml` (already so in the Synology file). It is idle: HTTP-API-only, no periodic polling unless `WATCHTOWER_HTTP_API_PERIODIC_POLLS=true`, no published ports, label-scoped. Existing users re-download the compose file once; old files keep working unchanged.
- **README has an "Updating" section** (Install update button, or `docker compose pull && docker compose up -d`); the Docker docs link to it.

### Fixed
- **The bundled watchtower needs no token setup.** The app generates a random token once (`data/watchtower/api-token`), watchtower reads it from that file (the fork supports file-path secrets) and starts only after the app is healthy, so it no longer exits and restart-loops with an empty token. A `WATCHTOWER_HTTP_API_TOKEN` in `.env` still overrides it.
- **Watchtower failed on Docker Engine 29+** with "client version 1.25 is too old". The archived `containrrr/watchtower:1.7.1` is replaced by the maintained fork `nickfedor/watchtower:1.22`, which negotiates the API version (same labels, `/v1/update` endpoint and bearer token; the endpoint is enabled with `WATCHTOWER_HTTP_API_ENDPOINTS=update`).
- **Removed the `faces-openvino` profile.** It pointed at `ghcr.io/botnick/tgdl-faces:openvino-latest`, which was never published.

### Service worker
- `VERSION = 'v2310'`
## [2.30.0] — 2026-09-30

tgdl-core, the Go engine, now does the heavy file work (hashing, file checks, folder walks, face clustering); the Content-Security-Policy is editable in Settings; cluster pairing, direct streams and background engines work; API security fixes.

### Security
- **The update status routes need a session.** `GET /api/update/status`, `/api/auto-update/status` and `/api/update/history` answered anonymous callers (they sit before the dashboard's auth check, like `POST /api/update`, which was closed earlier). They now answer 401 without a session. Guests keep the capability probe the status bar's "Update available" sheet reads; the job status and the update history are admin-only (403), like the Maintenance pages that show them.
- **The config API no longer returns the share secret, the guest password hash or the proxy password.** `GET /api/config` answers `web.shareSecretSet`, `web.guestPasswordHashSet` and `proxy.passwordSet` instead, like the sidecar tokens; a save that leaves them out keeps the saved values. `/api/maintenance/config/raw` redacts the share secret and the guest hash too.
- **The factory reset needs an explicit confirmation.** `DELETE /api/purge/all` wiped every file, row, cached thumbnail and group entry on a bare request. It now requires the body `{"confirm": "DELETE ALL"}` — the dashboard's Purge All Data button (after its two confirmation sheets) sends it — and answers anything else with `400 {code: "CONFIRM_REQUIRED"}` without touching anything. A dashboard tab opened before the update gets that message in its error toast; reloading the page fixes it.

### Changed
- **tgdl-core, the app's Go engine, now does the heavy file work, and it is required.** It handles:
  - file hashing (download-time duplicate check, Find duplicates, the NSFW hash blocklist);
  - Verify files and the boot and hourly integrity sweep;
  - Re-index from disk;
  - the disk-usage figure shown while the library is empty;
  - face clustering.
  The Node code it replaced is removed: the hash worker pool, the `fs.stat` sweep, the folder walks and the DBSCAN worker. Results don't change. Tests prove it against the removed Node code, against Node's own `fs.stat` / `fs.readdir` on the machine they run on, and against frozen fixtures. That covers the exact error codes Verify files relies on before it removes a library entry.
  The dashboard stays responsive while these jobs run. Face clustering uses every core: 5,000 faces take ~0.3 s instead of ~7 s, and 20,000 take ~4 s instead of ~2 min. Folder walks are 6–7× faster. See [docs/GO-CORE.md](docs/GO-CORE.md).
- **If tgdl-core can't run, the app still starts and everything else works** (dashboard, `/api/auth_check`, downloads).
  - Verify files, Re-index from disk, Find duplicates and Re-cluster answer `503 TGDL_CORE_UNAVAILABLE` with the fix instead of starting.
  - A finished download is stored without a hash, as after a read error before.
  - The integrity sweep removes nothing.
  - Nothing crash-loops.
- `TGDL_GO_CORE`, `TGDL_GO_FEATURES`, `config.advanced.goCore` and `HASH_WORKER_DISABLE` no longer do anything. They are harmless if set, and a saved `advanced.goCore` block is dropped the next time settings are saved.
- **`GET /api/system/health` → `goCore`:**
  - loses `mode` and `modeSource`, and the per-feature shadow and breaker counters;
  - gains `problem`, `platform` and `features.<hash|stat|walk|dbscan>.available`.
- **`/metrics`:** `tgdl_gocore_parity_*` is gone, and `tgdl_gocore_calls_total` now also counts `feature="stat"`, `"walk"` and `"dbscan"`.

### Fixed
- **A Range a file can't satisfy answers 416**, not 500. `/files/*`, `/share/*`, the cluster file bridge and every other file stream now answer `416 Range Not Satisfiable` with `Content-Range: bytes */<size>` (RFC 9110) and without the file's type, validators or long cache lifetime; `/share` no longer counts such a request as an access.
- **A malformed JSON body answers 400, an oversized one 413**, not 500. Every API route: a body that isn't valid JSON (or is a bare `null` / string) gets `400 {"error":"Malformed JSON body"}`, one over the 2 MB limit `413 {"error":"Request body too large"}`, an unsupported charset or encoding 415.
- **The share-link rate limit settings take effect.** The `advanced.share.rateLimitMax` and `rateLimitWindowMs` config keys were never applied — `/share/*` kept the built-in 60 requests per minute. They now apply from startup and right after a save (a new window starts fresh counters; a new limit keeps them), and are re-read every 30 s like the dashboard API limit.
- **Cluster: pairing codes work.** Every pairing-code handshake was refused (`401 bad_signature`): the initiator signed it with a key derived from its own cluster token, and the receiver only checked its token and per-pair secrets. It's now signed with a key derived from the code alone, which the receiver checks against the codes it issued (and it still accepts the old token-derived key from a peer holding the same token). Two installs with different cluster tokens can pair with a code. Both peers need this version; an older peer still refuses codes, and the dashboard now says so instead of "Token rejected". Pairing with the cluster token is unchanged.
- **Cluster: the background engines run.** The catalog sync poll, the `/ws/cluster` link, LAN discovery and the failover watcher were meant to start on the first cluster request, but the starter was registered after every cluster route, so they only started after a manual failover run — and events a peer pushed reached the database but not the dashboard. They now start at boot when a peer is paired, right after a pairing, and when a paired peer connects. An install with no paired peer starts none of them. A failed dial to an unreachable peer no longer counts as "seen" (which kept failover from ever taking over its groups) and no longer schedules two reconnects per failure.
- **Cluster: direct stream mode works.** `POST /api/cluster/sign-url` stored the link's expiry in milliseconds but signed it in seconds, so every direct-stream URL answered `401 bad_sig`. It now stores seconds, and its answer adds `exp` (seconds). A peer on an older version answers without `exp`: its files are streamed through the proxy instead of redirecting the browser to a URL that can't work.
- **Cluster: federated thumbnails show.** A peer answered a thumbnail request with a JSON description of the file (including its local cache path) labelled `image/webp` instead of the image. It sends the WebP now; a thumbnail from an older peer shows the placeholder instead of a broken image.
- **The WebSocket docs listed a `monitor_event` message that was never sent.** Engine events (`download_start`, `download_progress`, `download_complete`, `queue_length`, …) go out under their own type with the data in `payload` — what the dashboard listens to; the relay's `{ type: 'monitor_event', ...event }` spread hid that by overwriting its own type. The relay now builds that message explicitly (nothing changes on the wire) and [docs/API.md](docs/API.md#websocket) lists the real types.

### Added
- **tgdl-core 0.2.0** answers the integrity file checks (`fs.stat` for up to 1000 paths per call), walks folders (recursive `fs.readdir` + `fs.stat`, streamed) and clusters faces (DBSCAN), next to hashing. New release builds for 32-bit ARM Linux (`linux-arm`, ARMv7: Raspberry Pi 2+, older ARM NAS) and Intel Macs (`mac-x64`).
- **`npm install` installs tgdl-core**: it downloads the pinned `core-v0.2.0` build for your platform and checks it against the release's `SHA256SUMS`, or builds it when Go is installed. `npm run install:core` runs the same step by hand; `TGDL_CORE_SKIP_INSTALL=1` skips it.
- **A banner when tgdl-core can't run** (missing binary, failed download, unsupported platform, or it keeps crashing) with the exact fix. The same text is in `GET /api/system/health` → `goCore.problem` and in the log.
- `scripts/bench-gocore.js` compares the old Node code with tgdl-core for hashing, the integrity sweep, folder walks and face clustering. It reports wall time and event-loop delay. See [docs/GO-CORE.md](docs/GO-CORE.md#measured).
- **Configurable Content-Security-Policy.** Settings → Dashboard security now has a CSP editor: enable/disable, report-only mode, and the full source list per directive, applied on the next request. Saved as `web.csp`; installs without it keep today's exact header. `frame-ancestors` changes drop `X-Frame-Options` so embedding works. `TGDL_CSP=off` disables the CSP regardless of the setting (recovery).

### Service worker
- `VERSION = 'v2300'`
## [2.29.1] — 2026-09-29

Security fixes: the update endpoint now requires an admin, saving a group no longer broadcasts secrets to every dashboard (guests included), re-authentication requires the admin password, and the API rate limit applies from boot. Everyone should update.

### Service worker
- `VERSION = 'v2291'`

## [2.29.0] — 2026-09-29

Chats the app can no longer read — deleted, banned, private or left, moved to a supergroup — are now paused instead of retried, so they stop using Telegram's limits. The dashboard says why and what to do (Check again, switch account, follow the new group, stop monitoring), with a Needs attention list and automatic re-checks.

### Changed
- **A chat no account can open is paused, not switched off.** Older versions set `enabled:false` (and `suspended` for banned chats) at startup and never looked again; now the monitoring setting stays yours and the chat resumes by itself when it's reachable. Entries older versions switched off keep their setting, show the same badge, and lose the old flags once they're reachable again (so they can be switched back on). Unresolved `unknown:` recovery entries are auto-disabled as before.

### Fixed
- **A flood wait or timeout at startup could switch a healthy chat off for good** — the startup check treated any error as "no account can open it". Only a definite answer from Telegram counts now.
- A restart no longer asks Telegram about each chat twice (the startup check's newest message is reused) and no longer re-asks about chats already known to be unreachable.
- The sidebar no longer makes the server re-resolve every chat on each list refresh because of a name that can't resolve (typically a dead chat).
- The status bar's chat count dropped to 0 after the periodic stats update, which only carries file and disk totals. Missing fields now keep their last value.

### Added
- **One standard for chats that can't be reached.** Every configured chat now has an access state: *Not a member*, *Banned*, *Private*, *Deleted*, *Restricted* (by Telegram, with its reason) or *Moved* (a group upgraded to a supergroup, with the new id). It's worked out from Telegram's own answers (`CHANNEL_PRIVATE`, `CHANNEL_INVALID`, `USER_BANNED_IN_CHANNEL`, a forbidden or migrated chat in the dialogs list, the "moved to" service message, …) per account, and kept with the error code, when it was first seen, last checked and which accounts were asked. A chat is only paused when **no** account can read it — if another account still can, that one takes over and the chat keeps downloading.
- **Paused chats cost nothing.** Polling, live updates, the download queue (no more five retries per file), backfill (including the automatic first and catch-up backfills), avatar and name lookups, Stories and auto-forwarding skip them with a local check — no Telegram call. Each one is checked again on its own, one chat a minute at most: after 1 hour, 6 hours, then daily. A dialogs refresh that shows the chat again, or a live message from it, flips it back to normal right away, and adding an account re-checks them all (one a minute).
- **The same badge everywhere** — the Chats list, the sidebar, the Add sheet, the chat page and Recovery cleanup.
- **Chat page banner** saying what happened and what to do, what Telegram said, since when, when it's checked next and which accounts were asked, with **Check again**, **Follow the new group** (moved groups: adds the new group with the same settings and turns the old one off), **Switch account** (with 2+ accounts), **Stop monitoring** and **Remove from list** (the list entry only — downloaded files stay, nothing changes in Telegram). The Monitoring switch reads "Paused — this chat can't be reached" and Backfill is off. A forward destination that refuses our posts gets a note, and forwarding to it pauses instead of uploading every file to be refused.
- **Chats → Needs attention** (with a count; `#/groups?tab=attention`) lists every configured chat that can't be reached — also the ones that dropped out of your dialogs list — with Check all again, Stop monitoring all and Remove all from list. The other tabs show a one-line pointer to it, and Settings → Tools lists "N chats can't be reached".
- The backfill sheet refuses such a chat with the reason and a Check again button instead of failing after the fact.
- API: `access` on `/api/groups`, `/api/dialogs` and `/api/chats/lookup` rows; `GET /api/chats/access`, `POST /api/chats/access/recheck` (one chat now, or all in the background), `POST /api/chats/access/stop`, `POST /api/chats/access/remove`, `POST /api/chats/:id/follow-migration` (admin only); `POST /api/history` answers `409 CHAT_UNREACHABLE`; WS `chat_access_changed`. See [docs/API.md](docs/API.md#chat-access).

### Service worker
- `VERSION = 'v2290'`
## [2.28.0] — 2026-09-29

A new layout with four places — Library, Chats, Queue, Settings — plus a chat details page instead of the settings dialog, one Add box for chats, @usernames and t.me links, an in-app account sign-in, Tools under Settings, and a go-anywhere palette (Ctrl+K). Also the first Go component, tgdl-core, which checks file hashes alongside Node in shadow mode.

### Changed
- **Group Settings is a page, not a dialog** — see *Chat details page* above. The old dialog's "Recent files" list is gone (Open gallery shows them); every setting and action it had is on the page, with the same element ids.
- **Chats list rows** show a Monitor switch and Backfill… instead of an Active / Paused / Add label; tapping a row opens the chat's details page. Coming back to the list keeps its search text and scroll position instead of reloading it.
- The NSFW hash-blocklist check hashes through the worker pool (and `tgdl-core` when enabled) like the downloader and the duplicate scan, instead of on the main thread; the result is the same.
- **Four places, on every screen.** The desktop sidebar and the phone bottom nav now show the same four places: **Library**, **Chats**, **Queue** and **Settings**. Backfill is a tab of Chats (Chats | Backfill), and Maintenance is the Tools section of Settings. Every old link still works and lands in the right place: `#/backfill` opens the Backfill tab, `#/maintenance` the Tools card, `#/maintenance/<tool>` that tool's group page with its card highlighted. Library brings you back to the chat you had open; tap it again for All Media. The downloaded-chats list in the sidebar stays as the library's chat filter. No settings or saved preferences change.
- **Settings has a side table of contents on wide screens.** The section chips become a list next to the page (with Monitor and Tools added) that follows the section you're reading; phones keep the search box and the chips on top.

### Fixed
- **Adding an account from the dashboard could loop on a wrong code or freeze the server.** A wrong code (or phone number / 2FA password) was retried over and over with the same value until Telegram answered FLOOD_WAIT, and the page waited 30 s for an answer; cancelling on the code step made the server spin until it ran out of memory. A wrong value now comes straight back as an error and the next try works; cancelling stops the sign-in.
- **Bulk Pin in the gallery sent one request per file** — it's one request per 1000 files now.
- **An account added on the old `add-account.html` page wasn't watched until the next restart** — the page never told the running engine about it. It does now (the new wizard too).
- **Coming back to a chat's gallery from another page showed the generic gallery icon** in the header instead of the chat's avatar.
- **Reloading a chat's gallery dropped you on All Media.** Opening a chat rewrote the address to `#/viewer`; a chat now has its own address (`#/viewer/<chat>`), so reload, Back and shared links land on it. `#/viewer` still opens All Media.
- **The Realtime monitor card was hard to read in the light theme** — white title and numbers on a white panel. It now uses the light theme's colours.
- **Settings: jumping to a section from the chips landed in the wrong place** — a fixed 112 px offset under the search bar. The offset now follows the bar's real height, so the section lands right below it on phones and at the top on desktop, and cards no longer show through the gap above the sticky bar.

### Added
- **Backfill in one step.** "Backfill older messages…" (a chat's details page, the Add sheet, the empty chat gallery, and a new history button in a chat's header — in the ⋮ menu on phones) opens one sheet: pick how far back (Last 100 / 1k / 10k / All, or type a number), press Start, and the same sheet shows the live progress (messages checked, files downloaded, elapsed) with Stop, Backfill page and Queue buttons. It used to take a preset in the modal, a jump to the Backfill page and a second Start plus a confirm. If a backfill is already running for that chat, the sheet follows it instead of failing. The Backfill page stays for all jobs and history; starting a limited backfill there no longer asks for a second confirmation ("All history" still does).
- **Chat details page.** A chat's settings are now a page (`#/groups/<id>`) instead of the three-tab Group Settings dialog: its avatar, name, type and member count, a Monitoring switch, how many files it has and their size, **Open gallery** and **Backfill…** on top, then one list — What to download (media types; the forum-topic filter under More), Forward to, Accounts (only with two or more accounts; cluster routing only with paired peers), Storage (numbers + Rescue mode) and a Danger zone (Delete files / Wipe all, as before). Changes save on their own with a short "Saved" note — no Save button, and the Chats list doesn't reload. A chat that isn't in your list yet can be opened too; the first change adds it. The sidebar cog, the Chats list, the empty chat gallery and a new settings button in a chat's header (phones: the ⋮ menu, or tap the chat's name) all lead here; Back returns to where you were, including the phone's Back gesture.
- **Add sheet on the + button** ("Add chat or link" on the Chats page on wider screens). One box takes a chat name, an `@username` or a `t.me` link — public, private (`t.me/c/…`), invite (`t.me/+…`, `joinchat/…`) or a message link. Chats come up as rows with a Monitor switch and Backfill…; turning Monitor on for a new chat adds it with photos + videos and offers **Customize** (its details page) instead of a settings dialog. A message link gets a Download button; an invite to a chat you're not in shows its name and member count with Open in Telegram. Paste several links, Stories, Add account and Browse chats are under More. The Chats page list uses the same rows.
- **Add a Telegram account without leaving the dashboard.** `#/account/add`, Settings → Accounts "Add account", the empty Chats page, onboarding step 2 and the + sheet open a wizard over the page: phone → code → 2FA password (only if the account has one) → pick chats to monitor. A wrong code, an expired code, a flood wait (with how long), a wrong password or missing API credentials (with a link to Settings → Telegram API) show under the field; "Resend code" unlocks after a minute; Cancel, Esc, Back or closing the tab cancel the sign-in on the server. `add-account.html` still works for old links.
- `GET /api/chats/lookup?q=` resolves an `@username`, a `t.me` / `tg://` chat link, an invite link or a message link to the chat behind it (with its config state); `POST /api/downloads/pin` pins or unpins many files in one request (`{ids, pinned}`, admin only, at most 5000 ids).
- **Go companion process `tgdl-core` (phase 1 of moving heavy work from Node to Go).** A small Go binary (`core-service/`) that the app starts next to itself on `127.0.0.1` with a per-start token. Its first job is SHA-256 file hashing (download-time dedup, the duplicate scan, the NSFW hash blocklist). This release runs it in **shadow** mode: Node's hash is always the one used, and about 1 in 20 files (up to 256 MB) is hashed again by Go in the background and compared. It only reads files inside your download folders (anything else is hashed by Node). Nothing changes for you — same data folder, database, config, API, Docker entrypoint, ports and healthcheck — and if the binary is missing, can't be downloaded, isn't built for your platform, crashes or times out, hashing runs on the Node worker pool exactly as before. The Docker image builds it in (`/app/bin/tgdl-core`); bare-metal installs download it from the `core-v0.1.0` release and check it against the release's `SHA256SUMS` (unsupported hosts, e.g. macOS on Intel, simply keep Node). See [docs/GO-CORE.md](docs/GO-CORE.md).
- `TGDL_GO_CORE=off|shadow|on|auto` and `TGDL_GO_FEATURES="hash=on"` (or `advanced.goCore` in the config; env wins). `on` / `auto` hash with Go and fall back to Node on any error; in the benchmark (`scripts/bench-gocore-hash.js`) Go hashed a single stream about 2.9× faster (1.8 vs 0.63 GB/s, warm cache) with the same event-loop delay as the worker pool. `off` doesn't start it at all. `HASH_WORKER_DISABLE` and `HASH_WORKER_POOL_SIZE` keep their meaning (the pool size also sets Go's concurrency).
- `GET /api/system/health` has a new `goCore` block (mode, process state, version, per-feature route, breaker, counters); `/metrics` has `tgdl_gocore_calls_total{feature,result}`, `tgdl_gocore_parity_checks_total{feature}` and `tgdl_gocore_parity_mismatch_total{feature}`.
- `npm run build:core` builds `tgdl-core` for the current machine (`--release` builds all six release targets plus `SHA256SUMS`). Releases are tagged `core-vX.Y.Z` and are never marked Latest.
- **Go anywhere (Ctrl/⌘+K).** One search box for everything: pages, the Tools groups and each tool, every setting (from the Settings search index — picking one opens Settings on that field and flashes it), your chats by name, and actions (start / stop / restart the monitor, add a chat, add an account, paste a link, Stories, switch theme, keyboard shortcuts). Open it with Ctrl/⌘+K, the search button at the top of the sidebar, or the search icon in the header on phones. Matching works word by word in Thai and English and forgives typos ("thmb" finds Thumbnails). ↑ ↓ move, Enter opens, Esc closes. `/` still focuses the page's own search.
- **Tools: the maintenance pages, regrouped.** The 11 Maintenance pages are now four Tools pages under Settings — **Library health** (Duplicates, Thumbnails, Seekbar previews, Video faststart), **Safety & AI** (NSFW, Faces), **Backup & sync** (Backup, Cluster) and **System** (Logs, Updates, Recovery). Each tool is a card with its current status (last run, coverage, what's running with a progress bar), a run / stop button right on the card, and Open for the full tool page, which keeps its tab strip to the other tools of the group. The Tools card in Settings lists what needs attention first — Faces sidecar offline, photos to review, a failed backup, an offline peer, errors in the last hour, an update, chats no account can open, failed thumbnails — using cheap reads of the existing status endpoints.

### Service worker
- `VERSION = 'v2280'`
## [2.27.1] — 2026-09-29

Fixes a way installs upgraded from the single-account era could get their Telegram session revoked.

### Fixed
- **Installs upgraded from the single-account era could get their Telegram session revoked.** The dashboard still connected the old `data/session.enc` next to the migrated copy in `data/sessions/`, putting one auth key on two connections, which Telegram may answer with `AUTH_KEY_DUPLICATED` (forced re-login). The old file is now only used when no account exists in `data/sessions/`, and a legacy connection is closed as soon as the accounts are loaded.
- The update check reads up to 100 recent releases, so frequent sidecar releases can't push the latest app release out of view.

### Service worker
- `VERSION = 'v2271'`
## [2.27.0] — 2026-09-29

A simpler dashboard: one search box for the gallery (Thai and mid-word too), one-step backfill from any chat, one Sort & filter control, search in Settings, clearer multi-select with a single bulk-action bar, and a Queue that opens on what's downloading. Long-press to select now works on phones.

### Changed
- **Queue opens on "Active".** The Queue page now starts on an Active view — downloading, queued and paused jobs — so finished work doesn't bury what's running; Failed, Done and All are the next chips, and the narrower Downloading / Queued / Paused / Duplicate / NSFW Blocked views follow after a divider. The old "Active" chip (downloading only) is now called "Downloading". `#/queue` opens the Active view, `#/queue/<filter>` (e.g. `#/queue/all`, `#/queue/failed`) still opens that filter. The chips are one row that scrolls sideways on phones instead of three wrapped rows, the speed limit moved from the bottom strip into the toolbar's ⋮ menu, and on phones / narrower windows the Pause all … Cancel queued actions (and on phones the sort picker) live in that menu too, with their labels. An empty filter now says what it means ("Nothing downloading right now", "No downloads match …") with a Show all button.

### Fixed
- **Press-and-hold to select in the gallery did nothing on phones.** The long-press timer was cleared right after it was armed, so select mode could only be reached through the header button. Holding a tile for half a second selects it again (and dragging on adds more). Pinned tiles also hid their ✓ in select mode behind the pin badge; the badge moves to the other corner while selecting.
- **Thai (and any non-English) dashboard showed "Viewer" as the page title** of whatever page it opened on, until you navigated somewhere else — the translations loading after the first render reset the title to the markup's placeholder. Page titles and subtitles now re-translate to the right page's name.
- **Queue: the account chip was hidden by the file name.** The "pulled via account" chip sat inside the truncated file-name line, so on desktop it was cut off even for short names. The name now truncates on its own and the chip stays visible.
- **Refreshing All Media reset the type tab.** Pull-to-refresh (or a purge) on All Media switched Photos / Videos / … back to All while reloading; it now keeps the tab (and the search query). Opening All Media from a chat still starts unfiltered. A slow gallery response can no longer paint over a newer tab / chat / search you switched to meanwhile.

### Added
- **Search the gallery.** A search box above the type tabs (All Media and inside a chat) finds files by file name or chat name as you type, shows "N results" with a clear (✕) button, keeps the active type tab and pinned filter, and pages / opens / selects like the normal gallery. It uses the existing full-text index (prefix match) and falls back to a substring match when that finds nothing, so a word in the middle of a file name or part of a Thai chat name is found too. No results shows why and offers Clear search / Search all media / Clear filters. Press `/` to jump to the search box of the page you're on (gallery, Settings, Queue, Chats, Backfill); `Esc` clears it. `GET /api/downloads/search` accepts optional `type`, `pinned`, `pinnedFirst` and `order=newest`, and returns `pinned` / `extension` like the gallery feeds.
- **One "Sort & filter" control for the gallery.** The button next to the search box opens a sheet with the type (All / Photos / Videos / Files / Audio — the tabs stay as the one-tap shortcut), the order (Everything newest first / Pinned first / Only pinned) and the layout (Grid / Compact / List). It replaces the separate Pinned chip; the button shows the active pinned mode ("Pinned first", "Pinned only", or a dot on phones). Your saved "pinned first" preference is read as the default, so nothing changes until you pick something else. A filter that hides everything now says so ("Nothing matches these filters") with a Clear filters button instead of "No media files".
- **Backfill in one step.** "Backfill older messages…" (Group Settings → Data, the empty chat gallery, and a new history button in a chat's header — in the ⋮ menu on phones) opens one sheet: pick how far back (Last 100 / 1k / 10k / All, or type a number), press Start, and the same sheet shows the live progress (messages checked, files downloaded, elapsed) with Stop, Backfill page and Queue buttons. It used to take a preset in the modal, a jump to the Backfill page and a second Start plus a confirm. If a backfill is already running for that chat, the sheet follows it instead of failing. The Backfill page stays for all jobs and history; starting a limited backfill there no longer asks for a second confirmation ("All history" still does).
- **Search in Settings.** A search box at the top of Settings filters the page as you type: cards that don't match hide, matching labels are highlighted, the Advanced panel opens when the hit is inside it, and Enter jumps to the first match. It matches the English and the Thai wording (so "proxy" or "autoplay" work on a Thai dashboard too) and also lists tools that live on other pages — search "backup", "duplicates" or "logs" and a shortcut to that Maintenance page appears. `/` focuses it.
- **Selecting files is easier to find and to finish.** On phones a one-time tip at the top of the gallery explains press-and-hold to select (Try it / Got it; remembered in this browser, and hidden for good once you've used select mode). The selection bar now appears as soon as select mode is on ("Tap items to select"), has a ✕ to leave select mode, keeps every bulk action (Download ZIP, Pin, Delete) in one place with the actions on their own row on phones, and disables them while nothing is selected. "Select all" (and Ctrl/⌘+A) selects every loaded file of the view, not just the tiles currently kept on screen, and says "50 of 74 selected" when more exist — "Select all 74" then loads the rest of the view (up to 5,000 files) and selects it too.

### Service worker
- `VERSION = 'v2270'`
## [2.26.0] — 2026-09-29

All three sidecars (faces, NSFW, seekbar) now work on another machine — tokens, path mapping, uploads under proxy size caps. Face scanning is 20-30x faster on CPU, the dashboard is lighter and faster on phones, backups and seekbar previews are more reliable, and the README has real screenshots.

### Security
- Guest sessions received the admin statistics push over WebSocket (including cluster peer stats); each connection now gets the payload for its own role, like `GET /api/stats`.
- **Sidecar API tokens are write-only in the dashboard.** `GET /api/config` returns `apiTokenSet` instead of the token and the raw-config view redacts it — this also covers `advanced.seekbar.apiToken` and the faces sidecar's `advanced.ai.faces.sidecarToken`, which were returned in clear.
- **seekbar-service 0.4.0:** with `SEEKBAR_API_TOKEN` set, `/sprite/{id}` and `/meta/{id}` need the token too, so a sidecar exposed through a tunnel doesn't hand out thumbnails of your videos (`SEEKBAR_PUBLIC_MEDIA=true` keeps them open). Both sidecars log a warning when they listen beyond localhost without a token.
- **seekbar-service 0.4.0:** optional `SEEKBAR_ALLOW_ROOTS` limits path mode to the listed directories (symlinks resolved); a path outside them is answered "source not found", so the app uploads the file instead.

### Performance
- **Tailwind is now a prebuilt static stylesheet.** The dashboard, login, add-account and setup pages loaded the Tailwind Play CDN (`cdn.tailwindcss.com`), which compiled CSS in the browser on every load and re-scanned the DOM on every mutation — a constant CPU/RAM cost on phones with big galleries. `npm run build:css` (Tailwind v3 CLI, config in `scripts/tailwind.config.cjs`, same `tg-*` colours and v3 defaults as the old inline config) now emits `src/web/public/css/tailwind.css`, which is committed so Docker and bare-metal installs need no build step. It is linked after `main.css` (where the CDN injected its `<style>`), so computed styles are identical to the CDN build. The service worker precaches it, and `tests/tailwind-css.test.js` fails CI when the committed CSS is stale.
- **No more request floods from WebSocket events.** The Engine card refetched `/api/monitor/status` on every `history_progress` / `download_*` / `queue_length` event, and the status bar + gallery footer refetched `/api/stats` (and monitor status) on every `download_complete` / `file_deleted` — dozens of requests per second during a backfill or auto-prune sweep. They now render from the server's existing pushes (`monitor_status_push` every 3 s, debounced `stats_update`), refetching only on WS reconnect.
- **Hidden pages stop rendering.** The Queue page rebuilt its chips (via `innerHTML`, re-attaching listeners), totals and sparkline — and re-sorted the whole job list on every new job — every 150 ms even while another page was open; now only the bottom-nav badge updates until you come back. Chip counts update in place, and finished/failed jobs are capped at the newest 500. The Logs view only appends lines while visible, and the Cluster page's 30 s peer poll stops when you leave it.
- **Faster startup.** The `<link rel="modulepreload">` hints hard-coded `?v=2.5.1`, and since the server's version stamper skips URLs that already carry a query, the 7 preloads fetched module URLs nothing ever imported; they are now bare so the server stamps them like the `<script>` tag. `settings.js` (~3.3k lines) and `backfill.js` are no longer in the boot import graph — they load on first visit (and are warmed in idle time right after boot). The first route renders as soon as auth + groups are known instead of also waiting on `/api/stats` and the cluster-peer lookup (still awaited when a non-local gallery scope is saved).
- **The always-visible monitor status dot no longer repaints every frame.** Its "running" pulse (and the Engine card's ping) animated `box-shadow`, which forces a paint per frame for as long as the monitor runs; they now animate `transform` / `opacity` on a `::after` ring (compositor-only) with the same look, and respect `prefers-reduced-motion`.
- **Gallery DOM stays bounded on 10k–100k-file libraries.** The gallery keeps a sliding window of tiles (≈400 on phones) over the loaded list: rows scrolled far away are replaced by a spacer of the exact measured height and re-rendered from memory when you scroll back — no refetch, no jump. Cuts always land on row starts (column count + time-section headers), so tiles never shift columns.
- **WebSocket storms tamed, dead phone sockets dropped.** Some events were written to every client as fast as they were produced: `download_progress` once per gramJS chunk, `history_progress` once per scanned message, and `queue_length` and `queue_changed` once per enqueue. There was no ping/pong either, so a phone whose connection went half-open kept 5–15 MB queued for about 15 minutes. These events are now coalesced in 500 ms windows (latest wins per download, scan or queue; at most 2 progress frames per second per download). Message shapes are unchanged, so already-open tabs keep working. Held frames always go out before the messages that depend on them: a job's progress before its start, complete, error or cancel, a scan's progress before its cancelling or done, and everything before `monitor_state` or a global queue operation. A client more than 1 MiB behind skips progress frames only. If it would miss a state change (a download finishing, a deletion, a job completing), it is disconnected instead, and the dashboard reconnects and re-syncs. A 30 s ping terminates sockets that miss a pong or stay backed up across two pings; browsers answer pings automatically, and the SPA reconnects on its own. A simulated 10 s burst (20 downloads, a backfill scan, 2000 enqueues) went from 19,020 frames (3.4 MB) per client to 500 frames (107 KB). WebSocket protocol errors no longer surface as an uncaught exception.
- **Thumbnail generation no longer starves file I/O.** Up to 16 sharp jobs ran at once, but each holds a libuv pool thread for its whole run and the pool had Node's default of 4 threads. During a gallery scroll, every `stat`, `sendFile` read and hash queued behind thumbnails: a probe read's p50 latency rose to 470 ms. The Docker image, `runner.js`, `runner.sh` and the PM2 ecosystem file now set `UV_THREADPOOL_SIZE=16`, and the default image-thumb concurrency is 4 (`THUMBS_IMG_CONCURRENCY`). Thumbnail throughput is unchanged, and the same probe now runs at 0.6 ms p50 during a 480-thumb burst. `express.static` also no longer runs a `stat()` for `/api/*` and `/files/*` requests, which never map to a file under `public/`.
- **Avatars without a photo no longer hit Telegram on every render.** Each sidebar re-render requested `/api/groups/:id/photo` for chats without a cached photo, and every request asked every account again to resolve the chat. The server now remembers "no photo set" for 1 h. It remembers a chat for 10 min only when every connected account reports it as not found. FLOOD_WAIT, timeouts and connection errors are never cached. Repeat requests get an immediate 404, and the 404 response headers are unchanged. **Refresh photos**, the group-name refresh and saving a group always ask Telegram again. A chat that adds a photo appears within the hour, or immediately after **Refresh photos**.
- **Thumbnail scrolling after the first hour no longer waits on the server.** `/api/thumbs/:id` was sent with `public, max-age=3600, must-revalidate`, so once a tile was more than an hour old, every tile in a scroll waited on a 304 round-trip. It now sends `private, max-age=3600, stale-while-revalidate=2592000`. It stays fresh for the same hour, so a regenerated thumbnail still shows up within the hour; after that the cached tile renders at once while it revalidates in the background. `private` keeps shared proxies from storing auth-gated images.
- **HTTP compression is now actually on.** The server only loaded the `compression` middleware if the package happened to be installed, and it was never listed in `package.json`, so responses went out uncompressed. It is now a regular dependency. The SPA's text assets drop from about 2.1 MiB to 0.5 MiB gzipped, and gallery page JSON shrinks more than 10×. Raw file routes (`/files/`, `/share/`, `/photos/`, the cluster file bridge), Range requests and media types are never compressed, so video seeking still works. `COMPRESSION_LEVEL=0` now turns compression off.
- **Sidebar and Downloads load without waiting on Telegram.** `/api/groups` and `/api/downloads` used to wait for a fresh Telegram dialogs fetch every time the 5-minute name cache expired. That meant one `getDialogs` per account, run one after another, plus up to 60 s of gramJS flood-sleep. A failing account also made every request try again. The name cache is now stale-while-revalidate: an expired map is returned immediately while one shared background refresh runs, and the accounts are queried in parallel. A failed or empty refresh keeps the previous names and is retried at most every 30 s. With nothing cached yet (first boot), a request waits at most 2 s before rendering config and DB names.
- **New `downloads` indexes.** `idx_group_name_size` covers the sidebar's per-group count/size/name aggregate (about 2× faster at 150k rows, index-only). `idx_gallery_type_pinned_date` and `idx_gallery_group_pinned_date` serve "pinned first" gallery pages straight from the index; a type tab with pinned-first dropped from 25 ms to 0.1 ms per page at 150k rows. Existing libraries over 50k rows get these indexes, plus `idx_file_path` (below), built in the background after the dashboard is listening. The builds start 90 s after boot and run one at a time 45 s apart, so an upgrade never delays startup or the healthcheck. That is about 0.4 s in total at 150k rows, roughly linear with size. Queries run on the old plans until the builds finish. If the process is killed in the middle of a build (for example a healthcheck restart loop on a very large library on a slow disk), that index is not retried automatically. The log names it and gives the command to build it while the dashboard is stopped: `npm run build-indexes`, or `node scripts/build-indexes.js` in Docker. Smaller and new libraries build them at startup. No existing index is removed.
- **One aggregate pass per sidebar paint instead of four.** `/api/groups` and `/api/downloads` each ran their own `GROUP BY group_id` over every row, and the auto-triggered `POST /api/groups/refresh-info` added a `DISTINCT` scan plus a per-group `UPDATE` walk. The per-group name/count/size aggregate is now computed once and cached for 15 s. The cache is invalidated by the same events that refresh the footer stats (download complete, deletes, purges, config changes) and by `groups_refreshed`. Refresh-info reuses the cached aggregate, and its per-group `UPDATE` seeks `idx_group_name_size` (200 groups: 50 ms down to 10 ms at 150k rows).
- **Gallery bulk delete no longer freezes the server.** Selected paths were resolved with a `REPLACE(file_path, …)` comparison, which scanned the whole table once per path: about 7–14 s of blocked event loop for 1000 tiles at 150k rows. Paths now resolve through a new `idx_file_path` index, taking 5 ms for 1000 paths. The SPA sends tile ids, and paths remain supported for older clients and peer tiles. The same index speeds up the 404 auto-prune in `/files/` and backup file lookups (15 ms full scan down to an index seek).

### Fixed
- **Update check could miss app releases.** It asked GitHub for the repo's "latest release", which can be a sidecar release (`faces-v…`, `nsfw-v…`, `seekbar-v…`); it now picks the newest `vX.Y.Z` app release. Sidecar release workflows no longer mark their releases as Latest.
- **Backup mirror "Run now" failed with "This database connection is busy".** The catch-up walk held a SQLite cursor open while queueing upload jobs on the same connection. It now walks the library in batches of 500 and yields between them, so a large library no longer stalls the dashboard either.
- **A backup job whose local file is gone no longer errors the whole destination.** A missing or unreadable file (deleted, rotated away) now fails that one job immediately instead of retrying five times and then flagging the destination as errored. A successful mirror "Run now" also clears a stale error badge.
- **Snapshot backups: retention now actually keeps "Retain copies" archives.** Pruning ran on a 60 s timer instead of after the upload, logged failed deletes as "pruned", and could touch any file under `snapshots/`. It now runs right after each snapshot upload, only considers `snapshots/snapshot-YYYYMMDD-HHMMSS.tar.gz`, logs listed / kept / pruned counts honestly, and resets the destination's Files / Size to what is left on the remote. The local staging copy in `data/backups/` is deleted once uploaded (never while another destination still has it queued). Manual-mode destinations are unchanged. Staging archives left behind by earlier versions are not touched — delete old `data/backups/snapshot-*.tar.gz` files by hand if you want the space back.
- **Scheduled snapshots ran twice per slot.** The cron check ticks every 30 s and a matching minute contains two ticks, so a `0 3 * * *` destination built and uploaded two archives each night (halving what "Retain copies" covered). It now fires once per matching minute.
- **Editing a backup destination wiped its saved credentials.** The Edit form says "leave blank to keep" but the server replaced the whole provider config, so saving any change (or clicking Test connection in the form) dropped every secret you didn't retype. Blank secrets now keep their stored values, and the form pre-fills the non-secret fields (host, bucket, paths, …) instead of showing them empty. If an earlier edit already wiped a destination's secrets, re-enter them once.
- **Wrong page count with "Pinned" on in a group's gallery.** The per-group total ignored the pinned filter, so pagination kept offering pages of nothing.
- **Finished maintenance jobs could still look "running".** Status endpoints for re-index, thumbnail build and video optimise laid the last progress tick over the job's own state, so a stale `stage` / `running` from progress could win. The job's own `running` / `stage` / `error` now always take precedence, and a finished job's saved progress no longer carries `running: true`.
- **Docker: DNS failures (`EAI_AGAIN`) on hosts that mount `/etc/hosts` / `/etc/resolv.conf` as `0640`.** The app runs as `node` and couldn't read them, so every lookup failed. The entrypoint now makes `/etc/hosts`, `/etc/resolv.conf` and `/etc/hostname` world-readable (they hold no secrets) before dropping privileges.
- **"Disk Quota Exceeded" on every download, even after deleting files.** The downloader's disk-usage counter only ever went up, so once an install had downloaded `maxTotalSize` (default 50 GB) over its lifetime, every download failed — deletes and auto-rotate didn't help. The quota check now also reads the catalogue's total size (once a minute) and pulls the counter down to it, so deleting or rotating files lets downloads resume. A file shared by several downloads (duplicate detection) still counts once for new downloads. No action needed.
- **Video optimise failed on iPhone videos with metadata tracks.** MP4/MOV files carrying a data track (Apple `mebx` timed metadata, timecode) failed the faststart rewrite with "Could not find tag for codec" and were retried on every sweep. The rewrite now retries once without data tracks — audio, video and subtitles are kept; the non-playable metadata track is dropped. A file that still fails three times is left alone (shown under "Skipped") until it changes on disk, and a failed rewrite no longer leaves a `.faststart.tmp` file next to the video.
- **Seekbar: an external sidecar never really worked.** The URL and token entered in the dashboard were ignored (only `SEEKBAR_SIDECAR_URL` was read); a sidecar that couldn't see a video silently left it to the app's own ffmpeg; and when it wrote sprites to its own folder the database recorded that remote path, so the player's hover preview got a 404 while the video counted as done. Sprites now always end up in the app's `data/seekbar` (downloaded back when needed) — if that fails the video is retried by the next scan instead of being recorded. A remote sidecar that is down at startup is re-checked every 30 s instead of staying "unavailable" until a settings save or restart.
- **Seekbar sidecar: JPEG sprites always failed, and a deleted sprite was never regenerated** while its JSON was still there (the sidecar answered "done" without writing anything). Fixed in seekbar-service 0.4.0; the app also avoids the second case with 0.3.3.
- **NSFW external classifier:** video tiles were sent to the sidecar as temp-file paths it can't read on another host, and the first video switched every later photo from path mode to base64 for the rest of the session — tiles are now sent from memory. A photo the sidecar allowed but couldn't find was stored with no score instead of being sent to it. Behind a reverse proxy with a path prefix, a dropped connection aborted instead of retrying (the liveness check went to `https://host/health` instead of `https://host/nsfw/health`).
- **Seekbar previews for long videos were marked "failed" for good.** The seekbar sidecar call gave up after 60 s while the sidecar kept encoding, the app then started a second, local ffmpeg on the same video, and that one was killed after 120 s with an error the scan treats as a broken file — so long videos never got a preview. Jobs are now submitted to the sidecar and polled until done, with a time budget of the video's length (5–60 min); once the sidecar accepted a job no local ffmpeg is started for it. Running out of time, or the sidecar forgetting the job (restart), is retried by the next scan instead of marking the video failed. Works with the current sidecar (seekbar-v0.3.3), no update needed. Existing "failed" marks are cleared once on upgrade, so the next seekbar scan retries those videos (files that really are broken are marked again).
- **Failed backfills stayed in memory forever.** Finished and cancelled backfill jobs are dropped from the in-memory job list after the 5-minute grace window, but failed ones never were. A group whose auto catch-up kept failing added one entry per attempt for the life of the process. Failed jobs are now evicted the same way; they remain in the persisted history the Backfill page reads.
- **Deleting one file could drop another group's gallery entry.** `DELETE /api/file` removed every DB row with the same file name, so deleting `photo_123.jpg` in one chat also removed another chat's row for its own `photo_123.jpg`, even though that file stayed on disk. It now removes only the rows for that exact path. The SPA also sends the tile's id, which the server checks against the real file first. With an id, only that download is removed, and the file stays while another download (download-time dedup) still uses it. Gallery bulk delete now sends the id of every selected tile that shows the same file, not just one of them.
- **Gallery tiles popped in blank and the next page loaded late.** The tile-thumbnail and load-more `IntersectionObserver`s (gallery + Maintenance → Thumbnails) used the viewport as root while `#content-area` is the scroller, so their 1200–1500 px prefetch margins were effectively 0. They are now rooted on the scroller, and a short page re-checks the sentinel so paging can't stall.
- **Scrolling back up after a long scroll left the top of the gallery empty.** The old DOM trimmer measured the spacer as the sum of tile heights (≈3× too tall with 3 columns), removed tile counts that weren't a multiple of the column count (tiles shifted columns), never re-rendered trimmed tiles, and stopped observing new tiles after a trim.
- **Deleting a file shifted the viewer by one.** After a `file_deleted` push (auto-prune / rescue sweep) or an in-viewer delete, later tiles kept their old `data-index`, so tapping them opened the neighbouring file. Tiles are now re-indexed in place, and an in-viewer delete no longer re-renders (and scrolls) the whole gallery.
- **AI / similar search results grew the previous view's pages underneath them** when scrolled to the bottom.
- **Returning to the Library threw the loaded gallery away.** Switching to Settings / Queue / … and back emptied the grid and refetched page 1, losing the scroll position (and any type filter). The grid, filter and scroll position are now kept when nothing that shapes the list (chat, type filter, pinned, cluster scope) changed; pull-to-refresh and purges still refetch. Other pages now open at the top instead of at the gallery's scroll offset.
- **Phones: bottom UI slid under the browser toolbar / home indicator.** The layout used `100vh` (the *largest* mobile viewport); body, Queue list, log pane, sheets and the gallery-scope menu now use `dvh` with a `vh` fallback. `viewport-fit=cover` is set, so the existing `env(safe-area-inset-*)` rules finally take effect (they were all 0): the bottom nav grows by the home-indicator inset instead of squeezing its icons, the viewer's top bar / bottom controls, sheets, sidebar drawer and side notches (landscape) are padded, and on an installed iPhone PWA in light theme the white status-bar text gets a dark band instead of vanishing on the white header. The browser/status-bar `theme-color` follows the app theme (was a fixed brand blue).
- **360 px layouts.** The video control row (430 px wide) hides skip ±/mute below `sm`; the gallery selection bar (under the bottom nav, off-screen) and the Queue batch bar sit above the bottom nav + status bar, wrap and go icon-only; the FAB no longer overlaps the status bar or a selection bar; Maintenance page headers no longer overflow horizontally; the Group Settings modal fits the visible screen with only its body scrolling.
- **Tap targets.** Viewer Share / Delete / Download are ≥ 44×40 px, the Group Settings close button 40 px, Queue row buttons 36 px with more spacing, sheet close buttons 44 px, and bottom sheets can be swiped down from a finger-sized area around the grab handle. On touch screens the mini-player controls are always visible and unpinned tiles no longer carry an invisible, tappable pin button.
- **Login / add-account zoomed in on iPhone** when focusing an input (15 px text); inputs are 16 px, and `min-height: 100dvh` is no longer overridden by the `100vh` fallback.
- **Viewer swipes / drag-to-close were dead on phones**: `touch-action: manipulation` let the browser claim the pan and cancel the pointer stream. The media panes (image, video tap layer, audio, office/fallback) now own their gestures; text / code / PDF panes keep native scrolling.
- **Pull-to-refresh never fired on touch** — it listened to pointer events on a scrolling container, which the browser cancels once it starts panning. It now uses passive touch events (mouse keeps the pointer path).
- **Video buffering spinner sat over smooth playback.** It showed on `stalled` (fires during healthy progressive download) and only hid on canplay/playing. It now tracks `waiting` → cleared by `playing` or `currentTime` advancing, shows at once only on a cold start, waits 200 ms for mid-playback waits/seeks, and never shows while paused.
- **Double-tap to seek also paused the video / toggled fullscreen** on touch: the second tap's click is swallowed and `dblclick` is ignored without a hover-capable pointer.
- **Deleting from the viewer could delete-then-hide the wrong file.** `file_deleted` is broadcast before the HTTP response returns, so the index-based splice removed the neighbour too. The file is now removed by identity and the viewer advances to the next item instead of closing.
- **Empty gap in the viewer.** The never-populated preview strip reserved a 72 px band between the media and the info bar.
- **One tap on a sidebar chat could open it several times / send several monitor-toggle PUTs.** Click + keydown handlers were re-attached to every row on each sidebar render, but rows keep their DOM when nothing changed, so after N `config_updated` events a tap ran N times. The list now uses one delegated listener, the ▶/⏸ toggle ignores repeat taps while its PUT is in flight, and Enter/Space on the row's inner buttons no longer also opens the chat.
- **Saving a chat's settings on the Groups page no longer reloads the list.** It re-fetched every chat from Telegram, blanked the list, jumped back to the top and dropped the search filter; now only that row updates.

### Added
- **faces-service 0.5.0 is now the bundled face sidecar** (20-30x faster on CPU, see its changelog). Bare-metal installs download it on the next start; the old binary stays on disk. Embeddings are compatible, so existing People groups are kept.
- **Back closes the open overlay.** Android's system Back, the browser Back button and the iOS PWA edge swipe now close the media viewer, a bottom sheet or the Group Settings modal (topmost first) instead of leaving the page underneath. Closing an overlay with ✕ / Esc / swipe consumes its history entry, so the next Back still goes to the previous page; navigating from an overlay (e.g. Group Settings → Backfill shortcut, FAB → Browse chats) waits for that step so it can't be undone.
- **Pinch and double-tap zoom in the image viewer** (touch / pen), with panning while zoomed; the mouse-wheel zoom now zooms toward the cursor. Swipe-to-navigate and drag-down-to-close are paused while zoomed or pinching.
- **Pin / unpin from the viewer's action bar** (admins, local files) — same endpoint as the tile's pin chip; the gallery tile updates in place.
- **Run the NSFW and seekbar sidecars on another machine** — a GPU box, a separate container, behind a reverse proxy (path prefixes like `https://host/seekbar` work) or a Cloudflare Tunnel. Maintenance → NSFW → External and Maintenance → Seekbar previews → System health → External now take the URL, an optional **API token** and an optional **path mapping** (`app path=sidecar path`, for a shared mount at a different path). **Test** reports whether the sidecar is reachable, its version, whether the token is accepted and how files will reach it. When the sidecar can't read the app's files, NSFW images are uploaded to it (anything over 1.5 MB is downscaled to 1024 px first) and seekbar videos are uploaded in 32 MB chunks with the finished sprite downloaded back — both stay under Cloudflare's 100 MB request limit. Every field has an env var that wins over the dashboard (`TGDL_NSFW_SIDECAR_URL` / `TGDL_NSFW_API_TOKEN` / `TGDL_NSFW_PATH_MAP`, `SEEKBAR_SIDECAR_URL` / `SEEKBAR_API_TOKEN` / `SEEKBAR_PATH_MAP`), and changes apply without a restart. Setup with copy-paste Docker commands: docs/DEPLOY.md "Running a sidecar on another machine". Local and auto-spawned sidecars work exactly as before.
- Sidecar updates that go with it: **nsfw-service 1.2.0** (optional `TGDL_NSFW_API_TOKEN`, raw image uploads) and **seekbar-service 0.4.0** (video uploads, the app's sprite settings applied per job, `ghcr.io/botnick/tgdl-seekbar` image). Older sidecars keep working: nsfw-service 1.1.0 gets base64 images and no token; seekbar-service 0.3.3 is used for videos it can read (same path or a path mapping) and the app's own ffmpeg renders the rest, as today. New installs download seekbar-service 0.4.0; an already-downloaded sidecar binary is kept.
- **Face clustering with a sidecar on another machine: path mapping, token and Test in the dashboard.** Maintenance → AI → External now takes the API token (write-only) and a path mapping next to the URL (`advanced.ai.faces.pathMap` / `TGDL_FACES_PATH_MAP`), so a GPU box that mounts the downloads at a different path reads photos and videos in place instead of receiving every file. **Test** reports the version, whether the token is accepted and how files will be sent. Files it can't read go to faces-service 0.5.1's new raw `/detect/upload` (a quarter less data than base64; older sidecars keep getting base64). Requests now stay inside a ~40 MB body budget: a photo that used to hit a proxy's limit (a 168 MB PNG failed with 413 behind a 100 MB cap) is sent as a 4096 px copy with its face boxes scaled back, and video frames are grouped by size. The token is sent as `X-API-Token` instead of `Authorization: Bearer`, so it no longer clashes with a reverse proxy's own auth. Local and Docker-compose sidecars are unchanged; the pinned sidecar binary stays 0.5.0.

### Service worker
- `VERSION = 'v2260'`
## [2.25.0] — 2026-09-29

Data-safety, security and performance release — nothing can wipe or orphan your library any more (unmounted disks, shared files, duplicates), NSFW scans no longer freeze the dashboard or restart Docker containers, memory leaks fixed, and a redesigned release-notes viewer. No action needed when updating.

### Fixed — integrity sweep could wipe the library
- **An unmounted or unreadable downloads disk no longer deletes your library.** The integrity sweep (runs 30 s after boot and hourly) treated any `stat` error as "file deleted" and pruned those downloads — with a split-disk setup, an HDD that isn't mounted yet, or a network share that dropped, that meant every row (plus faces, NSFW scores, pins). It now skips entirely when the downloads folder can't be read, only counts `ENOENT`/`ENOTDIR` as missing, and automatic runs refuse to prune when more than half the library looks missing (Maintenance → Verify files still prunes on demand).
- Downloads stored through a federated-dedup reference (`_clusterref/…`) or under a custom `download.path` outside `data/downloads` were pruned on every sweep; they're kept now.
- Pruning is done in chunks with yields instead of one transaction, which blocked the server for ~35 s at 150k dead rows (long enough to fail the Docker healthcheck).

### Fixed — duplicates / deleting files
- **Maintenance → Duplicates showed nothing after a scan.** The status endpoint dropped the found sets from its response and kept reporting `running: true` after the scan finished, so the page rendered an empty result (or a scan that never ended) since v2.x's WS-payload trim.
- **Deleting could remove a file another download still used.** Download-time dedup stores a repeat download — often from another group — as a reference to the file already on disk. Deleting that duplicate from the gallery, from Duplicates (whose default "keep oldest" selected it), from NSFW review, or deleting a group's files removed the shared file and left the kept download pointing at nothing. Files are now only removed once no remaining download uses them; deleting a group's files keeps files other groups still use.
- The duplicate finder lists one entry per physical copy and no longer reports downloads that already share one file (nothing to reclaim), so "reclaimable" sizes are accurate.
- The disk rotator, the Rescue-mode sweeper and cluster conflict resolution / peer delete requests also no longer delete a file that another download still uses.
- Opening a missing file in the gallery (404) no longer drops its download when the file's whole folder is missing too — that's an unmounted disk or a renamed folder, not a deleted file.
- After a restart, Maintenance → Duplicates rebuilds the list from the hashes already stored instead of staying empty until a full re-scan.

### Security
- **NSFW sidecar path mode is now default-deny.** With `TGDL_NSFW_ALLOW_ROOTS` unset, `nsfw-service` used to read any path it was sent — and it listens on `0.0.0.0` without auth. It now matches the faces sidecar: path mode only for files under `TGDL_NSFW_ALLOW_ROOTS`, otherwise 403 and the app falls back to `image_b64` automatically. **Action:** if the sidecar shares the downloads directory with the app, set `TGDL_NSFW_ALLOW_ROOTS` to keep the faster path mode. Decoder / internal error messages are logged instead of returned.
- `telegram-notify.yml` runs with an empty `GITHUB_TOKEN` permission set.
- **Download-queue spillover stored Telegram credentials in the database.** Jobs spilled past the "History spillover threshold" were serialised with their Telegram client — API hash and auth key in plaintext in `db.sqlite` — and could not be downloaded after being reloaded. The spillover is removed (the history walker's backpressure already keeps the queue bounded), the old table is dropped with its pages zeroed, and the setting is gone. No action needed.
- File tokens issued before this release keep working (as guest) until they expire, so open dashboard tabs aren't affected by the token change above.
- **Guest sessions could reach admin-only `/files/?peer=` fetches.** `GET /api/files/token` is on the guest allowlist, and any valid file token made `/files/` treat the request as admin, bypassing the guest block on federated peer files. File tokens now carry the minting session's role in their HMAC, and `/files/` applies that role. Tokens issued before the upgrade stop verifying; the SPA falls back to cookie auth and refreshes its token on its normal schedule.
- **Sidecar URL probes** (`POST /api/maintenance/nsfw/sidecar-test`, `POST /api/ai/faces/health-test`) now parse the admin-supplied URL with `URL`, reject embedded credentials and inputs over 2048 chars, and trim trailing slashes without the quadratic `/\/+$/` regex.
- **LIKE patterns didn't escape `\`.** Folder-rename path rewrites and file search escaped `%` / `_` but not the escape character itself, so a folder name containing `\` could match — and rewrite — another folder's `file_path` rows.

### Performance
- **NSFW scans no longer freeze the dashboard or trip the Docker healthcheck.** onnxruntime-node runs inference synchronously on the calling thread, so the in-process classifier blocked the event loop for the whole batch (1.3 s per step measured; ~8 s on a 2-thread box) — HTTP/WS stalled and autoheal restarted the container mid-scan when `/api/auth_check` timed out. Inference and image decoding now run in a worker thread (max event-loop delay during a scan: 1.28 s → 36 ms).
- **~2.3× faster local NSFW scans.** Photos are resized by sharp to the model's input size before inference instead of being decoded at full resolution into JS memory, and are classified in batches; video sprites are decoded once instead of once per sampled tile, with no temp-JPEG round trip. Inference threads default to half the CPU threads (max 8) instead of every logical core; override with `TGDL_NSFW_THREADS`.
- The NSFW model is released after 5 minutes idle instead of staying loaded for the life of the process.

### Memory
- **Telegram session cache no longer grows forever.** gramJS added a fresh copy of every user/chat it saw to an in-memory set that never de-duplicated — tens of MB per day per account on a monitoring install. It now keeps one entry per peer.
- **Discarded Telegram clients are fully shut down** (`destroy()` instead of `disconnect()`), so reloads, removed accounts and failed logins no longer leave clients running in the background. A revoked legacy session no longer opens a new connection on every avatar request.
- **Dropbox backups stream large files** instead of holding up to 150 MB per file in memory (3 in parallel); S3/SFTP libraries load only when such a destination is used (~16 MB less at boot).
- Idle hash workers are released after a minute; the libvips operation cache is off (thumbnails are cached on disk); the Docker image sets `MALLOC_ARENA_MAX=2` to curb native-memory fragmentation.

### Changed
- **Redesigned release notes** (click the version in the status bar): one card per version with its date and summary, sections tagged by kind (Security, Fixed, Performance, …) with counts on collapsed cards, the installed version marked, older versions collapsed, and a search box. Maintainer-only details (the empty "Unreleased" heading, service-worker cache versions) are no longer shown.

### Fixed
- **`npm run pre-download-models` failed with `Cannot find module`** ([#64](https://github.com/botnick/telegram-media-downloader/issues/64)). `scripts/pre-download-models.js` was referenced since v2.15 but never committed. It now exists and seeds the NSFW model cache with the configured model + precision (no-op when an NSFW sidecar is configured). The Docker build no longer runs it: `/app/data` is hidden by the `./data` bind-mount at runtime, so a build-time download never reached the running container. See [DEPLOY.md](docs/DEPLOY.md) for offline seeding.
- **NSFW "Precision" setting was ignored.** Scans and preloads always loaded the `q8` variant because the server dropped `advanced.nsfw.dtype` when building the scan config.
- **Face scan marked photos "no faces" whenever the sidecar was away.** Connection errors, timeouts, 5xx and "model still loading" all counted as a finished scan, so a sidecar restart, an OOM kill, or the auto-resume after a container restart (which fires seconds after boot, long before an auto-spawned sidecar is ready) permanently stamped every photo it touched with zero faces. Rows are now stamped only once the sidecar actually answered for the file; while it is down the scan waits for it (`TGDL_FACES_SIDECAR_WAIT_MS`, default 5 min), then stops with an error and resumes where it left off next time. A file that keeps crashing or timing out the sidecar is retried on its own and then skipped for that run — never marked scanned. New downloads made while the sidecar is down are left for the next scan instead of being stamped. If an earlier scan finished suspiciously fast with no faces, run **Reindex** once the sidecar is reachable.
- **Face clustering blocked the whole server.** Phase B (DBSCAN over every face) ran on the event loop — ~3.5 s at 3 000 faces, minutes at 20 000 — long enough to fail the Docker healthcheck, get the container restarted by autoheal, auto-resume the scan, and block again. It now runs on a worker thread (event-loop delay during clustering: 3.5 s → 12 ms). Clusters are bit-for-bit the same.
- **One large person made clustering quadratic.** The expansion queue re-added a face once per neighbour and popped with `Array#shift()`; a 1 000-face person took ~50 s. Each face is now queued once (60× faster on that case, identical output).
- **Videos longer than ~5 minutes to process always failed.** Node's built-in fetch cut sidecar requests off after 300 s regardless of the scan's own (much longer) deadline; the video was then retried and eventually recorded as having no faces. Sidecar calls now use an undici client whose socket timeouts sit above every request deadline.
- **Split-disk installs (`TGDL_DOWNLOADS_DIR`) scanned nothing.** The face scan and new-download hook resolved files under `<data>/downloads` only, so every photo was "missing" and stamped. They now resolve against the configured downloads directory first.
- **`cpuThrottleRatio: 0` was ignored** (turned back into the 0.5 default), and the documented `TGDL_FACES_CPU_THROTTLE_RATIO` env var was never read.
- **Split dropped the new person's name.** The AI page sends `newLabel`; the server only read `label`. Both are accepted.
- **Face crops.** Avatars are cached on disk (`thumbs/face-crops/`), rendered at most `TGDL_FACE_CROP_CONCURRENCY` (default 4) at a time, and the People grid loads them 4 at a time instead of firing dozens of full-resolution decodes at once. Video faces are cropped from the frame they were detected in (stored for new scans; older rows search a few seek points for the matching face) instead of always frame 0 — and the per-face crop endpoint now works for video faces at all. Avatar URLs carry a version so a merge / split / reassign shows the new cover instead of a week-cached one.
- **People sorting only covered the first 2 000 clusters.** Sort by faces / quality / name now happens server-side (`/api/ai/people?sort=&dir=`, also passed to federated peers), with an ascending/descending toggle (click the active sort again); unnamed people sort first ascending, last descending.
- **External faces sidecar ("External sidecar URL") scanned nothing.** A remote sidecar whose allow-list accepted the path but didn't have the file answered `file_not_found`, which was stored as "no faces" for every photo. Such files are now re-sent as bytes (and the client stays in bytes mode); videos the sidecar can't open are decoded locally and sent as frames. `https://` and path-prefixed sidecar URLs now work for the health / info probes too, and an unreachable external or Docker sidecar shows as failed in the AI doctor instead of "running". New optional shared secret: `TGDL_FACES_API_TOKEN` on the sidecar, `TGDL_FACES_SIDECAR_TOKEN` / `faces.sidecarToken` on the app (compose wires one `.env` value to both); a wrong token stops the scan with a 401 instead of marking files scanned.
- **Face scanning didn't work on a stock Docker install.** `docker-compose.yml` sets `FACES_SERVICE_URL=http://tgdl-faces:8011` even when the `faces` profile isn't running, so the app pointed at a container that doesn't exist and never used its own auto-spawned sidecar. When that exact URL's host doesn't resolve, the app now auto-spawns the sidecar inside its container (same as bare metal: downloaded to `data/faces-service/bin/` once AI + face clustering are on), and re-checks when a scan starts — bring the profile up later and it switches over. Custom URLs and a running profile behave as before. The AI doctor shows the active mode (compose sidecar / auto-spawned in this container / external URL).
- **Fresh installs downloaded the faces sidecar at boot.** The auto-spawn only checked `faceClustering` (on by default), not whether AI was enabled at all, so every new install fetched the ~100 MB binary and started it. It now starts only once AI and face clustering are both on; switching AI on (or starting a scan) starts it.
- **Sidecar download failed to unpack on Windows.** With Git's GNU tar first on PATH, `tar -xzf C:…` treated `C:` as a remote host; the built-in fallback extractor then misparsed the archive (chunks were processed concurrently) and crashed with an unhandled `ENOENT` on a garbage file name. tar now runs inside the target folder with a relative path, and the fallback parses the stream strictly in order.
- **Status and scan queries on big libraries.** Picking the next scan batch walked every already-scanned row (~90 ms per 16-photo batch late in a 210 k-photo scan, all on the event loop) — now O(batch). `/api/ai/status` counted indexed rows with a full table scan and re-counted the quality backfill (~0.9 s together at 300 k rows) on every refresh; both are now cheap / cached.

### Changed
- **Faces sidecar CPU use** (takes effect with sidecar 0.5.0 — the compose images and the next `faces-v0.5.0` binary): inference threads are sized from the container's real CPU limit instead of the host core count, idle spinning is off, only the models the pipeline uses are loaded, and faces too small / low-confidence to keep are dropped before the embedding models run. Pinned to 4 cores, a Telegram-size group photo went from 22 s to 0.9 s. EXIF-rotated photos (phone originals sent as files) were rotated twice before detection and lost faces; they are now oriented correctly. See [faces-service/CHANGELOG.md](faces-service/CHANGELOG.md).
- An auto-spawned faces sidecar (same host / container as the dashboard) keeps one core free for the app and runs at lower CPU priority (`TGDL_FACES_SIDECAR_NICE`, default 10; 0 disables), and is relaunched immediately if it exits instead of after three failed 60 s health checks.
- The `faces-cuda` compose profile's image (`ghcr.io/botnick/tgdl-faces:cuda-latest`) is now published by the release workflow.

### Service worker
- `VERSION = 'v2250'`
## [2.24.5] — 2026-05-31

Hardening follow-up to v2.24.4 — connection-leak + revoked-session fixes from an adversarial audit of the reconnect/self-heal code.

### Fixed
- **Leaked Telegram connections on account reload.** `loadAll()` overwrote an already-loaded client in the map without disconnecting it, so every add/delete reload orphaned the previous account's MTProto socket + gramJS timers. It now tears down the old client before replacing it, and `reloadAccounts()` is single-flight so concurrent reloads can't double-connect.
- **Revoked sessions stayed "connected" forever.** The keep-alive sweep only revived dropped sockets; a session revoked server-side (logout/device-revoke/2FA change) kept `connected === true` and was pinged in a silent loop. It now probes `checkAuthorization()` and backs off, surfacing a re-login warning.
- **Stuck reconnect could stall the keep-alive sweep.** A hanging `connect()` is now bounded by a 15s timeout so one sick account can't delay every other account's keep-alive ping.

### Service worker
- `VERSION = 'v2245'`

## [2.24.4] — 2026-05-31

Telegram connection resilience — auto-reconnect dropped clients, self-healing group→account binding.

### Fixed
- **Dashboard stuck on "Telegram client not connected" / "Failed to load dialogs"** with a valid, authorized session. A dropped MTProto socket (Telegram idle-disconnect, network blip, or exhausted reconnect retries) left a client `connected === false` permanently — the keep-alive loop skipped disconnected clients instead of reviving them. It now reconnects them before pinging, with per-account backoff.
- **Backfill "No available account has access to this group" after deleting and re-adding the same account.** Group→account binding self-heals: a dead `monitorAccount` pin is skipped, the group probes every connected client, and the winning account is re-pinned automatically. Removing an account clears its stale group pins (pins to other accounts left intact), and the web add/delete routes hot-reload the engine so groups rebind without a manual restart.

### Service worker
- `VERSION = 'v2244'`

## [2.24.3] — 2026-05-25

CSP `upgrade-insecure-requests` fix for HTTP / LAN access.

### Fixed
- **HTTP/LAN login broken** — helmet's default CSP included `upgrade-insecure-requests`, causing browsers to force HTTPS on plain-HTTP LAN connections (`ERR_SSL_PROTOCOL_ERROR`). Now dynamically injected only when `forceHttps` is enabled and the request is already on HTTPS.

### Service worker
- `VERSION = 'v2243'`

## [2.24.2] — 2026-05-25

Video player: skip buttons, mobile seek overlay, tap-to-show-controls fix, continuous player fix.

### Added
- **Skip back / forward buttons** in the video controls bar — uses the configurable step (default 5 s, Settings → Video Player).
- **Double-tap seek overlay** — YouTube-style visual feedback (icon + seconds label) on mobile when double-tapping left/right halves of the video.

### Fixed
- **Tap-to-show-controls paused video** — tapping to reveal hidden controls no longer toggles play/pause; applies to both desktop and mobile.
- **Continuous player not playing next video on mobile** — auto-advance now forces autoplay regardless of the separate "Autoplay videos" toggle, and wraps around at the end of the gallery.
- **Double-tap seek hardcoded 10 s** — now honours the `viewer-skip-step` setting, same as keyboard arrows.

### Changed
- **Fullscreen touch targets** — all video control buttons meet 44 px minimum in fullscreen for easier mobile tapping.

### Service worker
- `VERSION = 'v2242'`

## [2.24.0] — 2026-05-25

Continuous player, FTS5 smart search, speed sparkline, HSTS fix.

### Added
- **Continuous player** — auto-advance through the gallery: videos advance on end, photos advance on a configurable timer (2-15s, default 5). Wraps around at the end. Crossfade transition between files. "AUTO" badge shown in viewer when active.
- **Photo slideshow interval** — Settings > Video Player > slider appears when continuous play is enabled.
- **FTS5 smart search** — full-text search over `file_name` + `group_name` with prefix matching. Auto-populated on first boot, kept in sync via triggers. Falls back to LIKE if FTS5 unavailable.
- **Speed sparkline** — SVG mini-graph (60 samples) next to the speed readout in the Queue aggregate bar.
- **Group name pill** — clickable blue chip in the viewer info bar, navigates to the group gallery. Desktop: below meta line. Mobile: inline with action buttons.
- **`POST /api/system/health`** — process uptime, heap, CPU, DB size, WS clients.

### Fixed
- **HSTS stuck on HTTP** — helmet's default HSTS overrode the forceHttps middleware, causing browsers to cache a 1-year HTTPS redirect even after disabling forceHttps. Now: `helmet({ hsts: false })` + explicit `max-age=0` when forceHttps is off.

### Changed
- **Filmstrip dynamic sizing** — thumb width/height adapt to video aspect ratio (9:16 portrait, 16:9 landscape, 4:3). Fill available viewport width. Larger thumbs (52-72px base height). Touch-friendly scroll snap on mobile.
- **Modal info bar** — stacked layout on mobile, icon-only buttons, group pill responsive.

### Service worker
- `VERSION = 'v2240'`

## [2.23.2] — 2026-05-25

Video duration badge fix — gallery tiles now show duration on non-federated installs.

### Fixed
- **Video duration badge missing** — `getDownloads` and `getAllDownloads` used `SELECT * FROM downloads` without joining `seekbar_sprites`, so `duration_sec` was always null and tiles never displayed the duration overlay. Now both queries include `LEFT JOIN seekbar_sprites`.
- **Flaky CI test** — job-tracker WS test timeout increased from 60ms to 200ms for slow Windows runners.

### Service worker
- `VERSION = 'v2232'`

## [2.23.1] — 2026-05-25

Seekbar scan reliability — every skip/fail case now marks the DB so videos are never re-scanned.

### Fixed
- **ffmpeg 120s timeout** — corrupt videos that hang ffmpeg indefinitely are now killed after 120s and marked as failed.
- **0-byte sprite rejection** — ffmpeg can exit cleanly with an empty output file; now detected and treated as permanent failure.
- **Skip DB marking** — file-missing and no-duration videos now insert a `seekbar_sprites` row so they are never re-selected.
- **Cache-hit DB backfill** — sprites on disk from interrupted scans now get their missing DB row backfilled from the JSON meta.

### Changed
- Seekbar sidecar bumped to v0.3.3.

### Service worker
- `VERSION = 'v2231'`

## [2.23.0] — 2026-05-24

Mobile-first UI overhaul — every page fits on phone without horizontal scroll.

### Added
- **Gallery virtual scroll** — sliding-window caps DOM at 600 tiles with height-preserving spacer.
- **Health dashboard** — `GET /api/system/health` endpoint (uptime, heap, CPU, DB, WebSocket clients) + real-time card UI.
- **DB composite indexes** — `idx_gallery_group_type_date`, `idx_gallery_type_date`, `idx_video_filepath` (verified via EXPLAIN QUERY PLAN).
- **Seekbar concurrent scan** — 6 parallel jobs (configurable via `cfg.concurrency`).

### Changed
- **Sidebar nav redesigned** — colored icon badges (blue/purple/green/gray/amber) + rounded active state with brand-blue fill.
- **Media tabs** — equal-width on mobile, no horizontal scroll. Toggle chips (Pinned/Scope) icon-only on <640px.
- **Modal info bar** — stacks vertically on mobile, buttons icon-only + right-aligned.
- **Queue rows** — card layout on mobile (thumb + name + progress bar + status pill inline), full grid on desktop.
- **Sheet dialogs** — transitions 200ms→150ms, snappier spring curve, focus via rAF instead of setTimeout.
- **Mobile gallery** — tighter grid (100px tiles), tap scale feedback, momentum scroll, 3-col on <380px.

### Service worker
- `VERSION = 'v2230'`

## [2.22.6] — 2026-05-24

Seekbar scan fix — corrupt videos no longer stall the bulk scan.

### Fixed
- **Seekbar bulk scan now uses sync mode** — sidecar async mode silently dropped failed jobs, causing "21 generated / 85K videos" scans that appeared done but processed almost nothing.
- **Corrupt H.264 videos marked permanently** — invalid NAL, missing moov atom, and empty-stream errors now insert `format: 'failed'` in the DB so corrupt files are never re-scanned.
- **Sidecar permanent errors propagated immediately** — no longer falls through to local ffmpeg for errors that would repeat identically.

### CI
- Removed `codeql.yml` and `release-drafter.yml` workflows.
- Trimmed CI matrix from 6 jobs to 2 (Node 22 × Ubuntu + Windows).

### Service worker
- `VERSION = 'v2226'`

## [2.22.5] — 2026-05-24

GPU throughput boost — push RTX 4080-class GPUs from 15% to 50-70% utilization.

### Changed
- **Sidecar concurrency 8→24** for GPU (auto-scaled; override with `TGDL_FACES_MAX_CONCURRENCY`).
- **onnxruntime CUDA tuning** — parallel execution mode, max cuDNN workspace, 4 GB arena.
- **Parallel frame extraction** — ffmpeg spawns 6 concurrent processes instead of sequential.
- **Pipelined chunk dispatch** — Node sends 3 batch-b64 chunks concurrently to keep GPU saturated between network round-trips.
- **Chunk size 20→30** — fewer HTTP requests per video.

### Performance
- Measured 3.8 fps → 26.6 fps on ext sidecar via Cloudflare tunnel (7× improvement).

### Service worker
- `VERSION = 'v2225'`

## [2.22.4] — 2026-05-24

External sidecar now supports video face detection via b64 fallback + GPU throughput boost.

### Added
- **Video b64 fallback** — `detectFacesInVideo` extracts frames locally with ffmpeg and sends them as base64 when the sidecar cannot access files by path (external/remote mode).
- **`POST /detect/batch-b64`** sidecar endpoint — accepts an array of base64 images for GPU-pipelined parallel detection; designed for video frame batches.
- **Auto-scale concurrency** — GPU sidecars now default to 8 parallel inferences (was hardcoded 2); configurable via `TGDL_FACES_MAX_CONCURRENCY`.
- **`TGDL_FACES_SKIP_QUALITY`** env — skip per-face quality score computation for higher throughput.

### Changed
- Video detection on GPU uses parallel `ThreadPoolExecutor` instead of sequential frame loop.
- `_pathRejectedLogged` flag now set by video 403 handler too — prevents 198K wasted round trips on large libraries.
- Node client sends frames in chunks of 20 via `/detect/batch-b64` with automatic fallback to sequential `/detect`.

### Service worker
- `VERSION = 'v2224'`

### Sidecar
- Bumped faces-service to v0.4.0.

## [2.22.3] — 2026-05-24

Sidecar toggle fix — inline onclick eliminates module-cache binding failures.

### Fixed
- **Toggle buttons now clickable** — switched from `addEventListener` (broke due to ES module caching across SPA tab switches) to inline `onclick` handlers calling `window` globals.
- **Sidecar URL populated on load** — `/api/ai/status` now includes `faces.sidecarUrl`.
- **Stale test results** cleared when URL input changes.

### Service worker
- `VERSION = 'v2223'`

## [2.22.2] — 2026-05-23

Explicit sidecar mode controls — test before switching, switch back with one click.

### Changed
- **Use External / Use Local buttons** — entering a sidecar URL no longer auto-switches on blur. Test the connection first, then click "Use External" to apply. "Use Local" button appears when external is active for easy rollback.

### Service worker
- `VERSION = 'v2222'`

## [2.22.1] — 2026-05-23

External sidecar performance fix — eliminates wasted round-trips on cross-machine deployments.

### Fixed
- **Faces/NSFW b64 fast-path** — after the first `path_not_allowed` rejection, all subsequent files go directly to b64 upload instead of trying path mode first. Cuts per-file latency in half on external sidecar setups (Cloudflare Tunnel, cross-machine).
- **Batch detection skip** — `detectFacesBatch` and `classifyBatch` skip the batch path request entirely when path mode is already known to fail.
- **Log spam** — "path mode rejected" logged once per session instead of per file.

### Removed
- **Seekbar external config** — removed `seekbar.sidecarUrl` / `apiToken` from config defaults, settings UI collect/populate, and `/api/maintenance/seekbar/sidecar-test` endpoint. Go binary requires shared filesystem; Docker env `SEEKBAR_SIDECAR_URL` still works for compose setups with shared volumes.

### Service worker
- `VERSION = 'v2221'`

## [2.22.0] — 2026-05-23

Web-configured external sidecar overrides Docker env + mode indicator.

### Added
- **Sidecar mode badge** — AI page badge now shows 🌐 External / 🐳 Docker / 💻 Local so operators know exactly which sidecar path is active.
- **`/api/ai/status` mode field** — faces model payload includes `mode` from `getSidecarStatus()`.

### Changed
- **Web sidecar URL overrides Docker env** — `config.advanced.ai.faces.sidecarUrl` (set from dashboard) now takes priority over `FACES_SERVICE_URL` env var, so operators can switch to an external GPU sidecar without touching Docker config.

### Removed
- **Seekbar external sidecar UI** — Go binary requires shared filesystem (path-based, no upload/b64 fallback). Seekbar still works via Docker volume, NFS mount, or local auto-spawn.

### Service worker
- `VERSION = 'v2220'`

## [2.21.1] — 2026-05-23

Sidecar reliability fixes for external GPU deployments.

### Fixed
- **Faces sidecar Windows crash** — monkey-patch insightface `print()` calls that throw `WinError 1` when stdout is redirected (covers both `download()` and `download_onnx()`).
- **Seekbar corrupt video retry loop** — permanently-failed videos (no stream, invalid NAL, moov not found) now get a `format='failed'` marker row in `seekbar_sprites` so bulk scans skip them instead of retrying endlessly.
- **Seekbar failed row completeness** — all 15 fields populated in the permanent-fail upsert.

### Service worker
- `VERSION = 'v2211'`

## [2.21.0] — 2026-05-23

Seekbar sidecar web config, categorized sidebar, queue NSFW badge, dedup perf.

### Added
- **Seekbar sidecar URL** configurable from dashboard (Maintenance > Seekbar) with API token support and Test button.
- **Categorized sidebar** — groups list organized by type (Channels / Groups / DMs / Bots / Folders) with monitored-first sort and collapsible sections.
- **Queue "NSFW Blocked" badge** — files auto-deleted by the NSFW hash blocklist now show a distinct red badge instead of the generic "Duplicate" label.
- **Queue filter chip** "NSFW Blocked" for filtering blocklist deletions.

### Changed
- **Dedup scan 4× faster** — hash page size 50→200, progress fires every 10 files, grouping stage shows determinate progress bar.
- **`_refreshSummary()` O(1)** — uses Set instead of Array.includes for selected-file byte counting.
- **Set building** yields every 25 instead of 50 for quicker feedback.

### Fixed
- **Seekbar API token** now passed in health-test connection probe.
- **Seekbar ffmpeg retries** — permanent errors (no video stream, invalid NAL, moov not found) skip retry immediately.
- **Tab bar chip spacing** — `:first-of-type` CSS selector replaced with adjacent-sibling rule that actually matches toggle chips.
- **Avatar 404s** — non-numeric group IDs (folders, `unknown:*`) skip photo fetch, show gradient initials directly.
- **Sidebar search + collapsed sections** — search finds groups inside collapsed sections; separators hide per-section instead of globally.
- **Removed sidebar search-input** — cleaned up `#search-input`, its listeners, and the focus_search shortcut.

### Service worker
- `VERSION = 'v2210'`

## [2.20.0] — 2026-05-23

External AI sidecar — offload face detection and NSFW classification to a remote GPU server.

### Added
- **External sidecar URLs** configurable from the web dashboard — face detection (Maintenance > AI > System Health) and NSFW classification (Maintenance > NSFW settings).
- **NSFW HTTP client** (`src/core/nsfw-client.js`) — mirrors the faces-client pattern with retry, b64 fallback, cached health probe.
- **NSFW sidecar routing** in `nsfw.js` — when `sidecarUrl` is set, classification routes to the external service; falls back to local WASM when empty.
- **Standalone NSFW sidecar** (`nsfw-service/`) — FastAPI + transformers + torch with GPU auto-detect. Dockerfile included.
- **Health-test proxy endpoints** — `POST /api/ai/faces/health-test` and `POST /api/maintenance/nsfw/sidecar-test` for CORS-safe connection testing from the browser.
- **Env var** `TGDL_NSFW_SIDECAR_URL` — mirrors the faces-service pattern for Docker/k8s deployments.

### Fixed
- **SSRF protection** on health-test endpoints — rejects non-http(s) URL schemes.
- **NSFW background classifier** respects `cfg.enabled=false` even when a remote sidecar URL is configured.

### Service worker
- `VERSION = 'v2200'`

## [2.19.6] — 2026-05-15

Deferred file deletion + unified cleanup across all 15 delete paths.

### Added
- **Deferred file deletion** (`src/core/deferred-delete.js`) — `deferDelete()` renames media files to `downloads/.deleted/<uuid>` instantly (same-filesystem atomic move), then `startDrain()` walks the directory async in the background. Boot recovery picks up leftovers.

### Fixed
- **Unified all 15 delete paths** to the same pattern: deferDelete → DB delete → purge thumbs → purge seekbar → purgeOrphanPeople → drain. Previously only 3 paths had full cleanup.
- **5 missing `purgeOrphanPeople` calls** added (gallery bulk delete, disk rotator, rescue sweep, cluster dedup, cluster cross-delete).
- **WS frame overflow on large deletes** — `bulk_delete` broadcast sends `count` instead of full ids array; dedup done payload strips duplicateSets via non-enumerable property.
- **JSON body limit** raised from 256 KB to 2 MB so bulk deletes of 50K+ ids don't fail.
- **CLI purge-all** photo delete crash (bare `unlinkSync` without try/catch).
- **`.deleted` directory** excluded from reindexFromDisk + boot `.part` cleanup scans.

### Service worker
- `VERSION = 'v2196'`

## [2.19.5] — 2026-05-15

Cancel responsiveness + dedup unlimited sets.

### Fixed
- **Seekbar cancel hangs** — bulk scan now uses async sidecar mode so cancel takes effect immediately instead of waiting for the current ffmpeg sprite to finish (could block minutes on large videos).
- **Faces scan cancel hangs** — abort signal forwarded through `detectFacesBatch` and `detectFacesInVideo` HTTP calls so in-flight sidecar requests are aborted on cancel.
- **Seekbar signal chain** — abort signal propagated from JobTracker through scan-runner → generator → client → fetch, with pre-flight `signal.aborted` check before ffprobe.

### Changed
- **Dedup scan no longer capped at 500 sets** — returns all duplicate sets found, sorted by reclaimable space.

### Service worker
- `VERSION = 'v2195'`

## [2.19.4] — 2026-05-15

People card cleanup, GitHub-style changelog viewer.

### Changed
- **People card** — replaced 3 separate corner badges (face count, video icon, quality) with a single bottom-center info pill (`34 · 🎬 · MQ`). Cleaner, easier to read at a glance.
- **Changelog viewer** — full GitHub-style markdown rendering: nested lists, tables, fenced code blocks, horizontal rules, styled headings. 58 previously-hidden indented items now render correctly.

### Service worker
- `VERSION = 'v2194'`

## [2.19.3] — 2026-05-15

DB performance, sidecar GPU optimization, boot cleanup, dedup hardening.

### Added
- **DB composite indexes** — `idx_gallery_group_date` and `idx_gallery_pinned_date` cover all gallery ORDER BY patterns; EXPLAIN shows SEARCH instead of SCAN.
- **DB pragmas** — `cache_size = -64000` (64 MB page cache) + `temp_store = MEMORY` (RAM temp tables) per better-sqlite3 best practices.
- **Dedup "Delete all extras"** — one-click bulk delete keeping oldest or newest per set, with confirm + progress bar.
- **Filename+size dedup layer** — `fileAlreadyStored()` fallback in `registerDownload()` catches re-posts when first row has no hash.
- **Boot `.part` cleanup** — purge orphaned `.part` files from crashed downloads on startup; monitor catch-up re-downloads automatically.
- **5 new DB tests** — pinned NULL backfill, pinnedOnly, pinnedFirst, getOldestDownloads skip-pinned, getStats shape.

### Fixed
- **`datetime(created_at)` wrapper** removed — ISO-8601 text is lexicographically sortable; SQLite now uses `idx_created_at` directly.
- **`COALESCE(pinned, 0)`** removed (6 spots) — one-time NULL→0 backfill on boot; queries use `pinned` directly with index support.
- **`getStats()` 2 queries → 1** — COUNT + SUM in single statement; called every ~2s.
- **Reindex 0/0 groups** — backend now emits `processed`/`total` fields.
- **NSFW bulk whitelist/unwhitelist/reclassify** — batched 500 items with progress.
- **Integrity size-fixing** — batched 500-row transactions with progress.
- **Reindex picks up `.part` files** — filtered out in both scan paths.

### Changed
- **Seekbar sidecar v0.3.2** — GPU scale filters (`scale_vaapi`, `scale_cuda`) replace `hwdownload` + software scale; ~45x less PCIe transfer per frame. Thread cap `NumCPU / concurrency` prevents oversubscription.
- **Faces sidecar v0.3.2** — batch endpoint processes files in parallel via `ThreadPoolExecutor` instead of sequential loop; ~2-4x throughput on GPU.
- **Faces scan runner** — sends parallel chunk requests instead of one sequential batch.

### Service worker
- `VERSION = 'v2193'`

## [2.19.2] — 2026-05-15

Dedup scan non-blocking, filename dedup, bulk-delete all, progress feedback audit.

### Added
- **Dedup "Delete all extras"** — one-click bulk delete keeping oldest or newest copy per set, with confirm dialog and live progress bar.
- **Filename+size dedup layer** — `fileAlreadyStored(group, name, size)` fallback in `registerDownload()` catches re-posts when the first row has no hash yet.

### Fixed
- **Dedup GROUP BY blocks event loop 3-15s on 1M rows** — replaced single GROUP BY with paginated scan (5 000 hashes/page, yield between pages). Dashboard stays responsive throughout.
- **Reindex shows 0 / 0 groups** — backend emitted `scanned`/`groups` but frontend read `processed`/`total`; added the missing fields.
- **NSFW bulk-whitelist/unwhitelist/reclassify no progress** — split into 500-item batches with `processed`/`total` progress events.
- **Integrity sweep size-fixing blocks without progress** — split single transaction into 500-row batches with progress between each.

### Service worker
- `VERSION = 'v2192'`

## [2.19.1] — 2026-05-15

Monitor state resume on restart + dedup scan responsiveness fix.

### Added
- **Monitor auto-resume** — start/stop now persists `monitor.autoStart` to config so the monitor resumes its last state on restart. Graceful shutdown preserves the flag.

### Fixed
- **Dedup scan freezes dashboard** — the grouping phase (GROUP BY + 500 set-building queries) blocked the event loop without yielding; added `setImmediate` yields before/after the heavy query and every 50 sets so WS progress events flush to the browser.

### Changed
- **Vitest config** — added `vitest.config.js` to exclude `agent worktrees` from test discovery (stale worktree copies caused port conflicts on cluster e2e tests).

### Service worker
- `VERSION = 'v2191'`

## [2.19.0] — 2026-05-14

Video duration badges, pin icon refresh, monitor auto-start default change.

### Added
- **Video duration on gallery tiles** — YouTube-style `1:23` badge on video thumbnails. Duration sourced from `seekbar_sprites` via LEFT JOIN; available on all three gallery endpoints (all / group / search).

### Changed
- **Pin icon** reverted to `ri-pushpin-2-fill` / `ri-pushpin-2-line` (was `ri-map-pin-*`).
- **Monitor auto-start** now defaults to off — operators must click Start or set `monitor.autoStart: true` in config.

### Service worker
- `VERSION = 'v2190'`

## [2.18.13] — 2026-05-14

Dedup scan/delete performance fix for large libraries + comprehensive related-data cleanup on all delete paths.

### Fixed
- **Dedup scan hangs on 100k+ files** — added `idx_file_hash` and `idx_unhashed` partial indexes on `downloads`; the grouping query now uses an index-only scan instead of a full table scan (~100× faster on large libraries).
- **Dedup delete hangs on Docker** — `deleteByIds` called `resolveStoredPath` twice per file (6 stat calls each on bind mounts); merged into a single pass (3 stat calls), halving I/O.
- **Seekbar sprite files orphaned on every delete path** — FK CASCADE deleted the `seekbar_sprites` DB row before `purgeSeekbarForDownload` could read the file paths; all 10 delete paths now pre-fetch paths before the CASCADE fires.
- **Orphan `people` rows after dedup/NSFW/integrity deletes** — `purgeOrphanPeople()` was only called from `deleteDownloadsBy`; now runs after every bulk-delete path that bypasses it.
- **Missing thumb/seekbar cleanup** on single-file delete, integrity sweep, cluster cross-delete, cluster sweep, auto-prune on 404, and recovery group purge.

### Service worker
- `VERSION = 'v21813'`

## [2.18.12] — 2026-05-13

Docker build fix — missing CHANGELOG.md whitelist.

### Fixed
- **Docker build failure** — `CHANGELOG.md` was excluded by the `*.md` glob in `.dockerignore`; added the negation so the COPY directive finds the file.

### Service worker
- `VERSION = 'v21812'`

## [2.18.11] — 2026-05-13

NSFW settings persistence fixes — three fields silently ignored by the save path.

### Fixed
- **NSFW blocklist toggle** not saved from the Maintenance → NSFW page (autosave payload was missing `blocklistEnabled`).
- **NSFW preload-on-boot** never fired — `_nsfwCfg()` didn't return `preload`, so the startup check always saw `undefined`.
- **NSFW video tiles** setting ignored — `_nsfwCfg()` didn't return `videoMaxTiles`; scans always used the default 48.
- Added server-side validation for `preload` (boolean coerce) and `videoMaxTiles` (`clampInt 3–200`).

### Service worker
- `VERSION = 'v21811'`

## [2.18.9] — 2026-05-13

File-access bearer tokens, iOS Safari fullscreen, viewer light-mode contrast, and pin icon refresh.

### Added
- **`GET /api/files/token`** — mints a short-lived HMAC-signed bearer token for `/files/` paths. Append `?token=<exp>.<sig>` to any file URL to authenticate without a session cookie — enables Cloudflare redirect-to-DDNS workflows. 1-hour TTL, auto-refreshed by the SPA.
- **PWA install feedback** — tapping the install button now shows a toast with platform-specific guidance when the browser doesn't support programmatic install (iOS: "Tap Share → Add to Home Screen").

### Changed
- **Pin icon** — switched from pushpin (`ri-pushpin-2-*`) to map-pin (`ri-map-pin-*`). Outline when unpinned, filled when pinned; icon class toggled in JS instead of CSS `content` override.
- **Pin chip hidden for guests** — gallery tiles no longer render the pin button for guest sessions.

### Fixed
- **Video fullscreen on iOS Safari** — falls back to `video.webkitEnterFullscreen()` when the standard Fullscreen API is unavailable. Both the in-player and modal-level fullscreen buttons handle the webkit path, and `webkitbeginfullscreen` / `webkitendfullscreen` events keep the icon in sync.
- **Video controls legibility in light mode** — added `text-shadow` / `drop-shadow` on control buttons and icons; light-mode gradient darkened to 92% opacity floor.

### Service worker
- `VERSION = 'v2189'`

## [2.17.0] — 2026-05-12

Seekbar timeline previews — Netflix/YouTube-style hover thumbnails for the in-app video player, generated by a standalone Go sidecar. Plus the v2.16 AI installer follow-ups and a cluster of busy-DB / config-merge fixes that surfaced on real installs.

### Added
- **Seekbar preview subsystem** — `src/core/seekbar/` Node module plus a standalone Go service (`seekbar-service/`) that generates WebP sprite-sheet timeline previews for every video. Spawned automatically on first use (PyInstaller-style binary released as `tgdl-seekbar-<platform>-<arch>`), or pulled as `ghcr.io/botnick/tgdl-seekbar` via the `docker compose --profile seekbar` profile. Off by default.
- **Maintenance → Seekbar previews** page — master toggle, auto-on-download toggle, KPI strip (indexed videos / disk usage / last scan / ffmpeg status), settings (interval / tile width / columns / quality / format / max tiles / concurrency), hardware acceleration sub-card with provider probe. JobTracker-driven Scan now + Cancel + Wipe cache, mirrors `/maintenance/thumbs` UX.
- **Netflix-style hover preview in the viewer** — `#video-sprite-preview` element with rounded tile, centered time pill, and shimmer overlay for `pending` state (video pre-generation still in flight). `data-state` machine: `ready` / `pending` / `disabled` (feature off or peer-owned row); polling backoff (4s/8s/16s/32s/60s); live refresh via `seekbar_sprite_ready` WebSocket events.
- **Seekbar HTTP API** — `GET /api/seekbar/sprite/:id` + `GET /api/seekbar/meta/:id` for the player, plus 12 admin routes under `/api/maintenance/seekbar/*` (build/cancel/status, rebuild, regen single, list, stats, health, hwaccel-probe, sidecar restart). Full reference in `docs/API.md`.
- **`tgdl-faces-install` auto-detect installer** — `python -m tgdl_faces.install` probes the host (OS, arch, `nvidia-smi`, `/dev/dri`) and `pip install`s the matching onnxruntime EP automatically. Idempotent; flags `--dry-run`, `--force {cpu,gpu,directml,openvino}`, `--no-uninstall`. Wired into the Node spawn fallback so first run on a fresh host pulls the right wheel without operator action.
- **`POST /api/ai/faces/install-deps`** — admin endpoint that streams installer stdout over `ai_faces_install_progress` / `ai_faces_install_done` WebSocket events. Maintenance → AI exposes it via the "Install GPU acceleration" card.

### Changed
- **`POST /api/config` deep-merge** now covers `advanced.seekbar` and `advanced.ai.faces` as first-class namespaces — a partial PATCH preserves sibling keys instead of silently wiping them. Caught when seekbar toggle saves were being dropped because the `merged.advanced` reducer didn't list the new namespace.
- **Maintenance → AI page UI refresh** — header now carries just Cancel + Scan now + a `⋯` overflow menu (Re-cluster · Reindex from scratch · **Manage GPU support**). The install card auto-shows when the sidecar is unhealthy and is reachable on demand from the overflow. Mirrors the Build thumbnails layout for muscle-memory consistency.
- **insightface `estimate_norm` monkey-patched to use `SimilarityTransform.from_estimate`** — replaces the deprecated `SimilarityTransform.estimate` call that emitted a FutureWarning on every detect. Future-proofs against scikit-image 2.2 removing the old API.
- **`/detect` and `/health` access lines no longer flood the dashboard log feed** — `faces-spawn.js` now classifies the sidecar's uvicorn access lines and drops successful 200s; errors and non-2xx still surface verbatim.

### Fixed
- **better-sqlite3 cursor lock during seekbar scan no longer freezes downloads** — `scan-runner.js` paged via `.iterate()` held the connection's exclusive lock across `await` boundaries, blocking the realtime downloader's `kv['queue_history']` writer for minutes. Rewritten as keyset paging (`pageMissingSeekbarVideos` / `pageSeekbarSprites` open-and-close per batch) so the connection is free between rows.
- **Seekbar config changes now reach the running Go sidecar** — `POST /api/config` calls `refreshSeekbarSidecar()` and broadcasts `seekbar_config_changed`, so port / hwaccel / concurrency tweaks take effect without a manual dashboard restart. The viewer also subscribes to invalidate its `enabled` cache.
- **`pregenerateAi` no longer crashes the process on `SQLITE_BUSY`** — the post-download face indexer's `setAiIndexedAt` / `insertFace` writes now run through a busy-aware retry helper (4× with 50 ms backoff). A long-running cluster sweep / dedup `.iterate()` on the same connection used to collide with the UPDATE and surface as `Unhandled rejection: TypeError: This database connection is busy executing a query`. If retries are exhausted the row stays `ai_indexed_at = NULL` and gets re-picked by the next scan.
- **Seekbar settings inputs persisted reliably** — `_gatherScopedPayload('maintenance-seekbar')` now collects every numeric / select input on the page, and `loadAdvanced(config)` hydrates them on mount so reloading the page doesn't show placeholders over saved values.

### Database
- Additive — `seekbar_sprites` table (one row per indexed video; `download_id PRIMARY KEY REFERENCES downloads(id) ON DELETE CASCADE`, sprite + meta paths, duration, frames, cols/rows, tile size, format, bytes, source size/mtime, `generated_at`) + `idx_seekbar_generated_at`. Created lazily on first boot of v2.17.

### Service worker
- `VERSION = 'v2196'` — invalidates shell + asset caches so browsers pick up the new viewer / settings / maintenance modules without a hard refresh.

## [2.16.0] — 2026-05-11

AI subsystem rewrite — face clustering moves to a Python sidecar with multi-platform GPU acceleration. Semantic search and auto-tag were removed (Track J / K cleanup of the v2.15 surface).

### Added
- **Python face-clustering sidecar** (`faces-service/`) — FastAPI + insightface buffalo_l (512-dim ArcFace embeddings). Auto-spawn via prebuilt PyInstaller binary download OR `python -m tgdl_faces` fallback when the host has Python ≥3.10 + deps. Operator opt-out via `TGDL_FACES_AUTO_DOWNLOAD=false`.
- **Multi-platform GPU acceleration** — `pyproject.toml` extras (`[gpu]`, `[directml]`, `[openvino]`) install the matching onnxruntime variant. Docker profiles `faces-cuda` and `faces-openvino` ship pre-built images. Auto-probe + UI dropdown picks the right backend; CPU fallback works everywhere.
- **Hardware probe** — `GET /api/ai/faces/provider-probe` runs a tiny onnxruntime session against every candidate provider; the UI dropdown disables options that don't verify and tags the recommended one with ★.
- **Detector model dropdown** — switch between insightface presets (`buffalo_l` / `antelopev2` / `buffalo_m` / `buffalo_s`) from Maintenance → AI. Change triggers automatic sidecar restart.
- **Reindex from scratch** button — wipes every face detection + cluster and re-scans every photo (gated behind a confirm sheet). Use after swapping the detector model or to clear bad clusters.
- **27 face-config knobs** all overridable via `TGDL_FACES_*` env vars (epsilon, minPoints, detSize, batchSize, providers, timeouts, port range, mirror URLs, etc). Full reference in `docs/AI.md`.

### Changed
- **Master toggle is no longer a hard gate** — clicking "Scan now" or "Re-cluster" auto-enables `advanced.ai.enabled` instead of toasting "Turn on AI subsystem first."
- **People clusters KPI** now reads `peopleCount` (rows in the `people` table) instead of `withFaces` (distinct downloads-with-detection), so the header tile and the People grid below report the same number.
- **Slider saves persist** — `_mergeAi` precedence in `manager.js` previously made flat-key saves silently revert; the slider now writes BOTH the flat alias and the nested `faces.*` canonical path, and `/api/config` deep-merges `advanced.ai.faces` so partial PATCHes preserve sibling fields.

### Removed
- `@vladmandic/face-api` and `@tensorflow/tfjs-node` are no longer optional dependencies — the npm install no longer touches `napi-v8` wheels that broke on Windows + Node 22.
- Search + Auto-tag pipelines (`image_embeddings`, `image_tags`, `Xenova/clip-vit-base-patch32`, sqlite-vec, HF token plumbing) — all the v2.15 endpoints under that surface now 410 Gone.

### Database
- Additive — extends `faces` with `quality_score` + `landmarks_json` (nullable, populated by sidecar). Embedding dim migrated 128→512 on first sidecar boot; the dim-mismatch guard purges stale rows in a single transaction and broadcasts `ai_faces_dim_change` so the UI shows a "model upgraded — re-cluster recommended" banner.

### Docs
- `docs/AI.md` rewritten — architecture diagram, platform support matrix, install command per host, GPU variant tables for both pip extras and docker-compose profiles.
- `faces-service/README.md` — per-variant install commands + smoke-test instructions.

## [2.15.0] — 2026-05-11

AI subsystem — semantic search, auto-tag, and face clustering. All three run locally with public open-source models, opt-in via `config.advanced.ai.enabled`.

### Added
- **Maintenance → AI** page with 3 tabs (Search / Tags / People). Master switch + per-capability toggles + scan controls + result grids in one place.
- **Semantic search** powered by `Xenova/clip-vit-base-patch32` (MIT, public). Embeddings persisted in a new `image_embeddings` table; cosine top-K via streamed iterator.
- **Zero-shot auto-tag** against a configurable label list (30 defaults — portrait, landscape, screenshot, etc).
- **Face clustering** via `@vladmandic/face-api` (MIT, weights bundled in the npm package — no HF dep) + DBSCAN. UI supports rename + delete.
- **`pregenerateAi(downloadId)`** post-download hook auto-indexes new photos in the background when AI is enabled.
- **12 `/api/ai/*` endpoints** + three JobTrackers (`aiIndex` / `aiTags` / `aiPeople`) with `ai_index_*` / `ai_tags_*` / `ai_people_*` WS event prefixes.
- **`sqlite-vec` lazy probe** lights up an accelerated badge in the AI page when the optional dep is installed; in-memory cosine fallback otherwise.
- **Docker model pre-warm** (`scripts/pre-download-models.js` + Dockerfile RUN) so first-scan latency is milliseconds. Tolerates offline CI via `|| true`.

### Configuration
- New `config.advanced.ai` namespace (`enabled` defaults `false`). Tunable: model, dtype, batch size, label list, tag confidence floor, face DBSCAN eps + minPoints, optional `hfToken`.
- New optional deps: `@vladmandic/face-api ^1.7.15`, `sqlite-vec ^0.1.9`.

### Database
- Additive only — new tables `image_embeddings`, `image_tags`, `people`, `faces` + `downloads.ai_indexed_at` column + partial index. The v2.13 idempotent DROP block is removed so existing installs upgrade in place.

### Guard rails
- New tables registered in `scripts/check-oom-patterns.sh`. Scan loop yields via `setImmediate()` after each batch + bounded LRU on label embeddings — same anti-OOM posture as NSFW.

## [2.14.0] — 2026-05-11

Recovery cleanup tooling — closes the "no account has access" log spam loop and adds the per-group data + 1-click monitor toggle the operator has been asking for.

### Added
- **Maintenance → Recovery cleanup** page. Surfaces every group whose id is `unknown:<folder>` (residue from `npm run recover` against a downloads table from a different Telegram account) or whose previous resolution failed. Bulk operations: re-resolve, disable, delete, pin to a specific account. Hub tile shows a red badge with the count and auto-hides when there's nothing to clean up.
- **Sidebar 1-click monitor toggle** (▶/⏸ icon next to the cog on every config-defined group row). Optimistic UI — flips immediately, rolls back on failure.
- **Group modal "Data" tab** — stats card (file count / size / type breakdown / last download) + paginated recent-files strip + per-group `Delete files only` (keep config) + `Wipe all data` (purge config + DB + folder). Lazy-loads on tab click so opening the modal stays fast.
- **`/api/groups/:id/stats`** and **`/api/groups/:id/files`** endpoints (paginated). New **`POST /api/groups/:id/delete-files`** drops downloads + files but keeps the group monitored.
- **`/api/maintenance/recovery/{list,resolve,disable,delete,reassign}`** endpoints with a shared `recoveryBulk` JobTracker.

### Fixed
- **Resolver auto-disables on first miss + logs ONE summary line** instead of N "Skipping … — no account has access" warnings. Subsequent restarts are silent because the failed groups carry `enabled:false` + `_resolveFailedAt` in `kv['config']`.
- **Per-group diagnostic reasons** replace the generic skip line: `index_miss` (folder not in any loaded account's dialogs), `banned:CHANNEL_PRIVATE`, `probe_failed:<code>`, `empty_folder`. Surfaced in the Recovery cleanup page so the operator knows what to fix.
- **`reloadConfig` re-runs the resolver** for newly-added `unknown:` groups so adding via the dashboard doesn't require a monitor restart.
- **`recover_groups.js`** prints a clear warning when restored rows carry synthetic ids and forces them to `enabled:false` even with `--enable` so the very first monitor start doesn't log-spam.

### Internal
- SW bumped `v2138` → `v2140`.
- `_describeLoadedAccounts()` helper renders the active account label in the resolver summary.
- 19 new i18n keys per locale (en + th lockstep).

## [2.13.3] — 2026-05-10

### Fixed
- **Recovery `unknown:foo` resolver actually works for accounts with > 500 joined chats.** v2.13.1's resolver fetched `getDialogs({limit: 500})` per `unknown:` group; users with hundreds of channels saw less-active chats fall outside the top-500 and the resolver still logged `Skipping … — no account has access` even though they're members. Rewritten to build a single dialogs index (`_buildDialogsIndex`) once per `start()` with `limit: 3000` for active + `limit: 500` for archived across every loaded client, then resolve every `unknown:` group via O(1) Map lookup. Also added a `getEntity(folderName)` fallback so a folder name that's a public Telegram username — but never appeared in the user's dialog list — still resolves.
- The resolver also indexes by `entity.username`, not just by sanitized title, so `unknown:bbbbbn5`-style folders pulled from CLI archives match without falling back to the slower probe.

### Internal
- SW bumped `v2137` → `v2138`.

## [2.13.2] — 2026-05-10

Final OOM-safety pass — closes the one remaining stack-overflow risk in cluster sync and adds a CI-style regression guard so v2.13.1's streaming patterns can't silently come back.

### Fixed
- **Cluster sync `sinceId` advance no longer spreads a row array into `Math.max`.** `Math.max(sinceId, ...rows.map(…))` in `src/core/cluster/sync.js` would throw `RangeError: Maximum call stack size exceeded` if a future page bump or a malicious peer pushed > ~65 535 rows in one frame. Replaced with a bounded for-loop accumulator (also marginally faster). Same family fix applied to `Math.max(1, ...counts)` in the NSFW histogram render.

### Added
- **`scripts/check-oom-patterns.sh`** — POSIX shell guard that exits non-zero on (a) any `.prepare(…)…all()` over a high-cardinality table without an explicit `LIMIT` or natural `WHERE id = ?` bound, and (b) any `Math.max/min(...spread)` outside comments. Wired into `npm run check`, which lefthook already runs on pre-commit. Comments describing the antipattern don't trip the guard.

### Internal
- SW bumped `v2136` → `v2137`.
- Audit log: every category audited in v2.13.1 is now confirmed safe (paginated HTTP, capped caches, streamed SQL sweeps, sliding-window DOM, debounced localStorage). The plan file documents the full coverage matrix.

## [2.13.1] — 2026-05-10

OOM-safety sweep across every SQL / HTTP / render path that handles "lots of data". Triggered by a `FATAL ERROR: Reached heap limit Allocation failed` inside `Statement::JS_all` on a 1M-row library. Every affected surface now streams or paginates; the contributor guide documents the rule for future feature work.

### Fixed
- **`monitor.js` resolves synthetic `unknown:foo` group ids before probing.** Recovery groups (created by `reindexFromDisk` when files exist on disk but the DB was empty) were getting "Skipping … — no account has access" on every config reload because `getMessages('unknown:…')` always throws. The resolver now walks each loaded client's dialogs, matches `sanitizeName(title) === folderName`, rewrites `group.id` to the canonical numeric id in memory + kv['config'] + downloads.group_id, and probes with the real id.
- **Share-links sheet paginates.** `GET /api/share/links` accepts `?limit=500&offset=N&q=substring` and returns `{links, total, limit, offset, hasMore}`. The maintenance modal does server-side search + a "Load more" affordance instead of fetching everything.
- **Backend big-table sweeps stream.** `kvList`, `getNsfwIdsByTier` use `.iterate()` instead of `.all()`; `listSessions`, `listPeers`, `listDestinations`, `/api/resync-dialogs`, `/api/groups/refresh-info`, `peer_groups` lookup all carry a defence-in-depth `LIMIT`.
- **Backend caches LRU-capped.** `_failedJobMeta` (5 000 entries), `_dialogsNameCache.byId` (50 000), `state.groupNameCache` (1 000 in the SPA).
- **`scanDiskDeep` yields to the event loop every 100 entries** so a 1M-file tree walk doesn't starve WS broadcasts.
- **Queue page sliding window.** DOM caps at 500 rendered rows; older rows fall off the top as the bottom appends.
- **Maintenance logs view** caps at 500 lines on mobile (was 1 000) for old-phone smoothness.
- **Notification bell `localStorage` writes are debounced** (100 ms coalesce window) so a 100-event/sec error burst doesn't burn main-thread time on `JSON.stringify`.

### Added
- `src/core/util/streaming.js` — `streamRows` (the canonical iterator-batched-drain helper), `lruCap`, `paginate`. Mirrored in `src/web/public/js/utils.js` (`lruSet`, `lruCap`).
- Big-data contributor guidelines — four invariants every new feature must respect (LIMIT/iterate, yield-every-N, capped caches, virtualised lists). Code review enforces them; CI does not.

### Internal
- SW bumped `v2135` → `v2136`.
- 1 141 specs passing. New behaviour covered by existing share-links + group-name tests; updated test fixtures to use `Map` for `groupNameCache`.

## [2.13.0] — 2026-05-10

### Removed
- **AI Search & Smart Organisation subsystem.** Semantic text→image search, face clustering (People view), perceptual near-duplicate dedup, and ImageNet auto-tagging are gone. `Maintenance → AI search` page, `/api/ai/*` routes, `src/core/ai/`, and the four `aiIndex / aiPeople / aiPhash / aiTags` JobTrackers all removed.
- DB tables `image_embeddings`, `image_tags`, `faces`, `people` and columns `downloads.phash` / `downloads.ai_indexed_at` / `peer_downloads.phash` are dropped on first boot via an idempotent migration. **Back up `data/db.sqlite` before upgrading** if you want to preserve the AI-derived data.
- `sqlite-vec` optional dependency, `AI_MODELS_DIR` / `AI_INDEX_CONCURRENCY` env vars, and 141 `maintenance.ai.*` / `maintenance.hub.ai.*` / `nav.maintenance.ai` i18n keys (en + th lockstep).

### Unchanged
- **NSFW classifier stays.** Separate page (`Maintenance → NSFW`), separate module (`src/core/nsfw.js`), separate config namespace (`config.advanced.nsfw`). `nsfw_score` column and the `@huggingface/transformers` + `sharp` dependencies remain.

### Internal
- SW bumped `v2122` → `v2130`.
- `state-migration.js` now strips the dead `advanced.ai` config namespace from `kv['config']` on first boot.
- ~5,600 LOC removed across backend, frontend, tests, and docs. `docs/AI.md` deleted.

## [2.12.2] — 2026-05-08

Multi-peer audit pass on the federated gallery surfaces shipped in v2.12.0. Four real bugs that affected operators with more than one paired peer; one UX cleanup on the footer.

### Fixed
- **First-load race lost the saved scope.** `state.galleryScope` was initialised to `'local'` in store.js, then overwritten by `initGalleryScope()` reading `localStorage` later in the boot sequence. The very first `/api/downloads/all` call therefore went out as `?include=local` even when the operator had previously selected "All peers". Fixed by reading `localStorage['tgdl-gallery-scope']` at module-load time, before the first gallery fetch.
- **Foreign-group click leaked into All Media.** Clicking a peer-owned group in the sidebar overwrote `state.galleryScope = peerId`. Navigating back to All Media after that kept the per-peer narrowing — the merged "All peers" view became silently broken until the user manually toggled the chip back. Fixed by introducing `state.viewerPeerScope` (per-view binding) that consumes the foreign-peer narrow without touching the chip's persistent state. Cleared on `showAllMedia()` and on chip change.
- **Pagination dropped the peer filter mid-scroll.** A previous one-shot scope binding cleared after the first page request, so page 2+ of a peer-narrowed per-group view re-broadened to the chip's scope and silently mixed in extra peers. The new `viewerPeerScope` persists across pagination and only clears on view exit.
- **Footer file count never reflected the scope.** v2.12.0 added `peerStats` to `/api/stats` but the SPA footer still rendered local `totalFiles` only. With scope = all, the footer now reads `{local} + {peers} peers` and tooltips per-peer breakdown; with scope = a specific peer, the footer reads that peer's count; scope = local renders unchanged.

### Internal
- Footer reload on chip change so per-scope totals stay in sync.
- New i18n key `footer.files.merged` (en + th lockstep).
- SW bumped `v2121` → `v2122`.
- 1238 specs passing.

## [2.12.1] — 2026-05-08

### Fixed
- **`GET /api/ai/health` could hang the request and silently kill the container.** The four AI Doctor probes ran via `Promise.all` with no per-check timeout; a hung native call (sharp/libvips, onnxruntime-node, sqlite-vec dlopen) would dangle the request past the dashboard's 15 s client timeout and, on memory-limited Docker hosts, OOM-kill the process with no app-level logs. The Doctor card showed the generic "/api/ai/health endpoint failed" error and the operator had no diagnostic to act on.

### Changed
- **Per-probe timeout** — every check inside `health.summary()` is now wrapped in a 6 s `withTimeout()` race; a stuck probe returns a structured `{ok:false, timedOut:true}` payload with platform-aware remediation text instead of blocking the whole summary.
- **`checkSharp()` no longer invokes libvips** — it reads `sharp.versions.vips` only. A broken libvips binding would SIGSEGV from native code on `.toBuffer()`, bypassing every JS catch and producing a no-log container exit. Version metadata is enough to confirm the binding loaded.
- **`checkSqliteVec()` is cached per process** — `mod.load(db)` is only called once; repeat health hits return the cached structured payload instead of re-dlopen'ing the extension.
- **Route-level safety net** — `GET /api/ai/health` sets a 20 s `req/res.setTimeout`, dedupes concurrent in-flight summaries, and serves a 30 s in-process cache so a panicked operator clicking Refresh can't compound load on the underlying probes.
- **Verbose `ai-health` structured logs** — every probe emits start/done/timeout lines (with elapsed ms and request id) to the dashboard log + docker stdout, so a future incident has a paper trail of which probe was running last.

### Internal
- New `health._resetSqliteVecCacheForTests()` test hook + 6 new specs covering timeout fallback, log emission, cache hit, and "no DB" no-cache path. Suite at 1238 passing.
- SW bumped `v2120` → `v2121`.

## [2.12.0] — 2026-05-08

Layer 1 of the federated-gallery rollout. The main gallery surfaces (All Media / per-group view / search) now optionally include files from every paired peer; the sidebar Downloaded Groups list merges peer-owned groups with a "from {peer}" badge; peer-owned tiles route their thumbnails + media bytes through the existing cluster bridge. Default behaviour is unchanged — federation is opt-in via a new gallery scope chip, hidden entirely on non-cluster installs.

### Added — Federated gallery surfaces
- **Gallery scope chip** in the media-tabs row (admin-only, hidden when 0 peers paired). Options: This peer / All peers / per-peer entries with online status. State persists in `localStorage['tgdl-gallery-scope']`.
- **Per-tile peer badge** — federated tiles render a "from {peer}" pill in grid mode and an inline subtitle suffix in list mode so the source dashboard is always visible at a glance.
- **Sidebar Downloaded Groups merge** — peer-owned groups appear with the same "from {peer}" badge. Clicking a foreign group switches the gallery scope to that peer and opens the per-group view filtered to its files. Foreign groups are read-only (no settings cog).
- **Live refresh** — `peer_catalog_update` and `peer_groups_update` WS events trigger gallery + sidebar reloads when scope ≠ local, so peer changes appear without manual refresh.

### Added — Server endpoints
- **`?include=local|peers|all`** on `/api/downloads/all`, `/api/downloads/:groupId`, `/api/downloads/search`. Default is `local` (backward-compatible). Guest sessions are forced back to `local` server-side; federation stays admin-only on every surface.
- **`?peerId=<id>`** further narrows federated queries to a single peer.
- **`/api/cluster/peer-thumbs/:remoteId`** — HMAC-only peer-to-peer thumbnail handler.
- **`/api/cluster/thumbs/:peerId/:remoteId`** — cookie-authed browser proxy that signs a request to the peer's `peer-thumbs` route, streams the response, and falls back to a 1×1 placeholder PNG when the peer is offline (60 s cache to prevent the gallery from spamming the console with 404s).
- **`/files/<path>?peer=<id>`** — extends the existing local file route with peer routing. When `?peer` is present, the request is served via `streamFromPeer()` (proxy) or `requestSignedShareUrl()` (direct stream mode). Guest sessions are 403'd.
- **`/api/groups`** now appends every paired peer's groups (deduplicated by id; locally-owned groups gain a `mirroredOn: [peerId, ...]` field so a future "+N peers" badge can render without a server change). Guest sessions skip the merge.
- **`/api/stats`** gains a `peerStats` array (`peerId`, `peerName`, `online`, `totalFiles`, `totalSize`, `totalSizeFormatted`). Empty on non-cluster installs and for guest sessions.

### Internal
- New `src/web/public/js/media-url.js` — central URL builder (`getThumbUrl`, `getMediaUrl`, `getDownloadUrl`, `isPeerRow`). Replaces inline `/api/thumbs/${id}` / `/files/${path}` constructions in `app.js`, `viewer.js`, `gallery-context.js`. Federation routing lives in one file.
- New `src/core/db.js` helpers: `getAllDownloadsFederated`, `getDownloadsForGroupFederated`, `searchDownloadsFederated`, `getStatsFederated`. UNION ALL of `downloads` + `peer_downloads` with a normalised `sort_ts` column so `created_at` sorts correctly across the schema-mismatched columns (DATETIME string vs INTEGER unix-ms).
- 13 new federated-gallery tests in `tests/db-federated-gallery.test.js` (1232 specs total now passing).
- `POST /api/config` was already deep-merging the cluster namespace (v2.11.2 hardening).
- 6 new i18n keys (`gallery.scope.*` / `gallery.peer_badge` / `sidebar.group.peer_badge`) — en + th lockstep, drift checker clean (1217 keys).
- New CSS: `.tile-peer-badge`, `.gallery-scope-option[data-active]`, `#gallery-scope-menu` positioning.
- SW bumped `v2112` → `v2120`.
- **Cluster contract preservation** — every `$('cluster-…')` id intact; 5 `ws.on('peer_*' / 'cluster_*')` listeners preserved + 2 new ones added (`peer_catalog_update`, `peer_groups_update`); existing endpoints unchanged in their default behaviour.

## [2.11.2] — 2026-05-08

### Fixed
- **`POST /api/config` now deep-merges the `cluster` namespace** with the same convention used for `telegram`, `download`, `web`, `advanced`, etc. Previously the server's shallow merge meant a future caller that PATCHed only `cluster.replicate` (without first reading + cloning the rest of the cluster object) would silently erase `cluster.failover_grace_minutes`. The Settings → Federation panel was already safe (read-modify-write), but the server contract is now defensive — and `cluster.replicate` is merged one level deeper so a single-key policy toggle can never overwrite the rest of the policy map.

### Internal
- SW bumped `v2111` → `v2112`.
- Independent post-release audit confirmed: cluster element-IDs, WS event listeners, config key paths, and i18n keys are all intact across v2.10.0 → v2.11.2. Media-display path (gallery / lightbox / viewer / SW cache-bypass) untouched by the recent UI work.

## [2.11.1] — 2026-05-08

### Fixed
- **Group save would erase `ownerPeerId` / `backupPeerId` when no peers were paired.** v2.11.0 always included these fields in the `PUT /api/groups/:id` payload; if the cluster routing wrapper was hidden (no peers paired), both dropdowns held the empty default value, which the server's `if (req.body.ownerPeerId !== undefined)` guard treated as "delete". Operators with a previously-set owner peer would lose the assignment the first time they saved an unrelated group setting after a peer revocation. Fixed by tracking the wrapper's hidden state at save time — cluster routing fields are now omitted from the payload entirely when the wrapper is hidden, leaving any existing config untouched.

### Internal
- SW bumped `v2110` → `v2111`.

## [2.11.0] — 2026-05-08

Cluster federation gets a real operator UI. Settings → Federation now exposes the replication-policy editor (which config keys mirror across paired peers) and the failover grace tunable; the Group settings modal grows owner-peer / backup-peer dropdowns so per-group routing is finally editable from the dashboard. Every Maintenance subpage was passed through the standard layout template — NSFW / Logs / Backup / Updates now match Duplicates / Thumbs / Video / Cluster — and the long-standing CSS bug that hid the maintenance tab strip on the Cluster + Updates routes is fixed.

### Added — Settings → Federation
- **New chip + section** between Accounts and Download. Hidden for guest sessions and for non-cluster installs (the empty-hint banner shows when no peer is paired so the section is discoverable but inert).
- **Replication policy editor** — segmented control (Local / Cluster / Cluster-excl) per curated config key (`groups`, `accounts`, `web`, `download`, `rescue`). Writes to `config.cluster.replicate.<key>`, which `src/core/cluster/config-sync.js` already reads — no new server endpoint, mirroring kicks in immediately on the next save.
- **Failover grace slider** — `cluster.failover_grace_minutes` (1–60). `src/core/cluster/failover.js` reads the value at every 60-second tick.
- **This-peer summary card** — read-only peer name + ID with a deep-link to `/maintenance/cluster` for token / pairing / peer management. Avoids duplicating the cluster page's actions in two places.

### Added — Group settings modal cluster routing
- **Owner peer / Backup peer dropdowns** in the Accounts tab (auto-hidden when no peers paired). Saves to `groups[i].ownerPeerId` / `groups[i].backupPeerId`, which `src/core/cluster/router.js` and `failover.js` already read for download routing and automatic owner takeover.
- **Server-side**: `PUT /api/groups/:id` now accepts the two new fields with the same convention as `monitorAccount` (empty string → delete the key, falsy → leave existing).

### Changed — Maintenance subpages standardised
- **NSFW** restructured to the header + actions + 4-up stats grid template. Stats: Scanned / Whitelisted / **Borderline** (sum of the three middle classifier tiers) / Last scan. Every `nsfw-*` element id preserved.
- **Logs** wrapped in a header card with action buttons (Auto-scroll toggle, Pause, Clear, Download .log) on the right; filter chips moved into their own sub-card so the header stays scannable.
- **Backup** gained a 4-up stats strip (Destinations / Synced / Queued / Last mirror) populated from existing destination-status rows.
- **Updates** gained a 3-up stats strip (Current version / Last attempt / Pending) populated from `/api/version` + the existing update-history rows.

### Fixed
- **Maintenance tab strip hidden on Cluster + Updates pages** — `body[data-page="maintenance-cluster"]` and `maintenance-updates` were missing from the CSS selector at `main.css:2349`. Both selectors added; tabs now render across every per-feature maintenance subpage.

### Internal
- 8 new `settings.federation.*` i18n keys + `group.cluster.*` (9 keys) + `maintenance.{nsfw,backup}.stat_*` + `update.stats.*`. `en.json` and `th.json` lockstep; drift checker clean (1211 keys, all present in both).
- New `_initFederation()` in `src/web/public/js/settings.js` — reads `/api/cluster/identity` + `/api/cluster/peers` independently so non-cluster installs render the empty hint instead of failing. Idempotent (`_federationWired` flag).
- New `.federation-policy-btn[data-active="1"]` CSS rule for the segmented control. Brand colour active state, subtle hover.
- SW bumped `v2101` → `v2110`.
- **Cluster contract preservation** — every `$('cluster-…')` id in `maintenance-cluster.js` cross-checked against `index.html`; every server `broadcast({type: 'peer_*' / 'cluster_*'})` cross-checked against `ws.on(...)` listeners. No drift.

## [2.10.1] — 2026-05-08

Maintenance hub UI polish — the Cluster page now follows the same layout standard as Duplicates / Thumbnails, the sidebar reads as one tight column instead of an oversized stack, and the standalone account-pairing screen finally matches the dashboard theme.

### Fixed
- **Maintenance tab strip hidden on Cluster + Updates pages.** `body[data-page="maintenance-cluster"]` and `maintenance-updates` were missing from the CSS selector that displays `#maintenance-tabs`, so the strip silently disappeared on those two routes. Both selectors added; tabs now render across every per-feature maintenance subpage.

### Changed — Cluster page
- Header restructured to the standard maintenance pattern: title + subtitle on the left, primary actions (`Run sweep`, `Add peer`) on the right, **stats grid** below (Peers / Online / Conflicts / Last sweep) populated from `_peers` + `/api/cluster/conflicts`.
- **Identity card redesigned** as a profile block — avatar + display name + "This peer" pill, inline edit (pencil → editor row → Save / Cancel), dedicated Peer ID block with Copy, dedicated Cluster token block with Show / Copy / Pairing code / Use cluster's token / Rotate. Every existing element ID preserved so the existing JS wiring keeps working unchanged.

### Changed — Sidebar
- Nav rows compacted (`px-3 py-1.5` + `text-base` icons + `text-sm` labels, was `p-3` + `text-xl`); the column reads tighter without losing tap targets.
- "All Media" tile shrunk to a 9×9 avatar + `text-sm` / `text-[11px]` lines so it sits in proportion with the new nav rows.
- Internal dividers softened (`border-tg-border` → `border-tg-border/40`); the bordered chrome no longer competes with content.
- Footer disk + files line tightened (`text-[11px]` + `tabular-nums`); Sign-out button switched from solid red to a quiet red text on hover-only red bg.

### Changed — add-account.html
- Replaced the generic `bg-gray-800` / `border-gray-600` Tailwind utilities with the same `--tg-*` token system + `tailwind.config.tg` palette `login.html` already uses. Adds the radial-glow background, brand mark, IBM Plex Sans typography, theme-aware light/dark variants, and a numbered step indicator with active / done states. Pairing flow logic untouched.

### Internal
- New i18n keys: `cluster.stats.{peers,online,conflicts,last_sweep}`, `cluster.sweep.never`, `cluster.identity.{this_peer,subtitle,name.placeholder,name.edit,id.copied}`, plus the previously-missing `common.copy`. Both `en.json` and `th.json` updated; drift checker clean.
- SW bumped `v210` → `v2101` so the new shell + asset caches roll over on first load after the update.

## [2.10.0] — 2026-05-08

A foundation release. The headline is **cluster mode** — federate two or more dashboard instances into a single library with real-time sync, automatic failover, and LAN auto-discovery — but the v2.10 ship list also covers an auto-update overhaul, an AI subsystem that survives broken native deps, a re-auth modal so session expiry no longer kicks you out of the SPA, and a maintenance hub polish across every fire-and-forget tool.

### Added — Cluster mode (the headline)
- **Per-peer tokens.** Each pairing exchanges a fresh per-pair secret during handshake. Revoking one peer no longer invalidates the rest of the cluster.
- **Pairing codes.** Short 8-character single-use codes (5-min TTL) replace the v2.9 "paste the cluster token in both peers" wizard.
- **Real-time WS sync** over a persistent `/ws/cluster` channel. Catalog updates propagate in <1 second; the 5-minute polling fallback only kicks in if the link drops.
- **LAN auto-discovery** via UDP broadcast on port 28910. The Cluster page shows discovered peers and one-click pairs them with a fresh code.
- **Owner-peer routing** — `groups[i].ownerPeerId` designates a single peer as the downloader for that group; other peers see the catalog but stay silent on Telegram.
- **Backup peer + automatic failover** — `groups[i].backupPeerId` + `cluster.failover_grace_minutes` (default 5). When the owner is silent past the grace window, the backup atomically takes over and broadcasts `failover_completed`.
- **Relay-through-peer** — if peer A can't reach peer C but peer B can reach both, A's signed calls forward through B end-to-end (B never sees the inner payload).
- **Live config replication** — mark settings as `cluster.replicate.<key> = "cluster"` (or `"cluster_excl"`); changes propagate to every peer with last-writer-wins (timestamp + peer-id tiebreak).
- **Cross-peer file delete** with persistent retry queue — sweep's "keep this copy" decision actually deletes the losers on remote peers (was queue-only in v2.9).
- **Cluster-wide search** — `/api/cluster/search` fans out to every online peer, merges, dedups by `file_hash`.
- **Cluster stats** — disk-usage / dedup / egress aggregated per peer.
- **35 new `/api/cluster/*` endpoints** (admin-cookie + HMAC-signed peer-to-peer). **WebSocket events** for `peer_status`, `peer_catalog_update`, `peer_groups_update`, `cluster_config_changed`, `cluster_failover`, `cluster_sweep_progress` / `_done`, `peer_added` / `_removed`, `download_added` / `_deleted` / `group_changed`, `config_changed`. **10 new tables** (`peers`, `peer_downloads`, `peer_groups`, `peer_accounts`, `peer_history`, `peer_failover_log`, `peer_delete_jobs`, `peer_discoveries`, `cluster_egress_log`, `cluster_audit`).
- See [`docs/CLUSTER.md`](docs/CLUSTER.md). v2.9 → v2.10 re-pair instructions in [`docs/MIGRATION-v2.9-to-v2.10.md`](docs/MIGRATION-v2.9-to-v2.10.md).

### Added — Auto-update overhaul
- **`update_history` audit table** — every `/api/update` click writes one row (`triggered` → `success` / `failed` / `stalled`); the dashboard's new **Updates** page (`/maintenance/updates`) renders the trail with version transitions, durations, error codes, backup paths.
- **Pre-flight integrity gate** — watchtower reachability ping (5 s HEAD), live `PRAGMA quick_check`, snapshot write + verify-by-reopen, **then** trigger watchtower. Bad snapshots are deleted so a torn backup can't masquerade as a recovery point.
- **Boot instance ID** rotated on every container start; the new container's finaliser stamps the `triggered` row to `success` even when the image's semver is rebuilt under the same `:latest` tag (instance_id always differs).
- **Structured `error_code`** on every failure path (`WATCHTOWER_UNREACHABLE` / `DB_CORRUPT` / `BACKUP_FAILED` / `BACKUP_VERIFY_FAILED` / `TRIGGER_FAILED`); the SPA looks up an i18n message keyed on the code rather than relaying raw strings.
- **Server-configurable overlay stall timeout** — broadcast at boot via `UPDATE_OVERLAY_STALL_MS`; the SPA respects the value without redeployment.
- **Backup pruning** — keep `UPDATE_BACKUP_KEEP` (default 5) most-recent snapshots in `data/backups/`.

### Added — AI subsystem hardening
- **AI Doctor card** (`/api/ai/health`) — single payload covering sharp (libvips), `@huggingface/transformers` (ONNX/WASM runtime), `sqlite-vec` (optional vector ext), models cache directory. Each check returns platform-aware remediation text (musl vs glibc, sharp rebuild after Node upgrade, libvips install on Linux, etc.).
- **Graceful module loading** (`src/core/ai/safe-load.js`) — a missing libvips / wrong libc / stale Node ABI no longer crashes the AI subsystem at boot. Capabilities fail cleanly and independently; the rest keep working.
- **Lazy sharp** in `faces.js` + `phash.js` — `import sharp` deferred to first scan call, so the server boots even when sharp can't be required.
- **`maintenance-ai.js` rewrite** — federated architecture across 12 sub-modules in `src/web/public/js/ai/*` (capabilities, doctor, models, hf_token, people, tags, phash, search, stale-embeddings, etc.); each sub-module owns one card on the AI page.
- **AI router extracted** to `src/web/routes/ai.js` (factory pattern, deps injected) + every handler wrapped in `src/web/lib/safe-route.js` so a buggy AI endpoint can't trigger a process-level uncaught exception.
- Every `/api/ai/*` response carries both `ok: true` and `success: true` so legacy SPA caches and the new envelope co-exist.

### Added — Re-auth modal
- **In-SPA session re-auth** — when an admin endpoint returns 401, a password modal opens instead of a hard redirect to `/login.html`. The retried request resumes when the user signs in successfully.
- **Single-flight queueing** — three admin endpoints firing on page mount produce one prompt + three retries.
- **Graceful fallback** — if the modal fails or the user cancels, falls back to the legacy redirect so the operator always has an escape hatch.
- Fires `tgdl:reauth-success` so `app.js` can re-fetch `/api/auth_check` and update `body[data-role]` without a page reload.

### Added — Maintenance hub polish
- **Find duplicates page** — top stats panel (Total / Hashed / Awaiting hash / Last scan) hydrates from `GET /api/maintenance/dedup/stats` and persists across server restart via `kv['dedup_last_scan']`.
- **Verify files button** surfaced on the duplicates page (was buried in Settings).
- **Stage-specific progress labels** ("Hashing X / Y", "Grouping by hash…") with bigger spinner, h-2 bar, and right-aligned percentage.
- **Persisted last-run summaries** for thumbs build, faststart, reindex, files-verify — a fresh dashboard visit answers "did this even run before?" without re-running.
- **`/api/maintenance/<feature>/stats` endpoints** — verify, reindex, thumbs/build, dedup get new `/stats` endpoints; the existing `/faststart/stats` is extended with `lastRun`.
- **Stats panel + last-run cards** on thumbs and video pages mirroring the duplicates pattern.
- **`scripts/check_i18n_drift.js`** — zero-dep CI script that walks `data-i18n` attributes + `i18nT(…)` calls and diffs the union against `en.json` + `th.json`. Missing keys exit non-zero with a list.

### Added — Infrastructure
- **`autoheal` Docker sidecar** in the bundled `docker-compose.yml` — restarts containers whose healthcheck fails (catches event-loop hangs that `restart: unless-stopped` misses).
- **Memory ceilings** — `TGDL_MEM_LIMIT` (default `2g`) on the dashboard service so a runaway embeddings cache can't OOM the host.
- **Log rotation** baked into the compose file (10 MB × 5 files / container).
- **PM2 ecosystem.config.cjs** retargeted from `src/index.js` to `src/web/server.js`; `max_memory_restart: 1500M` + `listen_timeout: 30_000` for boot grace.
- **Settings → Advanced** is now a collapsible `<details>` element with a styled disclosure marker.

### Fixed
- **Race condition** in `thumbs/build-all`, `faststart/scan`, `dedup/scan`, `reindex` — the catch block broadcast `${prefix}_done` before the `finally` reset the running flag, so a retry after error got a spurious 409 ALREADY_RUNNING. All four routes migrated to `JobTracker`; the running-flag reset and broadcast happen atomically inside one tracker boundary.
- **Dual-state `/api/maintenance/reindex/status`** — used to OR `_reindexBgRunning` with `integrity.isReindexRunning()`, masking which subsystem actually owned the job. Single source of truth now.
- **`btn.textContent = …` wipes icons** — every action button on the thumbs / video / nsfw / duplicates pages migrated to the icon + `<span data-i18n>` pattern; JS swaps only the label span.
- **Chunked SQL `IN (?,…)`** in `dedup.deleteByIds` — `SQL_IN_CHUNK = 500` keeps each prepared statement well under SQLite's `SQLITE_MAX_VARIABLE_NUMBER` (32766 modern, 999 old). Bulk dedup-delete on libraries with thousands of duplicate sets works correctly on every SQLite build.
- **Filled 26 missing i18n keys** uncovered by the new drift script: `reauth.*` modal, `nsfw.bulk.*` / `nsfw.row.*` / `nsfw.empty.*`, `settings.maintenance_link.*`, `common.saved`, `maintenance.tabs.back`, `maintenance.ai.hf_token.save_failed`. Both en + th.

### Accessibility
- `aria-live="polite"` + `role="status"` on every maintenance progress region.
- `role="log"` + `aria-live="polite"` on the realtime log stream so screen readers announce new entries.
- `data-i18n-title` tooltips on every maintenance action button.

### Internal
- **40+ new DB helpers** (`upsertPeer`, `listOwnDownloadsSince`, `findClusterByHash`, `findCrossClusterDuplicates`, `recordFailover`, `enqueuePeerDeleteJob`, `claimNextPeerDeleteJob`, `upsertPeerDiscovery`, `recordEgress`, `aggregateEgress`, etc.) and a `from_instance_id` column on `update_history`.
- **Cluster WS upgrade handler** with HMAC auth at the upgrade handshake; cluster broadcast is wired via `global.__tgdlBroadcast` so download events propagate to paired peers without import cycles.
- **Cluster-aware monitor** — `setupRealtimeSync()` and `poll()` import `isLocalGroup` from `cluster/router.js` and skip groups owned by another peer (no duplicate Telegram traffic in a federated setup).
- **Cluster-aware downloader** — when a freshly hashed file matches a peer's hash, the local copy is replaced by a synthetic `_clusterref/<peerId>/<remoteId>` path; the bridge resolves it on read. Zero duplicate bytes across the cluster.
- **Express middleware** — new `src/web/lib/safe-route.js` wraps every AI handler (sync + async throws caught + JSON-enveloped); guards a buggy handler from triggering `process.on('uncaughtException')`.
- **Frontend label-span swap pattern** documented inline in `maintenance-duplicates.js` as the reference for other maintenance modules.
- **Tests added** — 14 cluster (`tests/cluster.*.test.js` covers identity, hmac, handshake, peers, sync, dedup, sweep, config-sync, discovery, failover, proxy, relay, tokens, e2e), 4 AI (`tests/ai.health.test.js`, `tests/ai.lazy-sharp.test.js`, `tests/ai.routes.test.js`, `tests/ai.safe-route.test.js`), 3 update (`tests/updater.test.js`, `tests/update-history.test.js`, `tests/update-routes.test.js`), 1 reauth-modal, 2 maintenance race + persistence (`tests/maintenance.race.test.js`, `tests/maintenance.dedup-jobtracker.test.js`). 1219 specs passing across 154 files (1 file + 2 specs skipped intentionally).
- **Route registration debug aid** — `router.js` logs unmatched paths to the console (devtools-only) and replaces them with `/viewer` so a typo doesn't sit in history.
- **SW VERSION** bumped `v281` → `v210` so installed dashboards pick up the new shell + asset caches on next visit.

### Migration notes
- v2.9 cluster pairings keep working until you re-pair (legacy global cluster_token is still accepted as an HMAC fallback during the v2.10 cycle). The Cluster page flags v2.9-paired peers `migrationRequired: true` — re-pair via the new Issue pairing code workflow to upgrade. Full instructions in [`docs/MIGRATION-v2.9-to-v2.10.md`](docs/MIGRATION-v2.9-to-v2.10.md).
- v2.11 will remove the legacy global-token fallback. Plan re-pairs before that release.
- **No config / DB migrations are required for non-cluster operators** — every cluster table + column is additive.

## [2.8.1] — 2026-05-08

### Added
- **`npm run recover`** (`scripts/recover_groups.js`) — rebuild `kv['config'].groups` after a botched JSON→SQLite migration without re-adding chats through the dialogs picker (which risks `Group A` / `Group A (2)` folder splits when Telegram returns a slightly different display name than the existing folder was sanitised against). Tries `data/config.json.migrated` first (preserves filters / auto-forward / monitor-account assignments / forum-topic whitelists), falls back to `SELECT DISTINCT group_id, group_name FROM downloads`. Dry-run by default; `--apply` writes via `saveConfig()`; `--enable` flips `enabled=true` on every restored group. Skips ids already in `kv['config']` — safe to re-run. Documented in `docs/TROUBLESHOOTING.md` ("Settings → Groups is empty after an upgrade").

### Internal
- SW bumped `v280` → `v281`.

## [2.8.0] — 2026-05-08

### Added — Auto-update reliability overhaul
- **Pre-flight ping** (5 s HEAD against `/v1/update`) before snapshotting — surfaces a misconfigured `WATCHTOWER_URL` or down sidecar instantly instead of after a wasted DB copy.
- **Live-DB `PRAGMA quick_check`** before snapshot — refuses to back up a corrupt DB.
- **Snapshot verification** — opens the freshly-written file read-only, confirms schema + clean `quick_check`. Bad snapshots are deleted so a torn backup can't sit in `data/backups/` masquerading as a recovery point.
- **Structured error codes** on `/api/update` failures: `WATCHTOWER_UNREACHABLE` / `DB_CORRUPT` / `BACKUP_FAILED` / `BACKUP_VERIFY_FAILED` / `TRIGGER_FAILED`.
- **Audit trail** — new `update_history` table; `GET /api/update/history` returns the last N attempts. The new container's boot path observes the version delta and stamps each `triggered` row to `success` (with `to_version`) or `stalled` (10-min timeout). Pre-flight failures are recorded too.
- **Front-end stall guard** — overlay swaps to "Update appears stalled" with **Retry connect** / **Dismiss** buttons after 120 s instead of spinning forever.
- **Bundled `sqlite-vec`** as an optional dep — fast vector search now installs by default; the in-memory fallback is reserved for `--no-optional` builds and >50k libraries.

### Fixed — JSON-state migration completeness
- **`POST /api/config` now writes to `kv['config']`** — the legacy file path was still being used by the settings endpoint, so saves silently drifted from the live row and got archived to `*.migrated` on next boot. (Symptom: "settings won't save on Docker.")
- **`advanced.thumbs.hwaccel`** now sources from `loadConfig()` instead of reading the dead `data/config.json` file. Dashboard-set GPU acceleration was a no-op on every install since v2.7.0.
- **Disk-usage cache** writes via `kvSet('disk_usage', …)` instead of the renamed `data/disk_usage.json`.
- **`history-jobs.json` → `kv['history_jobs']`**, **`queue-history.json` → `kv['queue_history']`**, **`data/logs/queue_backlog.jsonl` → new `queue_backlog` SQLite table** (FIFO pops in one transaction — can't double-deliver after a crash mid-rehydrate). Legacy files are auto-imported on first boot and archived to `*.migrated`.

### Fixed — Maintenance UI
- **Log viewer:** SOURCES filter list synced with what the server actually emits (added `ai`, `backfill`, `backup`, `faststart`, `http`; dropped 5 never-emitted names). Fail-open for unknown sources so future server-side log channels can't silently drop.
- **Find duplicate files:** `createdAt` sort comparator no longer string-subtracts (always returned `NaN`); "Keep oldest / newest" was riding on V8 stable-sort luck.
- **Hardware probe** (`/api/maintenance/thumbs/hwaccel-probe`) dedupes the compile-in list and runs `ffmpeg -init_hw_device <name>=hw` against each candidate — only backends that actually init successfully end up in `available`. Compile-in list returned as `compiledIn` for debugging.
- **Rescue Mode** sweeper now broadcasts `file_deleted` per row (existing gallery + stats listeners drop the tile / refresh footer for free) and a `rescue_sweep_done` aggregate (toast on the SPA, count > 0).
- **Auto-update failure** now surfaces an error toast — pre-v2.8.0 the click silently fell through when `runAutoUpdate()` threw before the WS-disconnect handover.

### Internal
- Removed dead `CONFIG_PATH` constants + vestigial `configPath` constructor argument across `runtime.js` / `monitor.js` / `index.js`. Clean-up after the JSON→SQLite migration.
- SW bumped `v279` → `v280`.

## [2.7.4] — 2026-05-07

### Added
- **PM2 ecosystem.config.cjs** for bare-metal Node deploys (Synology NAS, shared hosts, anywhere systemd isn't available or you'd rather not edit `/etc/systemd`). Caps restarts at 10 with a 2 s backoff so a bad config surfaces as a stopped process instead of pinning the CPU; tags log lines with timestamps; writes both streams to `data/logs/pm2-{out,err}.log` so existing backup/rotation paths cover them; ships `prod` (PORT=3000) and `staging` (PORT=3010) env profiles. Documented in `docs/DEPLOY.md`.

### Fixed
- **`Resilience.handleError` no longer rethrows after exit on `AUTH_KEY_UNREGISTERED`.** The auth-fail branch called `process.exit(1)` without a `return`, so when `exit` was stubbed (test runners, hosted environments where the harness intercepts exits) the function fell through to `throw error` and turned a controlled shutdown into an unhandled rejection.

### Tests
- `tests/resilience.test.js` (13), `tests/runtime.test.js` (13), `tests/forwarder.test.js` (15) — `guard()` / `handleFatal()` classification + recovery branches, runtime lifecycle + state-machine emissions + status() shape, auto-forwarder early-exit gates + destination resolution chain (alias → InputEntity → Entity → manual `InputPeerChannel` for `-100…` IDs).

### Internal
- `src/core/constants.js` centralises `BACKFILL_MAX_LIMIT`, `DIALOG_CACHE_TTL_MS`, `HISTORY_JOB_TTL_MS`, `BACKPRESSURE_CAP_DEFAULT` — previously duplicated across `server.js` (3-4 sites each), `history.js`, and `config/manager.js`. Pure extraction; values unchanged.
- `NATIVE_LOAD_FAIL` regex moved to `core/logger.js` as a single named export — was duplicated in `server.js`, `index.js`, and a narrower copy in the doctor check that has been widened to match.

## [2.7.3] — 2026-05-07

### Added — Multilingual AI search
- **Default semantic-search model is now `Xenova/siglip-base-patch16-256-multilingual` (~370 MB, 768-dim, 50+ languages).** The previous default (`Xenova/clip-vit-base-patch32`, 90 MB / English-only) returned poor results for non-English queries — typing "แมว" or "หาดทราย" against a Thai-first archive ranked random photos at the top because CLIP doesn't know Thai. SigLIP's text encoder shares a vector space across the languages it was trained on, so the same query box now serves both English and Thai queries from one index. **First boot after upgrade auto-wipes existing 512-dim CLIP embeddings and re-indexes** — state-migration detects the model mismatch in `image_embeddings`, DELETEs the stale rows, and resets `downloads.ai_indexed_at = NULL` so the regular scan loop rebuilds them with SigLIP. Operators see a one-time `[state-migration] reembed sweep: dropping N stale row(s)` line in the boot transcript.
- **Models panel preset chips.** New "English-only · CLIP" and "Multilingual · SigLIP" chips on `/maintenance/ai`. Click an inactive chip → confirmation sheet discloses download size + how many photos will need re-indexing → PATCH config + POST `/api/ai/index/reembed` in one round trip.
- **`POST /api/ai/index/reembed`** endpoint — wipes embeddings whose `model` differs from the active id, then kicks `runIndexScan`. Atomic via the existing JobTracker (returns 409 ALREADY_RUNNING if a scan is already live).
- **Defence-in-depth filters in vector-store.** `blobToVector` now rejects mismatched-dim blobs (a 512-dim CLIP row can't be silently treated as 768-dim SigLIP), and `topK()` filters cached rows by current model id so a runtime swap can't pollute results before the wipe completes.

### Performance
- **Gallery deep-scroll now holds 60 fps on 5000-tile archives.** The previous behaviour relied on `content-visibility: auto` to skip layout for off-screen tiles, but every tile still held a decoded thumbnail bitmap in memory — at 5000 tiles that was ~150 MB resident even when only ~20 were on screen, and main-thread time managing that working set dragged scroll down to ~20 fps past the 2000-row mark. A new tile-window `IntersectionObserver` (1500 px buffer either side of viewport) detaches `.tile-thumb` children into a per-tile `WeakMap`-stashed `DocumentFragment` when they leave the buffer and reattaches the fragment on re-entry. The browser image cache still answers from a 304 the second time around so there's no flicker. Selection state and click delegation are unaffected because they key off the outer `.media-item[data-path]` node — never evicted.
- **Tile placeholder sizing tuned per mode/breakpoint.** The previous `contain-intrinsic-size: auto 200px` was 25-50 % off the real rendered tile height (120-180 px in grid mode depending on the column-width breakpoint), which made the scrollbar drift every time a tile crossed `content-visibility`'s reveal threshold. Set explicit values per `.view-compact`, `.view-list`, and the desktop breakpoint so the placeholder matches the real geometry.
- **Dropped 10 000+ inline `onload` / `onerror` closures** from a typical 5000-tile gallery — replaced with two capture-phase delegated listeners on the grid root. Same visual outcome (fade-in on success, hide on failure), zero per-tile parser/GC cost.

### Fixed
- **AI tag/face scans no longer fail with HuggingFace 401s.** Operators who installed before the public-default model swap still had `Xenova/mobilenet_v2` and `Xenova/yolov5n-face` saved in `kv['config'].advanced.ai`, both of which now require gated access; every scan would log `Unauthorized access to file: …/config.json` for those rows. Boot-time state-migration now sweeps known-gated ids out of saved config (rewriting them to the matching public default — `Xenova/vit-base-patch16-224` for tags, `Xenova/yolos-tiny` for faces). The `/api/ai/status` endpoint also returns a `gatedWarnings` array so the dashboard can show a one-click "Apply public default" banner when an operator pastes a gated id at runtime. Idempotent — clean configs are untouched.

### Internal
- SW bumped `v278` → `v279`.
- `biome check --write .` swept 9 pre-existing format errors out of the tree (multi-line ternaries / chained `.status().json()` calls Biome wants on one line). Pure whitespace; no logic touched.

## [2.7.2] — 2026-05-07

### Fixed
- **`GET /api/config` and 23 other endpoints failed with `ENOENT: config.json`** after the v2.7.0 SQLite migration archived the file. Writes were already routed through `saveConfig()` (kv-backed), but every per-request reader still pulled the tree via `fs.readFile(CONFIG_PATH)` — fine while the file existed alongside the new kv row, but ENOENT'd the moment migration renamed it to `config.json.migrated` on first boot. Most user-visible symptom: the SPA's "Downloaded Groups" sidebar rendered empty even though SQLite had the full group list. The Queue / Settings / Backfill panels silently degraded the same way. Replaced every stale read with `loadConfig()` (kv-backed since v2.7.0, self-heals when the merged shape diverges).
- **`GET /api/ai/perceptual-dedup/groups` no longer returns 500 with "Do not know how to serialize a BigInt"** — the BigInt `phash` field is stripped from response rows. The field was unused by the UI; the in-memory grouper still uses it internally.
- **Front-end API client aborts requests after 60 s** (`AbortController`) instead of hanging indefinitely when the backend stalls. Errors carry `timedOut === true` so callers can show a specific toast.

### Tests
- `tests/api-resilience.test.js` (5) — Express error-middleware shape, `api.js` fetch-timeout abort path, `findPhashGroups` response is JSON-safe.

### Internal
- SW bumped `v277` → `v278`.

## [2.7.1] — 2026-05-06

### Changed — NSFW review tool redesign
- Grid view (3 / 4 / 6 cols by breakpoint) replaces the one-row-per-file list; click a tile to open the full media viewer with score / tier overlay.
- Lightbox shortcuts: `w` whitelist (or restore) · `r` re-classify · `d` delete. Actions auto-advance so the operator never has to click "next".
- Page shortcuts (modal closed): `[` / `]` page · `1`-`5` pick tier · `0` clear tier.
- Tier + page + show-whitelisted live in `#/maintenance/nsfw?tier=...&page=...&whitelisted=...` so refresh / back-button restore filter context. Bare URL defaults to the `uncertain` tier.
- "Show whitelisted" toggle + per-row Restore + bulk "Restore all" recover from accidental whitelists. `/v2/unwhitelist` now accepts the same `{tier|...}` body shape as the other bulk endpoints.
- Histogram: `h-32`, tier-band shading behind bars, vertical threshold marker (`τ` label), x-axis ticks at 0 / 25 / 50 / 75 / 100%.
- Settings card collapses into a native `<details>` / `<summary>` so the review surface lives above the fold.

### Performance
- `getNsfwHistogram` is one `GROUP BY bin` SQL pass (was: load every score into Node and bin in JS).
- `getNsfwTierCounts` is one `CASE-SUM` (was: 5 separate `COUNT(*)`).
- `getNsfwIdsByTier` is one `SELECT id` (was: paginated walker, 75+ queries on a 15k-row tier). `scoreMin` / `scoreMax` filters pushed into SQL.
- New partial index `idx_nsfw_tier (file_type, nsfw_whitelist, nsfw_score) WHERE nsfw_score IS NOT NULL` covers the hot path for tier counts, list pagination, and bulk-id resolution.
- Page init parallelises 5 independent fetches via `Promise.all`.

### Fixed — NSFW review
- Cache-clear confirm dialog now styles the destructive button correctly (`confirmDanger` was an unrecognized field; uses the documented `danger` flag).
- Bulk-action buttons recover automatically when a `nsfw_bulk_done` event drops in flight: 60 s watchdog re-polls `/v2/bulk/status`, and `ws.on('open')` reconciles on reconnect.
- `nsfw_bulk_progress` payload's `processed` / `total` now drives a live "Processing N / M…" hint instead of being discarded.
- Duplicate "Keep" per-row button removed (was a wrapper around `/v2/reclassify`).

### Fixed — HTTP resilience (no more 502 bursts on transient errors)
- HTTP server drains in-flight requests on uncaught exceptions instead of calling `process.exit(1)` immediately. Concurrent clients hitting the box during the watchdog restart window used to all see `502 Bad Gateway`; the 5-second drain lets them complete (or get a clean 5xx) first.
- Express error middleware converts a thrown route handler or `next(err)` call into a JSON 500 instead of leaving the response open until the reverse proxy times out (which surfaces as 502 to the client).
- Node socket timeouts aligned with reverse-proxy windows — `keepAliveTimeout` 65 s, `headersTimeout` 70 s, `requestTimeout` 120 s. The Node default of 5 s let nginx / Cloudflare reuse a keep-alive socket the origin had already closed, producing spurious 502s.

### Tests
- `tests/db-nsfw.test.js` (11) — tier-counts shape, histogram density + bin clamp, ids resolver edge cases, `EXPLAIN QUERY PLAN` index selection.

## [2.7.0] — 2026-05-06

### Changed — Runtime state moves into SQLite
- **`data/config.json` → `kv['config']` row** in `data/db.sqlite`. `loadConfig()` / `saveConfig()` keep their existing signatures; only the storage backend changes. Atomic writes ride on SQLite transactions instead of tmp+rename.
- **`data/web-sessions.json` → `web_sessions` table.** Indexed `expires_at` makes the GC sweep an O(log n) delete instead of a whole-file rewrite on every login/logout.
- **`data/disk_usage.json` → `kv['disk_usage']` row.** Same 10-second debounce window, no more JSON file on disk.
- **`fs.watch` → in-process `EventEmitter`.** `saveConfig()` emits `change` synchronously after the row commits; `monitor.js` subscribes via `watchConfig()` and reloads without a filesystem signal. Removes the 100 ms debounce and dodges the cross-platform inconsistency of `fs.watch`.

### Added
- Generic kv accessors in `src/core/db.js`: `kvGet`, `kvSet`, `kvDelete`, `kvList`.
- Session accessors: `insertSession`, `findSession`, `deleteSession`, `deleteAllSessions`, `deleteSessionsByRole`, `deleteExpiredSessions`, `listSessions`.
- `src/core/state-migration.js` — one-shot importer that runs inside `getDb()` on first boot. Reads any leftover `config.json` / `disk_usage.json` / `web-sessions.json`, writes them into the new tables, then renames the sources to `<file>.migrated` as a reversible backup. Idempotent on re-run.

### Migration
Existing installs upgrade in place — first boot moves your settings, sessions, and disk-usage cache into `data/db.sqlite` and renames the JSON files to `*.migrated`. To roll back, stop the dashboard, rename the `.migrated` files back to `.json`, and downgrade.

### Tests
- `tests/kv.test.js` (8) — round-trip, UPSERT, updated_at, delete, list, corrupt-row tolerance.
- `tests/web-sessions.test.js` (8) — insert / find / role check / by-role / GC / self-clean of expired tokens.
- `tests/state-migration.test.js` (5) — full fixture: 3 JSON files in, 3 rows out + `.migrated` renames + expired-token drop.
- `tests/config-manager.test.js` (7) — kv-backed seed, deep-merge, self-heal write-back, addGroup upsert, EventEmitter delivery + unsubscribe.

## [2.6.17] — 2026-05-06

### Added
- **Queue page batch actions + Retry All.** The Queue only had per-row controls and three "all queued" shortcuts (pause/resume/cancel); long failure runs after a network hiccup or session re-auth meant clicking Retry on every failed row, and there was no way to act on a chosen subset. This release adds: per-row checkboxes + a header tri-state checkbox; click toggles, Shift+click does range, Ctrl/Cmd+click toggles a single row, Ctrl/Cmd+A selects all visible, Esc clears; a floating action bar that appears at the bottom when ≥1 row is selected and mirrors the per-row vocabulary (Pause / Resume / Retry / Dismiss / Cancel) — the bar respects the queue page's visibility so it doesn't leak across navigation; and a new "Retry All" toolbar button that's disabled when there are no failed rows. Backed by two new endpoints — `POST /api/queue/retry-all` walks every cached failed job, and `POST /api/queue/batch` accepts `{ keys, action }` so one user gesture is one round trip regardless of selection size. Selection survives WS churn (jobs are pinned by key, not row ref); rows that disappear via cancel/dismiss are pruned out of the selection automatically.

### Internal
- SW bumped `v276` → `v277`.

## [2.6.16] — 2026-05-06

### Fixed
- **Docker image shipped ffmpeg with VA-API compiled in but no userland drivers**, so `-hwaccel vaapi` silently fell back to CPU decode inside the container even when the host passed `/dev/dri` through. The Settings → Advanced → Thumbnails dropdown listed `vaapi` as available (because `ffmpeg -hwaccels` advertises it from compile-time support, regardless of runtime), but selecting it produced no actual acceleration. Adds `intel-media-va-driver` (iHD, Gen8+ + Quick Sync runtime), `i965-va-driver` (Gen4-Gen7), and `vainfo` (operators can now `docker exec <ctr> vainfo` to confirm the driver loaded inside the container without baking their own debug image). All three packages live in Debian bookworm `main` so no non-free repo enablement is required. AMD users go through Mesa's `radeonsi` (`mesa-va-drivers`) — left out to keep the image lean; can be added in a follow-up if reported.

### Internal
- SW bumped `v275` → `v276`.

## [2.6.15] — 2026-05-06

### Fixed
- **Auto-download silently routed every job through the default Telegram client**, even when the chat was only reachable via a 2nd/3rd account. Monitor's poll/handler paths and history's backfill now pin the working client into each job, and `DownloadManager` prefers `job.client` over its constructor-injected default for both `downloadMedia` and the `FILE_REFERENCE_EXPIRED` refresh path. Symptoms: groups visible only to a non-default account would surface in the Monitor stats but their files never landed on disk (or pulled from the wrong session).
- **`/api/download/url` mutated `downloader.client` per request** as a hack to switch sessions for a paste-link job — a latent race where any concurrent download suddenly tried to fetch bytes through the URL-resolver's session. Replaced with a per-job `client` field. Stories download + retry-from-Queue retain the same client too, so a job that originally ran on account #2 doesn't fall back to the default on retry.

### Added
- **Queue page now shows which Telegram account pulled each job**, as a small chip next to the filename. New `AccountManager.getIdForClient()` reverse-lookup powers the attribution; snapshot + WS payloads (`download_start`, `download_progress`, `download_complete`, `download_error`) carry `accountId` + `accountName`. Legacy rows without account info skip the chip cleanly. Tooltip i18n keys: `queue.account.tooltip` (en + th).

### Internal
- SW bumped `v274` → `v275`.

## [2.6.14] — 2026-05-06

### Internal
- **Toolchain swap: Biome 2 + Lefthook replaces eslint, prettier, husky, and lint-staged.** Single binary now does lint + format + autofix; pre-commit hook runs `biome check --write` only on staged files (via `{staged_files}` in `lefthook.yml`). Lint config tuned to match the prior eslint.config.js intent (project predates a linter — focus on real bugs, not style; rules that would force source-code rewrites are off and can be enabled in follow-up PRs). 128 files reformatted on first pass — pure whitespace + quote churn from switching formatters; no behavior changes. README, CONTRIBUTING, and AUDIT.md updated to reflect the new toolchain. Five CodeQL alerts on the merge ref were dismissed (`won't fix`) because they were re-detections of pre-existing patterns at line numbers that shifted under reformat — the underlying logic was untouched. (PR #28)
- Removed `apps/` and `packages/` directories — leftover artifacts (~10 MB) from a never-shipped monorepo experiment, unrelated to the runtime.
- README's `npm run web` reference was a long-standing dead link (no such script). Replaced with `npm start` (dashboard) and `npm run menu` (interactive CLI menu).
- SW bumped `v273` → `v274`.

## [2.6.13] — 2026-05-06

### Fixed
- **Manage Groups only showed chats from one account** when 2+ Telegram accounts were linked. `/api/dialogs` was calling `getDialogs()` on the AccountManager's *default* client only, so any chat exclusive to a second/third account silently disappeared from the picker (the sidebar's `/api/groups` view was already correct because it goes through `getDialogsNameCache()`, which fans out across all clients). The endpoint now fans out across every connected client in parallel, dedupes by chat id (first sighting wins; active beats archived), and also returns an `accounts: [{id, name, phone, username}]` directory + `accountIds: []` per dialog so the SPA can attribute each chat back to the account(s) it lives in.
- **Manage Groups now shows account chips** under each chat title (only when 2+ accounts are linked — single-account installs see no change). Each account gets a stable color hashed from its id so the same chip is recognisable across rows + reloads. The chip label prefers `@username`, falls back to phone, then display name. Hovering shows a richer title (name · phone · @username). A chat shared by both accounts gets two chips. Added on `.chat-row .row-account-chips` + `.chat-row .account-chip` with dark/light theme variants.
- **i18n: 8 referenced keys were never added to the locale files** so they showed their inline fallback text in both English and Thai instead of the translation: `maintenance.dedup.set_header_v2`, `maintenance.dedup.set_reclaim`, `maintenance.dedup.loading_remaining`, `maintenance.dedup.stat.{sets,copies,files,reclaim}`, and `maintenance.ai.toggle.failed`. Added all 8 to `en.json` + `th.json` (en/th now have full key parity at 1335 each).
- **`tests/shortcut-overrides.test.js` was failing 5/6 in `vitest run`** because the polyfill installed at module top-level only ran when `globalThis.localStorage` was strictly `undefined`; some other test in the suite leaked a stub Storage object (no `setItem`) onto the global, so the polyfill never installed and `localStorage.setItem(...)` from inside test bodies threw. Switched to always-assigning the polyfill and re-installing in `beforeEach` so each test sees a fresh writable store regardless of suite ordering.

### Internal
- SW bumped `v272` → `v273`.

## [2.6.12] — 2026-05-06

### Fixed
- **Maintenance tab strip was hidden on the Video page** added in v2.6.10. The CSS `display: flex` rule that toggles the `#maintenance-tabs` strip on per-feature pages enumerates each page slug explicitly (`body[data-page="maintenance-thumbs"] #maintenance-tabs, …`); `maintenance-video` was missing from that list, so navigating into `/#/maintenance/video` hid the strip + back link entirely. Adds the missing selector. (PR #25)

### Internal
- SW bumped `v271` → `v272`.

## [2.6.11] — 2026-05-06

### Fixed
- **Mobile gallery video viewer flashing "Error 4: playback failed"** on roughly a quarter of opens, with the Retry button always succeeding. Cause: mobile Safari (and occasionally Chrome on Android) fires a spurious `MEDIA_ERR_SRC_NOT_SUPPORTED` event right after the first `src=` assignment when an in-flight HTTP fetch from a previous unload is still aborting. The user-visible Retry was doing the same thing the new auto-retry does — re-assign the same URL and call `load()` — so the file itself was never broken. Fix: `_showError()` silently retries once when the error code is 4 on a first attempt (bounded via `_errorRetries`, reset every `.load()`), and `unload()` now nulls out `video.onerror` *before* `removeAttribute('src') + load()` so the abort no longer fires a stray event into a stale handler. Genuine unsupported-codec failures still surface the overlay after the single retry. (PR #23)

### Internal
- SW bumped `v270` → `v271`.

## [2.6.10] — 2026-05-06

### Added
- **Maintenance → Optimise videos for streaming** (`#/maintenance/video`). MP4 / M4V / MOV / 3GP files whose `moov` index atom lives at the end of the file (the encoder default for many sources, including the clips this app downloads from Telegram) break the HTML5 `<video>` element in subtle ways: the player has to fetch every byte of `mdat` before it can paint a frame, decode audio, or honour a seek — so the gallery viewer looked like the video had no audio and the seek bar was dead. The new sweep walks every catalogued video, peeks the first 64 bytes to find the second atom, and rewrites any file whose `moov` is not at the head with `ffmpeg -movflags +faststart -c copy -map 0`. Stream-copy means no re-encode and no quality loss; the operation is I/O bound and finishes in seconds per file. Atomic publish via `<file>.faststart.tmp` + rename, sanity-checked tmp size (within 5–110 % of source) so a half-written file never overwrites the original. Concurrency capped at 2 by default (env `FASTSTART_CONCURRENCY`); WS progress + done events drive a determinate progress bar; `/api/maintenance/faststart/status` recovers in-flight state on tab reopen. The dashboard surfaces total / optimised / pending / skipped counts. Scan is admin-only and gated by `_faststartRunning` single-flight.
- **Auto-faststart on every new download.** The downloader fires `optimizeDownloadInBackground(id)` after the post-insert thumb pre-generation, so MP4s land in faststart-optimised form for the gallery's first view. No-op for non-video / non-MP4 / already-optimised rows. Same fire-and-forget shape as the thumb pre-gen — failures are warned once to console and silently retried by the maintenance sweep next time.

### Migration
Existing libraries: open `Maintenance → Optimise videos for streaming` once, click `Optimise all`, wait. The sweep runs in the background; you can leave the page or close the tab. New downloads after the upgrade are fixed inline.

### Internal
- SW bumped `v269` → `v270`.

## [2.6.9] — 2026-05-06

### Fixed
- **Video thumbnails were missing on Debian-based Docker hosts** (every `/api/thumbs/<id>` for a video row returned `404 "No thumb"` while images worked fine, and `Maintenance → Build all` reported `built=0` with `errored=0` because failures were silently coerced to "skipped"). Root cause: `_generateVideoThumb` writes a `<sha>.webp.tmp` file for atomic-rename-on-success, but the system `/usr/bin/ffmpeg` from `apt-get install ffmpeg` (Debian 12 / bookworm) refuses to infer the output muxer from a `.tmp` extension and exits non-zero with `Unable to find a suitable output format`. The bundled `@ffmpeg-installer/ffmpeg` build used on macOS / Windows happens to fall back to the codec hint, which is why localhost worked while production did not. Fix: pass `-f webp` explicitly in the single-pass libwebp branch so the muxer is named regardless of the destination filename. The JPEG → sharp fallback path was not affected (its tmp file already ends in `.jpg`).

### Internal
- SW bumped `v268` → `v269`.

## [2.6.8] — 2026-05-05

### Fixed
- **Gallery tile thumbnails were stuck at `opacity: 0`** so every photo and video tile rendered as a black box even though the WebP thumb file was generated, the HTTP response was 200, and the `<img>` element loaded successfully. CSS keeps `.media-item img` invisible until a `.loaded` class is added — that class used to be wired up by the lazy-load IntersectionObserver, but the tile template had moved to native `loading="lazy"` and no longer carried `data-src`, so the observer never fired. The tile now adds `.loaded` from inline `onload` / `onerror` handlers, which works for both successful loads and 404 fallbacks. (PR #19)

### Changed
- **Node baseline raised to 22 LTS** (was `>=20.0.0`). Node 20 reaches EOL April 2026; 22 has been LTS since October 2024. The Docker runtime image moves to `node:24.15.0-bookworm-slim` (current Active LTS, supported through April 2027). `src/index.js`'s doctor check is updated to match. (PR #20)
- **CI matrix** now tests against Node `22` and `24` instead of `20` and `22`. (PR #20)
- **Production deps bumped** by dependabot's grouped PR: `@aws-sdk/client-s3` 3.1041.0 → 3.1042.0, `@aws-sdk/lib-storage` 3.1041.0 → 3.1042.0, `better-sqlite3` 12.6.2 → 12.9.0, `ws` 8.19.0 → 8.20.0. (PR #21)
- **GitHub Actions bumped** by dependabot's grouped PR: `actions/checkout` v4 → v6, `actions/setup-node` v4 → v6, `github/codeql-action` v3 → v4, `docker/setup-buildx-action` v3 → v4, `docker/build-push-action` v6 → v7, `docker/login-action` v3 → v4, `docker/metadata-action` v5 → v6 (8 actions total). `release-drafter/release-drafter` is intentionally pinned at v6 — v7 currently fails on `pull_request` triggers with `Validation Failed: target_commitish` because it tries to update the in-progress draft against `refs/pull/<n>/merge`, which the GitHub Releases API rejects. Revisit once upstream cuts a v7 patch. (PR #16)

### CI
- **Docker smoke test fixed** — was flaking on every PR with `FAIL: no node process running as node user`. The healthcheck-then-`ps` approach grepped column 2 (`COMMAND`, where `comm` is truncated) with a fragile `awk` pattern that silently failed even when `ps -ef` could see the node process. Switched to grepping column 1 (`UNAME`) of `ps -ef` directly, wrapped in a 10× / 1 s retry loop purely for boot timing. The retry never had to fire on the verifying run; the column choice was the actual bug. (PR #20)

### Internal
- SW bumped `v267` → `v268`.

## [2.6.7] — 2026-05-05

### Fixed
- **Default AI face + tag models swapped** to publicly-accessible alternatives. `Xenova/yolov5n-face` and `Xenova/mobilenet_v2` are gated/restricted on HuggingFace (return 401 even with a valid `Read` token, while `Xenova/clip-vit-base-patch32` and other Xenova models work fine). New defaults:
    - faces: `Xenova/yolos-tiny` (general detector, "person" class drives the clustering pipeline; ~31 MB)
    - tags: `Xenova/vit-base-patch16-224` (ImageNet-1k head, drop-in replacement for the tag cloud)

### Migration
Existing configs still pointing at `Xenova/yolov5n-face` / `Xenova/mobilenet_v2` need to be flipped manually: open `/maintenance/ai` → Models panel → paste the new id into the Apply field, click Apply, then preload.

### Internal
- SW bumped `v266` → `v267`.

## [2.6.6] — 2026-05-05

### Fixed
- **AI master Start/Stop toggle now lives in static HTML** at the top of `/maintenance/ai`. Was rendered dynamically inside the Capabilities grid, which meant a stale-cache JS bundle (or any render-path failure) hid it entirely — operators saw "Start scan" buttons but no way to actually start the subsystem. Static markup keeps the control visible regardless of what the grid does. State pill (`On` / `Off`) syncs live with the toggle.

### Internal
- SW bumped `v265` → `v266`.

## [2.6.5] — 2026-05-05

### Added
- **HuggingFace token "Test" button** on `/maintenance/ai`. Pings `huggingface.co/api/whoami-v2` with the typed (or saved) token. Shows green "signed in as <name>" on success, red "Token rejected by HuggingFace" on 401 — so the operator knows the token works before kicking off a model preload.
- **Show/hide eye toggle** on the token field so operators can verify they pasted the right value without re-typing.
- **"Get a token →" link + collapsible How-to** (sign in → Settings → Access Tokens → Read role → paste). Removes the "where do I find this?" friction.

### Internal
- New endpoint `POST /api/ai/hf/test { token? }` → `{ ok, status, name?, message? }`. Falls back to the saved `advanced.ai.hfToken` when the body's `token` field is empty so a save-then-test flow works too. 5-second timeout, 401/network errors surface verbatim.
- SW bumped `v264` → `v265`.

## [2.6.4] — 2026-05-05

### Fixed
- **Share v2 URLs returning "Invalid share link"** — route handler still expected the legacy `?exp=&sig=` shape; URL builder generates `?s=<sig>` (v2). Handler now accepts both, looks up the row first, and verifies the sig against the stored `expires_at`. Filename slug routes (`/share/<id>/<filename>?s=…`) also work.
- **Stale CSS in production** — `<link href="/css/main.css?v=2.6.0">` was hard-coded. Newer releases shipped CSS classes (`.share-maint-toolbar`, `.log-src-chip`, `.ai-hero`) that the SW kept serving from the v2.6.0 cache. The cache-bust rewriter now covers `/css/` paths too, and the `<link>` no longer carries a stale literal version.

### Added
- **HuggingFace access token field** on `/maintenance/ai`. Set it from the web instead of needing `HF_TOKEN` in env. Stored in `config.advanced.ai.hfToken`; both NSFW and AI capability loaders read it.

### Internal
- SW bumped `v263` → `v264`.

## [2.6.3] — 2026-05-05

### Fixed
- **pHash write crash** — "The bound string, buffer, or bigint is too big". `setPhash` now bit-casts the unsigned 64-bit hash into the signed 64-bit range SQLite can store, and `listAllPhashes` reads in `safeIntegers(true)` mode so values outside JS Number's 2^53 envelope round-trip cleanly. Hamming distance still works at the bit level (the helper masks back to 64 bits before XOR).
- **AI model loads behind 401 / rate limits** — every transformers.js fetch now sends an `Authorization: Bearer …` header when `HF_TOKEN` (or `HUGGINGFACE_TOKEN` / `HUGGINGFACEHUB_API_TOKEN`) is set in env. Lets operators pull gated repos + dodge anonymous rate-limit walls.
- **Docker smoke test exit 127** — bookworm-slim runtime image was missing `procps`, so the CI smoke test's `docker exec smoke ps -o user=,comm=` returned 127. `procps` is now installed in the runtime stage (~500 KB).

### Internal
- SW bumped `v262` → `v263`.

## [2.6.2] — 2026-05-05

### Fixed
- **NSFW default model swapped** to `AdamCodd/vit-base-nsfw-detector`. The previous default `Falconsai/nsfw_image_detection` is PyTorch-only — its `onnx/` directory 404s, so transformers.js can't load any of the dtype variants (q8/fp16/fp32/q4 all fail). AdamCodd ships full ONNX coverage and is the de-facto transformers.js NSFW classifier.
- Operators on a fresh install no longer hit "Could not locate file" preload errors out of the box.

### Internal
- SW bumped `v261` → `v262`.

## [2.6.1] — 2026-05-05

### Fixed
- NSFW model load — default `dtype: 'q8'` (quantized) + auto-fallback through fp16/fp32/q4 when the chosen variant isn't on the HF CDN.
- Queue rows missed the duplicate flag — `runtime._serializeJob` now propagates `deduped`; rows render a "Duplicate" tag + a Duplicate filter chip.
- `confirmSheet` accepts both `{message,confirmLabel,danger}` and `{body,confirmText,destructive}` (half the call sites silently dropped options before).
- Service Worker `/js/` strategy flipped to network-first so stale `.js` can't outlive a deploy. Bumped `v260` → `v261`.
- Trimmed verbose Maintenance-card help text.

### Added
- NSFW: model-id input + precision picker + Preload-now button + Preload-on-start toggle + Wipe cached weights. Endpoints: `POST /api/maintenance/nsfw/preload`, `GET /api/maintenance/nsfw/model-status`, `DELETE /api/maintenance/nsfw/cache`.
- AI master switch + per-capability toggles on `/maintenance/ai`.
- Settings chip-nav — 10 chips per top-level card with IntersectionObserver-driven active state.
- Active share links modal — stats grid + sticky toolbar + filter chips + Cleanup-expired bulk action + polished row design (state pill, Open/Copy/Revoke 28×28).
- Logs filter chips — branded toggle pills with per-source coloured dot + live count badge + All/None.
- Duplicates page — bulk "Keep oldest / Keep newest / Clear" toolbar.
- Install-update button disables + relabels to "Up to date" when on the latest release.
- Verify-files done event also lands in the bell notification list.

### Changed
- Per-tool settings moved to per-tool maintenance pages (no duplicate in Settings → Advanced).
- Backfill page patches active rows in place on WS progress (was full innerHTML rewrite per tick).
- AI hero search drops purple accent — uses Telegram blue, label-above-chip layout, disabled mic removed.
- Thumb-miss warning: 15-min window + 200-miss floor + 30-min cooldown + opt-out toggle (~2/h instead of ~60/h).
- `notify-clear-btn` icon-only.

### Internal
- New config keys: `advanced.nsfw.dtype`, `advanced.nsfw.preload`, `advanced.thumbs.warnMisses` (allow-list-validated).
- New WS events: `nsfw_model_downloading`, `ai_model_progress`.
- `setupAutoSave` binds at `<body>` so per-tool settings cards autosave through the same pipeline.

## [2.6.0] — 2026-05-04

### Added — Single-row Maintenance hub
- **Sidebar collapsed from 6 maintenance entries to 1.** A new `#/maintenance` hub page renders every tool as a card grid (1 / 2 / 3 columns by viewport) with live status pills wired to the WS progress channel. Per-feature deep links (`/maintenance/duplicates`, `/maintenance/nsfw`, etc.) still resolve directly so power users keep their muscle memory.
- New `src/web/public/js/maintenance-hub.js` (~120 LOC) — coalesced WS dispatcher + status hydration on (re-)entry.
- Mobile + desktop both benefit; the previous 5+ rows dominated the sidebar at every viewport.

### Added — Local AI search & smart organisation (opt-in)
- **Semantic search** — CLIP image+text embeddings (`Xenova/clip-vit-base-patch32`, ~90 MB, WASM). `POST /api/ai/search { query }` returns top-K rows ranked by cosine similarity.
- **Face clustering ("People")** — YOLOv5n-face detector + CLIP-on-crop embeddings + DBSCAN. Admin can rename clusters and browse photos per person.
- **Auto-tag** — ImageNet classifier (`Xenova/mobilenet_v2`, ~14 MB) writes top-K labels per photo into `image_tags`. Powers the tag cloud + #tag filter on the new page.
- **Perceptual dedup (pHash)** — DCT-based 64-bit hash, no model required. Groups near-duplicates by Hamming distance; reuses the existing dedup-delete pathway.
- New page `#/maintenance/ai` with toggles, scan progress, search, tag cloud, people grid, and near-duplicate groups. Default-OFF; every capability is gated by `config.advanced.ai.<cap>.enabled`.
- 12 endpoints under `/api/ai/*`, all admin-only and JobTracker-driven (returns 200 immediately, WS progress).
- Models lazy-loaded into `data/models/` (override with `AI_MODELS_DIR`); fresh installs pull zero AI weights.
- Optional `sqlite-vec` fast-path auto-detected at boot; in-memory cosine fallback covers libraries up to ~50k photos.
- Documentation: `docs/AI.md` (architecture, models, troubleshooting); `docs/DEPLOY.md` env-var table updated; README "Why people use it" bullet added.
- 17 new tests under `tests/ai/`: pHash determinism + Hamming distance, vector-store BLOB round-trip + cosine + top-K ordering, DBSCAN cluster isolation.

### Added — Gallery + viewer polish
- Right-click context menu on gallery tiles (Open / Download / Copy link / Share / Pin / Forward / Delete); `ContextMenu` key fires the same menu on the focused tile.
- Pin / unpin per file (star icon on every tile) + a "Pinned" filter chip in the gallery type strip + opt-in "Surface pinned at the top" library setting.
- Drag-drop a `t.me/...` URL anywhere on the dashboard → auto-queue download with a dashed-border drop overlay.
- Bulk **Download ZIP** button on the selection bar — streams a STORE-mode archive (multi-GB safe, no archive ever lives in RAM).
- Mini-player — sticky bottom-right preview that keeps a video clip playing after the viewer modal is closed; click to expand back. Opt-in via `viewer-shrink-on-close` localStorage flag.
- In-app changelog viewer — overlay sheet that fetches `/CHANGELOG.md` and renders a markdown-parsed timeline, triggered by clicking the version chip in the status bar.
- Locales: new `gallery.context.*`, `favorites.*`, `viewer.pip.*`, `viewer.selection.*`, `dragdrop.*`, `prefs.*`, `tour.*`, `changelog.viewer.*`, `groups.accent_color`/`groups.description`/`groups.rename_inline`, `storage.breakdown.*` keys in `en` + `th`.

### Added — Power-user / accessibility
- Screen Wake Lock during downloads — feature-detected via `navigator.wakeLock`; auto-acquires when a job is in flight, releases when the queue drains, re-acquires on tab visibility-change.
- System notifications on download complete + click-to-focus dashboard. New `notifyGeneric(title, body)` helper for one-shot finished events.
- Keyboard shortcut customisation — `localStorage['tgdl-shortcut-overrides']` lets users rebind every shortcut; new exports `loadShortcutOverrides`, `setShortcutOverride`, `effectiveShortcuts`, `resetShortcutOverrides` from `shortcuts.js`.
- High-contrast mode — `@media (prefers-contrast: more)` block in `main.css` plus a manual `html[data-contrast="more"]` toggle.

### Added — Server endpoints
- `POST /api/downloads/:id/pin { pinned: bool }` — toggle the `pinned` column. Broadcasts `download_pinned` over WS.
- `POST /api/downloads/bulk-zip { ids: [...] }` — streams a ZIP attachment of every requested file. Cap: ~4 GiB total + 65 535 entries (no ZIP64). Filename: `tgdl-<group>-<count>files-<ts>.zip`.
- `GET /api/downloads/all?pinned=1&pinnedFirst=1` and `GET /api/downloads/:groupId?pinned=1&pinnedFirst=1` — opt-in pinned filter / sort.
- `GET /CHANGELOG.md` — read-once Markdown serve for the in-app viewer (admin + guest), 1-hour `must-revalidate` cache.

### Added — DB
- `setDownloadPinned(id, pinned)` and `getDownloadById(id)` in `src/core/db.js`.
- `getAllDownloads` / `getDownloads` accept `{ pinnedOnly, pinnedFirst }` opts; existing callers behave identically.

### Performance
- **Hash worker pool** — new `src/core/hash-worker.js`. SHA-256 streaming on a `worker_threads` pool (default `min(8, ⌊cpus/2⌋)`, `HASH_WORKER_POOL_SIZE` overrides). Wired into `core/downloader.js` and `core/dedup.js` so multi-GB hashing no longer blocks the main event loop.
- **HTTP compression** — optional `compression` middleware enabled via `createRequire` (gracefully no-ops if the package isn't installed). Skips already-compressed media (`image/*` / `video/*` / `audio/*`). `COMPRESSION_LEVEL` env var (default 6).
- **Static asset caching** — `/icons/*` joins `/css/*` and `/js/*` in the 1-year `immutable` Cache-Control bucket when the request carries the `?v=`. `/locales/*` gets `must-revalidate` for translation freshness.
- **`<link rel="modulepreload">`** for the SPA's hot-path import graph (`app.js`, `api.js`, `ws.js`, `router.js`, `i18n.js`, `store.js`, `utils.js`).
- **Streaming bulk ZIP** — pure-JS PKZIP writer (`src/core/zip-stream.js`) with backpressure-aware piping so a 5 GB selection writes through to the response sink without buffering.

### Tests
- `tests/perf-headers.test.js` (8) — Cache-Control assertions for `/css/`, `/js/`, `/icons/`, `/api/*`, `/sw.js`, `/locales/*`, `/files/*`.
- `tests/hash-worker.test.js` (5) — known SHA-256 round-trip across the pool, in-process streamer, concurrent requests, missing-file rejection, `HASH_WORKER_DISABLE=1` fallback.
- `tests/zip-bulk.test.js` (3) — EOCD parse, STORE-mode round-trip across multiple files, `safeArchiveName` invariants.
- `tests/shortcut-overrides.test.js` (6) — defaults, override persistence, replacement, reset, malformed JSON tolerance, defensive type filtering.

### Docs
- `docs/DEPLOY.md` — env var rows for `HASH_WORKER_POOL_SIZE`, `HASH_WORKER_DISABLE`, `COMPRESSION_LEVEL`.
- `README.md` — two new bullets under "Why people use it" (gallery polish + perf passes).

## [2.5.0] — 2026-05-04

### Added — Universal background-job pattern
- **`src/core/job-tracker.js`** — single-flight orchestration primitive every long-running admin endpoint now wraps. Exposes `tryStart(runFn)` (returns `{started:true}` or 409 `ALREADY_RUNNING`), `cancel()` via AbortController, `getStatus()` snapshot, automatic WS broadcast of `<kind>_progress` + `<kind>_done`, plus `log()` integration. **Cloudflare-safe by construction**: every wrapped POST returns ≤500 ms.
- **13 endpoints converted** to fire-and-forget — previously any of these could time out behind a 100 s reverse-proxy: `files/verify`, `db/vacuum`, `db/integrity`, `restart-monitor`, `resync-dialogs`, `dedup/delete`, NSFW v2 bulk-{delete,whitelist,unwhitelist,reclassify} (shared tracker), `thumbs/rebuild`, `auto-update`, `groups/refresh-info`, `groups/refresh-photos`, `groups/:id/purge` (multi-flight per id), `purge-all`. Each gets a `/status` companion, a WS event prefix, and a frontend that hydrates state on init.
- **`src/web/public/js/job-buttons.js`** — frontend helper. `wireJobButton({ btn, statusUrl, eventPrefix, runUrl })` — one binding, six call sites in Settings. Hydrates from `/status` on mount, listens to WS, handles 409 by re-hydrating instead of erroring.
- **Multi-client coordination**. Start a `Build all thumbnails` on a phone → desktop's button immediately disables. Cancel from desktop → both clients re-enable. State lives on the server, every client is a renderer.
- **Cancel + abort threading**. Long jobs accept an `AbortSignal`; clicking Cancel stops the worker within seconds.
- 14 new tests (`tests/job-tracker.test.js` + `tests/job-tracker-multi-client.test.js`) — single-flight, 409 path, abort propagation, two virtual WS clients receive the same payload.

### Added — Backup destinations (NAS-style multi-provider mirror + snapshot)
- **`#/maintenance/backup`** — full-page admin surface for off-host backups. Cards-grid layout with per-destination Run / Pause / Test / Edit / Remove buttons + recent-jobs strip + WS-driven live state.
- **Three first-class providers**: S3-compatible (covers AWS / Cloudflare R2 / Backblaze B2 / MinIO / Wasabi from one driver via `@aws-sdk/client-s3`), local filesystem / NAS mount, SFTP (`ssh2-sftp-client`).
- **Three modes per destination**: `mirror` (every `download_complete` enqueues a job), `snapshot` (cron-scheduled tar.gz of `db.sqlite` + `config.json` + `sessions/`, retains last N copies on the remote), `manual` (only fires on `POST /run`).
- **Persistent retry queue** — DB-backed (`backup_jobs`), exponential backoff (capped 30 min), max-attempts giveup, boot-time recovery of stuck `uploading` rows.
- **Optional client-side encryption** — AES-256-GCM with a per-destination salt + PBKDF2-SHA256 (200k) key derivation. Passphrase lives in process memory only; restart re-prompts via the dashboard's Unlock action. File format: `magic 'TGDB' | version | iv | ciphertext | tag`.
- **Credentials encrypted at rest** — provider configs in `backup_destinations.config_blob` are AES-256-GCM-encrypted under a KEK derived from `config.web.shareSecret`.
- **Endpoints**: `GET/POST /api/backup/destinations`, `PUT/DELETE /:id`, `POST /:id/test|run|pause|resume|encryption|unlock`, `GET /:id/status|jobs`, `GET /api/backup/jobs/recent`, `POST /api/backup/jobs/:id/retry`, `GET /api/backup/providers`.
- **WS events**: `backup_destination_added/updated/removed`, `backup_progress`, `backup_done`, `backup_error`, `backup_queue_drained`.
- **Stub providers** for FTP / Google Drive / Dropbox — wizard pickers list them as "coming soon"; their dependencies are `optionalDependencies` so default installs stay slim.
- **`BACKUP_WORKERS_PER_DEST`** env var (default 3) caps per-destination concurrency.
- 20 new tests (encryption round-trip, credentials encrypt/decrypt with rotation, queue retry timing, local-provider full I/O); 2 S3 tests skipped without `MINIO_TEST_ENDPOINT`.

### Changed — Share-link URL format (v2.5)
- **`/share/<linkId>?exp=<sec>&sig=<43chars>`** → **`/share/<linkId>/<filename>?s=<43chars>`**. The expiry is now read from the DB row (single source of truth), the URL drops `?exp=` entirely, and a sanitised filename segment makes downloads land with a sensible name. The HMAC still binds `(linkId | exp_at_issue)`, so URLs minted before this release continue to verify cleanly — backwards compatible.
- **Telegram-themed error page** (`src/web/public/share-error.html`) — friends who hit an expired / revoked / bad-sig / not-found / file-missing link now get a branded card with icon, friendly title, and explanation instead of the raw `{"error":"Share link is not valid","code":"expired"}` JSON. Browsers get the HTML; `Accept: application/json` callers keep the JSON for backwards compat. Status code stays `401` so external scanners can't enumerate which link ids are valid.

### SW
- VERSION bumped `'v240'` → `'v250'` (semver-aligned for v2.5.x line). Service worker shell pre-cache picks up the new `share-error.html` automatically.

### Docs
- New `docs/BACKUP.md` — full provider walkthroughs, encryption / passphrase management, restore procedure, cost notes per provider.
- `docs/DEPLOY.md` — `BACKUP_WORKERS_PER_DEST` env var documented; share-link URL format note.
- `README.md` — backup bullet under "Why people use it", updated keywords.

## [2.4.0] — 2026-05-04

### Added — Maintenance pages (4 admin-only surfaces)
- **`#/maintenance/duplicates`** — full-page Find Duplicates: scan, group-by-hash review table, per-row keep/delete, bulk "keep oldest / newest", inline Re-index button. Replaces the in-Settings sheet.
- **`#/maintenance/thumbs`** — full-page Build Thumbnails: cache stats, fire-and-forget build with WS progress (`thumbs_progress`/`thumbs_done`), wipe-cache action, ffmpeg capability badge.
- **`#/maintenance/nsfw`** — full-page NSFW review with **5-tier dynamic logic** (def_not / maybe_not / uncertain / maybe / def, boundaries 0.3 / 0.5 / 0.7 / 0.9). Stats cards, score histogram (vanilla SVG), per-tier paginated list, per-row Keep / Delete / Whitelist / Re-classify, bulk-action toolbar, scan controls. Replaces the binary above/below threshold review.
- **`#/maintenance/logs`** — realtime server log viewer (admin). Subscribes to the new WS `log` channel + backfills the in-memory ring buffer via `GET /api/maintenance/logs/recent`. Filter by source / level, search, pause, autoscroll, download `.log`. Stops you from needing `docker logs` for routine debugging.
- All four pages enforce admin via `ADMIN_ROUTE_PREFIXES` (`router.js`) + `data-admin-only` (CSS gate) + the existing server-side `guestGate` middleware.

### Added — Re-index from disk
- **`POST /api/maintenance/reindex`** + companion `/status` — walks `data/downloads/` and `INSERT OR IGNORE`s catalogue rows for files the DB doesn't know about (idempotent on `(group_id, message_id)`). Recovers from a wiped DB without re-downloading from Telegram. Fire-and-forget, broadcasts `reindex_progress` + `reindex_done`. Surfaced from `/maintenance/duplicates`.

### Added — Realtime log channel
- **`log({ source, level, msg })`** helper in `src/web/server.js` writes into a 1000-entry ring buffer and broadcasts a `log` WS message. Mirrors to stdout/stderr so the docker-logs path keeps working. Used by NSFW scan progress, thumbs build, dedup, reindex, and a thumb-miss tally.
- **Notification bell** in the content-header — surfaces warn / error events from the WS `log` stream. Badge count, persisted last-50 in `localStorage`, browser tab title flash on important events while the tab is hidden, "Clear all" action.

### Added — HEIC display + sharp 0.34
- **HEIC / HEIF inline transcode** — `/files/<path>?inline=1` for `.heic` / `.heif` returns a JPEG via sharp + libvips libheif (built into sharp 0.34). Cached at `data/thumbs/heic-cache/<sha-of-path-and-mtime>.jpg`; raw bytes still serve when `?inline=1` is absent. iPhone uploads now preview in the gallery instead of falling into the "documents" bucket.
- `core/downloader.js` recognises `.heic` / `.heif` / `.gif` as `photo`, `.webm` as `video`, `.opus` / `.flac` as `audio`.

### Added — `npm run doctor` (diagnostics CLI)
- One-shot runtime check: Node version + ABI, config load, `better-sqlite3` open + row count (with `npm rebuild` hint on `NODE_MODULE_VERSION` mismatch), `data/` writability, port availability (honours `PORT`), `ffmpeg` on `PATH`. Cross-platform, non-interactive — safe for CI / Docker. Exits `1` on any blocking failure.

### Added — Auto-save Settings (debounced)
- Every Setting input now writes to `/api/config` 800 ms after the last edit, no scroll-to-Save round trip required. Inline status indicator: idle → "Editing…" → "Saving…" → "Saved at HH:MM:SS" with an ARIA-live region for screen readers. Tab-hide and field-blur flush early so unsaved edits don't vanish on tab close. The manual Save button stays as an early-flush escape hatch.

### Added — Mobile content-header overhaul
- Header restructured for narrow viewports: paste-link / stories / view-mode / refresh collapse into a `⋮` overflow menu at <640 px. Subtitle hidden, avatar/title shrunk, engine pill icon-only at <380 px. Always-visible cluster: menu / avatar / title / engine pill / 🔔 bell / select-mode.
- Per-page header icon (settings → ⚙️, queue → ✅, maintenance pages → relevant icons) — replaces the bug where a previously-selected group's photo bled across pages.

### Added — Force HTTPS hardening
- Confirm sheet on enable (defends against accidental clicks that lock the operator out of a fresh dashboard with no TLS cert behind it).
- `Strict-Transport-Security: max-age=31536000; includeSubDomains` on every secure response when Force HTTPS is on.
- New TLS-lockdown section in `docs/DEPLOY.md` with pre-flight checklist.

### Changed — Architecture
- **CSS extracted from `index.html`** — the inline `<style>` block (1525 lines) is now `src/web/public/css/main.css`, served via `<link rel="stylesheet" href="/css/main.css?v=2.4.0">`. Service worker preloads it via `SHELL_URLS`. `index.html` shrunk from 3847 → 2325 lines (-1522). Easier to edit, browser + SW cache the stylesheet independently of HTML changes. Future split into per-concern files (theme / layout / gallery / components) is queued for v2.4.1.
- **Docker base image: `node:20.20.2-alpine` → `node:20.20.2-bookworm-slim`.** `onnxruntime-node` ships glibc-only prebuilt binaries — alpine's musl libc could not load them, so containers died at boot with `Error loading shared library ld-linux-x86-64.so.2`. Bookworm-slim has glibc out of the box. `apk` swapped for `apt-get`, `su-exec` for `gosu` (drop-in equivalent), entrypoint path `/sbin/tini` → `/usr/bin/tini`. Image grows ~40 MB but actually runs.
- **`docker-compose.yml` defaults `TRUST_PROXY=1`** — most Docker deployments are behind a reverse proxy, and without this the rate-limiter floods stderr with `ERR_ERL_UNEXPECTED_X_FORWARDED_FOR` validation warnings on every request.
- **Background-job pattern** — `thumbs/build-all`, `dedup/scan`, `nsfw/scan`, `reindex` all return 200 immediately and stream progress via WS. Companion `/status` endpoints (`/dedup/status`, `/thumbs/build/status`, `/reindex/status`, `/nsfw/status`) let a re-opened page recover the live state without polling. Closing the tab no longer kills work in flight.
- **Lint cleanup** — dead code removed across core / web / scripts / tests (`directoryCache`, `normalizeName()`, `hasMissingKeys`, debug `RAW EVENT` block + `peerId` derivation, unused imports `Api` / `closeTopSheet` / `api` / `escapeHtml` / `getFileIcon` / `insertDownload`, unused `chatId` / `lastCrashTime` / `DB_PATH`, destructured `id` → `_id`). Net `-19` warnings, no behaviour change.

### Fixed
- **`navigateTo is not defined` race on first click** — the inline `onclick="navigateTo('…')"` handlers on sidebar nav-items would throw whenever `loadGroups()` / `loadStats()` rejected before app.js's `init()` finished, because the `window.navigateTo = …` assignments lived after the await chain. Hoisted the entire `window.*` exposure block to right after the synchronous bootstrap so the bindings are live the moment the module finishes parsing — independent of any later network failure.
- **Backfill flashing "Done" milliseconds after Start** — `core/history.js` swallowed errors via `catch + emit('error')` then unconditionally `emit('complete')` in `finally`, so the Promise returned by `downloadHistory` resolved cleanly no matter what failed. The most common surface was "no available account can read this group" — operators saw a green "Done" pill with zero downloads. The catch now re-throws after emitting so server.js's `.then() / .catch()` actually routes failures to `history_error`. Added log channel emission with a hint for the most common cause (no account in group).
- **Backfill failures invisible on the realtime log channel** — both the user-triggered (`POST /api/history`) and the auto-spawn (first-add bootstrap, post-restart catch-up) paths now emit a structured `log` event with the group name, group id, and a friendly hint when the message points at account access.
- **Sidebar `chat-row` overlapping the sticky search input on scroll** — the sidebar groups header was at `z-10` and the avatar's type-badge inside `chat-row` was also `z-10`. Source-order made the chat-rows win on scroll-up. Bumped the sticky header to `z-20`.
- **Downloaded Groups all showing the megaphone icon regardless of type** — `/api/groups` and `/api/downloads` didn't carry `type`, so the avatar fell back to an id-prefix heuristic (every `-100…` id ⇒ channel) which conflated supergroups with channels. Both endpoints now enrich rows with `type` from the dialogs cache (channel / group / user / bot), matching what Manage Groups already shows.
- **`opacity: 0` on cached thumbnails leaving tiles permanently invisible** — the lazy-loader was setting `el.src = el.dataset.src` BEFORE attaching `onload`, which meant cached images fired their `load` event synchronously before the handler attached, so the `.loaded` class was never added and CSS kept the tile at `opacity: 0`. Handler now attaches first; we also add `el.complete` recovery for the same-tick race and an `onerror` fallback so broken thumbs don't stay invisible either.
- **Disk-usage footer reading stale "930 KB" after Purge all** — when the DB sum is zero (catalogue empty / freshly purged) `/api/stats` now walks `data/downloads/` recursively for the real on-disk size and refreshes `disk_usage.json` instead of trusting the legacy snapshot.
- **`tests/db.test.js` no longer touches the user's real `data/db.sqlite`** — the test now points the DB module at an `os.tmpdir()` mkdtemp via the new `TGDL_DATA_DIR` env override and removes the directory in `afterAll`.
- **Header avatar bleed** — clicking a group in the sidebar then navigating to Settings used to leave that group's photo in the header. Reset on every page change + per-page icon mapping.
- **Engine pill queue-count badge invisible on small phones** — the `<380 px` icon-only collapse zeroed `font-size` for the whole pill including the inline queue-count digit. Restored `font-size: 10px` on the badge inside the same media query.
- **Maintenance Thumbs page auto-completing the build before it finished** — `POST /thumbs/build-all` is fire-and-forget but the page treated the immediate 200 as completion (rendering "Built undefined / undefined" toasts), then failed any subsequent click with a 409. Now the page kicks off the build, waits for `thumbs_done` over WS, and recovers in-flight state via `GET /thumbs/build/status` on re-mount so closing the tab + coming back resumes the progress bar.
- **Maintenance Logs viewport overflow on landscape mobile** — `height: calc(100vh - 320px) min-height: 320px` evaluated negative on a 360 px-tall viewport and the min-height fallback then cropped the bottom rows under the bottom nav. Switched to `clamp(240px, calc(100vh - 320px), 70vh)`.
- **Maintenance Logs search jank** — full re-render of the 1 000-line buffer fired on every keystroke. Debounced 150 ms.
- **Empty gallery left with no actionable hint** — the "ทำไมบางกลุ่มไม่เจอ media" pattern. The empty state now shows a contextual title + body + admin action buttons (Run Backfill / Group Settings / Re-index from disk for per-group, Add account / Manage groups for all-media), so the operator knows where to go next.
- **Cloudflare 524 timeout on `/api/maintenance/dedup/scan`** — the SHA-256 sweep was awaited inside the POST handler, so on a 50 GB library the request could outlast Cloudflare's 100 s tunnel timeout long before completing. Converted to the same fire-and-forget pattern as thumbs / nsfw / reindex: 200 immediately, progress + final result via WS (`dedup_progress` / `dedup_done`), recovery via `GET /dedup/status`. Closing the tab no longer cancels the scan; opening the page from another device shows the live progress.
- **`onnxruntime-node` glibc crash defended at the process level** — even with the Dockerfile on bookworm-slim and the dep moved to `optionalDependencies` (see below), an existing install with the broken module on disk could still emit `Error loading shared library ld-linux-x86-64.so.2` and bring the process down via unhandledRejection. Added an explicit guard in `src/web/server.js` (and `src/index.js` for the CLI) that recognises native-load failure messages and logs once-and-survives instead of crashing.
- **`ERR_ERL_UNEXPECTED_X_FORWARDED_FOR` validation warning storm** — express-rate-limit v7's self-help diagnostic ran on every request when `trust proxy` was at the default `false`. We now default `trust proxy` to `'loopback'` (overridable via `TRUST_PROXY` env), and we explicitly disable the `xForwardedForHeader` + `trustProxy` validators on the rate-limiter since we configure trust proxy correctly ourselves. Other validators stay enabled.

### Changed — Cross-platform support
- **`@huggingface/transformers` → `optionalDependencies`.** It transitively pulls in `onnxruntime-node`, whose Linux prebuilds are glibc-only and crash on musl images (alpine) at module load. Moving it out of `dependencies` means `npm install` on any platform is safe by default; the NSFW review feature is now an opt-in install (`npm install @huggingface/transformers`). `npm run doctor` reports availability so operators know whether the feature is wired up.

### Changed — Build thumbnails state shape
- Field names in `_thumbBuildState` and the `thumbs_progress` / `thumbs_done` WS payloads aligned with what `buildAllThumbnails()` returns: `processed / total / built / skipped / errored / scanned`. Replaces the placeholder `done / errors` keys, which made the maintenance log line read `done=undefined errors=undefined`.

### Changed — Multi-client coordination
- Maintenance pages (Find duplicates, Build thumbnails, NSFW scan, Re-index) now hydrate from `GET /<feature>/status` on (re-)entry. Starting a long-running job on a phone now disables the corresponding button on the desktop client too — and vice versa — because state lives on the server and the front-end is a renderer.
- **Express `ERR_ERL_UNEXPECTED_X_FORWARDED_FOR` warning spam** — silenced by the `TRUST_PROXY=1` default in `docker-compose.yml`.

### Changed — DB
- **`src/core/db.js` honours `TGDL_DATA_DIR`** — set the env var to relocate the data root (used by the test isolation above; also lets Docker / multi-instance deploys override the path without symlinks). Default behaviour unchanged.
- New tier-aware NSFW APIs: `getNsfwTierCounts`, `getNsfwHistogram`, `getNsfwListByTier`, `reclassifyNsfw`, `unwhitelistNsfw`. Tier dictionary exported as `NSFW_TIERS`.

### Changed — Dependencies
- **`sharp ^0.33.5` → `^0.34.5`** to dedupe with the nested copy `@huggingface/transformers` already pulls in. node_modules sheds the duplicate libvips and platform binaries. Bonus: HEIC / HEIF input + output now available out of the box.

### SW
- VERSION bumped `'v48'` → `'v240'` (semver-aligned for the v2.4.x line). `/css/main.css` added to `SHELL_URLS` so the new stylesheet preloads on install.

### Docs
- `docs/DEPLOY.md` — new "Force HTTPS (TLS lockdown)" section with pre-flight checklist.
- `docs/DEPLOY.md` — `TGDL_DATA_DIR` documented in the env vars table.
- `docs/TROUBLESHOOTING.md` — `npm run doctor` documented as the first stop.
- `README.md`, `CONTRIBUTING.md` — `npm run doctor` in the CLI cheatsheet + contributor onboarding.

## [2.3.48] — 2026-05-02

### Added
- **`npm run doctor`** — runtime diagnostics in one command. Reports Node version + ABI, config load, `better-sqlite3` open + row count (with rebuild hint on `NODE_MODULE_VERSION` mismatch), `data/` writability, port availability (honours `PORT`), and `ffmpeg` on `PATH`. Cross-platform (Windows / macOS / Linux), non-interactive — safe for CI / Docker. Exits 1 on any blocking failure.

### Fixed
- **Disk-usage footer no longer reads stale "930 KB" after Purge all** — when the DB sum is zero (catalogue empty / freshly purged) `/api/stats` now walks `data/downloads/` recursively for the real on-disk size and refreshes `disk_usage.json` instead of trusting the legacy snapshot. The old cache was written sparingly by earlier downloader versions and never invalidated on purge, so a wiped dashboard could keep footer-reporting a multi-week-old size.

### Changed
- **`tests/db.test.js` no longer touches the user's real `data/db.sqlite`** — the test now points the DB module at an `os.tmpdir()` mkdtemp via the new `TGDL_DATA_DIR` env override and removes the directory in `afterAll`. Previously a local `npm test` would create + delete the production DB file under `data/`.
- **`src/core/db.js` honours `TGDL_DATA_DIR`** — set the env var to relocate the data root (used by the test isolation above; also lets Docker / multi-instance deploys override the path without symlinks). Default behaviour unchanged.
- **`sharp ^0.33.5` → `^0.34.5`** to dedupe with the nested copy `@huggingface/transformers` already pulls in. Same `rotate()` / `resize()` / `webp()` patterns we use are stable across the bump; node_modules sheds the duplicate libvips and platform binaries.
- Lint cleanup: dead code removed across core / web / scripts / tests (`directoryCache`, `normalizeName()`, `hasMissingKeys`, debug `RAW EVENT` block + `peerId` derivation, unused imports `Api` / `closeTopSheet` / `api` / `escapeHtml` / `getFileIcon` / `insertDownload`, unused `chatId` / `lastCrashTime` / `DB_PATH`, destructured `id` → `_id` in accounts/history/monitor). Net `-19` warnings, no behaviour change.

### SW
- VERSION bumped `'v47'` → `'v48'`.

## [2.3.47] — 2026-05-02

### Fixed — Guest scope (strict viewer)
- **Guest is a strict read-only viewer** — browse downloaded media, adjust their own appearance / video-player preferences (browser-side), sign out. Operational surfaces (Groups picker, Backfill, Queue, Engine, Maintenance, Advanced, Accounts, Rate Limits, Size Limits, Privacy/DM, Proxy, web-auth Security) are admin-only on both the front and the back.
- **Guest GET 403 on every read endpoint** — `app.use('/api', guestGate)` strips the `/api` prefix from `req.path`, so the allowlist (written with full paths) missed every entry. Now reads `req.baseUrl + req.path` and matches. Without this fix even the legitimate guest reads (downloads, groups list, stats, thumbs) returned 403.
- **`/settings` root reachable for guest** so they can use the Look & Feel chip; `/settings/<section>` deep-links honour the existing `GUEST_SETTINGS_SECTIONS` allow set (`appearance`, `video-player`).
- Settings chip-nav: System / Accounts / Downloads / Privacy & Net chips and their sections gain `data-admin-only` — guest sees only the Look & Feel chip + section.
- `#status-bar` (desktop bottom status bar) gains `data-admin-only` — its content (engine state, queue counters, WS link) is admin-info only; guest's disk/file count is in the sidebar footer.
- Admin-only init paths gated for guest in `app.js` and `settings.js` — `initStatusBar`, `initOnboarding`, `initQueue`, `initEngine`, `refreshRescueStats`, `POST /api/groups/refresh-info` all skip for guest sessions so the console stays clean.
- **Onboarding banner suppressed for guest** — JS guard in `initOnboarding` plus `body[data-role="guest"] #onboarding-banner { display: none }` belt-and-suspenders.

### Fixed — Other
- **`Cannot access '_configCache' before initialization`** crash on boot — the share-secret bootstrap IIFE awaited `readConfigSafe()` before the `let _configCache` declaration. Variable hoisted above the IIFE.
- **"Failed to load dialogs"** when no Telegram account is configured replaced with a friendly empty-state + "Add account" CTA. Server now returns `error: 'no_account'` (vs. `not_connected`) so the SPA can branch on intent.
- Settings page `<h2>` section labels removed — they duplicated the chip-nav identity. Cleaner, denser layout.

### Changed — UI polish
- **`login.html` restyled to match the dashboard theme** — brand mark on a Telegram-blue gradient disc, full `--tg-*` token swap, IBM Plex font, remixicon, soft radial glow, complete light/dark theme parity.
- **Settings tab strip: sticky-but-integrated.** `var(--tg-bg)` background sits inside the page column (no full-bleed banner), stays reachable while scrolling, doesn't read as a foreign component.
- **Sidebar gains a full-width red Sign out button** at the bottom (below the Disk/Files stats). Routes through `confirmSheet` so an accidental tap can't kick the operator out. The deeper Settings → Privacy & Net → Security → Sign out path stays for the dedicated flow.
- **Media search bar dropped from the Viewer page.** The standalone `<input id="media-search">` toolbar at the top of the gallery was rarely used — the sidebar's Downloaded Groups filter narrows by chat, the URL link picker handles "this exact message", and removing the bar gives the grid a full row of vertical real estate. The `/` keyboard shortcut to focus it is gone with it. The `Select` button moved into the page header next to Refresh, and only shows on the Viewer page (`body[data-page="viewer"]` gate).

### SW
- VERSION bumped `'v46'` → `'v47'`.

## [2.3.46] — 2026-05-02

### Changed — Settings tab strip: drop sticky + integrate with page flow
- Settings nav no longer sticky — sits flush with the page in the normal scroll flow, same pattern as the Groups page tabs (`#groups-tab-*`) and the Viewer media tabs. The sticky version floated as a foreign banner; the new version reads as part of the page header.
- Margin breakout (`-12px / -16px`) removed; the underline now lives within the page's content column instead of spanning the whole content area like a separator.
- Active indicator moved from `::after` pseudo to the chip's own `border-bottom` so the underline overlaps the nav's `border-bottom` cleanly (the standard tab-into-content pattern).
- Inactive icons drop to `opacity: 0.75` and snap to full opacity on hover/active — gives the row a calmer rest state.
- Font weight bumped to 500, padding tightened to `10px 14px` to read as proper tabs rather than buttons.

### SW
- VERSION bumped `'v45'` → `'v46'`.

## [2.3.45] — 2026-05-02

### Changed — Settings tab-strip redesign
- Settings section nav redesigned from solid pill-chips to flat underlined tabs. The pill chips fought the muted cards below them; the tab-strip sits flat against the page and matches the existing `.tab-item` pattern used by Viewer media tabs and the Group settings modal.
- Active state is `var(--tg-blue)` text + 2 px underline (no heavy fill). Sticky bar carries a single bottom border that doubles as the inactive baseline. Mask-image edge fade dropped — overflow-scroll is silent on phones, and the row fits flush on tablet+.
- HTML markup unchanged; CSS-only redesign on `.settings-chip-nav` + `.settings-chip`.

### Changed — Sidebar groups header breathing room
- Toggle button padding tweaked to `pt-3 pb-1.5` (was `py-2`) so the "Downloaded Groups" heading sits with proper top breathing room and connects more snugly to the search row below.
- Search row padding upgraded `px-2 pb-2` → `px-3 pt-1 pb-3` so it aligns horizontally with the toggle and gets honest bottom space before the chat list begins.
- Search input grew `py-1.5` → `py-2` for a more comfortable tap target.
- Sticky header now carries a soft `border-tg-border/40` bottom edge so it visibly separates from the scrolling list once the user scrolls.

### SW
- VERSION bumped `'v44'` → `'v45'`.

## [2.3.44] — 2026-05-02

### Fixed — Light/dark theme contrast pass
- **`--tg-*` CSS variables are now actually defined.** Every `var(--tg-…)` consumer (`.engine-status-pill`, `.media-item`, `.sheet-card`, `.chat-row`, `.role-pill`, `.bottom-nav`, …) silently fell back to the dark hex on a light page. Fixed via a `:root` block plus `html.theme-light` re-definition; one source of truth, both themes paint right.
- **Brand status colours darkened in light theme** to clear WCAG AA on white surfaces — `tg-blue` `#2AABEE` → `#0E78C2` (2.84:1 → 4.93:1), `tg-green` → `#008A6E`, `tg-red` → `#B91C1C`, `tg-orange` → `#B8860B`. Affects primary buttons, FAB, settings-chip active, nav-badge, links, status pills, role pills, engine pill states.
- **`:focus-visible` keyboard ring restored** — global `button:focus, input:focus, …{ outline: none }` was eclipsing it, leaving every form element + button with no visible keyboard focus. Suppression now scoped to `:not(:focus-visible)` so mouse-clicks lose the ring but keyboards keep it.
- **Sidebar `.nav-item.active` actually renders.** App was toggling `.active` in JS but no CSS rule existed, so the active page was invisible in the sidebar. Now shows a 3 px blue accent bar + tinted background.
- **Engine pill pulse halo** uses higher alpha + theme-correct green in light mode (was `rgba(79,174,78,0.20)` — invisible on a near-white header).
- **Disabled buttons** (`.tg-btn:disabled`, `.tg-btn-secondary:disabled`) now visibly distinct: `opacity: 0.5 + saturate(0.55) + cursor: not-allowed`.
- **Selection-bar Select-all / Clear** gained an underline-on-hover affordance — the buttons read as buttons, not body copy.

### Fixed — Missing light-theme overrides
- Yellow alert family (`text-yellow-400`, `bg-yellow-500/10`, `border-yellow-500/20`).
- Red alpha variants `bg-red-500/{5,15,25,30}`, `bg-red-600`, `hover:bg-red-700`, `border-red-400/60`, `hover:text-red-400`.
- Brand-blue alphas beyond `/10`+`/20`: `bg-tg-blue/{15,25}`, `border-tg-blue/30`, `hover:bg-tg-blue/{20,25}`, `hover:bg-tg-{green,orange}/20`, `border-tg-{green,orange}/30`.
- `.tab-item` (Viewer + Settings tab strips), `.skeleton` shimmer (was a navy stripe on white), `.media-item .select-badge` (was white-on-white), `.unread-pill.muted`, `.bg-gray-500` status dots, `.hover:bg-white/10` patches inside themed surfaces.
- Status pills in chat rows recoloured per theme: green/orange/grey hard-coded for dark were illegible on light surfaces.

### Added
- `.tg-input::placeholder` colour rule covers BOTH themes — dark previously fell back to a UA default that was barely legible on the panel bg.

### SW
- VERSION bumped `'v43'` → `'v44'`.

## [2.3.43] — 2026-05-02

### Added — Sidebar groups: collapse + filter
- "Downloaded Groups" header is now a button — tap to collapse/expand the list. State persists in `localStorage` (`tgdl.sidebar.groups.collapsed`).
- New filter input below the header, sticky at the top of the sidebar scroll area so it stays reachable on long lists. DOM-only filter (`filterSidebarGroups`) — no re-render, doesn't fight the existing `_lastHtml` cache, and survives WS-driven re-renders via `_reapplySidebarFilter`.
- Footer stats compacted into one row (Disk + Files share a line with leading icons), giving the list more vertical real estate.

### Fixed — Video thumbnails on stripped ffmpeg builds
- `_generateVideoThumb` now picks its codec path at boot via `_ffmpegHasLibwebp()` (cached). When libwebp is present (default Docker image) it stays on the fast single-pass `-c:v libwebp` flow. When missing (stripped Alpine/musl ffmpeg, Windows static builds) it falls back to a JPEG → sharp WebP pipeline so video thumbs still generate. The retry-at-1s-then-0s pattern is preserved on both paths; tmp JPEG is always cleaned up.

### SW
- VERSION bumped `'v42'` → `'v43'`.

## [2.3.42] — 2026-05-02

### Fixed — Settings chip-nav: no-reload section routing
- Tapping a chip from inside the Settings page no longer re-runs `loadSettings()` + `initEngine()`. The `/settings/:section` route now bypasses the full `renderPage()` when `state.currentPage === 'settings'` and just smooth-scrolls to the target wrapper. Removes the visible flicker / "reload feel" introduced in v2.3.40 and stops the IntersectionObserver from landing on the wrong card mid-rebuild.
- Deep-link resolution now prefers `#settings-<anchor>` (unique by construction on the chip-nav wrappers) over `[data-settings-section]` (legacy attribute that also lived on inner cards).
- Active chip is set immediately on click — no waiting for the IntersectionObserver to catch up after smooth-scroll completes.
- Removed a duplicate `data-settings-section="appearance"` attribute from the Appearance card; the section wrapper is now the single source of truth for that anchor.

### SW
- VERSION bumped `'v41'` → `'v42'`.

## [2.3.41] — 2026-05-02

### Added
- **Forwarder destination resolution: 3-stage fallback.** `getInputEntity` → `getEntity` (dialog-cache rescan) → hand-rolled `Api.InputPeerChannel` / `InputPeerChat` from the canonical `-100…` layout. The last-resort branch logs a yellow warning so operators can spot it, and recommends opening the channel once on the configured account if sends still fail.
- **`destination: 'saved'`** now aliases `'me'` (Saved Messages), matching common Telegram-bot phrasing.
- **TG message-id in forward log** — successful auto-forward writes `(msg #<id>)` after the destination so the destination copy is traceable from the dashboard.
- **Backfill quick presets**: "Last 5" and "Last 10" added to the per-chat history modal alongside the existing 100 / 1k / 10k / All buttons. Grid is now `grid-cols-3 sm:grid-cols-6` so the row stays one-line on tablet+.
- **Groups: "Unmonitored" tab** — third tab next to "All" / "Monitored Only", filters dialogs to chats not in the monitored set (`!d.inConfig && !d.enabled`).
- **Viewer "Select all" button** in the floating selection bar — exposes the existing `Ctrl/⌘+A` shortcut as a tap target so mobile users get the same affordance. Single source of truth: shortcut + button both call `selectAllVisible()` from `gallery-select.js`.
- **`TGDL_PORT` env override** — `docker-compose.yml` now uses `${TGDL_PORT:-3000}:3000` so a port collision on the host doesn't require a `docker-compose.yml` edit. Documented in `.env.example`.

### Refactor
- `switchGroupsTab` collapsed from a per-button toggle ladder to a `tabs.forEach` loop — adding a future tab is now a one-line array push.
- `_autoEnableSelectMode` lifted from `setupGallerySelect`'s closure to module scope so the new exported `selectAllVisible()` can reuse it.

### SW
- VERSION bumped `'v40'` → `'v41'`.

## [2.3.40] — 2026-05-02

### Changed — Mobile UI polish + Settings restructure
- Bottom-nav 6 → 5 tabs. Engine tab replaced by a header `engine-status-pill` (taps to `#/settings/engine`; running/error/reconnecting via animated dot; queue+active badge preserved).
- Settings page reorganised from a flat 15-card stack into 5 sticky-chip-nav sections: System / Accounts / Downloads / Look & Feel / Privacy & Net. Active chip mirrors the section in view via IntersectionObserver. `#/settings/<section>` deep-links unchanged.
- Per-page accent — `#content-header` now carries a 2 px underline that swaps per top-level page (Library blue / Chats green / Backfill orange / Queue cyan / Settings blue), driven by `body[data-page]`.

### Responsive + a11y
- Sidebar clamps to `min(85vw, 18rem)` so a 320 px phone always leaves a tap-out gap.
- Engine status grid `grid-cols-2 sm:grid-cols-4` (single row on tablet+, 2×2 on phone).
- View-mode menu clamps to viewport (`max-width: min(240px, calc(100vw - 24px))`).
- Header gains `pt-safe` + `@supports` height bump for notched displays.
- Bottom-nav badge offset `right: calc(50% - 1ch)` — tracks the icon regardless of font-size tier.
- Chip-nav is `role="tablist"`, sections are `role="tabpanel" aria-labelledby`. Engine pill `aria-label` reflects state via `header.engine_state`.

### Performance
- `.media-item` gains `aspect-ratio: 1 / 1`, `content-visibility: auto`, `contain-intrinsic-size: auto 200px`, panel-coloured skeleton — kills load-time layout shift and skips offscreen tiles natively.
- Image fade trimmed `0.3s → 0.18s`. Sheet transition `220ms → 180ms`; `will-change: transform` only while open.

### i18n
- 7 new keys in en.json + th.json: `settings.section.{system,accounts,downloads,appearance,network}`, `header.engine`, `header.engine_state`.

### SW
- VERSION bumped `'v39'` → `'v40'`.

## [2.3.39] — 2026-04-30

### Fixed — iOS double-tap zoom
- `body { touch-action: manipulation }` disables the double-tap-to-zoom gesture across the whole app. The HTML viewport's `user-scalable=no` is intentionally ignored on iOS 10+, so `touch-action` is the only reliable way to silence it. Pinch-zoom is preserved; per-element overrides (`#image-container`, `.lasso-active`) keep their custom touch handling.

### SW
- VERSION bumped `'v38'` → `'v39'`.

## [2.3.38] — 2026-04-30

### Added — Gallery picker: mobile gestures
- **Touch long-press** → enter select-mode + toggle (with `navigator.vibrate(10)` haptic when supported).
- **Drag after long-press** → continue selecting (Android Material pattern). Each tile the finger crosses is added once.
- **Two-finger drag** → lasso (iOS Photos pattern). One-finger drag is reserved for page scroll.
- Pinch-to-zoom cancels the in-progress long-press cleanly so it never trips a select.
- Long-press logic consolidated into `gallery-select.js`; the duplicate handler in `setupGalleryGestures` is gone.

### Docs
- README updated with the new touch gesture matrix.

### SW
- VERSION bumped `'v37'` → `'v38'`.

## [2.3.37] — 2026-04-30

### Docs
- README, `docs/API.md`, `docs/ARCHITECTURE.md`, `docs/DEPLOY.md`, `docs/TROUBLESHOOTING.md` brought current with the v2.3.x feature set: guest role, share-links, dedup, thumbnails, NSFW review tool, auto-update, smart-resume backfill, gallery gestures, view-mode picker.
- New WebSocket event matrix in `docs/API.md`.
- New SPA + backend module index in `docs/ARCHITECTURE.md`.
- New auto-update + ffmpeg + thumbnail concurrency env vars documented in `docs/DEPLOY.md`.

### SW
- VERSION bumped `'v36'` → `'v37'`.

## [2.3.36] — 2026-04-30

### Added — Gallery picker: desktop-grade gestures
- **Drag-to-select (lasso)** — rubber-band rectangle selects every overlapping tile.
- **Ctrl / Cmd + click** — toggle one tile, auto-enables select mode.
- **Shift + click** — range-select from the last anchor to here.
- **Ctrl / Cmd + A** — select all visible tiles.
- **Esc** — exit select mode + clear.
- **Delete / Backspace** — bulk-delete the current selection.
- All updates are in-place — toggling `.is-selected` on the matching tile, no full grid re-render. Lasso stays smooth on 1000-tile galleries.
- Long-press on touch (existing) still works.

### SW
- VERSION bumped `'v35'` → `'v36'`.

## [2.3.35] — 2026-04-30

### Changed — View modes: polished List + dropdown picker
- **List mode** redesigned — proper grid columns (thumb · name+group · size · date · open), hover row highlight, divider between rows, responsive (collapses to thumb+name+open on mobile).
- **Dropdown picker** replaces the cycle button — Grid / Compact / List shown together with active checkmark. No more clicking through to find the mode you want.
- Tile markup unified across modes; switching is pure CSS (instant, no re-render, no scroll drift).

### SW
- VERSION bumped `'v34'` → `'v35'`.

## [2.3.34] — 2026-04-30

### Changed — Backfill: smart resume + auto-spawn
- **Smart resume** — `iterMessages` now uses `maxId: minMessageId - 1` (or `minId: maxMessageId + 1` for catch-up) instead of walking every message from newest. Resuming a partially-completed backfill is ~80-90% faster.
- **Per-group lock** — second click on Backfill while one is running returns 409 with `code: 'ALREADY_RUNNING'` instead of spawning a duplicate iterator.
- **Auto-backfill on first add** — enabling a brand-new group with zero rows in `downloads` triggers a background backfill of the last N messages (default 100, configurable, 0 = disabled).
- **Auto catch-up after restart** — monitor's boot-time top-message check now spawns a `catch-up` backfill if the gap to the last stored row exceeds the configured threshold.
- **3 new history modes** surfaced in WS payloads + UI: `pull-older` / `catch-up` / `rescan`.

### Added — Auto-NSFW on download (if enabled)
- Every successful download fires `pregenerateNsfw(id)` alongside `pregenerateThumb(id)` — newly-arrived photos get classified in the background, no need to wait for the next batch scan. No-op when `advanced.nsfw.enabled` is false.

### Config (no hardcode)
- New `advanced.history.{ autoFirstBackfill, autoFirstLimit, autoCatchUp, autoCatchUpThreshold, batchInsertSize, batchInsertMaxAgeMs }`. All clamped server-side; defaults preserve current behavior.
- New Settings → Advanced rows for the auto-backfill knobs.

### SW
- VERSION bumped `'v33'` → `'v34'`.

## [2.3.33] — 2026-04-30

### Added — NSFW review tool (Phase 1: photos)
- Maintenance → "Scan images for NSFW (18+)" — classifies every photo locally via `@huggingface/transformers` (WASM, runs on Win / macOS / glibc-Linux / Alpine / ARM identically).
- Surfaces photos the classifier scored as **NOT 18+** (deletion candidates for a curated 18+ library) in a paginated review sheet — tick + bulk delete with confirm.
- Per-row "Mark as 18+" whitelists genuine 18+ false-negatives so future scans skip them.
- Background scan with WS progress + browser notification on completion. Cancel any time.
- Opt-in via Settings → Advanced → NSFW review tool. Threshold + concurrency + model id all config-driven (no hardcoded values). Model downloads once to `data/models/`.
- Config namespace: `advanced.nsfw.{ enabled, model, threshold, concurrency, batchSize, fileTypes, cacheDir }`.
- DB columns added (idempotent migration): `nsfw_score`, `nsfw_checked_at`, `nsfw_whitelist`. Indexes for unscanned-row scan and review-sort queries.

### SW
- VERSION bumped `'v32'` → `'v33'`.

## [2.3.32] — 2026-04-30

### Changed — Media gallery: smooth on big libraries
- Infinite-scroll page-2+ loads now append only the new tiles (`insertAdjacentHTML`) instead of re-rendering the whole grid. O(N_new) per scroll page, not O(N_total).
- WS `file_deleted` removes the single matching tile from the DOM in place — no full re-render.
- Click handling switched to event delegation; per-tile listeners gone.
- Search uses AbortController + sequence tag — fast typing cancels in-flight requests, no out-of-order race. Debounce 250 ms → 200 ms.

### SW
- VERSION bumped `'v31'` → `'v32'`.

## [2.3.31] — 2026-04-30

### Changed — Queue page: gradual load + in-place progress patches
- Append-only rendering: 50 rows on first paint, 50 more appended via IntersectionObserver as you scroll.
- Live progress events patch the matching row in place — no full re-render per WS tick.
- Search input debounced 120 ms; filter / sort / search reset scroll to top.
- Replaces the prior absolute-positioning virtualiser; smoother on large queues.

### Removed — Live downloads list from the Engine card
- The per-row live list duplicated the Queue page; replaced with a "View full queue" link.
- Engine card now focuses on monitor lifecycle + headline counters.

### SW
- VERSION bumped `'v30'` → `'v31'`.

## [2.3.30] — 2026-04-30

### Added — One-click in-dashboard auto-update (Docker)

A new **Install update** button in Settings → Maintenance (and on the status-bar update pill) pulls the latest container image and recreates the running container in place — same effect as `docker compose pull && docker compose up -d` but triggered from the UI. The data volume, config, and Telegram sessions are preserved verbatim; the SQLite database is snapshotted to `data/backups/` before the swap.

#### Security model — dashboard never touches `/var/run/docker.sock`

The web process intentionally does not get the Docker socket. Instead, the swap is performed by an opt-in `containrrr/watchtower:1.7.1` sidecar that:

- Has a **read-only** mount of `/var/run/docker.sock`.
- Runs with `WATCHTOWER_LABEL_ENABLE=true`, scoping operations to ONLY the container carrying the `com.centurylinklabs.watchtower.enable=true` label (added to `telegram-downloader` in `docker-compose.yml`). Even if compromised, watchtower cannot touch unrelated apps on the same host.
- Exposes its HTTP API behind a bearer token (`WATCHTOWER_HTTP_API_TOKEN`) that lives in `.env` and never enters `config.json`.

A hypothetical RCE in the dashboard cannot escalate to host root because the dashboard never sees the socket — it can only POST to watchtower's `/v1/update`, which is bounded to "pull and recreate the labeled container".

#### Data preservation

- The downloads volume (`./data:/app/data`) is bind-mounted; container recreation never touches it.
- `data/config.json`, `data/web-sessions.json`, `data/sessions/*.enc`, and `data/db.sqlite` all live under that mount.
- Before triggering watchtower the server runs `PRAGMA wal_checkpoint(TRUNCATE)` and copies the DB to `data/backups/db-pre-update-<utc-stamp>.sqlite` (most-recent 5 snapshots kept).
- Schema migrations (`CREATE TABLE IF NOT EXISTS`, `ALTER TABLE ADD COLUMN`) in `core/db.js` are idempotent and forward-compatible — older databases are upgraded transparently on first boot of the new image.

#### Setup (opt-in)

Existing installs continue to work unchanged. To enable the button:

1. Generate a token: `openssl rand -hex 32`.
2. Put it in `.env` next to `docker-compose.yml`:

   ```
   WATCHTOWER_HTTP_API_TOKEN=<hex>
   ```

3. Boot with the new profile:

   ```
   docker compose --profile auto-update up -d
   ```

Without the token (or without the profile) the dashboard renders an explanatory tooltip and falls back to linking the GitHub release page.

#### UI

- **Status-bar update pill** — clicking it now opens a chooser sheet with two actions: **Install vX.Y.Z** (one-click swap) and **View release notes** (GitHub).
- **Settings → Maintenance → Install update** — same chooser, plus a status line showing whether auto-update is ready, requires the profile, or is in standalone mode.
- **Full-screen "Updating…" overlay** appears the moment the swap is initiated, so the operator knows the imminent disconnect is intentional.
- **Auto-reconnect + auto-reload** — the SPA's existing WS reconnect logic re-establishes the connection once the new container's healthcheck passes; a version-change check then reloads the page so the new SPA bundle is live.

#### New endpoints

- `GET /api/update/status` — capability probe (`{ available, inDocker, watchtowerConfigured }`). Drives the disabled/help states in the UI.
- `POST /api/update` (admin-only) — snapshots the DB, calls watchtower, broadcasts `update_started` over WS, returns 200 with the snapshot path. Returns 503 with `code: 'AUTO_UPDATE_UNAVAILABLE'` and an actionable message when the sidecar isn't reachable.

#### Files

- `src/core/updater.js` — capability probe + DB snapshot + watchtower client.
- `docker-compose.yml` — opt-in `watchtower` service under the `auto-update` profile, with the label allowlist + HTTP API enabled.
- `.env.example` — new file documenting `WATCHTOWER_HTTP_API_TOKEN` (gitignored via existing `.env*` rule).

### SW
- VERSION bumped `'v29'` → `'v30'`.

## [2.3.29] — 2026-04-30

### Added — Server-side WebP thumbnails for the gallery

The gallery used to load full-size source files into every grid tile (or skip the preview entirely on mobile video). It now serves compact, server-generated WebP thumbnails — far smaller transfers, no decoder pressure on the client, and previews work consistently across image, video, and audio-with-cover-art on every viewport.

- **`src/core/thumbs.js`** — single helper exposing `getOrCreateThumb(id, w)`.
  - Image source → sharp resize → WebP (quality 70, effort 6). Honors EXIF orientation.
  - Video source → ffmpeg seeks 1 s in, scales + encodes to WebP in a **single pass** (no intermediate JPEG → sharp transcode), reading nothing past the first keyframe. ~10× faster than grab-then-resize.
  - Audio source → extracts the embedded cover-art (`attached_pic` stream) when present.
  - Cache lives at `data/thumbs/<sha-of-id+w>.webp`. Atomic publish via `.tmp → final` rename — a crash mid-write never produces a poisoned cache hit.
- **`GET /api/thumbs/:id?w=240`** (auth-gated, allowed for guest sessions) — cache-first, sends `Cache-Control: public, max-age=86400, immutable` + `Last-Modified` so the browser HTTP cache absorbs subsequent grid scrolls. Width snaps to `[120, 200, 240, 320, 480]` so a hostile caller can't fork a generation per pixel.
- **Concurrency**: image jobs run 8 in parallel (sharp is libvips C, RAM-bound); video jobs run 3 in parallel (ffmpeg pins a CPU core). Both env-overridable. In-flight de-duplication collapses 50 simultaneous requests for the same `(id, w)` into a single generation, so a fast scroll never spawns a job storm.
- **Auto-generation on download** — `pregenerateThumb(id)` fires from `registerDownload` after every successful insert (background, non-blocking, queues behind the same per-kind semaphores). The first gallery scroll already finds the WebP in cache.
- **Cache invalidation** — single-file delete, bulk-delete, and dedup-delete all call `purgeThumbsForDownload(id)` so a stale thumb never keeps serving bytes after the source file is gone.
- **Maintenance UI**:
  - **Build thumbnails for older files** — sweeps every download row that lacks a default-width thumb and queues generation. Honours the per-kind concurrency caps; broadcasts `thumbs_progress` over WS for a determinate progress bar. Single in-flight guard.
  - **Wipe cache** (refresh icon next to Build) — drops every cached WebP. Useful after a quality tweak or corruption scare; on-demand generation refills the cache on the next scroll.
  - Cache stat line ("N cached, X MB · ffmpeg unavailable — image-only" when applicable) sits under the row.

### Cross-platform install — no setup required

Out-of-the-box on every supported platform:

- **Standalone Win / macOS / glibc-Linux** — `npm install` pulls `sharp` (musl + glibc prebuilts) plus the optional `@ffmpeg-installer/ffmpeg` (bundles a static binary per platform). Zero manual setup.
- **Docker (alpine/musl)** — Dockerfile now `apk add --no-cache ffmpeg` so the system binary is on PATH. The npm `@ffmpeg-installer/ffmpeg` is moved to `optionalDependencies` so its glibc-only postinstall never fails the alpine `npm ci`.
- **Resolver order** — `process.env.FFMPEG_PATH` → `/usr/bin/ffmpeg` → `/usr/local/bin/ffmpeg` → `@ffmpeg-installer/ffmpeg` → bare `ffmpeg`. All exposed via `hasFfmpeg()` so the `/api/maintenance/thumbs/stats` payload tells the UI when video / audio-cover thumbs are unavailable on this host.

### Frontend

- Gallery tiles for images and videos render `<img loading="lazy" decoding="async" src="/api/thumbs/<id>?w=…">`. Mobile and desktop share the same code path — no more "blank black tile" on iOS Safari for video posters.
- Dedup-sheet preview thumbnails switched from `/files/<path>?inline=1` (full file) to `/api/thumbs/<id>?w=120` (~5-15 KB).
- SW bypass for `/api/thumbs/` so the SW cache doesn't balloon for libraries with thousands of tiles; the browser HTTP cache + `immutable` Cache-Control handles repeat fetches efficiently.

### CPU/GPU note

All generation is CPU-side (sharp via libvips, ffmpeg via libwebp). No GPU acceleration — keeps the deployment story zero-config across every host.

### SW
- VERSION bumped `'v28'` → `'v29'`.

## [2.3.28] — 2026-04-30

### Changed — Share-link limits and history retention are now config-driven
Removed the hardcoded TTL bounds, rate-limit thresholds, and history retention window introduced in earlier 2.3.x releases. Operators can now tune these via `config.advanced` without recompiling.

- **`advanced.share`** (new namespace) — `ttlMinSec`, `ttlMaxSec`, `ttlDefaultSec`, `rateLimitWindowMs`, `rateLimitMax`. Defaults preserve the previous behavior (60s / 90d / 7d / 60s / 60). Each field is clamped on save and applied immediately on `config_updated` (no restart). The share-link rate-limit middleware reads the current values per-request via function-form `windowMs` / `limit`.
- **`advanced.history.retentionDays`** (new) — was hardcoded to 30; now configurable, range 1-3650. Resolved at every read of the on-disk job list so a save takes effect on the next prune.
- `share.js` exports `applyShareLimits()` and `getShareLimits()`; the original `TTL_*_SEC` constants stay exported as `*_DEFAULT` aliases for callers (and the test suite) that want the spec values.

### Tests
6 new tests covering `applyShareLimits` / `getShareLimits` (default revert, range clamping, inverted-bounds rejection, 10-year ceiling cap, NEVER sentinel preserved). Full suite: 99 / 99 passing.

### SW
- VERSION bumped `'v27'` → `'v28'`.

## [2.3.27] — 2026-04-30

### Added — Token-based shareable media links
Admins can mint signed share-URLs that let a non-user (e.g. a friend) stream or download a single media file without logging into the dashboard.

- **HMAC-SHA256 signed URLs** — `/share/<linkId>?exp=<epoch>&sig=<43-char-base64url>`. The sig binds `linkId|exp` so flipping either invalidates it. Verified with `crypto.timingSafeEqual` (length-checked first to avoid early-return timing leaks).
- **Per-server secret** in `config.web.shareSecret` — 32 random bytes, lazy-generated on first boot, persisted via the existing atomic config writer. Rotating it invalidates every outstanding link.
- **`share_links` table** is the source of truth for revocation + audit (`access_count`, `last_accessed_at`, optional `label`). FK `ON DELETE CASCADE` on `download_id` so deleting/purging a file kills every outstanding link automatically. `PRAGMA foreign_keys = ON` set per-connection for the cascade to fire.
- **Public `GET /share/:linkId`** — registered BEFORE `checkAuth` and added to `PUBLIC_PATH_PREFIXES`. Three independent gates: rate limiter (60/min/IP), HMAC verify, then DB row check (revoked/expired). All failure modes return 401 with a body code (`bad_sig` / `revoked` / `expired`) so an external scanner can't enumerate which links exist. Hands off to `safeResolveDownload` + `res.sendFile` so **Range requests work** end-to-end (videos can be scrubbed). `Cache-Control: no-store` + `X-Frame-Options: DENY` + `Referrer-Policy: no-referrer`.
- **Admin API `/api/share/links*`** (admin-only via the chokepoint added in v2.3.26):
  - `POST /api/share/links` — body `{ downloadId, ttlSeconds?, label? }` → returns `{ url, expiresAt, id }`. TTL clamped to `[60s, 90 days]`. **`ttlSeconds: 0` = "never expires"** — sentinel honored end-to-end (DB stores `expires_at = 0`, verifier skips the time gate, frontend renders "Never expires").
  - `GET /api/share/links?downloadId=…` — list links for one file (Share sheet) or all (Maintenance sheet).
  - `DELETE /api/share/links/:id` — revoke. Idempotent.
- **UI: Share button in viewer modal** (next to Delete/Download, marked `data-admin-only`). Opens a sheet with TTL radio (1h / 24h / 7d / 30d / 90d / Never), optional label, "Create share link" button (auto-copies on success), and a list of existing links with per-row Copy / Revoke + access counter.
- **UI: Maintenance → Active share links** sheet — search across filename / group / label, "Active only" toggle, per-row Copy / Revoke. Single source of truth for the admin's outstanding link inventory.
- **Service Worker bypass** for `/share/*` — never cache, so a revoked link can't keep serving from the SW.

### Added — Download-time deduplication (no-duplicate writes)
The downloader now hashes every file the moment it lands on disk and folds duplicates into the existing copy.

- **`src/core/checksum.js`** — single canonical `sha256OfFile(absPath)` helper. Every code path that hashes media (the post-write check in `downloader.js`, the on-demand catch-up scan in `dedup.js`, any future verification flow) imports this one function. Same algorithm (SHA-256), same encoding (lowercase hex, 64 chars), same streaming read strategy. `dedup.js`'s previous local `hashFile` is now a thin alias.
- **Downloader** computes the SHA-256 right after the atomic `.part → final` rename, then queries the DB for an existing row with the same `file_hash` AND `file_size`. If one exists AND its file is still present on disk:
  - The new copy is `unlink`ed.
  - The new DB row is inserted with `file_path` pointing at the existing file (so the gallery shows the file in this group too without storing duplicate bytes).
  - `incrementDiskUsage(0)` — disk-rotator quota stays accurate.
  - `download_complete` event carries `deduped: true` for monitor logs.
- Hash failures (rare — race with sweepers) fall through and store the row normally; the existing on-demand `dedup` scan picks them up later.

### Tests
21 new tests in `tests/share.test.js`: secret bootstrap (generation / regeneration / fingerprint), sign / verify round-trip with tamper rejection (linkId, exp, sig), base64url shape, secret-rotation invalidates, TTL clamp (defaults / floor / ceiling / NEVER sentinel / null vs 0 distinction), URL builder, sig-masking helper. Full suite: 93 / 93 passing.

### SW
- VERSION bumped `'v26'` → `'v27'`.

## [2.3.26] — 2026-04-30

### Added — Guest role (read-only viewer alongside admin)
The dashboard now supports an opt-in **read-only "guest" role** alongside the admin password. Guests can browse media and watch videos but cannot delete files, change settings, or manage Telegram accounts. Their video player preferences (autoplay/volume/etc.) save to localStorage and are independent from admin's.

- **`config.web.guestPasswordHash` + `config.web.guestEnabled`** — new optional config keys. If unset the dashboard behaves exactly as before.
- **Sessions carry a role** — `data/web-sessions.json` records now include `role: 'admin' | 'guest'`. Legacy sessions (no role field) default to admin; no forced re-login on upgrade.
- **Default-deny `/api` chokepoint for guests** — a single middleware after `checkAuth` consults an explicit allowlist (`GET /api/downloads*`, `GET /api/stats`, `GET /api/groups` (read), `GET /api/queue/snapshot`, `GET /api/monitor/status`, `GET /api/history*`, `POST /api/logout`). Anything not on the list returns `403 {adminRequired:true}`. New mutation routes are admin-gated for free.
- **`POST /api/auth/guest-password`** (admin-only) — set/enable/disable/clear the guest password from Settings → Dashboard Security. Rejects equality with the admin password (would render the guest role unreachable). Disabling or clearing the password also revokes every active guest session immediately.
- **SPA: `body[data-role]` CSS gate.** Every admin-only DOM node carries `data-admin-only`; a single CSS rule hides them when `state.role === 'guest'`. Sidebar nav (Backfill/Stories/Account add), Settings sections (everything except Video Player + Appearance), gallery delete buttons, queue mutation buttons — all gone for guests in one pass.
- **SPA router** redirects guest sessions away from `#/groups`, `#/backfill`, `#/queue`, `#/engine`, `#/stories`, `#/account/add`, and any `#/settings/<section>` other than `video-player` / `appearance` to `#/viewer`.
- **Header role pill** ("Guest") so the user always knows which role is active.
- **`api.js` 403 interceptor** toasts `errors.admin_only` for the rare race where a stale guest tab fires an admin call.

### Added — Recent backfills: per-row delete + Clear all
The Recent backfills list (last 30 days) was display-only; long lists could not be tidied up.

- **`DELETE /api/history/:jobId`** — drops one finished entry from the in-memory map + on-disk `history-jobs.json`. Refuses to delete a running job (cancel first).
- **`DELETE /api/history`** — clear every finished entry in one call. Running jobs are preserved.
- **Per-row × button** + **Clear all** on Backfill → Recent. Cross-tab via WS `history_deleted` / `history_cleared` so other open tabs drop the row in real time.

### Added — Checksum-based duplicate finder (Maintenance)
The `downloads.file_hash` column has been in the schema since v2 but was never populated. Maintenance now exposes a one-shot scan that hashes every file, groups byte-identical copies, and lets the admin pick which to keep.

- **New `src/core/dedup.js`** — `findDuplicates()` walks every row missing `file_hash`, streams SHA-256 over the file, writes the digest back, then GROUPs BY hash for sets where COUNT > 1. First scan is O(bytes-on-disk); subsequent scans are nearly free.
- **`POST /api/maintenance/dedup/scan`** — runs the catch-up + grouping. Broadcasts `dedup_progress` over WS for a determinate progress bar. Single in-flight guard: a second concurrent scan returns 409.
- **`POST /api/maintenance/dedup/delete`** — body `{ ids: [...] }`. Deletes the selected files from disk AND drops their DB rows in one transactional sweep. Reports `{ removed, freedBytes, missingFiles }`.
- **Maintenance UI** — new **Find duplicate files** button. Scans, then opens a sheet with every duplicate set: thumbnails, filenames, group, date, file URL preview link. Default selection deletes all but the **oldest** copy in each set; per-set **Keep oldest / Keep newest** shortcuts; per-row checkbox flips. Bottom of the sheet shows live "N selected · X MB will be freed" totals + an explicit destructive confirm before deletion.

### Changed — Mobile gallery: smooth + working video previews

- **`FILES_PER_PAGE` is now viewport-aware** — desktop stays at 100; mobile (`max-width: 768px`) drops to 50, matching the lower tile-per-row count so DOM size scales with screen size.
- **Mobile video tiles use a poster-only render** — `<video preload="none">` is unreliable on mobile Safari (often paints a blank black tile) and high-memory across a 50-tile grid even when it works. Mobile now renders an icon + play badge inside a subtle gradient instead. Tap still opens the full viewer with the real `<video>`. Desktop keeps the existing lazy `<video>` for hover scrub.
- `<img>` tiles gained `loading="lazy"` to avoid an iOS over-eager prefetch when the user scrolls fast.

### Tests
- 8 new tests in `tests/web-auth.test.js` covering the role-aware `loginVerify`, `isGuestEnabled`, `issueSession({ role })`, and `revokeAllGuestSessions`.

### SW
- VERSION bumped `'v25'` → `'v26'`.

## [2.3.25] — 2026-04-28

### Changed — backpressure abort window 5 min → 15 min
The history-backfill backpressure was aborting jobs whose pending queue sat just barely above the cap (e.g. 513 vs 500), even when the downloader was healthy.

Why it fired: a single bad-luck job that hits FloodWait every retry can stall for `MAX_FLOOD_RETRIES × delay` = 8 × 60 s = **8 min** before the downloader gives up and emits an `error` event. The backfill abort at 5 min therefore guaranteed a kill in this scenario, even though the downloader was healthy and would have recovered.

- **Default `backpressureMaxWaitMs`** bumped 5 min → **15 min** in both `history.js` (inline fallback) + `settings.js` (Advanced default) + `server.js` (config validator default). Existing user configs that have an explicit value keep theirs unchanged.
- **New `stalled` event** emitted by the history runner at the half-way mark (7.5 min by default). Carries `{ pending, cap, stallSeconds }`. The runtime forwards it for the SPA to render a "stalled, still trying…" hint without dropping the job.

### SW
- VERSION bumped `'v24'` → `'v25'`.

## [2.3.24] — 2026-04-28

### Changed — gallery feels smooth
- **Pre-fetch the next page from 1200 px away.** The IntersectionObserver on `#load-more-sentinel` now uses `rootMargin: '1200px 0px 1200px 0px'`, so the next batch is requested while the user is still ~1200 px from the bottom of the current one. Combined with the bigger page size below, the visible scroll-stutter on a long gallery should be gone.
- **`FILES_PER_PAGE: 50 → 100`.** Half the round trips for the same scroll distance.

### Changed — `/api/monitor/status` and `/api/stats` now WS-push
The 30 s + 60 s safety polls in `monitor-status.js` and `statusbar.js` are replaced with WebSocket broadcasts:

- **Server**: `_pushMonitorStatus()` broadcasts `monitor_status_push` every 3 s with the full `/api/monitor/status` snapshot. `_pushStats()` broadcasts `stats_push` every 30 s with the full `/api/stats` payload. Both skip the build entirely when no WebSocket clients are connected, and coalesce overlapping async builds via an in-flight flag. The single GET endpoints stay on for the SPA's first paint + a manual refresh.
- **SPA `monitor-status.js`**: dropped the 30 s `setInterval`, the visibilitychange-driven catch-up, and the timer machinery. One HTTP fetch on the first subscriber so the bar isn't blank for 3 s, then rides the WS push for the rest of the session. Re-fetches once on every WS reconnect (`__ws_open`) to fill the gap a disconnect window left.
- **SPA `statusbar.js`**: dropped the 60 s stats poll. Listens for `stats_push` and applies the payload directly. Mutation events (`download_complete` / `file_deleted` / `bulk_delete` / `purge_all` / `group_purged`) still trigger an immediate refetch so the user sees their own delete / new download instantly, ahead of the next 30-second push.

Net effect: on an idle dashboard with WS connected, server-side load + client-side wakeups for these two endpoints drop from ~3 calls/min to **0**.

### SW
- VERSION bumped `'v23'` → `'v24'`.

## [2.3.23] — 2026-04-28

### Fixed — hotfix for v2.3.22 regression
- **Infinite recursion → "Maximum call stack size exceeded"** the moment the user clicked any sidebar nav. v2.3.22 added `navigateTo('viewer')` inside `showAllMedia()` to fix the "click does nothing on Settings page" bug. But `renderPage('viewer')` was *already* the caller of `showAllMedia()`, so the chain became: sidebar click → `showAllMedia` → `navigateTo` → `renderPage('viewer')` → `showAllMedia` → `navigateTo` → … → stack overflow → crash loop in the SPA. Guarded the navigation with `if (state.currentPage !== 'viewer') { navigateTo('viewer'); return; }` so renderPage re-enters the function exactly once with the page already visible, and never fires the loop.

### Changed
- **SW VERSION** bumped `'v22'` → `'v23'`.

## [2.3.22] — 2026-04-28

### Fixed
- **Clicking "All Media" did nothing visible** when the user was on Settings / Engine / Queue / Backfill. `showAllMedia()` reset state and started the fetch but never called `navigateTo('viewer')`, so the response loaded into a hidden DOM and the user saw no change. `openGroup()` already navigates correctly; brought `showAllMedia()` in line.
- **Header avatar lingered on the previous group's photo** after switching to All Media. `updateHeaderAvatar()` now treats `groupId == null` as "non-group view" and renders a generic gallery glyph instead of leaving the previous chat's avatar floating in the header. `showAllMedia()` calls `updateHeaderAvatar(null, null)` so the swap happens the moment you click.

### Changed
- **SW VERSION** bumped `'v21'` → `'v22'`.

## [2.3.21] — 2026-04-28

### Fixed
- **Queue page extremely laggy + 404 spam in console.** Two related causes:
  - Video rows rendered `<video preload="metadata" src="/files/…">` for every visible done item; Chromium pulls ~256 KB of MP4 header per row on every render, re-fired on every scroll → smoking-hot CPU + network and the "queue โครตหน่วง" report.
  - Image rows rendered `<img src="/files/…">` even for files that had been rotated / deleted / never fully written → 404 console spam.
  - **Fix**: dropped the per-row thumbnails entirely. Each row now shows a tinted icon placeholder coloured by media type (blue for image, white-on-black for video, orange for audio, grey for everything else). Click-to-view still opens the actual file in the in-app viewer when the row is `done`. Zero network round-trips, zero 404 risk.

### Added
- **Max Download Speed: free-form input.** The hard-coded 5-option dropdown (Unlimited / 1 / 5 / 10 / 20 MB/s) is now a numeric input + KB/s / MB/s / GB/s unit picker. Empty value = unlimited; any number resolves to bytes on save. The label above the input mirrors the current value live.

### Changed
- **Default Volume slider** — step `5` → `1` for fine control, label + value live on one balanced row above the bar (was label-above + value-below). Picks up the branded `.tg-range` thumb so it matches the player's volume slider.

### SW
- VERSION bumped `'v20'` → `'v21'`.

## [2.3.20] — 2026-04-28

### Fixed
- **Status-bar disk usage was still nonsense after v2.3.19** ("Disk: 1.03 MB" with 8 786 files) because the DB rows themselves carried `file_size = 0 / NULL` from older downloader versions that didn't always stat after rename. The integrity sweep now **backfills the correct on-disk size** every time it walks a row whose stored `file_size` doesn't match the actual `fs.stat().size`. Result: after one boot-sweep pass (≈30 s after start, then every `intervalMin` minutes), the status-bar disk number reflects reality. The sweep also now tolerates the legacy `data/downloads/` prefix in `file_path` (same fix v2.3.19 applied to `safeResolveDownload()`), so rows that were previously skipped as "outside downloads dir" will now stat + heal cleanly.
- **Manual `Verify files on disk`** in Settings → Maintenance now reports `sizeFixed` alongside `pruned`, so you can see how many DB rows had their byte-count repaired.

### Changed
- **SW VERSION** bumped `'v19'` → `'v20'`.

## [2.3.19] — 2026-04-28

### Fixed
- **Queue thumbnail / "click to view" 404'd for every finished item.** Root cause: `downloader.js`'s `buildPath()` defaults to `'./data/downloads'` (relative), so `writtenPath` (and the `complete` event payload's `filePath`) is a relative string like `data/downloads/<group>/images/<file>`. v2.3.6's stripper only handled the absolute form (`/app/data/downloads/<…>`); when the input was relative-with-prefix it slipped through unchanged → SPA built `/files/data/downloads/<…>` → `safeResolveDownload()` joined to `DOWNLOADS_DIR` a second time → 404. Two-part fix:
  - `pushQueueHistory()` now walks **three** forms (absolute under `DOWNLOADS_DIR` / relative `./data/downloads/` / relative `data/downloads/`) and strips whichever it sees, so new entries persist the canonical `<group>/<type>/<file>` form.
  - `safeResolveDownload()` is now **lenient on the legacy prefix** — it strips any leading `data/downloads/` (and `data\downloads\` on Windows) before joining to `DOWNLOADS_DIR`, so existing queue-history entries + DB rows from before this release also resolve correctly.
- **All Media: some tiles 404 / "click open viewer" failed for some files.** Same root cause — DB rows from before the path-stripping fix carried the legacy prefix. The `safeResolveDownload()` change above fixes those too without a DB rewrite.
- **Status-bar disk usage showed nonsensical values** (e.g. `930.54 KB` with 8 784 files). The endpoint was reading from `data/disk_usage.json` — a cache that older downloader versions wrote sparingly and never invalidated when the DB was purged + repopulated. Switched to the live `SUM(file_size)` from the DB (`getDbStats().totalSize`); falls back to the JSON cache only when the DB sum is zero.

### Changed
- **SW VERSION** bumped `'v18'` → `'v19'`.

## [2.3.18] — 2026-04-28

### Added — `?v=` cache-busting on JS / locale assets
- **HTML rewrite**: `<script src="/js/...">`, `<link href="/locales/...">`, etc., are post-processed before the SPA HTML is served, appending `?v=<APP_VERSION>` to every internal `js/` or `locales/` URL.
- **JS rewrite**: every relative `import './X.js'` (and `import('./X.js')`, `import './X.js'`) inside the served JS modules is rewritten to carry the same `?v=` so the child URL inherits the cache-bust and the browser HTTP cache can't stale-serve a single transitive module while the rest of the bundle is fresh.
- **Cache-Control upgrade**: any `/js/*.js` or `/locales/*.json` request that arrives with a `?v=` query string now returns `Cache-Control: public, max-age=31536000, immutable`. Bare requests (no `?v=`) keep the conservative 1 h fallback so a curl / direct fetch still revalidates.
- **In-memory rewrite cache** so the regex runs once per file per process lifetime; a server restart re-reads (which is exactly what we want after `docker compose pull`).

The combined effect: a fresh release flips every internal asset URL automatically (no manual filename hashing, no build step), the browser HTTP cache treats it as a different resource, and the SW cache-first path naturally fetches the new bytes too.

### Changed
- **SW VERSION** bumped `'v17'` → `'v18'`.

## [2.3.17] — 2026-04-28

### Removed
- **Help paragraph under the Font picker.** The text was stuck at "All ten options support Thai" since v2.3.14, never updated when v2.3.15 added the 10 Latin-only fonts (and would have grown stale again next time the registry expands). Removed entirely — the picker is self-explanatory because the `<optgroup>` labels already say "Thai-capable", "Latin (Thai falls back)", and "No webfont".
- Dropped i18n keys `settings.font_help` (en + th). 637 → **636 keys total** (parity preserved).

### Changed
- **SW VERSION** bumped `'v16'` → `'v17'`.

## [2.3.16] — 2026-04-28

### Fixed
- **Font picker `<select>` was rendering empty** for some users. Root cause: `app.js`'s init wired the picker through `await import('./fonts.js')` (dynamic import). When the service worker had a stale shell cached, the dynamic import either resolved to the wrong module instance or failed silently — either way `populateSelect()` never ran and the dropdown stayed empty (`<!-- Options populated by js/fonts.js… -->` comment visible only to anyone inspecting the DOM).
  - Switched to a **static `import * as Fonts from './fonts.js'`** at the top of `app.js` so the SW handles `fonts.js` like any other shell module.
  - Added a **defensive re-populate inside `loadSettings()`** so opening the Settings page always seeds the dropdown, even if init's first attempt failed. The change-listener gets wired exactly once per session via a module-level `_fontPickerWired` flag.
- **SW VERSION** bumped `'v15'` → `'v16'` so the static-import path actually reaches the browser instead of being served from the v2.3.15 cache.

## [2.3.15] — 2026-04-28

### Added — Latin font choices
- **10 Latin Google Fonts** added to the picker on top of v2.3.14's 10 Thai-capable fonts: **Roboto**, **Inter**, **Open Sans**, **Lato**, **Source Sans 3**, **Manrope**, **DM Sans**, **Work Sans**, **Plus Jakarta Sans**, **Outfit**. Thai characters fall back through the `--tgdl-font-family` chain to IBM Plex Sans Thai so a Latin-only pick (e.g. Roboto) still renders Thai cleanly.
- The `<select>` is now grouped by `<optgroup>`: **Thai-capable** (10), **Latin (Thai falls back)** (10), **No webfont** (1) = **21 total**.

### Fixed
- **Per-group view: media not complete after switching from a Photos / Videos tab.** When the user filtered All Media to Photos and then clicked a group in the sidebar, the previous `state.currentFilter` survived → `loadGroupFiles()` fetched `?type=images` only → user saw a partial library and the tab UI silently said "All". Both `openGroup()` and `showAllMedia()` now reset the filter to "all" and re-paint the tab strip to match.

### Changed
- **SW VERSION** bumped `'v14'` → `'v15'` so the new font registry + filter-reset reach the browser.

## [2.3.14] — 2026-04-28

### Added — user-selectable font
- **Settings → Appearance → Font** — pick from 11 options (10 Google Fonts that support Thai + a no-webfont "System default"). IBM Plex Sans is still the default. Switching applies live across the whole app via a `--tgdl-font-family` CSS variable; mono regions (time block, log viewer, queue size column) stay on IBM Plex Mono regardless of UI choice.
  - **IBM Plex Sans** (default, current pair: IBM Plex Sans + IBM Plex Sans Thai)
  - **Noto Sans Thai** (Google's own pan-script family)
  - **Sarabun** (very common Thai government / SaaS font)
  - **Prompt** (modern Thai display)
  - **Kanit** (popular UI face)
  - **Mitr** (rounded, friendly)
  - **K2D** (geometric, pairs well with Latin)
  - **Bai Jamjuree** (geometric)
  - **Athiti** (humanist sans)
  - **Niramit** (light / airy)
  - **System default** (no webfont — uses the OS's native Thai face; useful for air-gapped deployments)
- **Boot-time font preload** in `index.html` reads the saved choice from `localStorage` BEFORE first paint and injects the matching `<link>` so the SPA opens with the right font already in CSSOM (no flash of unstyled text on cold load).
- New module `js/fonts.js` houses the font registry + `applyFont()` + `populateSelect()`. The boot-time `<script>` mirrors the same registry inline (the script runs before the module graph evaluates).
- **i18n**: `settings.font`, `settings.font_help` (en + th lockstep, 637 keys total).

### Changed
- **SW VERSION** bumped `'v13'` → `'v14'` so the new `index.html` (with boot script + font select) reaches the browser instead of being served from the v2.3.13 cache.

## [2.3.13] — 2026-04-28

### Changed — locale tone + casing pass

- **`th.json` rewritten in formal-but-readable Thai** — the tone a Thai-language SaaS product (Notion Thai, Microsoft Thai) would ship. Removed casual particles, used polite constructions, replaced slangy translations ("เซฟ" → "บันทึก", "หน้าตา" → "รูปลักษณ์", "หลุดจาก server เลย" → "ขาดการเชื่อมต่อกับเซิร์ฟเวอร์"). No trailing periods on Thai sentences (Thai punctuation convention). Tech terms kept in English where Thai devs say them that way (`monitor`, `queue`, `session`, `proxy`, `gramJS`, `MTProxy`, `WebSocket`, `dashboard`, `container`, `Stories`, `release notes`, `PiP`, `fullscreen`, `Backfill`, `Rescue`).
- **`en.json` recapped to proper English casing**:
  - **Buttons / form labels / nav items / tab names** → Title Case (`Save Credentials`, `Add Account`, `Browse Chats`, `Run Again`, `Restart Monitor`, `Telegram API`).
  - **Help text / descriptions / toasts / confirmations** → sentence case with terminal periods.
  - **Acronyms** always ALL CAPS: PiP, HTTPS, JSON, SQLite, OTP, FloodWait, MTProxy, NTP, WAL, etc.
  - **Tech proper nouns** kept verbatim: Telegram, GitHub, Docker, Express, gramJS, IBM, GHCR.
- All 635 keys preserved (parity 635 / 635); every `{placeholder}` token, `_html` markup, code span, and URL untouched.
- **SW VERSION** bumped `'v12'` → `'v13'` so the recapped strings actually reach the browser instead of being served from the previous cache.

## [2.3.12] — 2026-04-28

### Added
- **Settings → Video Player** now covers every realistic playback preference. New options on top of v2.3.9's autoplay/start-muted/loop/auto-advance/resume/default-speed/default-volume:
  - **Show Picture-in-Picture button** (toggle) — hide if you never use PiP, frees toolbar space.
  - **Show speed button** (toggle) — same idea; default speed is still configurable below.
  - **Double-tap to fullscreen** (toggle) — defaults ON to match legacy behaviour.
  - **Skip step (s)** (number, 1–60, default 5) — controls how far ← / → arrow keys jump. Shift-arrow now jumps `step × 2` for power users.
  - **Hide controls after (s)** (number, 1–30, default 3) — auto-hide delay for the player toolbar.

### Changed
- **Sidebar "Viewer" entry removed** — was a third redundant entry-point to the same `#/viewer` page (the "All Media" card right below + the bottom-nav "Library" item already cover it). Cleaner sidebar; no functional change.
- **Update-check cache TTL: 1 h → 10 min** to shorten the window between a release going live and the dashboard showing the update pill. Cache is shared across all clients of one instance, so 6 upstream calls per hour total is comfortably under GitHub's 60-req-per-hour-per-IP unauthenticated rate limit.
- **Service-worker cache** bumped `'v11'` → `'v12'` to flush the older cached JS for users upgrading through this release.

### i18n
- 18 new keys (10 settings labels/help + 8 toast confirmations), en + th lockstep, 635 keys total.

## [2.3.11] — 2026-04-28

### Fixed
- **Service-worker cache was holding stale `settings.js` + `index.html` for users who pulled v2.3.5–v2.3.10.** SW `VERSION` was last bumped to `'v3'` in v2.3.4 and never since (despite the comment "Going forward, this string bumps with every meaningful release" — sorry). Result: a user pulled v2.3.7 → v2.3.10, the new HTML loaded fine (network-first for navigation), but `/js/settings.js` stayed cached (cache-first for static assets) so the new Video Player toggles rendered with no behaviour wired. Bumped to `'v11'`; the activate handler purges every non-matching cache key on first hit, so the upgrade is one reload.
- **Update-check cache was 6 hours.** That window meant a fresh release could be live for hours before the dashboard's update pill appeared. TTL lowered to **1 hour**; additionally the cache is **bypassed when the running container is at-or-newer than the cached `latest`** (means we just rolled forward and a release was probably published in the window — re-fetch instead of trusting the stale "no update" answer).

### Added
- **IBM Plex Sans + IBM Plex Mono + IBM Plex Sans Thai** as the primary UI / mono / Thai fonts. Thai users get a font that ships proper Thai letterforms instead of falling back to the system; mono digits in the time block / queue size column / log viewer become consistent across browsers. Roboto kept in the fallback stack so an offline session that already cached it still renders cleanly.

### Changed
- **Branded range-slider** styling now covers every range input (player volume, Settings → Video Player default volume, plus a `.tg-range` class for future inputs). 14 × 14 white thumb with brand-blue ring on a 4 px track in both Webkit + Firefox. Settings → Video Player volume slider now matches the player's exactly instead of rendering the UA default.

## [2.3.10] — 2026-04-28

### Fixed
- **Video player controls layout was jittery + the volume slider clashed with the time text.** The volume slider used a `w-0 → group-hover:w-20` collapse trick that pushed every control to its right (including the `00:00 / 00:00` time block) sideways every time the cursor crossed the mute button. Worse, hover-only meant touch users couldn't reach it at all.
  - Volume slider is now **always visible at 80 px on `sm:` and up** (hidden on phones — system volume buttons + the mute toggle cover that case better).
  - Each child of the controls row has a **fixed footprint** (play `40 × 40`, mute `36 × 36`, volume `80 × 4`, speed/PiP/FS `36 × 36` each); the time block is mono-font with `tabular-nums` so digits don't reflow as the clip plays.
  - Right cluster (speed / PiP / fullscreen) is pinned to the right via a `flex-1` spacer instead of `justify-between` on the parent — separates layout intent from the inner spacing so a future toolbar item can slot in cleanly.
  - **Polished volume thumb**: 12 × 12 white circle with brand-blue ring, custom track height 4 px on both Webkit and Firefox. Default UA thumb was comically large on Chromium and barely visible on Firefox.
  - Speed button reads `1×` (multiplication sign) instead of `1x` (lowercase x) — matches the dropdown labels in Settings → Video Player.

## [2.3.9] — 2026-04-28

### Added
- **Settings → Video Player** — dedicated section for every playback preference. All settings are browser-side (`localStorage`), no server round-trip; the viewer module reads the same keys on every clip `.load()` so changes take effect on the next open.
  - **Autoplay videos** — start playing automatically on open. Falls back to a muted start if the browser blocks autoplay-with-sound.
  - **Start muted** — toggles the saved mute state explicitly (also satisfies most browsers' autoplay policy).
  - **Loop video** — `<video loop>` flag, restarts the clip at the end.
  - **Auto-advance to next** — when a video ends and looping is off, opens the next file in the gallery automatically (60 ms debounce so the previous `onended` returns first).
  - **Remember position** — toggle to disable the existing per-clip resume behaviour. Defaults to ON to preserve legacy behaviour; the saved per-clip key is preserved when off so re-enabling restores everyone's history.
  - **Default playback speed** — bound directly to the existing `video-speed` localStorage key, so changing it propagates to every player open instantly.
  - **Default volume** — same pattern, bound to `video-volume` (0–100% slider with live label).
- **i18n**: 12 new keys for the settings labels + helper text + toast confirmations (en + th lockstep, 621 keys total).

## [2.3.8] — 2026-04-28

### Fixed
- **Backfill page "Recent backfills" was showing the same chat several times** when the user re-ran a job (e.g., a Failed run + a manual retry produced two visible rows). Recent list is now deduped by `(groupId, limit)` — the **newest attempt** is shown, with a small `× N attempts` badge surfacing how many earlier runs were folded in. Different limits for the same chat (`Last 100` vs `All`) stay as separate rows because they're genuinely different actions. Underlying `data/history-jobs.json` still records every attempt for audit; only the UI list collapses.
- **i18n**: `backfill.row.attempts`, `backfill.row.attempts_help` (en + th lockstep, 598 keys).

## [2.3.7] — 2026-04-28

### Fixed
- **History backpressure abort** ("History backpressure timed out (5min) — downloader appears stuck") now only fires when the downloader genuinely makes **zero forward progress** during the wait window. The previous logic counted from when the queue first hit the cap and aborted at +5 min regardless of how many downloads completed in that window — a slow large clip, a heavy FloodWait throttle, or any sustained-but-progressing run could trip it. The new check subscribes to the downloader's `complete` event AND watches `pendingCount` for a decrease; either resets the no-progress timer. The abort message now includes the actual pending count + cap so it's clear whether the cause is a stalled worker (FloodWait, network) or a misconfigured cap. Combined with the v2.3.6 FloodWait infinite-retry fix, the spurious 5-min abort should be gone in practice.

## [2.3.6] — 2026-04-28

A blocker fix in the gallery (libraries with thousands of files were capped at ~209 visible), plus the priority items from a third audit pass — silent FloodWait loops, Windows-reserved filenames, downloader/rotator races, queue UX overhaul, and the avatar flicker.

### Fixed — blocker
- **All Media was capped at ~400 files.** `loadAllFiles()` was hard-coded to fetch the first 20 groups × 20 files each, with no pagination and no infinite-scroll. A library with 2454 files would render only ~209 in the gallery (and Photos / Videos tabs ~30–50 each). New endpoint `GET /api/downloads/all?page&limit&type` orders by `created_at DESC` across every group, the SPA's existing `setupInfiniteScroll` sentinel pages it, and the per-tab type filter is now a server-side `?type=` query so the count under each tab is accurate. Also fixed an off-by-one where a perfectly-packed last page kept pagination armed forever.

### Fixed — critical
- **FloodWait retry was a tight infinite loop.** `downloader.js:717` called `return this.download(job, attempt)` *without* incrementing `attempt`, so a sustained throttle would re-enter forever. Now tracks FloodWait retries on a separate counter (`MAX_FLOOD_RETRIES = 8`); the normal retry budget stays untouched but a persistent flood gives up cleanly.
- **`sanitizeName()` produced filenames Windows refuses to open.** A chat literally named `CON`, `PRN`, `AUX`, `NUL`, `COM1`–`COM9`, or `LPT1`–`LPT9` (with or without an extension) would land in a folder Windows can't even `stat`. Reserved-name check now prefixes with `_`. Also switched the truncation from `slice(0, 80)` (UTF-16 char count → mid-codepoint cut on multibyte chars) to UTF-8 byte truncation that backs off to the last full codepoint.
- **Rename collision silently overwrote.** `fs.rename(.part, final)` is destructive on every major platform — two accounts that produced the same final filename would see one's content quietly replace the other's, with the earlier DB row pointing at the wrong bytes. Now suffixes ` (1)`, ` (2)` … on collision.
- **Disk-rotator could delete a file the downloader was mid-writing.** Caused intermittent `Downloaded file is empty (0 bytes)` failures in the wild because the rotator's sweep would unlink the `.part` out from under the active download. Downloader now publishes `_activeFilePaths: Set<string>`; the rotator's constructor takes a `getActiveFilePaths` accessor and skips any candidate whose absolute path is in the Set.
- **gramJS keep-alive kept hammering throttled DCs.** The `Api.PingDelayDisconnect` catch was logging FloodWait but pinging again 60 s later. Now serves a 10-minute backoff per offending account before the next ping; warn lines are still coalesced to one per 5 min.

### Fixed — UX
- **Avatar flicker on every sidebar re-render.** `/api/groups/:id/photo` was inheriting the global `/api/*` `Cache-Control: no-store` policy, so every `renderGroupsList()` paint forced a fresh round-trip and a brief flash. The endpoint now overrides with `private, max-age=86400, stale-while-revalidate=604800` — bytes are content-addressed by group ID and rewritten in place when the photo changes, so the long TTL is safe.
- **Queue page overhaul.**
  - Finished rows are clickable and open the matching media in the in-app viewer (image / video / audio).
  - Cancel + dismiss now go through the themed `confirmSheet` (was instant, easy to mis-tap).
  - Progress bar reads 100 % when status is `done` (was stuck at 0 %); shows blank for queued (was 0 %).
  - Size column shows `…` for queued items whose size hasn't been negotiated yet, `—` only when truly unknown.
  - Real thumbnail (image / video poster) for finished rows where we know the file path; the icon stays as fallback.
- **Forwarder delete-after-forward unlink failure** is now logged at WARN with the filename instead of swallowed inside the upload catch — the integrity sweep will eventually reap the orphan.

### Fixed — DB performance
- **`busy_timeout = 5000`** added at boot. A long write (rescue / disk-rotator bulk delete) used to fail concurrent reads instantly with `SQLITE_BUSY`; now waits up to 5 s.
- **`wal_autocheckpoint = 1000`** explicit. Tames `-wal` growth on sustained writes.
- **Hot-path prepared-statement cache.** `isDownloaded()` and `fileAlreadyStored()` were re-preparing the same SQL on every call (called per message in every monitor pass); module-level `_prep()` cache fixes that.

### Added — endpoint + i18n
- `GET /api/downloads/all` for the All Media surface.
- `queue.confirm.cancel_title`, `queue.confirm.cancel` in en + th lockstep (596 keys total).

## [2.3.5] — 2026-04-28

### Fixed
- **Telegram release notifier was sending raw Markdown.** `.github/workflows/telegram-notify.yml` was POSTing the release body to `sendMessage` with `parse_mode=HTML` after only HTML-escaping it — so `**bold**`, `### headers`, and `` `code` `` shipped as literal characters. Replaced the escape step with a tiny inline Python pass that converts the GitHub-Markdown subset we actually use (headers, bold, italic, inline code, fenced code, bullets, links, hrules) into the matching Telegram-HTML subset (`<b>`, `<i>`, `<code>`, `<pre>`, `<a>`, `•`) before sending. Code blocks and inline code stay HTML-safe; the link `[text](url)` form is preserved.

## [2.3.4] — 2026-04-28

Last items from the multi-pass audit. Closes the remaining "deferred" tasks: WS reconnect storm, sheet stacking edge case, log-read hang, stale service-worker cache.

### Fixed
- **WebSocket reconnect storm.** ws.js now caps automatic reconnects at 12 attempts (~6 minutes of capped backoff) and emits a `__ws_giveup` pseudo-event. The status bar paints the WS dot orange + shows a one-time toast and a click-to-retry handler, instead of leaving the user staring at a silent red dot with no way to recover other than refresh.
- **Sheet stacking backdrop click.** Backdrop click on a sheet that's no longer the topmost no-ops, so a stacked Sheet B's backdrop can't fall through and close the underlying Sheet A.
- **Log-read hang in Maintenance.** `fetch /api/maintenance/logs/download` now uses an AbortController with a 30 s ceiling, releases the in-flight server-side stream on abort, and surfaces a clear "log read timed out" message instead of leaving the View button disabled forever.
- **Service-worker cache stuck on `v1`.** The static `VERSION = 'v1'` meant deploys never invalidated the shell + asset caches automatically. Bumped to `v3`; the `activate` handler will purge the old `tgdl-shell-v1` / `tgdl-assets-v1` caches on first hit. (Going forward, this string bumps with every meaningful release.)
- **i18n keys.** `ws.giveup`, `ws.giveup_retry`, `maintenance.logs.timeout` in en + th lockstep (594 keys total).

## [2.3.3] — 2026-04-28

Second-pass audit plus four additional defects surfaced in production. Fixes a real entity-cache shape bug and a path-traversal hole in the profile-photo endpoint that the first audit missed.

### Fixed — security
- **Path traversal in `/api/groups/:id/photo`** — `req.params.id` was interpolated straight into a filesystem path with no validation. A request like `/api/groups/..%2F..%2Fetc%2Fpasswd/photo` could escape `PHOTOS_DIR`. Now requires `id` to match `/^-?\d+$/` (signed Telegram ID) and runs a `fs.realpathSync` check before `sendFile`.
- **CSRF defence-in-depth.** Added an Origin / Referer same-host check to every `POST` / `PUT` / `PATCH` / `DELETE`. Requests with neither header (CLI, native clients) pass through — the `sameSite=strict` cookie still gates them.
- **Prototype-pollution filter** on the `POST /api/config` body. Strips `__proto__`, `constructor`, `prototype` keys recursively before any `{ ...currentConfig, ...req.body }` spread.

### Fixed — backend correctness
- **`entityCache` shape bug.** First lookup returned `{ entity, client }`, but the cache stored only `entity`. Every subsequent cache hit returned a bare entity, so callers reading `r.entity` got `undefined` and silently fell through to "unknown chat" naming. Cache now stores `{ entity, client, at }`, has a 30-min TTL, and a 5000-entry hard cap so it can't grow without bound.
- **`saveConfig()` was not atomic.** `fs.writeFileSync(CONFIG_PATH, json)` could be observed mid-write by `fs.watch` consumers (monitor.js's `reloadConfig`), making `JSON.parse` throw on a half-written file. Switched to temp-file + `fs.renameSync()` (atomic on POSIX + NTFS).
- **Standalone-downloader IIFEs** in `/api/stories/download` and `/api/download/url` had no error boundary — a throw inside the drain loop became an unhandled rejection. Wrapped in `.catch()`.
- **`/api/dialogs` cache TTL** could become permanent if the system clock jumped backward (NTP correction). Wrapped the `now - cache.at` comparisons in `Math.max(0, …)`.
- **EADDRINUSE on `server.listen()`** failed silently — the container exited with no clue where to look. Added an `error` handler that prints a clear "Port X is already in use" message and `process.exit(1)`.

### Fixed — frontend
- **VideoPlayer seek bar + play/pause didn't reset between clips** — switching clips from the gallery left the progress bar mid-track and the play icon showing the previous clip's state, because a stale `ontimeupdate` from the OLD source could fire after `load()` reset the UI but before the new src had taken over. Now explicitly `pause()` + `currentTime = 0` + null `onloadedmetadata` BEFORE the UI reset.
- **Backfill `startElapsedTimer()` defensive guard** — clears any existing interval before re-arming so a router double-fire on `#/backfill` can't stack two tickers.

## [2.3.2] — 2026-04-28

Audit-driven defect sweep — fixes uncovered while reviewing v2.3.1 in detail. No new feature surface; everything below is correctness, leak-prevention, or UX polish.

### Fixed — frontend
- **VideoPlayer fullscreen listener leak.** Every viewer open used to attach a fresh `fullscreenchange` listener on `document` without removing the previous one. After 100 opens, 100 stale callbacks fired on every F11. Listener ref is now stored on the player instance and detached in `unload()` / `destroy()`.
- **VideoPlayer resume race.** `onloadedmetadata` from a previous clip could fire after a new clip had loaded and seek the new file to the wrong timestamp. The handler is now nulled in `unload()` so a stale resume can't bleed across clips.
- **Backfill page elapsed-time ticker leak.** `setInterval` fired every 1 s for the rest of the tab's life even after navigating away from `#/backfill`. Router now calls `stopBackfillPage()` on route change.
- **Status-bar double-bound on hot reload.** `initStatusBar()` had no idempotence guard, so a stray double call (recovery flow, dev hot-reload) bound every WS handler twice and fired each event 2×. Added `_booted` guard.
- **Update-pill dismiss double-fire.** Rapid clicks on the new update notifier's × could fire the dismiss handler twice before the badge hid. Added per-paint `dismissing` guard.
- **i18n early-bootstrap race.** Modules that translated during bootstrap (before `initI18n()` resolved) saw an empty dict. Added a `ready` promise consumers can `await`.
- **Gallery section headers were `position: sticky`** inside a CSS Grid, which clipped trailing tiles and stacked multiple "Today / Yesterday / …" headers at the top of the scrollport while scrolling. Reverted to inline static headers.
- **`setting-max-disk` dropdown was non-functional** — the `<input list>` datalist autocomplete didn't render a clickable arrow on most browsers / mobile. Replaced with a real numeric input + unit `<select>` (MB / GB / TB). Legacy free-form values like "500GB", "1.5 TB", "250 MB" still parse correctly on load.
- **Light-mode dim text** — labels like "Downloaded Groups" in the sidebar were rendered in `#65737E` on a `#F4F4F5` background, which barely passed contrast and needed hover to read. Bumped `.text-tg-textSecondary` to `#4B5563` (Tailwind gray-600) in light mode for headers and footer captions.
- **Borderless inputs in both themes** — `.tg-input` was declared `border: none` in dark mode and only `<input>` (not `<select>`) got a light-mode border, so dropdowns blended into their card background. Added a subtle 1 px border in dark mode (`#38444D`, hovers to `#4A5C6E`, focuses to the brand blue) and broadened the light-mode rule to cover both inputs and selects.
- **`.tg-btn-secondary` had no base CSS in dark mode** — the class was used on dozens of buttons (Save credentials, Export, Resync, Restart, log View/Copy/Download, Backfill presets, Remove account, …) but only had a light-mode override. Dark-mode buttons fell back to the browser default and looked broken. Added a proper base style (panel-grey background, subtle border, hover + active + disabled states) and tightened the light-mode override to match.

### Fixed — backend
- **Schema migrations now smoke-tested at boot.** The `ALTER TABLE ADD COLUMN` migrations were wrapped in `try/catch` to ignore "column already exists", which also swallowed real failures (out-of-disk, locked DB, corrupt schema). A `SELECT pinned, pending_until, rescued_at, ttl_seconds, file_hash FROM downloads LIMIT 0` after the migration block forces "no such column" failures to surface at boot instead of mid-download.
- **Graceful shutdown** on `SIGTERM` / `SIGINT`. Stops the integrity sweep, rescue sweeper, disk rotator, monitor, and keep-alive ping; closes every WebSocket with code 1001; drains the HTTP server. Hard-exit safety net at 5 s. Makes `docker compose restart` snappy and stops phantom WS reconnect attempts during the bounce.
- **`/api/maintenance/logs/download` realpath check.** Basename filter alone could be tricked by a symlinked log entry on case-insensitive FS; now both sides are resolved with `fs.realpathSync` and compared against `LOGS_DIR`.
- **`/api/maintenance/resync-dialogs` batched in a single transaction** instead of N `UPDATE` statements between every async `resolveEntityAcrossAccounts` call. Avoids WAL contention with concurrent gallery readers.
- **Keep-alive FloodWait surfaced.** The `Api.PingDelayDisconnect` catch was silent — a throttled DC kept getting pinged, digging the FloodWait deeper. Now logs once per account per 5-minute window when the failure is FloodWait, and clears the warn cache once a ping lands cleanly.
- **Monitor delete-event errors logged.** `handleDeleteEvent` failures (DB locked, FloodWait, missing row) used to vanish into a silent catch — the rescue panel never learned why a "rescued" badge didn't appear. Now warns to the console.

### Added — i18n
- **7 keys that the code referenced but were absent from the locale files** (rendered as raw key strings or fallback text in the UI): `backfill.row.cancel_title`, `purge.all.title`, `purge.all.title2`, `purge.group.title`, `settings.size.total_disk_help`, `viewer.bulk.title`, `viewer.delete.title`.
- **Thai locale fully humanized.** All 591 strings rewritten in natural conversational Thai instead of stiff machine-translation tone. Tech terms (`monitor`, `queue`, `download`, `session`, `proxy`, `worker`, `dashboard`, `cookie`, `Stories`, `Backfill`, `FloodWait`, `gramJS`, `Maintenance`, `Rescue`, `VACUUM`, …) kept in English where that's how Thai users actually say them. Confirmations made direct, help text rewritten in a friendly explanatory tone, possessive `ของคุณ` spam removed, every `{placeholder}` token preserved.

## [2.3.1] — 2026-04-28

### Added
- **In-dashboard update notifier.** New `GET /api/version/check` (public) polls `api.github.com/repos/.../releases/latest`, caches the result for 6 h server-side, and degrades fail-soft (last-known-good cache served on transient errors; cold-start unreachable returns `updateAvailable:false` rather than blanking the UI). The status-bar shows a clickable **"Update available → vX.Y.Z"** pill linking to the release page when the latest tag is newer than the running version (semver-numeric compare, pre-release suffix ignored). Per-version dismiss button writes to `localStorage` so the same release is never re-nagged; a per-session toast fires once so users notice on first load even if the chip is offscreen on a narrow viewport.
- **i18n keys.** `update.available`, `update.toast`, `update.click_for_release`, `update.dismiss` (en + th lockstep).

## [2.3.0] — 2026-04-28

A large quality-of-life release. Web dashboard learns to do every CLI op, the download pipeline self-heals, and four new top-level surfaces ship.

### Added — major features
- **Queue page** (`#/queue`) — IDM-style download manager. Sortable + filterable table of every job (Active / Queued / Paused / Failed / Done) with per-row pause / resume / cancel / retry, global pause-all / resume-all / clear-finished, throttle slider (max 50 MB/s), virtualised render handles 1000+ jobs without lag. WS-driven; survives a tab reload via `data/queue-history.json`.
- **Backfill page** (`#/backfill`) — promoted from a panel-buried-in-modal to a first-class surface. Three cards: active jobs (live progress + cancel), start-a-new-backfill (group picker + preset chips 100/1k/10k/All/custom), recent jobs (last 30 days). Deep-linkable per-group via `#/backfill/<groupId>`. Cancel actually aborts the in-flight gramJS download (mid-stream throw + .part cleanup), not just dequeues.
- **Rescue Mode** — per-group option that keeps only messages deleted from Telegram source within a retention window. New DB columns `pending_until` + `rescued_at`, monitor subscribes to `UpdateDeleteChannelMessages` + `UpdateDeleteMessages` across every connected account, sweeper auto-prunes anything still on Telegram after the window. Per-group override of the global default.
- **Maintenance panel** (Settings) — CLI-free ops surface: resync Telegram dialogs, restart monitor, DB integrity check + VACUUM, view + download log files in-browser, view raw `config.json` as a collapsible JSON tree, export a Telegram session string (password-gated, blurred until reveal, auto-clears in 60 s), sign-out-everywhere, force file-integrity verify. Web-only password reset flow (token printed to `docker logs` on a fresh container).
- **PWA support** — `manifest.webmanifest` + service worker + install prompt. Add-to-home-screen on mobile, Install button on desktop Chrome/Edge. SW caches the app shell + bypasses `/api/*`, `/files/*`, `/photos/*`, `/metrics`, `/ws`, and the auth pages.
- **Auto-rotate** — disk quota sweeper. When `diskManagement.maxTotalSize` is exceeded, deletes oldest unpinned downloads first. Runs every `sweepIntervalMin` (default 10 min). Toggle in Settings → Size Limits.
- **Settings → Advanced** — 14 hot-path constants surfaced as runtime-configurable settings (downloader concurrency limits, history backpressure cap + break intervals, disk-rotator batch size, integrity sweep interval, web session TTL, …). Defaults preserve existing behaviour.

### Added — operational
- **Status-bar version chip** ("v2.3.0 · sha7") at the bottom-right, links to the matching commit on GitHub. Auto-bumps on every CI push (`docker build --build-arg GIT_SHA=…`).
- **Self-healing downloads.** `downloader.js` re-stats the final file after `fs.rename` and retries on 0-byte / missing files (NFS quirks, mid-write crash). Boot-time + hourly integrity sweep walks every `downloads` row and drops the ones whose file is gone. `/files/*` 404s also background-prune the matching DB row by exact `file_path` match.
- **Monitor auto-start on container boot** when at least one account is loaded and at least one group is enabled. Opt out via `monitor.autoStart: false`.
- **Keep-alive ping** every 60 s (`Api.PingDelayDisconnect` with 90 s extension) to stop the per-DC reconnect cascade that used to fill `network.log` to multi-MB sizes.
- **`network.log` rotation** at 5 MB per file, 2 generations kept (10 MB cap total). No log lines ever skipped — only rotated.
- **`/api/version`** (public) — `{ version, commit, builtAt }` for the status-bar chip + bug reports.
- **`/api/queue/*`** — snapshot, per-job pause/resume/cancel/retry, global pause-all/resume-all/cancel-all/clear-finished, throttle save.
- **`/api/maintenance/*`** — resync-dialogs, restart-monitor, db/integrity, db/vacuum, files/verify, logs (list + download), config/raw, session/export (password-gated), sessions/revoke-all (password-gated).
- **`/api/rescue/stats`** — pending / rescued / cleared counters for the Settings panel.

### Added — UI/UX polish
- **Themed `confirmSheet` + `promptSheet`** primitives in `sheet.js` — every native `confirm()` / `alert()` / `window.prompt()` in the SPA replaced with focus-trapped, drag-dismissible, brand-styled dialogs.
- **Per-row settings cog** in the Downloaded Groups sidebar — one tap into Group Settings.
- **Header view-mode toggle** cycles grid → compact → list, persisted in localStorage.
- **Telegram-style chat avatar** in the page header, mirrors the sidebar's avatar+initial when entering a group.
- **Light-theme polish** across every newer panel (Queue, Backfill, Rescue, Maintenance, sheets, status bar).
- **Tg-toggle** bumped from 36×20 → 44×24 with a soft thumb shadow.
- **Total-Disk input** is a free-form text box with datalist suggestions (50GB → 10TB) instead of a 5-option dropdown.
- **In-browser log viewer** (`<pre>` with auto-scroll-to-bottom + Copy + Download fallback).
- **Collapsible JSON tree** for raw config.json with Expand/Collapse-all + Copy.
- **Session-export blur shield** — string is `blur-sm` until the user clicks Reveal; auto-clears in 60 s; manual Clear button; red-tinted warning card.

### Added — i18n
- **bilingual coverage** (English + Thai) brought from 65 keys at v2.1 → 580 keys at v2.3, every interactive surface routed through `i18nT()` / `i18nTf()` (interpolation helper). en/th key parity enforced in CI smoke + audit agents.

### Fixed — security
- **`_requirePassword` bypass**. `loginVerify` returns `{ok, upgrade?}`, NOT a bare boolean. The previous `!loginVerify(...)` check made any non-empty string a valid password on Export Session and Sign-out-everywhere — a full account-takeover vector for anyone with a session cookie. Now reads `result?.ok` like every other call site.
- **Password-gate** on Export Session + Sign-out-everywhere — even with a valid cookie, the user has to retype their dashboard password. Mitigates session-hijacker abuse.

### Fixed — correctness
- **"Unknown chat" leaking everywhere.** Server-side `bestGroupName(id, configName, dbName, dialogsName)` resolves in priority: live Telegram dialogs cache → config → DB → "Unknown chat (#id)" placeholder. SQL `MAX(group_name)` was returning the literal string "Unknown" because it sorts above most ASCII titles — CASE-filtered before MAX. Live `getDialogsNameCache()` shares the same source as the Browse-chats picker (5 min TTL, 5 min cache for full `/api/dialogs` body).
- **Filter → viewer wrong file**. Tile data-index pointed into the filtered list; viewer indexed `state.files[idx]` (unfiltered). Photos-filter + click photo #3 was opening a video. Now passes `originalIndex` + filter-aware prev/next.
- **Filtered-list-aware prev/next** in the viewer, double-tap-left/right to seek ±10 s on mobile.
- **Search-input dead handler** — was selecting `.group-item` (renamed to `.chat-row` long ago).
- **Bottom-nav Engine highlight** — tab lit up Settings instead of Engine; new `navKey` override on `renderPage`.
- **`/api/downloads/search` shadowed** by `/api/downloads/:groupId` — the catch-all route was matching first; now short-circuits on `groupId === 'search'`.
- **Browser notification dead handler** — runtime broadcast spreads inner type so the outer `monitor_event` envelope never reached subscribers; switched to `download_complete` directly.
- **Gallery ghost tiles** after auto-prune / disk-rotate / rescue-sweep — `file_deleted` WS handler now drops the matching tile + refreshes stats.
- **Atomic config writes** — every `fs.writeFile(CONFIG_PATH, …)` (9 callsites) routed through `writeConfigAtomic(config)`. Previously a crash mid-write left a corrupt config.

### Fixed — Docker / deployment
- **`Cannot find module '/app/src/web/server.js'`** at runtime — `chmod -R a+rX /app` between mkdir and chown in the Dockerfile (BuildKit on Windows hosts was laying down mode-0 layers).
- **Bind-mounted `/app/data` permissions** — entrypoint now runs as root, `chown -R node:node /app/data`, then `su-exec` drops to node before exec'ing the CMD.
- **Stale local images** — compose defaults to GHCR `:latest` with `pull_policy: always`; local dev can still build from source by uncommenting `build:`.
- **CI smoke test** verifies the built image actually runs (file perms, healthcheck within 30 s, app process running as `node` not root).

### Fixed — performance
- **Video playback lag** — `/files/*` cache bumped from 60 s → `private, max-age=2592000, immutable` (downloaded files are content-immutable). Browser stops revalidating every 64 KB range chunk through the auth + path-resolve pipeline.
- **Per-request config disk-read** — `readConfigSafe()` memoised for 2 s. During a video playback, force-https + checkAuth no longer disk-read on every range chunk.
- **Sidebar flicker** on WS bursts — cache `_lastHtml` and skip the `innerHTML` reassignment when nothing changed.
- **`/api/monitor/status` polling** consolidated behind one shared module (was duplicated 3× across modules); cadence dropped from 3 s → 30 s safety net (WS handlers cover the active updates).
- **`/api/stats`** throttled from 15 s → 60 s + WS-driven refresh on every `download_complete` / `file_deleted` / `bulk_delete` / `purge_*`.
- **Login + setup brute-force limiters** stay on regardless of the global rate-limit toggle.

### Changed
- **API rate limit toggle** — now opt-in (default off) for self-hosted private dashboards. Previous 600/min default was masking real load as 429s on chatty SPAs.
- **`force HTTPS`** is opt-in, default off.

### Removed
- Inline `confirm()` / `alert()` / `window.prompt()` calls in the SPA — every callsite now routes through the themed sheet primitive.

## [2.2.0] — 2026-04-27

### Added — observability
- **`GET /metrics`** — OpenMetrics / Prometheus 0.0.4 text format. Zero-dep collector in `src/core/metrics.js` fed by `src/core/runtime.js` events. Counters for downloads / failures / history jobs / URL + Stories pulls / login outcomes; gauges for queue depth, active downloads, workers, accounts, monitor state; histogram for download duration; standard `process_*` gauges. Endpoint registered before the auth middleware so a scrape job without a session cookie still reaches it. Optional `?token=…` gating via `TGDL_METRICS_TOKEN`.

### Fixed
- **Docker: `Cannot find module '/app/src/web/server.js'`** at runtime. Two compounding causes:
  1. **Mode-0 COPY layers.** BuildKit (Windows hosts and some gha-cache hits) was laying down `/app/src/*` and `/app/scripts/*` with mode `0` — `node` user owned the files but had no read permission, so Node returned ENOENT-shaped errors on EACCES traversal. Fixed by `chmod -R a+rX /app` between mkdir and chown in the Dockerfile.
  2. **Stale local images.** `docker compose up` reused locally-cached `telegram-media-downloader:latest` from a prior build instead of pulling fresh. The compose file now defaults to the prebuilt GHCR image (`ghcr.io/botnick/telegram-media-downloader:latest`) with `pull_policy: always` — `docker compose up -d` always grabs the current release. Local dev can still build from source by uncommenting `build:`.
- **`Telegram connection failed: ENOENT … data/config.json`** on every first boot. `connectTelegram()` blindly read `config.json` before the user had set anything up. It now returns silently when the file is missing or has no `apiId` / `apiHash`, and only logs a real error for non-ENOENT failures. The boot banner is also state-aware now: "First run? Open …" / "Open … and run `npm run auth` …" / "Sign in at …" depending on setup state. Banner reads the version from `package.json` directly so it shows the real version even when started with bare `node src/web/server.js`.

### Operational
- **CI smoke test for the Docker image.** `.github/workflows/docker.yml` now runs the freshly-built image, verifies file permissions are sane, and polls the in-container healthcheck for 30 s. A green build now means the image actually boots — not just that the Dockerfile parses.
- **Dockerfile cleanup.** Dropped `ENV TGDL_RUN=monitor` (only `runner.js` reads it; CMD runs `server.js`) and `COPY watchdog.ps1` (PowerShell script, unusable in Alpine).

## [2.1.0] — 2026-04-26

### Added — UI/UX overhaul (Telegram-grade desktop + mobile)
- **Hash router** with deep-linking (`#/viewer`, `#/groups/<id>`, `#/settings/<section>`, `#/stories`, `#/account/add`). Browser back/forward + URL share work everywhere.
- **Sheet primitive** — bottom-sheet on mobile (drag handle + swipe-to-dismiss), centered card on desktop. Drives shortcuts, destination picker, paste-link, stories, FAB action sheet. Focus trap + Esc-closes-topmost.
- **Mobile bottom navigation** (Library / Chats / Engine / Settings) replaces drawer-only switching at `< 768px`.
- **Floating action button** opens a Quick-Actions sheet (paste link, stories, add account, browse chats).
- Sidebar breakpoint moved from `lg` → `md` so 768–1023px ranges no longer get a cramped sidebar.
- **Telegram-style chat rows** for sidebar groups + dialog picker — avatar 48 px, bold name, last-activity subtitle, time-on-right, status pill, "selected chat" left bar.
- **Story-ring avatars** — animated conic-gradient ring around groups currently downloading; green status dot when monitoring; clears on `monitor_state=stopped`.
- **Gestures**: long-press in gallery enters select mode; pull-to-refresh on the viewer; swipe ←/→ between items in the modal viewer; vertical drag-down dismisses the viewer.
- **Time-grouped gallery** sections (Today / Yesterday / Earlier this week / Older) with sticky headers.
- **Skeletons** in the gallery and sidebar while data loads — no more empty/spinner pages.
- **i18n** with English + ไทย locales; Settings → Appearance → Language picker (Auto / English / ไทย); persisted in localStorage and applied without reload.
- A11y: real `aria-label` on every icon-only button (translatable), `min-h/w-[44px]` touch targets, `:focus-visible` Telegram-blue outline, `role="switch"` + Space/Enter on every `.tg-toggle`, `prefers-reduced-motion` respected for transitions and ring animation.
- Status bar hidden on mobile (where the bottom nav is the source of truth).

### Fixed
- Sidebar rows showing `Unknown · -1003666421064` with no avatar. PUT `/api/groups/:id` and `downloadProfilePhoto` now resolve via the multi-account `AccountManager` (with the legacy single-session client as a last-resort fallback). New endpoint `POST /api/groups/refresh-info` walks every config + DB-only group and back-fills the real name and cached profile photo. The SPA auto-fires it whenever it detects a placeholder name.
- CSP `script-src-attr 'none'` had been blocking the inline `onclick`/`oninput` handlers in `index.html` (toggles, range sliders, modal close). Added `script-src-attr 'unsafe-inline'` so the existing markup keeps working until the Phase 4 follow-up migrates handlers to `addEventListener`.

### Changed
- `npm start` (and the bare `node src/index.js`) now boots the dashboard directly instead of dropping into the interactive CLI menu. The legacy menu is reachable via `npm run menu` for headless / power-user workflows.
- `runner.js` / `watchdog.ps1` already default to `monitor`; this release also adds a POSIX `runner.sh` (Linux/macOS).

### Operational
- `.github/workflows/telegram-notify.yml` rewritten — fires on both `push` to `main` and `release.published`. Pre-releases get a 🧪 badge, release notes are HTML-escaped + length-trimmed for Telegram's parser.
- `release-drafter` + Conventional-Commits autolabeler land via `.github/workflows/release-drafter.yml` + `.github/release-drafter.yml`. The next release notes draft themselves from merged PRs.

## [2.0.0] — 2026-04-26

### Added — security
- Web dashboard auth refactor: scrypt-hashed passwords (per-password random salt), random session tokens persisted to `data/web-sessions.json`, `crypto.timingSafeEqual` everywhere.
- **Fail-closed by default**: a fresh install no longer falls through to "open access" if no password is set — every API call returns 503 and every page redirects to a setup wizard.
- WebSocket upgrade handshake validates the same session cookie as REST.
- `helmet`, `express.json({limit:'256kb'})`, `express-rate-limit` on `/api/login` (10 / 15-min / IP).
- Path safety on `/api/file` and `/files/*`: NUL-byte rejection, `path.normalize`, `fs.realpath` symlink check, default `Content-Disposition: attachment`.
- Per-blob random scrypt salt for AES session storage (wire format v=2, v=1 still decrypts).
- LICENSE, SECURITY.md, vulnerability disclosure policy.
- `docs/AUDIT.md` — full 166-finding audit with severity table.

### Added — web parity
- First-run password setup + change-password flow entirely from the browser; CLI is no longer required for security setup.
- 4-step web wizard for adding Telegram accounts (label → phone → OTP → 2FA).
- Account list / remove from Settings → Telegram Accounts.
- `/api/monitor/{status,start,stop}` + Settings → Engine card with live state, queue, active workers, uptime.
- History backfill from the Group settings modal (one-tap 100 / 1k / 10k).
- Dialogs picker covers archived chats and (opt-in) DMs.

### Added — features
- **Download by Link** (`POST /api/download/url`): paste any `t.me/.../<msg>`, `/c/<id>/<msg>`, `/c/<id>/<topic>/<msg>`, `tg://resolve`, or `tg://privatepost` URL and pull just that media.
- **Telegram Stories**: username + per-story selection, queued through the regular downloader.
- **TTL/self-destructing media**: monitor detects `media.ttlSeconds` and front-loads the queue so the file is captured before expiry.
- **Forum topics**: per-group filter list with whitelist mode.
- **Proxy** (SOCKS4/5 + MTProxy) wired into the GramJS client; Settings UI with TCP-reachability test.
- **Light / Dark / Auto theme** with OS-detected default, persisted in localStorage.
- **Browser notifications** opt-in for download-complete events.
- **Sticky status bar**: monitor state, queue, active workers, total files, disk usage, WS link.
- **Gallery search + multi-select + bulk delete**, including server-side `searchDownloads()`.

### Added — engine
- Dual-lane queue (`_high` realtime + `queue` history) — realtime no longer competes with backfill; spillover only displaces history.
- `core/runtime.js` singleton orchestrates monitor + downloader + forwarder in-process for the web server.
- WebSocket client (`ws.js`) with auto-reconnect and visibility-aware backoff.
- Connection manager `stop()` + monitor cleanup tracking; intervals are `unref`-ed so the process can exit cleanly.
- Backpressure max-wait in history (5 minutes) so a stuck downloader can't hang the command forever.

### Changed
- `runner.js` and `watchdog.ps1` now read `TGDL_RUN` env (default `monitor`) instead of hard-coding `history` — production supervision actually keeps a long-running process alive.
- gramJS internal noise (`TIMEOUT`, `Not connected`, `Reconnect`, etc.) is now classified instead of silently dropped: it logs to `data/logs/network.log` and only surfaces in stderr when `TGDL_DEBUG=1`.

### Fixed
- Terminal raw-mode is restored on `exit` / SIGINT / SIGTERM — no more dead shells on crash.
- Plaintext apiId no longer printed at CLI startup.
- `.gitignore` malformed line removed; `docs/` is now tracked.
- Orphan `src/index.js_fragment_setupWebAuth` deleted.

### Migration notes
- Old `config.web.password` (plaintext) is auto-rehashed to `config.web.passwordHash` on first successful web login.
- Old AES blob format (`v=1`) keeps decrypting; new writes are `v=2`.
- Existing `data/db.sqlite` is migrated forward automatically — `ttl_seconds` and `file_hash` columns are added on first start.

## [1.0.0]

Initial public version. See `git log v1.0.0` for the per-commit history.
