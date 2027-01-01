---
title: "API reference"
description: "HTTP and WebSocket reference for tgdl-server 3.x: dashboard login, roles, downloads, queue, backups, cluster, AI sidecars, share links and /metrics."
parent: Features
nav_order: 4
---

# API reference

This page lists the HTTP routes and WebSocket events of `tgdl-server`, the single Go binary that runs the dashboard in 3.x, as of 3.77.0. The dashboard itself uses these routes, so what it does can be scripted.

Base URL: `http://<host>:3000` (`PORT` changes the port, `TGDL_BIND_HOST` the listen address). Requests and responses are JSON unless a row says otherwise.

The routes are internal to the dashboard rather than a versioned public contract: names and payloads follow the dashboard and can change between releases. Request bodies are only described where they are short and stable. For anything else, watch what the dashboard sends in your browser's network tab.

## Authentication and access

### API tokens

For scripts, make a token under **Settings → Browser and apps** (at most 50)
and send it with each request. No cookie, no password, and no `Origin` rules:

```sh
curl -H "Authorization: Bearer tgdl_..." -H "Content-Type: application/json" \
     -d '{"url":"https://t.me/channel/123"}' http://localhost:3000/api/save
```

| Scope | What it may do |
|---|---|
| `save` | `/api/save` and `/api/save/have`, nothing else. |
| `read` | What a guest may read under `/api/` (see [Access levels](#access-levels-used-in-the-tables)), and `/files/…`. |
| `full` | What the admin may do, except: sign-in and passwords (`/api/auth/…`), saving `/api/config`, `/api/tokens`, `/api/people`, `/api/webhooks`, `/api/maintenance/session…` and adding Telegram accounts (`/api/accounts/auth…`). |

A `full` token can still delete files, chats and backups, and change what has
routes of its own (alerts, automations, speech to text, backups, cluster), so
keep it like a password. Routes that ask for the dashboard password ask a
token for it, too.

A token that is unknown or was removed gets `401` with code `BAD_TOKEN`, one
that may not do something `403` with `TOKEN_SCOPE`. The WebSocket takes no
tokens.

### Session cookie

- `POST /api/login` with `{"password": "..."}` sets the **`tg_dl_session`** cookie (`HttpOnly`, `SameSite=Strict`, path `/`; `Secure` only when `TGDL_SECURE_COOKIES=1`). Send that cookie on every later request.
- With [two-step sign-in](CONFIGURATION.md#two-step-sign-in) on, the admin password alone answers `403 {"code": "TWO_STEP_REQUIRED"}`. Send both together: `{"password": "...", "code": "123456"}`; `code` is from the app or a recovery code.
- The password decides the role: the admin password gives **`admin`**, the optional guest password gives **`guest`**. The code of a [person](#people) in place of a password signs in as that person.
- Sessions are stored server-side. They last 7 days by default (`TGDL_SESSION_TTL_DAYS`, or the dashboard's session-length setting, 1–365 days) and are renewed when they are used in the last quarter of that time. Logging out, changing a password, turning guest access off or *Revoke all sessions* deletes them on the server and closes their WebSockets.
- Until a dashboard password exists (or while the dashboard is disabled), `/api/*`, `/v1/*` and WebSocket requests get `503 {"setupRequired": true}` and pages redirect to `/setup-needed.html`. Set the first password with `tgdl-server setup --password-stdin` (see [Deploy](DEPLOY.md)).

### Access levels used in the tables

| Level | Meaning |
|---|---|
| **Public** | No cookie needed. |
| **Guest** | Signed-in sessions, admin or guest. Rows marked **Session** are the same. |
| **Admin** | Admin session only. A guest gets `403 {"error":"Admin only","adminRequired":true}`. |
| **Peer** | Called by another tgdl-server in your cluster and checked with that peer's signature, not a cookie. |

Without a valid session, API calls get `401 {"error":"Unauthorized"}` and pages redirect to `/login.html`.

Guest sessions are **read-only and allowlisted**. Before a route runs, a guest may only make `GET` requests under `/api/auth_check`, `/api/version`, `/api/downloads`, `/api/albums`, `/api/groups`, `/api/stats`, `/api/thumbs`, `/api/seekbar/sprite`, `/api/seekbar/meta`, `/api/music`, `/api/playable`, `/api/timeline`, `/api/year`, `/api/on-this-day`, `/api/monitor/status` and `/api/files/token`, plus `POST /api/logout`. Guests may also open `/files/…`, `/photos/…` and the WebSocket. Other API calls answer a guest with `403`, also where the handler itself only asks for a session, such as `/api/config`, `/api/queue/*`, `/api/jobs`, `/api/dialogs`, `/api/ai/*`, `/api/power/status` and `/api/update/status`. The tables below mark those as **Admin**.

A [person](CONFIGURATION.md#people) who sees chosen chats has a shorter list of their own: `GET` on `/api/downloads`, `/api/downloads/all`, `/api/downloads/search`, `/api/downloads/{chat}`, `/api/timeline`, `/api/year`, `/api/on-this-day`, `/api/music`, `/api/stats`, `/api/groups` (without settings), `/api/groups/{id}/stats`, `files` and `photo`, the thumbnail, seekbar, playable copy, lyrics, transcript and picture text of a file, `/files/…` and `/photos/…`. The answers are about their chats only, and a file or chat that is not theirs is `404`, as if it did not exist. Without permission to download, `/files/…` needs `inline=1` (`403 {"code": "NO_DOWNLOAD"}`). Everything else is `403`. Their WebSocket connects and stays silent.

### Rate limits

| Routes | Limit (per client IP) |
|---|---|
| `POST /api/login/passkey…` | 60 per 15 minutes |
| `POST /api/login/telegram` | 60 per 15 minutes |
| `POST /api/login`, `/api/auth/change-password`, `/api/auth/reset/request`, `/api/auth/reset/confirm` (they share one bucket) | 10 per 15 minutes |
| `POST /api/login`, wrong passwords of all clients together | 100 per 15 minutes |
| `POST /api/auth/two-step/…`, `POST /api/auth/passkeys…`, `PUT /api/alerts/app` (one bucket) | 30 per 15 minutes |
| `POST /api/auth/setup` | 20 per 15 minutes |
| `GET /share/{id}` | 60 per minute by default (adjustable in the share settings) |
| `GET /share/album/…` | 1800 per minute (each picture is a request) |
| `POST /share/album/{token}/unlock` | 10 wrong passwords per 15 minutes; 200 for all clients together |

An optional limit for all of `/api/` (`web.rateLimit` in the settings, off by default) comes on top. The IPv6 addresses of one `/64` network count as one client. The limits are kept in memory and start again with the server.

Responses of a per-client limit carry `RateLimit` and `RateLimit-Policy` headers. Over the limit, the server answers `429` with `Retry-After`. The client IP is only taken from `X-Forwarded-For`/`Forwarded` when `TRUST_PROXY` says the proxy is trusted. See [Deploy](DEPLOY.md) for reverse-proxy setup.

### Cross-origin protection

There is no CSRF token. Instead, a `POST`, `PUT`, `PATCH` or `DELETE` that carries an `Origin` (or, failing that, `Referer`) header (and no API token) must come from the same host as the request, with `localhost`, `127.0.0.1` and `::1` on the same port counted as one host. A mismatch gets `403 "Cross-origin request blocked"`. Requests with neither header, such as `curl` or scripts, are allowed and depend on the cookie alone, which `SameSite=Strict` keeps out of other sites.

When *Force HTTPS* is on, plain-HTTP requests from anything but loopback are redirected with `308` (`GET`/`HEAD`) or refused with `403 "HTTPS required"`. Security headers (CSP, frame options, HSTS when forced) are added to the responses. `TGDL_CSP=off` drops the CSP header.

### Scripting example

```bash
curl -c jar -H 'Content-Type: application/json' \
     -d '{"password":"your-dashboard-password"}' http://localhost:3000/api/login
curl -b jar http://localhost:3000/api/stats
```

## Health, metrics and version

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/health` | Public | Liveness only: `200 {"ok":true,"service":"tgdl-server"}` while the process is serving HTTP. It does not check Telegram, the database or disk. Used by the Docker `HEALTHCHECK`. |
| `GET` | `/metrics` | Public, or token | Prometheus text format. If `TGDL_METRICS_TOKEN` is set, the request must include `?token=<value>`, otherwise it gets `401`. Exposes `tgdl_accounts_loaded`, `tgdl_active_downloads`, `tgdl_queue_size` (both queue lanes), `tgdl_workers` (current download concurrency), `process_resident_memory_bytes` (the memory the Go runtime holds from the system, not ffmpeg or the page cache), `process_heap_bytes` and `process_uptime_seconds`. If the queue cannot be read, the four `tgdl_*` values are left out. |
| `GET` | `/api/version` | Public | `{version, commit, builtAt}`. Supports `If-None-Match`. |
| `GET` | `/api/version/check` | Public | `{current, latest, updateAvailable, …}` from the newest stable GitHub release. An answer that says there is an update is kept for 10 minutes (`?force=1` skips that); without one, each call asks GitHub. When GitHub can't be reached it returns the last answer with `stale: true`, or `latest: null` with `error: "unreachable"`. |
| `GET` | `/api/power/status` | Admin | [Keeping the computer awake](CONFIGURATION.md#keep-the-computer-awake): `{mode, active, reason, reasonCode, since, method, error}`. |

## Save

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/save` | Admin, token `save` | `{url}` (any text with a link to a post) or `{chat, messageIds}`; `chat` is an ID such as `-1001234567890` or `@name`. With `date` (unix seconds) the first message must be from then, otherwise `OTHER_ACCOUNT`. Takes the whole album unless `single` is `true` or the link has `?single`. Answers `{chat, name, queued, present}`. Errors have a `code`: `NO_LINK`, `GONE`, `OTHER_ACCOUNT`, `NO_MEDIA`, `UNREADABLE`, `NO_ACCOUNT`, `CHAT_COMPLETED`, `FLOOD_WAIT`, `SLOW`. |
| `POST` | `/api/save/have` | Admin, token `save` | `{chat, messageIds}` → `{here, waiting}`. Asks the library only, never Telegram. |
| `GET` | `/api/save` | Admin, token `save` | `{ok, version}`, to test a connection. |
| `GET` | `/api/extension.zip` | Admin | The browser extension; `?for=firefox` for Firefox. |
| `GET` | `/save.user.js` | Public | The same button as a userscript. Holds no key. |
| `GET` | `/save.plugin` | Public | The plugin for exteraGram and AyuGram on Android. Holds no key. |
| `GET` | `/save?url=` | Public page | One button that saves the link; asks to sign in first when needed. |

## Trash

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/trash?limit=&offset=` | Admin | `{days, count, bytes, oldest, files: [{id, name, type, size, groupId, groupName, deletedAt}]}`, latest first; `bytes` is the disk space held. |
| `POST` | `/api/trash/restore?after=` | Admin | `{ids}`, `{batch}` (one deletion) or `{all: true}` → `{restored, missing, blocked, next}`. Works on up to 200 files; while `next` is not 0, call again with `after=<next>`. `missing`: the file is gone from the disk. `blocked`: the library has another file from that post. |
| `POST` | `/api/trash/delete` | Admin | The same body → `{deleted, next}`. Deletes for good; call again while `next` is not 0. |
| `GET` | `/api/trash/{id}/thumb`, `/api/trash/{id}/file` | Admin | Look at a deleted file. |

The days are `trash.days` in `POST /api/config` (0 to 3650, 0 = off). Sockets
of admins get `trash_changed`.

## Automations

[Automations](CONFIGURATION.md#automations): what the server does by itself with files that fit.

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/automations` | Admin | `{automations: [{id, name, enabled, existing, days, when, do, handled, lastAt, problem}], heard, trashDays, people, pictures}`. `problem` is `album` (it is gone), `trash` (switched off), `account` (none to forward with), `people` (nobody has the name) or `pictures` (search by picture is not ready); `people` are the names to choose from, `pictures` whether `shows` works; `heard`: a bot or webhook takes the messages. |
| `POST` | `/api/automations` | Admin | `{name, enabled, existing, days, when: {chats, types, words, notWords, minSize, maxSize, people, shows, alike}, do: {album, pin, forward, tell, trash}}` → `{id}`. `types` are `photo`, `video`, `audio`, `document`; sizes in bytes; `people` are names, `shows` a description of the picture, `alike` empty, `less` or `more` sure; `album` is an ID; `forward` a chat ID, `me` or `storage`. `trash` goes only with `tell`. `409` with code `TRASH_OFF` or `TOO_MANY` (50 at most). |
| `PUT` | `/api/automations/{id}` | Admin | The same fields, all of them. |
| `POST` | `/api/automations/preview` | Admin | The same fields, with `id` for a saved one. Changes nothing → `{total, bytes, files, now}`; `now` is how many it would handle right after saving. |
| `DELETE` | `/api/automations/{id}` | Admin | Remove it. What it did stays. |

## Webhooks

What [Tell other apps](CONFIGURATION.md#tell-other-apps) sends to an address of
the kind `json`, by `POST` with the event also in the header `X-Tgdl-Event`:

```json
{
  "event": "files", "sentAt": "2026-12-27T15:04:05Z", "version": "3.44.0",
  "text": "New files: 1 (1.2 MB)\n• Nature Shots: Sunrise",
  "count": 1, "size": 1258291,
  "files": [{
    "id": 812, "name": "IMG_812.jpg", "type": "photo", "size": 1258291,
    "path": "Nature Shots/images/IMG_812.jpg", "caption": "Sunrise",
    "messageId": 4711, "postedAt": "2026-12-27T15:03:58Z",
    "chat": {"id": "-1001234567890", "name": "Nature Shots"}
  }]
}
```

`path` is inside the downloads folder. More than 100 files come in several
requests. Other events have only `text` and, for problems, `over` (false when
it starts, true when it ends): `disk_low`, `disk_paused`, `disk_ok`, `account`,
`account_ok`, `monitor`, `monitor_ok`, `backup`, `daily`, `unsent` (what people took back), `gone` (posts deleted
on Telegram), `automation` (what an [automation](#automations) did), `test`. Answer with
any `2xx`; redirects are not followed. Anything else is tried again, after
`Retry-After` if you send it, otherwise after 1 minute, then twice as long each
time up to an hour. New files wait until they are taken; other events are
dropped after 24 hours, or when more than 50 wait.

With a signing key, `X-Tgdl-Signature` is `sha256=` and the HMAC-SHA256 of the
body in hexadecimal.

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/webhooks` | Admin | `{webhooks: [{id, name, kind, host, hasKey, enabled, events, chats, pictures, lastSentAt, lastError, waiting}]}`; never the address or key. |
| `POST` | `/api/webhooks` | Admin | Up to 20 (`409` `TOO_MANY`). `{kind, url, token, name, events: {files, problems, daily, gone, unsent, automation}, chats, pictures, lang, timezone}`; `kind` is `discord`, `ntfy`, `jellyfin` or `json`. |
| `PUT` | `/api/webhooks/{id}` | Admin | The same fields; what is missing stays, also `url` and `token`. `enabled` switches it on or off. |
| `DELETE` | `/api/webhooks/{id}` | Admin | Remove it with its address. |
| `POST` | `/api/webhooks/test` | Admin | The same fields, or `{id}` of a saved one. Sends a test now → `422` with the reason when it fails. |

API tokens cannot use these.

## Tokens

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/tokens` | Admin | `{tokens: [{id, name, scope, created, lastUsed}]}`. |
| `POST` | `/api/tokens` | Admin | `{name, scope}` with scope `save`, `read` or `full` → `{token, entry}`. The token is shown only here. |
| `DELETE` | `/api/tokens/{id}` | Admin | Locks the token out at once. |

## Auth

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/auth_check` | Public | `{configured, enabled, authenticated, role, person, passkey, setupRequired, guestEnabled, assistant, pictureSearch}`; the last two say whether the AI is on (for the admin) and whether pictures can be searched by what they show. `passkey` says, to someone not signed in, whether there is one for this address. `person` is `{name, download, until}` for someone who sees chosen chats (their `role` reads `guest`), else `null`. |
| `POST` | `/api/login` | Public | `{password, code?}` → sets the cookie and returns `{success, role}`. Wrong password: `401`. Two-step sign-in on and no `code`: `403` `TWO_STEP_REQUIRED`. Wrong code: `401` with `BAD_CODE` or `CODE_USED`; `429` `TOO_MANY_CODES` after 20 wrong codes in 15 minutes from all callers together. |
| `POST` | `/api/logout` | Public | Revokes the current session (if any), closes its WebSockets and clears the cookie. |
| `POST` | `/api/auth/setup` | Public, loopback only | First password, `{password}` (at least 8 characters). Refused through a proxy (`Forwarded`/`X-Forwarded-For` present) or from a non-loopback address. `409` once a password exists. |
| `POST` | `/api/auth/change-password` | Admin | `{currentPassword, newPassword}`, at least 8 characters and not the guest password. Signs out the other admin sessions and issues a fresh one. |
| `POST` | `/api/auth/guest-password` | Admin | Exactly one of `{password}`, `{enabled}` or `{clear: true}`. Changing or disabling guest access revokes guest sessions. |
| `GET` | `/api/auth/two-step` | Admin | `{enabled, since, recoveryLeft}`. |
| `POST` | `/api/auth/two-step/start` | Admin | `{password}` → `{secret, uri, qrImage}`. Nothing changes until it is confirmed. |
| `POST` | `/api/auth/two-step/confirm` | Admin | `{code}` within 15 minutes, from the same session → `{recoveryCodes}`. Ends every other admin session. |
| `POST` | `/api/auth/two-step/recovery-codes` | Admin | `{password, code}` → ten new `recoveryCodes`; the old ones stop working. |
| `POST` | `/api/auth/two-step/off` | Admin | `{password, code}`. |
| `GET` | `/api/auth/passkeys` | Admin | `{passkeys: [{id, name, host, created, lastUsed}], host}`; `host` is the address passkeys are made for here, empty where browsers have none. |
| `POST` | `/api/auth/passkeys/start` | Admin | `{password, code}` (`code` with two-step sign-in on) → the options for `navigator.credentials.create`, binary fields in base64url. `400` with the `code` `NO_PASSKEYS_HERE` without HTTPS or at a bare IP. |
| `POST` | `/api/auth/passkeys` | Admin | `{name, credential}` within 5 minutes, from the same session → `{id}`. |
| `DELETE` | `/api/auth/passkeys/{id}` | Admin | Remove one. |
| `POST` | `/api/login/passkey/start` | Public | The options for `navigator.credentials.get`. |
| `POST` | `/api/login/passkey` | Public | `{credential}` within 5 minutes, once → the session cookie. `401` with the `code` `BAD_PASSKEY`. |
| `POST` | `/api/login/telegram` | Public | `{data}`: `tgWebAppData` as Telegram gave it to the page, at most 10 minutes old → the session cookie. `403` `APP_OFF`; `401` `APP_STRANGER` (another account, or not signed for this bot) or `APP_LATE`. |
| `POST` | `/api/auth/reset/request` | Public | Prints a single-use reset token, valid 10 minutes, to the **server log/stdout**. The answer holds `ttlSeconds` and `twoStep`: whether two-step sign-in is on. |
| `POST` | `/api/auth/reset/confirm` | Public | `{token, newPassword, twoStepOff?}` sets a new admin password, signs out everybody, removes all passkeys and switches off opening the dashboard inside Telegram. Two-step sign-in stays on unless `twoStepOff` is `true`. |
| `POST` | `/api/maintenance/sessions/revoke-all` | Admin | `{confirm: true, password}`. Signs out every dashboard session, yours too. |

#### People

API tokens cannot use these. See [People](CONFIGURATION.md#people).

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/people` | Admin | `{people: [{id, name, chats, download, until, created, lastSeen}]}`, times in milliseconds, `until` `0` for no end. |
| `POST` | `/api/people` | Admin | `{name, chats: [chat ID], download, until}` → `{id, code}`. The code is not shown again; the link for it is `/login.html#<code>`. `400` with a `code`: `NAME`, `CHATS`, `UNTIL`; `409` `TOO_MANY` beyond 200. |
| `PUT` | `/api/people/{id}` | Admin | The same fields, all of them. Applies at once. |
| `POST` | `/api/people/{id}/code` | Admin | `{code}`: a new one. The old one stops working and the person is signed out. |
| `DELETE` | `/api/people/{id}` | Admin | Remove the person and sign them out. |

## Telegram accounts

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/accounts` | Admin | Loaded Telegram accounts. |
| `POST` | `/api/accounts/auth/begin` | Admin | Start the add-account wizard. Returns a wizard `sessionId`. |
| `POST` | `/api/accounts/auth/phone` | Admin | Wizard step: phone number. |
| `POST` | `/api/accounts/auth/qr` | Admin | Wizard step instead of the phone number: sign in by scanning a QR code from another Telegram app. Answers once the first code is ready (`state: "qr"` with `qrUrl`, `qrImage` as a PNG data URL, `qrExpires` in Unix ms); poll the wizard state for a refreshed code, `password`, `done` or `error`. |
| `POST` | `/api/accounts/auth/code` | Admin | Wizard step: login code. |
| `POST` | `/api/accounts/auth/2fa` | Admin | Wizard step: two-step verification password. |
| `POST` | `/api/accounts/auth/cancel` | Admin | Cancel the wizard. |
| `GET` | `/api/accounts/auth/{sessionId}` | Admin | Wizard state. |
| `DELETE` | `/api/accounts/{id}` | Admin | Remove an account. |
| `POST` | `/api/proxy/test` | Admin | Test a proxy before it is saved. |

## Chats and groups

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/dialogs` | Admin | Chats the accounts can see. Works without starting the monitor. If one account or folder fails, the chats that did load are returned with `incomplete: true`. Private chats are left out while their downloads are switched off, unless `?private=1` asks for them. |
| `GET` | `/api/dialogs/{id}/topics` | Admin | Forum topics of a group, `{topics: [...]}`. |
| `GET` | `/api/dialogs/{id}/comments` | Admin | The discussion group holding a channel's comments, `{comments: {id, name, username?, member}}`; `404 {error: "no_comments"}` when comments are off. |
| `POST` | `/api/dialogs/{id}/comments/join` | Admin | Joins that discussion group with the first account that can read the channel; same reply. Add it with `PUT /api/groups/{commentsId}` and `commentsOf: "<channel id>"`, which skips the channel's posts copied into the group. |
| `GET` | `/api/groups` | Guest | Configured chats with their settings and access state. The numbers of files are in `/api/downloads` and `/api/groups/{id}/stats`. |
| `PUT` | `/api/groups/{id}` | Admin | Save one chat's settings. `{"completed": true}` marks the chat **Backup completed** (#156): monitoring turns off and nothing more is downloaded from it; the reply adds `stoppedBackfills` and `cancelledDownloads`. `{"completed": false}` turns it off. While it is on, `{"enabled": true}` returns `409` with code `CHAT_COMPLETED`. |
| `POST` | `/api/groups/{id}/rules/test` | Admin | What [download rules](CONFIGURATION.md#download-rules) do with the last 200 messages. Optional `rules` and `filters` that are not saved yet; without them the saved ones are used. Reply: `scanned`, `media`, `passed` and `items` (`id`, `date`, `type`, `name`, `size`, `durationMs`, `text`, `pass`, `reason`: `type`, `size_limit`, `sender`, `topic`, `comments`, `words`, `not_words`, `extension`, `size`, `length`). Downloads and saves nothing. |
| `GET` | `/api/groups/{id}/stats` | Guest | Per-chat statistics. |
| `GET` | `/api/groups/{id}/files` | Guest | Files downloaded from one chat, latest first: `page` or `offset`, `limit` (default 50, at most 500), `type`. |
| `GET` | `/api/groups/{id}/photo` | Guest | Chat profile photo, downloaded on first request and then cached. |
| `POST` | `/api/groups/refresh-info` | Admin | Refresh chat names and details from Telegram (background). |
| `GET` | `/api/groups/refresh-info/status` | Guest | Progress of the above. |
| `POST` | `/api/groups/refresh-photos` | Admin | Refresh chat profile photos (background). |
| `GET` | `/api/groups/refresh-photos/status` | Guest | Progress of the above. |
| `DELETE` | `/api/groups/{id}/purge` | Admin | Remove a chat's downloads, files and settings (background). Not through the [trash](#trash): this cannot be undone. |
| `POST` | `/api/groups/{id}/delete-files` | Admin | Delete a chat's downloaded files only (background). Not through the trash either. |
| `GET` | `/api/groups/{id}/purge/status` | Guest | Progress of either purge. |

### Chat access

Deleted, restricted and unreachable chats.

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/chats/access` | Admin | Chats that are deleted, restricted or no longer readable, with Telegram's reason. |
| `POST` | `/api/chats/access/recheck` | Admin | *Check again*: re-test access (background). |
| `GET` | `/api/chats/access/recheck/status` | Admin | Progress of the re-check. |
| `POST` | `/api/chats/access/stop` | Admin | Stop the re-check. |
| `POST` | `/api/chats/access/remove` | Admin | Remove dead chats from the dashboard's list. |
| `GET` | `/api/chats/lookup?q=` | Admin | Resolve a username, link or ID to a chat. |
| `POST` | `/api/chats/{id}/leave` | Admin | *Leave / remove from Telegram* for one chat: `{accountId, confirm}` with the chat ID as `confirm`. |
| `POST` | `/api/chats/leave-batch` | Admin | Leave several dead chats from one account, `{accountId, ids, deleteFiles, confirm}`: up to 500, `confirm` is their number. |
| `GET` | `/api/chats/leave-batch/status` | Admin | Progress of the batch leave. |
| `POST` | `/api/chats/{id}/follow-migration` | Admin | Move a basic group's settings to the supergroup it was upgraded to. |

### Import a Telegram Desktop export

See [Configuration](CONFIGURATION.md#import-a-telegram-desktop-export). One at a
time. Every answer but those of the uploads is `{job}`, `null` without one:
`state` (`scanning`, `ready`, `importing`, `done`, `error`, `cancelled`), `chats`
(`key`, `groupId`, `name`, `type`, `here`, `messages`, `newMessages`, `files`,
`newFiles`, `newBytes`, `left`, `first`, `last`, `done`, and for exports made of web pages `ask`, with `own` or the name of the
chat it goes to in `into`), `read` and `total`
messages, the `messages` and `files` brought in, `failed` and `problems`.

| Method | Path | Access | Notes |
| --- | --- | --- | --- |
| `GET` | `/api/telegram-export` | Admin | The job. |
| `POST` | `/api/telegram-export/scan` | Admin | `{folder}` (a path on the server) or `{upload}` (an ID from below). `400` with a `code`: `path`, `no_folder`, `no_export`. A job that ends as `error` may have the code `not_export` or `broken`. |
| `PUT` | `/api/telegram-export/chat` | Admin | `{key, groupId, name, type}` says which chat one with `ask` is; an empty `groupId` keeps it as a chat of its own. `409` with the `code` `other_chat` (other messages have the same numbers there) or `taken`. |
| `POST` | `/api/telegram-export/import` | Admin | `{chats: [key], files}` with `files` `copy`, `move` or `none`. `507` without enough free space. |
| `POST` | `/api/telegram-export/cancel` | Admin | Stop; what was brought in stays. |
| `DELETE` | `/api/telegram-export` | Admin | Forget the export and remove uploaded files. |
| `POST` | `/api/telegram-export/uploads` | Admin | `{bytes}` → `{id}`. Starts a new upload and ends the one before. |
| `PUT` | `/api/telegram-export/uploads/{id}?path=` | Admin | One file of the export as the request body; `path` is its place in the export folder. |

### Import an existing collection

See [Configuration](CONFIGURATION.md#import-an-existing-collection). One
import at a time; progress is also sent as the `import_progress`
WebSocket event.

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/import/scan` | Admin | Body `{groupId, folder}` (absolute server path). Starts the scan: files, then the chat's history (metadata only), then matching. `409` while another import runs. |
| `GET` | `/api/import` | Admin | The job (`state`: `scanning`, `ready`, `applying`, `done`, `error`, `cancelled`), `counts` (`matched`, `review`, `unmatched`, `missing`, `already`) and, when not running, `lists` (first 500 of each). |
| `POST` | `/api/import/apply` | Admin | Body `{mode, matched, skip, picks}`: `mode` is `copy`, `move`, `in_place` or `archive`; `matched: true` imports every confident match except the `skip` file paths; `picks` is `[{file, messageId}]` for reviewed files. |
| `POST` | `/api/import/cancel` | Admin | Stop the running scan or import. |
| `DELETE` | `/api/import` | Admin | Discard the finished scan. |

### Message links

Catalog entries without their Telegram message (a file added by
*Re-index from disk* whose name has no message number gets a negative
placeholder `message_id`). Tools → Recovery → *Message links*. One scan at a
time; progress is also sent as the `relink_progress` WebSocket event. Only
catalog fields change; files, paths and history stay as they are.

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/maintenance/relink` | Admin | `unlinked` (entries without a message, stories excluded), the `job` (`state`: `scanning`, `ready`, `applying`, `done`, `error`, `cancelled`; `chats` with `state`, `error`, `messagesScanned`; `fillable`; `applied`), `counts` (`matched`, `review`, `duplicate`, `not_found`, `unscanned`, `linked`) and, when not running, `entries` (first 1000, each with `downloadId`, `groupId`, `name`, `size`, `path`, `status`, `method`, `message` or `candidates`). |
| `POST` | `/api/maintenance/relink/scan` | Admin | Body `{groupId}`; empty scans every chat with unlinked entries. Reads each chat's history (metadata only) and matches with the import matcher. `409` while a relink runs. |
| `POST` | `/api/maintenance/relink/apply` | Admin | Body `{matched, skip, picks, fill}`: `matched: true` links every confident match except the `skip` download IDs; `picks` is `[{downloadId, messageId}]` for reviewed entries; `fill: true` also fills in `telegram_media_*` and the topic on linked entries that lack them. A message that already has its own entry is skipped. |
| `POST` | `/api/maintenance/relink/cancel` | Admin | Stop the running scan or apply. |
| `DELETE` | `/api/maintenance/relink` | Admin | Discard the finished scan. |

### Message archive

Saved text of chats with `archiveMessages` on (see
[Configuration](CONFIGURATION.md#message-archive)).

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/chats/{id}/messages` | Admin | Saved messages, oldest first in the page. Query: `limit` (1–200, default 60), `before` / `after` (message ID), `topic` (forum topic ID), `q` (search text). Jump instead of paging with `around=<message id>` (page centred on it), `date=<unix seconds>` (first message at or after it), `oldest=1` or `unseen=1` (around the first new message; the newest page without one); these add `jump: {anchor, found}`, where `found` is false when that message was never saved. Returns `messages`, `hasOlder`, `hasNewer`, `total`, `deleted`, `firstDate`, `lastDate`, `enabled` and the chat's `topics`. Each message carries its `media` (downloaded files with `id`, `fullPath`, `type`, `storage`) a short `reply` preview and `edits`, the number of earlier texts. Without `before` / `after`, `firstUnseen` is the first new message (0: none). `cursor` goes into `upTo` of `/seen`. |
| `GET` | `/api/messages/search` | Admin | Search the saved messages of every chat and the spoken words and visible text of their files, newest first. Query: `q` (at least 2 characters; words in any order, `"exact phrases"`), `show` (`edited` or `deleted`: only those, newest change first; `q` may then be empty), `chat` (chat ID), `from` / `to` (unix seconds, `to` not included), `limit` (1–100, default 40), `before` (the `next` of the previous page). Returns `messages` (`groupId`, `id`, `date`, sender, `snippet`, media, `deleted`; with `show` also `changedAt` and `earlier`, the text before the last edit; for spoken words `speech: true`, `at` in milliseconds, `fileId`, `path` and `archive`, whether the message itself is saved; for text in a picture or video the same with `picture: true`), `next` (empty on the last page) and `terms`; the first page adds `total` and `chats` (`groupId`, `count`), which ignore `chat`. |
| `GET` | `/api/chats/{id}/messages/{message}/edits` | Admin | Every text a saved message had, oldest first: `texts` with `date`, `replacedAt` (`0` for the current one), `text` and `entities`. |
| `GET` | `/api/chats/{id}/messages/export?format=json\|html` | Admin | Download the whole archive of one chat, oldest first. |

### Unseen content badges (#148)

The dashboard remembers, per chat, how far it has looked at downloaded files
and at archived messages. Anything that arrived after that point is "new".
This is dashboard state stored in the database (`tgdl_chat_seen`); it
survives restarts and is shared by every admin browser. Telegram's own read
status is never read or changed.

All three routes are **admin only** (guests get 403).

Counting rules:

| Field | What counts |
|---|---|
| `photos` | new files of type photo, image, sticker |
| `videos` | new files of type video |
| `audio` | new files of type audio (voice included) |
| `files` | every other new file (documents, stories, ...) |
| `messages` | new archived messages (chats with "Save all messages") that are not deleted, not service messages, and have no downloaded file |
| `total` | `messages + photos + videos + audio + files` |

A message whose file was downloaded is counted once, as its file. Only files
that are on disk or in an archive location count (the same rule as the
sidebar file count). Backfilled content counts as new: it is new to the
library.

Cursors: media uses `downloads.id`, messages use `tgdl_chat_messages.archived_at`
(unix ms). Both only move forward. On upgrade the migration records the
current end of the library as the baseline, so existing content is not
flagged. Chats without their own row use that baseline, so a chat added
later starts counting from its first download.

#### GET /api/chats/unseen

Only chats with something new are listed.

```json
{
  "groups": {
    "-1001234567890": { "messages": 2, "photos": 3, "videos": 1, "audio": 0, "files": 1, "total": 7 }
  },
  "cursor": { "media": 18234, "messages": 1765958400123 }
}
```

`cursor` is the end of the library at the time of the read. Pass it back as
`upTo` when marking seen so content that arrived after the page was drawn
stays new.

#### POST /api/chats/{id}/seen

Body (optional, defaults to `{"scope":"all"}`):

```json
{ "scope": "media" | "messages" | "all", "upTo": { "media": 18234, "messages": 1765958400123 } }
```

`media` clears photos, videos, audio and files; `messages` clears the
message count; `all` clears both. `upTo` is clamped to the current end of the
library; omitted or 0 means "everything so far". A chat marked for the first
time starts from the baseline for the other scope.

With `message` (a message id) instead of `scope`, that message and everything
written before it is seen, files included, as far as it was here at `upTo`. An id
before the one already read changes nothing.

`400` for an unknown scope or an empty/oversized id. Response:
`{"success": true, "groupId": "...", "scope": "all"}`.

#### POST /api/chats/{id}/unseen

`{"message": 1234}` makes that message and everything after it new again; without
it, the last one of the chat. `404` when the chat has nothing.

#### POST /api/chats/seen-all

Same body as above (`id` not needed). Moves every chat's cursor, and the
baseline for chats without a row, to `upTo` / the current end. Response:
`{"success": true, "scope": "all"}`.

#### WebSocket: `unseen_changed` (admin sessions)

`{"type":"unseen_changed","payload":{...}}`, sent

- when a chat (or all chats) is marked seen: payload `{"groupId": "<id or empty for all>", "scope": "..."}`;
- when archived messages were stored: payload `{"reason": "new"}`, coalesced to at most one per second.

New downloads are already announced by `download_complete`; the dashboard
re-reads the counts on either event (debounced ~1.5 s).

#### Dashboard preference

`config.dashboard.unseenBadges`: `"unified"` (default) | `"separate"` | `"both"` | `"none"` — how the sidebar shows the counts (Settings → Dashboard → New content badges). The "New only" sidebar filter is a per-browser setting (`localStorage tgdl.sidebar.unseenOnly`).

`config.dashboard.openAt`: `"unseen"` (default) | `"newest"` | `"last"`, and `config.dashboard.markSeen`: `"scroll"` (default) | `"open"` | `"manual"`; see [New-content badges](CONFIGURATION.md#new-content-badges).

## Downloads and library

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/stats` | Guest | Library totals for the dashboard header. |
| `GET` | `/api/downloads` | Guest | The chats that have files, with their number and size. |
| `GET` | `/api/downloads/all` | Guest | Paged list of all downloads (gallery): `{files, total, page, totalPages}`. Query: `page`, `limit` (default 50, at most 500; 200 for the search), `type` (`images`, `videos`, `audio`, `documents`), `pinned`, `pinnedFirst` and what the rows below name. Local items other than stories carry `messageLink`: `linked` with `messageId`, or `unlinked` when the entry has no Telegram message yet (see [Message links](#message-links)). `sort`: `posted` (newest post first), `posted_asc`, `liked` (most reactions first) or `size`; without it, the latest download comes first. Items carry `postedAt` (unix ms), `caption`, `reactions` and `views` when known. `/api/downloads/{groupId}` and the search take and return the same. |
| `GET` | `/api/downloads/search` | Guest | Search the library: `q` is matched against file names, captions and chat names; every word has to be found, `"a phrase"` as it is. Best match first, `order=newest` for the latest download first, or `sort`. |
| `GET` | `/api/downloads/undated` | Guest | `{left, uncounted, reading}`: files whose post date, and whose reactions, were not read yet, and whether an account is connected to read them. |
| `GET` | `/api/downloads/{id}` | Guest | Downloads of one chat (`{id}` is the chat ID). |
| `GET` | `/api/albums` | Guest | Albums by name with `count`, `cover` (a download ID) and, for a saved search, `search`. For the admin also `people`: `{id, name, count}` of everybody with a name. |
| `GET` | `/api/playable/{id}` | Guest | A copy of a video for browsers that cannot show it. Starts making it and answers `{state}`: `working` (`percent`, `ahead` = videos before it), `ready` (`url`) or `no` with a `reason`: `fine` (plays as it is), `no_picture`, `no_ffmpeg`, `no_room`, `away`, `failed`. Ask again every second or two; a waiting one nobody asks about is dropped after 30 seconds. |
| `GET` | `/api/playable/{id}/file` | Guest | The copy, with `Range`. |
| `GET` | `/api/music?ids=1,2,3` | Guest | `files`: `title`, `artist`, `album`, `durationMs` and `lyrics` (whether there are any) of up to 50 audio files, read from the files themselves with ffprobe and kept. |
| `GET` | `/api/music/{id}/lyrics` | Guest | `text`: the words in the file, plain or with `[mm:ss.xx]` times. |
| `GET` | `/api/downloads/all?file={id}` | Guest | One file by its id, or an empty list. |
| `GET` | `/api/downloads/all?gone=1` | Guest | Files whose post was deleted on Telegram, latest first; `goneAt` says when. `gone` of `/api/albums` has their `count` and `cover`. |
| `GET` | `/api/downloads/all?from={s}&to={s}` | Guest | Files posted from, and before, these times (unix seconds; one is enough), newest post first unless `sort` says otherwise. Also on `/api/downloads/{groupId}` and `/search`. |
| `GET` | `/api/timeline` | Guest | `{months: [{month: "2024-03", count}]}` by post date, latest first. Query: `zone` (IANA name, default UTC) and what narrows the library: `groupId`, `q`, `type`, `pinned`, `album`, `tag`, `gone`, `include`. |
| `GET` | `/api/year` | Guest | [Year in review](CONFIGURATION.md#year-in-review): `{year, from, to, files, size, years: [{year, files}], months: [{from, to, files, size}], kinds: [{type, files, size}], chats: [{id, name, files, size}], chatsTotal, busiest: {from, to, files}, liked, written}`. Query: `year` (2013 to this one; default: the latest that is over and has files), `zone`. Guests get no `written`. |
| `GET` | `/api/on-this-day` | Guest | [This day in earlier years](CONFIGURATION.md#on-this-day-and-going-to-a-month): `{day, library, years: [{year, from, to, total, files, written, messages}]}`. Query: `day` (`2026-12-28`, default today), `zone`, `limit` (files per year, default 12), `messages=0`. Guests get no messages. |
| `GET`, `PUT` | `/api/on-this-day/settings` | Admin | `{library, without}`: whether the line above the library shows, and the chat IDs that never come up. What is left out stays. |
| `GET` | `/api/unsent` | Admin | [Unsent messages](CONFIGURATION.md#unsent-messages), latest first: `{items, total, next, enabled}`. Query: `chat`, `q`, `before` (the last answer's `next`). An item has `id, groupId, messageId, kind` (`private`, `groups`, `channels`), `chat, sender, senderId, date, deletedAt, text, before` (its first words, when it was edited), `entities` and `media` (`kind, name, size, seconds, file`: `here`, `library` with `downloadId`, or `missing`). |
| `GET` | `/api/unsent/{id}/file` | Admin | The file of an unsent message. |
| `DELETE` | `/api/unsent` | Admin | `{ids}` or `{all: true}`. |
| `GET`, `PUT` | `/api/unsent/settings` | Admin | `PUT` takes any of `enabled`, `hours`, `private`, `groups`, `channels`, `files`; what is left out stays. Both answer `{settings, waiting, kept, watching}`; `watching`: an account is connected. |
| `GET` | `/api/downloads/all?person={name}` | Admin | Files that show somebody of this name. A search (`q`) by the admin finds names, too. |
| `GET` | `/api/albums/{id}` | Guest | Name and search of one album. Its files: `album={id}` on `/api/downloads/all` and `/api/downloads/search`. |
| `GET` | `/api/albums/hashtags` | Guest | Hashtags in captions, most used first (`limit`). Their files: `tag=` on the same lists. |
| `POST` | `/api/albums` | Admin | Create: `{name, ids}`, or `{name, search: {q, type, groupId, tag, person}}` for a saved search. `person` is a name of somebody on the page of faces. |
| `PATCH` | `/api/albums/{id}` | Admin | Rename: `{name}`. |
| `DELETE` | `/api/albums/{id}` | Admin | Delete the album. Its files stay. |
| `POST` | `/api/albums/{id}/files` | Admin | Add `{ids}`, or take them out with `remove: true`. |
| `POST` | `/api/albums/containing` | Admin | How many of `{ids}` each album has. |
| `GET` | `/api/watch` | Admin | Unfinished videos and recordings of 5 minutes or more that were played for at least 30 seconds, latest first, up to 50, as in the library lists. `watched` is the part played (0 to 1), `watchLeft` the seconds left. |
| `GET` | `/api/watch/{id}` | Admin | `{known, position, duration, done}` of one file, in seconds. |
| `PUT` | `/api/watch/{id}` | Admin | Save `{position, duration}` in seconds; near the end the file counts as `done`. |
| `DELETE` | `/api/watch/{id}` | Admin | Take a file off the list. Its position is kept. |
| `POST` | `/api/downloads/{id}/pin` | Admin | `{pinned}`: pin or unpin one download. |
| `POST` | `/api/downloads/pin` | Admin | `{ids, pinned}`: pin or unpin up to 5000 downloads. |
| `POST` | `/api/downloads/bulk-delete` | Admin | `{ids}` or `{paths}`, up to 2000: delete downloads and their files (background). `409` `ALREADY_RUNNING` while another delete runs. They go to the [trash](#trash); `dedup_delete_done` has the batch as `trash`. |
| `POST` | `/api/downloads/bulk-zip` | Admin | `{ids}`: stream these downloads as a ZIP. Archived files are read from their location; missing ones are left out. |
| `GET` | `/api/files/archive-list` | Admin | `?path=`: what is inside a ZIP file of the library. Other archives answer `supported: false`. |
| `DELETE` | `/api/file?path=` | Admin | Delete one file under the downloads folder → `{success, trash}`; `trash` is the batch to restore, empty while the trash is off. |
| `GET` | `/api/thumbs/{id}` | Guest | Thumbnail image for a download. |
| `GET` | `/api/seekbar/meta/{id}` | Guest | Video seekbar sprite metadata. |
| `GET` | `/api/seekbar/sprite/{id}` | Guest | Video seekbar sprite image. |
| `GET` | `/api/files/token` | Guest | Short-lived file token, `{token, exp}`, valid 15 minutes for the caller's role. |

### Media files

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET`, `HEAD` | `/files/{path}` | Guest, or file token | A file from the downloads folder (`TGDL_DOWNLOADS_DIR` if set). Supports range requests. Sent as a download; with `inline=1` it opens in place. Instead of a cookie, `?token=<value from /api/files/token>` works too, which is useful for external players. The token opens `/files/` and nothing else. |
| `GET` | `/photos/{id}` | Guest | Cached profile photo from `data/photos/`. |

### A chat on Telegram

What the **On Telegram** page of a chat uses. Admin only. The chat is read
with the account it is tied to, or else with the first account that can open
it. Nothing is stored except by the download; what is played stays in memory for a while.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/api/telegram/{id}/media` | 60 messages with media, newest first: `{items, total, next, done, name, groupId}`. Query: `kind` (`visual` = photos and videos, `photos`, `videos`, `files`, `music`, `voice`, `gifs`), `before` (the last answer's `next`), `until` (unix time), `q` (words in the caption or file name). An item has `messageId, date, type, name, size, width, height, durationMs, caption, reactions, views, albumId, link, blur` (a tiny JPEG), `picture`, `play` (a video or audio file) and `have`: `here`, `elsewhere` (the same file came from another message), `missing` (downloaded, the file is gone) or `queued`; `file` is the library's copy. |
| `GET` | `/api/telegram/{id}/picture/{message}` | A small picture of the message's media, `large=1` for a larger one. `404` when there is none. |
| `GET` | `/api/telegram/{id}/play/{message}` | A video or audio file straight from Telegram, with `Range`. `404` when the post is gone, `415` for other files. |
| `POST` | `/api/telegram/{id}/download` | `{messageIds}`, at most 100. Answers `{queued, present, gone, added}`: lists of message IDs, and how many were new in the queue. |
| `POST` | `/api/telegram/{id}/have` | `{messageIds}`: `{files}` by message ID, for those the library has. |

Errors carry a `code`: `FLOOD_WAIT` (429, with `wait` in seconds), `SLOW`
(504), `UNREADABLE` (502), `NO_ACCOUNT`, `CHAT_COMPLETED`, `PURGE` (409).

### Message media actions (#147)

Contextual actions for one message's media, used by the gallery tile menu,
the media viewer and the conversation view. Both routes are **admin only**
(guests get 403).

#### `POST /api/messages/download`

Downloads, or downloads again, the media of archived/catalogued messages
from Telegram. Each message goes through the same durable queue as a pasted
message link (`POST /api/download/url`), keyed by chat + message, so:

- the result lands on the message's own catalog entry
  (`UNIQUE(group_id, message_id)`): the entry keeps its id, pin, tags, NSFW
  marks and other metadata; nothing is duplicated;
- a redownload writes the new copy under a new file name and the old file is
  removed only after the entry points at the new one (download first, swap
  second);
- the same message requested twice while it waits in the queue is queued
  once.

Body:

```json
{ "items": [{ "groupId": "-1001234567890", "messageId": 42 }], "redownload": false }
```

`{ "groupId": "...", "messageId": 42, "redownload": true }` (one item) is
accepted too. At most 50 items per request; `groupId` may be a string or a
number.

- `redownload: false` (Download from Telegram): a message whose file is on
  disk is answered `present` and not queued.
- `redownload: true` (Redownload from Telegram): the file is checked first,
  exactly like `POST /api/downloads/{id}/verify`. An intact file (stored
  SHA-256 matches, or no SHA-256 on record and the size equals Telegram's
  reported size) is answered `intact` with `hashChecked` and is **not**
  queued. Only a missing, empty, wrong-size or hash-mismatched file (or an
  entry with no local file) is queued; the result then carries `verify`
  with that check's status. The downloader drops the old file as a reuse
  candidate (cached hash cleared, size and SHA-256 compared) and fetches a
  fresh copy.

Response `200`:

```json
{ "success": true, "results": [
  { "groupId": "-1001234567890", "messageId": 42, "ok": true, "status": "queued", "id": 815, "mediaType": "videos" }
] }
```

| `status` | Meaning |
|---|---|
| `queued` | Added to the download queue. A `download_complete` WebSocket event with the same `groupId` + `messageId` follows when it lands. |
| `already_queued` | Already waiting in the queue; nothing added. |
| `present` | Download only: the file is already on disk (`id` is its entry). |
| `intact` | Redownload only: the file checked out, nothing queued. `hashChecked: true` = SHA-256 matched; `false` = no SHA-256 on record, size matches Telegram's. |
| `error` | Not queued; see `error` and `code`. |

Error `code`s: `NOT_LINKED` (message id ≤ 0 or not a message id),
`STORY` (story entries), `DUPLICATE` (same message twice in one request),
`ARCHIVED` (entry moved to an archive location: restore it from Storage),
`REMOTE` (cluster peer's copy), `UNREADABLE` (redownload: the current
file could not be read — check the disk first), `CHAT_UNREACHABLE` (the chat cannot be
reached). Telegram errors (message deleted, no media, account access) come
back as `error` text. When Telegram is not set up at all the response is
`500` (no API credentials) or `409` (no account) with `error` and the
per-item `results`.

#### `POST /api/downloads/{id}/verify`

Checks the local file of one catalog entry. Read only: nothing is pruned,
rewritten or re-hashed into the catalog.

Checks, in order: the entry has a local path; the file exists; it is not
empty; its size equals Telegram's reported size (`telegram_media_size`, or
the catalog `file_size` when Telegram's is unknown); and, when the catalog
has a SHA-256 (`file_hash`), the file hashes to it.

Response `200`:

```json
{ "id": 815, "groupId": "-1001234567890", "messageId": 42, "status": "hash_mismatch", "ok": false,
  "size": 1048576, "expectedSize": 1048576, "hashChecked": true, "canRedownload": true,
  "telegramLink": "https://t.me/c/1234567890/42" }
```

| `status` | Meaning |
|---|---|
| `ok` | Intact. `hashChecked: false` means only the size could be checked (no SHA-256 on record). |
| `missing` | No file at the catalog path. |
| `not_local` | The entry has no local file path. |
| `empty` | 0 bytes. |
| `size_mismatch` | Size differs from `expectedSize` (probably incomplete). |
| `hash_mismatch` | Bytes differ from the catalog SHA-256 (probably corrupt). |
| `unreadable` | The disk refused to read it (`error` has the reason). |
| `archived` | Moved to an archive location. |
| `remote` | A cluster peer's copy. |

`canRedownload` is true for `missing`, `not_local`, `empty`,
`size_mismatch` and `hash_mismatch` when the entry is linked to a real
Telegram message (not a story, message id > 0). `404` for an unknown id.

#### `telegramLink` on gallery items and archived messages

`GET /api/downloads/all|search|{groupId}` items that carry `messageId`
(`messageLink: "linked"`) and the messages of `GET /api/chats/{id}/messages`
now include `telegramLink`, the t.me address of the original message:

- `https://t.me/<username>/<message>` when the chat's public username is
  saved in its settings,
- otherwise `https://t.me/c/<channel id>/<message>` (opens for members),
- `/<topic>/` is inserted for forum topics other than General (archived
  messages only).

Only channels and supergroups (marked `-100…` IDs) have message links; the
field is absent for private chats, basic groups, stories, unlinked entries
and cluster peers' items.

## Queue and jobs

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/queue/snapshot` | Admin | Current download queue. `queued` lists the next 1000 jobs in the order the engine will start them; each carries `queuePos` (1 = next) and `priority` (`1` high, `0` normal, `-1` low). It also carries `forwardQueue`, the first page of the [forward queue](#forward-queue). |
| `POST` | `/api/queue/{key}/pause` | Admin | Pause one item. Queue actions other than `priority` and `clear-finished` need the engine to run and answer `409` when it does not. |
| `POST` | `/api/queue/{key}/resume` | Admin | Resume one item. |
| `POST` | `/api/queue/{key}/cancel` | Admin | Cancel one item. |
| `POST` | `/api/queue/{key}/retry` | Admin | Retry one failed item. |
| `POST` | `/api/queue/{key}/priority` | Admin | `{"priority":"high"\|"normal"\|"low"}`. Changes when a queued item starts; a running download continues. Works while the engine is stopped. |
| `POST` | `/api/queue/batch` | Admin | Apply one action to up to 1000 items: `{"keys":[…],"action":"pause"\|"resume"\|"cancel"\|"retry"\|"dismiss"\|"priority"}`, with `"priority":"high"\|"normal"\|"low"` for `priority`. |
| `POST` | `/api/queue/download/pause` | Admin | Pause the download queue only. |
| `POST` | `/api/queue/download/resume` | Admin | Resume the download queue. |
| `POST` | `/api/queue/pause-all` | Admin | Pause everything, the forward queue included. |
| `POST` | `/api/queue/resume-all` | Admin | Resume everything, the forward queue included. |
| `POST` | `/api/queue/cancel-all` | Admin | Cancel what waits in the download queue. |
| `POST` | `/api/queue/retry-all` | Admin | Retry all failed items. |
| `POST` | `/api/queue/clear-finished` | Admin | Clear finished items. |
| `GET` | `/api/jobs` | Admin | Not used in 3.x: no job runs here, so `jobs` is empty and the two routes below find nothing. Long tasks have `…/status` routes of their own. |
| `GET` | `/api/jobs/{id}` | Admin | One job. |
| `POST` | `/api/jobs/{id}/cancel` | Admin | Cancel a job. |

### Download order

The engine starts queued jobs in this order of groups: self-destructing
media, jobs set to high priority, live and explicit requests, history
backfill, jobs set to low priority. Inside each group,
`download.schedule` in `POST /api/config` decides:

| Field | Values | Default |
|---|---|---|
| `policy` | `order` (queue order), `smallest`, `largest`, `threshold` (files below `thresholdMB` first) | `order` |
| `thresholdMB` | number above 0 | `50` |
| `maxWaitMin` | 0–10080. With a size policy, a job that has waited longer starts first, oldest first. `0` turns this off. | `120` |
| `hours` | [Download hours](CONFIGURATION.md#download-hours): `enabled`, `from` and `to` (`HH:MM`), `timezone` (IANA name). Send all four to turn it on. | off |

A change applies to jobs already queued; running downloads continue. Priority
and schedule changes send `queue_changed` with `op` `priority`, `schedule` or
`batch` (`action: "priority"`); reload the snapshot for the new order.

### Queue: finished history, low-disk pause, download order (#147)

#### More fields of GET /api/queue/snapshot

- `recent` holds the 100 most recently finished jobs and failed jobs beyond them, up to 1000 (newest first). Older failed jobs are read with `GET /api/queue/finished`.
- Further fields:
  - `finishedTotals`: `{ "failed": n, "cancelled": n, "done": n }`. These are the true counts in the durable queue (`cancelled` = stored `skipped`, `done` = `completed`).
  - `disk`: the low-disk guard, same shape as `GET /api/queue/disk`.
  - `schedule`: the active download order, `{ "policy": "order|smallest|largest|threshold", "thresholdMB": 50, "maxWaitMin": 120, "hours": { "enabled", "open", "from", "to", "timezone" } }`. `hours.open` is false while downloads wait.

#### GET /api/queue/finished (admin)

Lists finished jobs of one status, newest first (by finish time). Works while the engine is stopped.

| Query | Default | Notes |
|---|---|---|
| `status` | `failed` | `failed`, `cancelled` or `done` |
| `offset` | `0` | non-negative integer |
| `limit` | `200` | 1 to 500 |

Response: `{ "status", "items": [queue rows, same shape as snapshot.recent], "total", "offset", "limit", "hasMore" }`. Invalid parameters return 400.

#### GET /api/queue/disk (admin)

The guard's last measurement. It is not re-measured on this call.

```json
{ "enabled": true, "paused": false, "reason": "", "freeBytes": 0, "minFreeBytes": 1073741824,
  "resumeBytes": 1181116006, "override": false, "checkedAt": 0, "error": "" }
```

- `reason`: `low_disk` means free space is below `download.minFreeGB`. `disk_full` means a download failed with ENOSPC, or on Windows ERROR_DISK_FULL / ERROR_HANDLE_DISK_FULL.
- `resumeBytes`: the free space at which claiming resumes on its own. It is the larger of the threshold and the size of the file that hit a full disk, plus a hysteresis of a tenth of that amount, kept between 64 MiB and 1 GiB.
- `override`: "Resume anyway" is in effect. It stays on until free space recovers or a download hits a full disk again.
- The downloads folder path is never included.

#### POST /api/queue/disk/recheck (admin)

The body is optional: `{ "force": false }`.
- Without force ("Check again"), it measures now. If there is room, the queue resumes. This also ends the 30 s minimum hold that follows a disk-full error.
- With `force: true` ("Resume anyway"), the queue resumes even when free space is below the threshold.

Response: the updated disk status. A `queue_disk_status` WS event is broadcast as well.

#### WS event `queue_disk_status`

`{ "type": "queue_disk_status", "payload": <disk status> }`. It is sent to all sessions when the guard pauses or resumes, and after a recheck.

#### Config `download.route` (3.21.3)

- `"auto"` (default when missing), `"media"` or `"regular"`. See [Configuration](CONFIGURATION.md).
- `POST /api/config` returns 400 for any other value, including null.
- It takes effect on save for downloads that start afterwards. `TGDL_FILE_DC` overrides it.

#### Config `download.minFreeGB`

- A number from 0 to 1048576, in GiB (decimals allowed). The default is 1 when the key is missing. 0 turns the threshold off; a disk-full error still pauses claiming.
- `POST /api/config` returns 400 for anything else, including null, a string or a negative value.
- It takes effect on save, without a restart.

#### Behaviour

- Workers check free space before claiming, at most every 5 s. Idle workers poll every second, so the queue resumes on its own after space is freed.
- While the guard is paused, jobs stay `pending`. This is separate from the operator's queue pause (`globalPaused`).
- A download that fails with a disk-full error goes back to `pending` with its attempt refunded (the same path as a FLOOD_WAIT). It never counts toward `download.retries`.

## Forward queue

Durable forward jobs (3.5.0 and later); how they move between states is in
[Forward queue](GO-FORWARD-QUEUE.md). All routes are admin-only. Changes are
announced with the `forward_queue_changed` WebSocket event.

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/forward-queue` | Admin | `?page=N` (50 jobs per page). Returns counts (`total`, `pending`, `active`, `forwarded`, `failed`, `interrupted`, `uncertain`, `notApplicable`), `paused`, `workerStatus` (`running` or `paused`), `concurrency`, `capacity`, `intervalSec`, `page`, `pageSize`, `hasMore`, `items` (pending, running, uncertain, failed and interrupted jobs) and `recent` (the last 10 forwarded). Each job has `id`, `groupId`, `groupName`, `messageId`, `fileName`, `topicId`, `destinations`, `destinationStates` (per destination: `settings`, `status`, `method`, `reason`, `fallbackReason`, `directFailed`, `destinationMessageId`), `stage`, `status`, `reason`, `attempts`, `retryAt` and `createdAt` (unix ms). |
| `POST` | `/api/forward-queue` | Admin | Forward library items: `{ids: [...]}` (download IDs) or `{paths: [...]}`, 1–100 completed downloads, plus `destination` (required) and an optional `caption`. Items already pending, running, forwarded or uncertain for that destination are skipped. `202 {success, queued, skipped}`. `409` when the source chat has no forward account. |
| `POST` | `/api/forward-queue/backfill` | Admin | Forward a chat's earlier downloads: `{groupId, destination, caption, beforeMessageId, limit}` (`limit` 1–100, default 50; newest first, below `beforeMessageId` when set). `202 {success, scanned, queued, skipped, nextBeforeMessageId, hasMore}`; pass `nextBeforeMessageId` back to continue. |
| `POST` | `/api/forward-queue/pause` | Admin | Pause forwarding only. `{success, bucket: "forward", paused: true}`. |
| `POST` | `/api/forward-queue/resume` | Admin | Resume forwarding. `{success, bucket: "forward", paused: false}`. |
| `POST` | `/api/forward-queue/retry-all` | Admin | Return every `failed` and `interrupted` job to the queue (never `uncertain` ones). They keep their attempt count, so a job that used up its 5 attempts gets one more. `{success, retried}`. |
| `POST` | `/api/forward-queue/{id}/retry` | Admin | Retry one `failed` or `interrupted` job with a fresh attempt count. `409` for any other state. |
| `POST` | `/api/forward-queue/{id}/reconcile` | Admin | Settle an `uncertain` job: `{action: "sent"}` marks its uncertain destinations forwarded; `{action: "resend", confirmDuplicateRisk: true}` queues them again. Optional `destinationIndex` limits it to one destination. Audited. Returns `{success, status, warning}`; `409` when the job is not uncertain. |
| `PUT` | `/api/forwarding/default-protection` | Admin | `{protect: true}` or `{protect: false}`: the default for protected forwarded copies (`forwarding.protect`). `{success}`. |

## History backfill

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/history` | Admin | Start a backfill of a chat's older messages: `{groupId, limit, mode, offsetId, offsetDate, minDate}`. `limit` is 1 to 50,000 messages (default 100), `0` for no limit. `offsetDate` takes only messages sent before it (Telegram's `offset_date`), `minDate` stops at messages sent before it; both are unix seconds, `YYYY-MM-DD` (UTC) or RFC 3339. Returns `409` with code `ALREADY_RUNNING`, `CHAT_UNREACHABLE` if the chat can't be read, or `CHAT_COMPLETED` if it is marked Backup completed. |
| `GET` | `/api/history` | Admin | Running backfills, and those that ended in the last 5 minutes. |
| `GET` | `/api/history/jobs` | Admin | `active`, and `recent`: the last 30 that ended. |
| `GET` | `/api/history/{jobId}` | Admin | One backfill job that runs or ended in the last 5 minutes. |
| `POST` | `/api/history/{jobId}/cancel` | Admin | Cancel it. |
| `DELETE` | `/api/history/{jobId}` | Admin | Remove a finished job from the list. |
| `DELETE` | `/api/history` | Admin | Clear finished jobs. |

### Backfill and processing history (#147)

#### `POST /api/history`: where to start

| Field | Type | Notes |
|---|---|---|
| `mode` | `pull-older` \| `catch-up` \| `rescan` \| `from-first` | Omitted or empty: `advanced.history.defaultMode` (default `pull-older`). Any other value: `400`. A bare `offsetId > 0` with no `mode` means `rescan`. `from-first` walks oldest to newest from the chat's first message (or from `startFrom`, or after `offsetId`); with `minDate`/`offsetDate` it answers `400`, unless it only came from the saved default, which then runs as `pull-older`. |
| `startFrom` (alias `startLink`) | number or string | "Start from message": a message ID (`77`, `"#77"`) or a message link (`https://t.me/c/<id>/<msg>`, `t.me/<username>/<msg>`, `tg://privatepost?...`, `tg://resolve?...`). The walk includes that message and goes older from it. Works with every mode; with `pull-older` it replaces the "below the oldest download" start. |
| `offsetId` | number or string | A number (exclusive Telegram offset). A non-numeric string is read as `startFrom`. |

Start-link checks:
- Private (`/c/`) links must name the same chat as `groupId` (marked `-100…` and the legacy unsigned form are the same chat), else `400 {"code":"START_OTHER_CHAT"}`.
- `@username` links: matched against configured groups' `username`; a username of another configured group, or one that differs from this group's stored username, is `400 START_OTHER_CHAT`. If it cannot be decided from config, the worker resolves it before the first page and ends the job with error "This message link is from a different chat than the one being backfilled" (not auto-retried).
- Unparseable input: `400 {"code":"BAD_START"}`.

Response adds `startId` when a start message was given. Job objects (`GET /api/history`, `/api/history/jobs`, WS payloads that carry the job) add `startId` and `requeuedFailed`.

Failed downloads (all modes): when a job starts, each `failed` queue row of the chat that still holds its message is put back to `pending` (attempts reset; `live` rows become `history` rows so the jobs-only pool claims them); the count is `requeuedFailed`. While walking, a message whose last download failed is requeued even outside `rescan` (counted in `downloaded`). Completed/skipped messages are still re-checked only by `rescan`.

#### `GET /api/history/defaults` (admin)

`200 {"defaultMode":"pull-older","modes":["pull-older","catch-up","rescan","from-first"],"maxLimit":50000}`

#### Config key `advanced.history.defaultMode`

`pull-older` | `catch-up` | `rescan` | `from-first`, default `pull-older`. Saving any other value stores `pull-older`. Settings → Advanced → history: "Default backfill mode".

#### `GET /api/maintenance/processing-history`: filters

Query parameters (all optional, combinable with `groupId`, `limit`, `offset`):

| Param | Notes |
|---|---|
| `outcome` | Comma list of `downloaded`, `reused`, `duplicate` (alias `duplicate_skipped`, `skipped`), `failed`, `interrupted`, `processing`. Unknown value: `400`. Filters `items` and `total` only; `stats` keep the breakdown of the other filters. |
| `q` | Up to 200 chars. Matches file name or chat name (substring, case-insensitive for ASCII), exact chat ID, or exact message ID (`123` or `#123`). |
| `since`, `until` | `created_at >= since`, `created_at < until`. Unix ms, unix seconds, `YYYY-MM-DD` (UTC midnight) or RFC 3339. Bad value: `400`. |

#### `POST /api/maintenance/processing-history/retry` (admin)

Body: `{"items":[{"groupId":"-100…","messageId":123}, …]}` — 1 to 500 items (duplicates folded). Missing `groupId`/`messageId`: `400`.

For each item: a `failed` queue row that still holds its message is requeued directly (`via:"queue"`, no Telegram call). Otherwise the message is read again from Telegram and queued exactly like `POST /api/download/url` (repair, so a completed file is re-checked; `via:"telegram"`). Story rows (message ID outside 1..2147483647) can only use the queue path.

`200 {"success":true,"queued":N,"results":[{"groupId","messageId","ok":true,"via":"queue"|"telegram","alreadyQueued"?:true}|{"groupId","messageId","ok":false,"error":"…","code"?:"CHAT_UNREACHABLE"}]}`

## Stories and URL downloads

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/stories/user` | Admin | List a user's or channel's stories, `{username}`. |
| `POST` | `/api/stories/all` | Admin | All active stories the account can see. |
| `POST` | `/api/stories/download` | Admin | `{username, storyIds}` (at most 100 IDs) → queue those stories. |
| `POST` | `/api/download/url` | Admin | `{urls: [...]}` or `{url}` with a link per line, up to 100: queue downloads from Telegram message links. Each link gets its own result and stands for one message, also in an album. |

## Monitor

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/monitor/status` | Guest | Monitor state and per-account status. |
| `POST` | `/api/monitor/start` | Admin | Start the realtime monitor. |
| `POST` | `/api/monitor/stop` | Admin | Stop it. It also stays off after a restart of the server. |
| `POST` | `/api/monitor/restart` | Admin | Restart it. |
| `POST` | `/api/maintenance/restart-monitor` | Admin | `{confirm: true}`. Restart the monitor as a tracked maintenance task. |
| `GET` | `/api/maintenance/restart-monitor/status` | Admin | Progress of the above. |
| `POST` | `/api/maintenance/resync-dialogs` | Admin | Re-read every account's chat list from Telegram and fill in missing chat names and photos. `{renamed: true}` also takes the new names of chats renamed on Telegram. |
| `GET` | `/api/maintenance/resync-dialogs/status` | Admin | Progress of the above. |

## Maintenance

Long tasks start with a `POST` and report progress through their `…/status` route and the matching [WebSocket events](#websocket).

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/maintenance/db/integrity` | Admin | SQLite integrity check. |
| `GET` | `/api/maintenance/db/integrity/status` | Admin | |
| `POST` | `/api/maintenance/db/vacuum` | Admin | `{confirm: true}`. Compact the database. |
| `GET` | `/api/maintenance/db/vacuum/status` | Admin | |
| `POST` | `/api/maintenance/db/backup` | Admin | Write a database snapshot to `data/backups/`. |
| `POST` | `/api/maintenance/files/verify` | Admin | Check that downloaded files still exist on disk. |
| `GET` | `/api/maintenance/files/verify/status` | Admin | |
| `GET` | `/api/maintenance/files/verify/stats` | Admin | |
| `POST` | `/api/maintenance/reindex` | Admin | Rebuild the library index from files on disk. |
| `GET` | `/api/maintenance/disk-rotator/status` | Admin | Disk rotation settings, current library size and the last sweep. |
| `GET` | `/api/maintenance/reindex/status` | Admin | |
| `GET` | `/api/maintenance/reindex/stats` | Admin | |
| `GET` | `/api/maintenance/dedup/stats` | Admin | Duplicate-file summary. |
| `GET` | `/api/maintenance/dedup/sets` | Admin | Duplicate sets. |
| `POST` | `/api/maintenance/dedup/scan` | Admin | Scan for duplicates. |
| `POST` | `/api/maintenance/dedup/scan/stop` | Admin | Stop the scan. |
| `GET` | `/api/maintenance/dedup/status` | Admin | Scan progress. |
| `POST` | `/api/maintenance/dedup/delete` | Admin | `{ids}`: delete chosen duplicates. They go to the [trash](#trash). |
| `GET` | `/api/maintenance/dedup/delete/status` | Admin | Delete progress. |
| `GET` | `/api/maintenance/similar` | Admin | Look-alike check: `{scan:{running,done,total,skipped,finishedAt,error?}, files, left}`; `left` files were not checked yet. |
| `POST` | `/api/maintenance/similar/scan` | Admin | Check the photos and videos that were not checked yet. |
| `POST` | `/api/maintenance/similar/scan/stop` | Admin | Stop the check; the next one continues. |
| `GET` | `/api/maintenance/similar/sets` | Admin | Groups that look alike, the 300 largest, best file first: `{sets:[{files,frees}], count, extra, frees}`. `near=1` is less strict. |
| `POST` | `/api/maintenance/similar/keep` | Admin | `{groups:[{keep, remove:[id]}]}`: delete the others of each group. Progress is that of the duplicate delete. |
| `POST` | `/api/maintenance/similar/apart` | Admin | `{ids}`: these files are not the same; do not group them again. |
| `GET` | `/api/maintenance/thumbs/stats` | Admin | Thumbnail coverage. |
| `GET` | `/api/maintenance/thumbs/list` | Admin | Thumbnail list. |
| `POST` | `/api/maintenance/thumbs/build-all` | Admin | Build missing thumbnails. |
| `GET` | `/api/maintenance/thumbs/build/status` | Admin | |
| `GET` | `/api/maintenance/thumbs/build/stats` | Admin | |
| `POST` | `/api/maintenance/thumbs/build/cancel` | Admin | |
| `POST` | `/api/maintenance/thumbs/rebuild` | Admin | Rebuild all thumbnails. |
| `GET` | `/api/maintenance/thumbs/rebuild/status` | Admin | |
| `POST` | `/api/maintenance/thumbs/rebuild-one/{id}` | Admin | Rebuild one thumbnail. |
| `GET` | `/api/maintenance/thumbs/hwaccel-probe` | Admin | Accelerators the ffmpeg build was compiled with. The backend used comes from `FFMPEG_HWACCEL` or `advanced.thumbs.hwaccel`. |
| `GET` | `/api/maintenance/faststart/stats` | Admin | MP4 faststart coverage. |
| `GET` | `/api/maintenance/faststart/status` | Admin | |
| `POST` | `/api/maintenance/faststart/scan` | Admin | Move video metadata to the front so playback starts sooner. |
| `GET` | `/api/maintenance/recovery/list` | Admin | Items needing recovery, including paused chats. |
| `GET` | `/api/maintenance/recovery/status` | Admin | |
| `POST` | `/api/maintenance/recovery/{op}` | Admin | `{op}` is `resolve`, `disable`, `ignore`, `unignore`, `reassign` (with `monitorAccount`) or `delete` (with `purgeDownloads: true` also the files). Body `{ids}`, up to 10,000 chats. |
| `GET` | `/api/rescue/stats` | Admin | Rescue statistics. |
| `GET` | `/api/maintenance/logs` | Admin | The `*.log` files in `data/logs/`. The server writes one there with the tray, or when `TGDL_LOG_FILE` points there; in Docker read the container log. |
| `GET` | `/api/maintenance/logs/recent` | Admin | The last lines the server wrote to its log since it started, at most 2,000: `{logs: [{ts, source, level, msg}], total, bufferSize}`. `level` is `info`, `warn` or `error`, guessed from the words. Query: `level`, `limit`. New lines come as the `log` WebSocket event. |
| `GET` | `/api/maintenance/logs/download` | Admin | Download one of these files, `?name=` and `lines` (default 5000, from the end). |
| `GET` | `/api/maintenance/processing-history` | Admin | Processing history: `?groupId=&limit=&offset=` (`limit` default 100, at most 500). Returns `stats` (`attempts`, `downloaded`, `reused`, `duplicates`, `failed`, `forwarded`, `forwardFailed`, `deleted`, `deleteFailed`, `uniqueFiles`), `items` (`id`, `groupId`, `groupName`, `messageId`, `fileName`, `fileSize`, `origin`, `outcome`, `reason`, `forwardStatus`, `forwardReason`, `deleteStatus`, `deleteReason`, `localDeleted`, `createdAt`), `groups` (`id`, `name`), `total`, `limit`, `offset`. Kept for 30 days and at most 200,000 attempts. |
| `DELETE` | `/api/purge/all` | Admin | Factory reset: all downloads, files and chat settings. Body must be `{"confirm": "DELETE ALL"}`. |
| `GET` | `/api/purge/all/status` | Admin | Progress of the reset. |

## Settings

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/config` | Admin | Effective settings, with secrets redacted. |
| `POST` | `/api/config` | Admin | Save settings; send only what changes. Connected dashboards get `config_updated`. Send it as `Content-Type: application/json`: a body of another type is ignored, and the answer is still `success`. |
| `GET` | `/api/maintenance/config/raw` | Admin | Raw stored configuration, with secrets redacted. |
| `GET` | `/api/csp` | Admin | The Content-Security-Policy currently in effect. |
| `GET` | `/api/alerts` | Admin | Telegram alerts: connected bot and chat, settings, last delivery and error. Never the token. `save` is whether messages to the bot are downloaded, `canSave` whether they can be (private chat), `saveError` why they cannot be read; the same switch lets the bot answer questions. `address` is the dashboard address for its buttons; `app` is whether the dashboard opens inside Telegram, `canApp` whether it could. `digests` are the IDs of the chats that are summed up every day, `digestChats` all that can be (`id`, `name`, `on`). |
| `PUT` | `/api/alerts` | Admin | Any of `enabled`, `events` (`disk`, `account`, `monitor`, `backup`, `daily`, `gone`, `unsent`, `automation`), `diskGB`, `dailyTime` (`HH:MM`), `timezone` (IANA name), `lang` (`en`, `th`, `id`, `zh-CN`), `save`, `address` (`http` or `https`, empty for none; another one switches `app` off), `digests` (`{"<chat ID>": true}` to have a chat summed up every day, `false` to end it). |
| `PUT` | `/api/alerts/app` | Admin | `{on, password, code}`: whether the dashboard opens inside Telegram (`password`, and `code` with two-step sign-in, only to switch it on). `409` `NO_APP_HERE` without a private chat and an `https` address; `422` when Telegram refuses the button. |
| `POST` | `/api/alerts/bot` | Admin | `{token}`. Checks the bot and returns its one-time `link` (15 minutes). |
| `POST` | `/api/alerts/link` | Admin | Looks once for the chat that opened the link: `{linked:false}` until it did. Optional `lang`, `timezone` and `address`. |
| `POST` | `/api/alerts/test` | Admin | Sends a test message now. |
| `DELETE` | `/api/alerts` | Admin | Disconnects the bot and deletes its token. |
| `POST` | `/api/maintenance/file-names/preview` | Admin | `{template}`. `examples` (`from`, `to`) on files of the library, `files` in total. `400` with `BAD_TEMPLATE` for one that cannot be a name. |
| `POST` | `/api/maintenance/file-names` | Admin | `{confirm: true}`. Renames the files of the library after the saved `download.nameTemplate`; progress in `file_names_*` events and `GET …/status`. `409` with `NO_TEMPLATE` when none is set. |
| `GET` | `/api/maintenance/folder-names` | Admin | Chats whose folder does not have the name of the chat: `{chats, files}`. Changes nothing. |
| `POST` | `/api/maintenance/folder-names` | Admin | `{ids, confirm: true}`. Renames the folders of these chats, with downloads paused meanwhile; progress in `folder_names_*` events and `GET …/status`. |
| `GET` | `/api/assistant` | Admin | AI: `on`, `local` (chosen model, empty for none), `localReady`, `models`, `private`, `services` with `connected`, `model` and the last `problem`, `download`. Never a key. |
| `PUT` | `/api/assistant` | Admin | Any of `local` (`small`, `better`, empty to remove it; downloads in the background) and `private` (only the model on this server answers). |
| `PUT` | `/api/assistant/services/{id}` | Admin | `{key, model}` for `google`, `openrouter`, `groq`, `zai`, `cloudflare` (also `account`) or `custom` (also `url`). Tries it, then saves it. Without `key` the stored one is kept, without `model` one is chosen. `409` with `CHOOSE_MODEL` and `models` when a server has several. |
| `DELETE` | `/api/assistant/services/{id}` | Admin | Disconnects a service and deletes its key. |
| `POST` | `/api/assistant/ask` | Admin | `{q, chat, timezone}`. Answers while it is written, as events (`text/event-stream`), each a JSON object with a `type`: `sources` (the numbered messages), `text`, `again` (start over, another model goes on), `done` (`by`, or `none` when nothing was found), `error` (`code`). |
| `POST` | `/api/assistant/summary` | Admin | `{chat, topic, from, last, lang, timezone}`: sums up a chat since `from` (seconds) or its `last` messages, in the language `lang` names in English. The same events. |
| `POST` | `/api/assistant/translate` | Admin | `{chat, ids, lang}` for 1 to 40 saved messages, or `{file, lang}` for the caption of a file; `lang` is the English name of the language. Events: `text` (`id` and the next piece), `again` (`id`, start over), `one` (`id` with the whole `text`; `same` when there is nothing to translate, `failed` when the model left it out), `done`, `error` (`code`). Translations are kept and come back without asking a model. |
| `GET` | `/api/picture-search` | Admin | Search by picture: `pack` (empty while off), `ready`, settings, counts (`done`, `failed`, `queued`, `leftPhotos`, `leftVideos`), the file in work, `download`, last `error`. |
| `PUT` | `/api/picture-search` | Admin | Any of `pack` (`standard`; switches it on and downloads the model in the background), `auto`, `photo`, `video`. |
| `DELETE` | `/api/picture-search` | Admin | Switches it off and deletes the model. |
| `POST` | `/api/picture-search/existing` | Admin | `{run}`. Starts or stops the pass over files already in the library. |
| `GET` | `/api/downloads/all?like={id}` | Session | Files that show the same kind of thing as this one, the closest first. `409` with `NOT_LOOKED_AT` when the server has not seen it. In results of a search and of `like`, `shown` marks files found by what they show, `shownAt` the moment in a video (ms). |
| `GET` | `/api/picture-text` | Admin | Text in pictures: `pack` (empty while off), settings, counts (`done`, `withText`, `failed`, `queued`, `leftPhotos`, `leftVideos`, and `again`: read by an earlier version that knew fewer languages), the file in work, `download`, last `error`. |
| `PUT` | `/api/picture-text` | Admin | Any of `pack` (`all` or `th-en`; switches it on and downloads the models in the background), `auto`, `photo`, `video`. |
| `DELETE` | `/api/picture-text` | Admin | Switches it off and deletes the models. Texts stay. |
| `POST` | `/api/picture-text/existing` | Admin | `{run}`. Starts or stops the pass over files already in the library. |
| `GET` | `/api/downloads/{id}/picture-text` | Session | `status` (`none`, `queued`, `running`, `done`, `failed`), `lines` (`t` text; in photos `b`, the four corners as x, y in thousandths of the picture; in videos `s` and `e` in milliseconds), `error`. Guests see finished ones only. |
| `POST` | `/api/downloads/{id}/picture-text` | Admin | Reads this file next. `409` with `NOT_CONNECTED` while it is off. |
| `DELETE` | `/api/downloads/{id}/picture-text` | Admin | Deletes the text of a file, or takes the file out of line. |
| `GET` | `/api/speech` | Admin | Speech to text: engine, settings, counts, the file in work, last error. Never the key. |
| `PUT` | `/api/speech` | Admin | Any of `auto`, `audio`, `video`, `maxMinutes` (`0` = no limit). |
| `PUT` | `/api/speech/local` | Admin | `{pack, language, auto}`. Switches the built-in engine on: `pack` is `all` or `th-en`, an empty `language` is detected, `auto` also switches new files on. The models are downloaded in the background; `GET /api/speech` shows `download`. |
| `PUT` | `/api/speech/engine` | Admin | `{url, model, key, language}`. Tries the engine, then saves it. Without `key` the stored one is kept for the same server. `model` may be empty for `tgdl-server speech-server`. `422` with a `code` when it does not work. |
| `DELETE` | `/api/speech` | Admin | Disconnects the engine and deletes its key, or the models of the built-in one. Texts stay. |
| `POST` | `/api/speech/existing` | Admin | `{run}`. Starts or stops the pass over files already in the library. |
| `GET` | `/api/downloads/{id}/transcript` | Session | `status` (`none`, `queued`, `running`, `done`, `failed`), `segments` (`s` and `e` in milliseconds, `t` text), `language`, `model`, `error`. Guests see finished ones only. |
| `POST` | `/api/downloads/{id}/transcript` | Admin | Makes the text of one file next, whatever the settings say. |
| `DELETE` | `/api/downloads/{id}/transcript` | Admin | Deletes the text, or takes the file out of line. |

## Backup

Destinations and modes are covered in [Backup](BACKUP.md).

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/backup/providers` | Admin | Available destination types. |
| `GET` | `/api/backup/destinations` | Admin | Configured destinations. |
| `POST` | `/api/backup/destinations` | Admin | Add a destination. |
| `PUT` | `/api/backup/destinations/{id}` | Admin | Edit it. |
| `DELETE` | `/api/backup/destinations/{id}` | Admin | Remove it. |
| `GET` | `/api/backup/destinations/{id}/config` | Admin | Its stored settings. |
| `GET` | `/api/backup/destinations/{id}/status` | Admin | Progress and last result. |
| `GET` | `/api/backup/destinations/{id}/jobs` | Admin | Its job history. |
| `GET` | `/api/backup/destinations/{id}/recovery` | Admin | The [recovery parameters](BACKUP.md#save-your-recovery-parameters) of an encrypted destination: salt and key derivation, no key. |
| `POST` | `/api/backup/destinations/{id}/test` | Admin | Test the connection. |
| `POST` | `/api/backup/destinations/{id}/run` | Admin | Run now. |
| `POST` | `/api/backup/destinations/{id}/pause` | Admin | Pause it. |
| `POST` | `/api/backup/destinations/{id}/resume` | Admin | Resume it. |
| `POST` | `/api/backup/destinations/{id}/encryption` | Admin | Turn encryption on or off, `{enabled, passphrase}`. |
| `POST` | `/api/backup/destinations/{id}/unlock` | Admin | Unlock an encrypted destination, `{passphrase}`. |
| `GET` | `/api/backup/jobs/recent` | Admin | Recent jobs across destinations. |
| `POST` | `/api/backup/jobs/{id}/retry` | Admin | Retry a failed job. |
| `GET` | `/api/backup/cleanup` | Admin | Interrupted uploads whose leftovers still have to be removed (`limit` up to 200, `offset`). |
| `POST` | `/api/backup/full` | Admin | Build a whole-app backup, `{passphrase, password}` (the dashboard password). Returns `{id, name, size}`. |
| `GET` | `/api/backup/full/{id}` | Admin | Download that file (kept for one hour). |
| `POST` | `/api/backup/full/restore/upload` | Admin | Upload a `.tgdl-backup` file as the raw request body (`application/octet-stream`, up to 16 GiB). Returns `{uploadId}`. |
| `POST` | `/api/backup/full/restore/verify` | Admin | Check it, `{uploadId, passphrase, password}`. On success it waits for the next start. Error codes: `WRONG_BACKUP_PASSWORD`, `NOT_A_BACKUP`, `NEWER_BACKUP`, `BAD_PASSWORD`, `NO_SPACE`. |
| `GET` | `/api/backup/full/restore/status` | Admin | `{pending, last, canRestart, bootId}`. |
| `POST` | `/api/backup/full/restore/cancel` | Admin | Drop the waiting restore and uploads. |
| `POST` | `/api/backup/full/restore/restart` | Admin | Restart the server to apply the waiting restore. |
| `GET` | `/api/archive-locations` | Admin | Archive locations `{locations:[{id,name,path,online,files,bytes,free,createdAt}], job}`; `job` is the current or last archive job. |
| `POST` | `/api/archive-locations` | Admin | Add a location `{name, path}`. The folder must exist, be writable and not overlap the downloads or data folders. Returns `{location}`. |
| `DELETE` | `/api/archive-locations/{id}` | Admin | Remove a location. `409` while files are archived there or a rule names it. Files on disk are not touched. |
| `POST` | `/api/archive-locations/{id}/move` | Admin | Move files to the location, `{ids:[…]}` or `{groupId}`. Runs as a background job (`202 {job}`); progress arrives as the WebSocket event `archive_job`. `409` when the location is not connected or another job runs. |
| `POST` | `/api/archive-locations/{id}/scan` | Admin | Adopt files that were moved to the location by hand (same relative path and size). Background job like `move`. |
| `POST` | `/api/archived/restore` | Admin | Copy archived files back into the downloads folder, `{ids:[…]}` or `{groupId}`. Background job like `move`. |
| `POST` | `/api/archive-job/stop` | Admin | Ends the running job. The file in work stays where it was. |
| `GET` | `/api/archive-rules` | Admin | What is archived by itself: `default` and each chat's `rule` (`{location, days, kinds}`; no `location`: nothing; no `kinds`: all of `photos`, `videos`, `audio`, `files`), `hours`, `waiting` per location, `chats`, `problems`, `stopped` and the last `runs`. With `?chat=` only that chat: `rule` (null: the default), `here`, `archived`, `waiting`. |
| `PUT` | `/api/archive-rules` | Admin | Any of `default`, `hours` (`"01:00-06:00"`, empty: any time) and `chats` with `rule` (null: they follow the default). |
| `POST` | `/api/archive-rules/retry` | Admin | Tries the files that could not be moved again. |

Library items (`GET /api/downloads/{groupId}`, `GET /api/downloads/all`) without a file in the downloads folder have `storage: "missing"`. Those of an archived file have `storage: "archived"` (drive connected) or `"offline"`, `path` set to the relative path, and `archiveLocation: {id, name}` plus `archivedAt`.

Whole-app backups are restored through the endpoints above ([details](BACKUP.md#whole-app-backup-and-restore)). Destination snapshots are restored offline with `tgdl-server backup-restore` (and `backup-decrypt` for encrypted archives).

## Cluster

Setup and concepts are in [Cluster](CLUSTER.md).

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/cluster/identity` | Admin | This server's peer ID and name. |
| `PUT` | `/api/cluster/identity` | Admin | Rename, `{name}`. |
| `GET` | `/api/cluster/identity/token` | Admin | Show the cluster token. |
| `POST` | `/api/cluster/identity/set-token` | Admin | Set the cluster token. |
| `POST` | `/api/cluster/identity/rotate-token` | Admin | Rotate the cluster token. |
| `POST` | `/api/cluster/identity/pairing-code` | Admin | Create a one-time pairing code. |
| `POST` | `/api/cluster/pairing-code` | Admin | Same as the above (older path). |
| `GET` | `/api/cluster/peers` | Admin | Paired peers. |
| `POST` | `/api/cluster/peers` | Admin | Pair with a peer using its address and pairing code. |
| `PUT` | `/api/cluster/peers/{peerID}` | Admin | Edit a peer. |
| `DELETE` | `/api/cluster/peers/{peerID}` | Admin | Unpair. |
| `POST` | `/api/cluster/peers/{peerID}/test` | Admin | Test the connection. |
| `GET` | `/api/cluster/audit` | Admin | Peer request audit log. |
| `GET` | `/api/cluster/sync/state` | Admin | Catalog sync state. |
| `POST` | `/api/cluster/sync/run` | Admin | Sync now. |
| `POST` | `/api/cluster/sweep/run` | Admin | Start the cross-peer duplicate sweep, optional `{minSize}` (default 1024). `409 ALREADY_RUNNING` while one runs. |
| `GET` | `/api/cluster/sweep/status` | Admin | Sweep progress. |
| `POST` | `/api/cluster/sweep/cancel` | Admin | Cancel the sweep. |
| `GET` | `/api/cluster/conflicts` | Admin | Duplicate groups found by the last sweep. |
| `POST` | `/api/cluster/conflicts/{id}/resolve` | Admin | `{keep: {peerId, remoteId}}`: keep one copy and delete the others, locally and on peers. Not through the trash. |
| `GET` | `/api/cluster/thumbs/{peerID}/{remoteID}` | Admin | A peer file's thumbnail through this peer; a 1×1 placeholder when the peer can't serve it. |

Peer-to-peer routes are not for scripts. Requests are signed with the secret of the pair (the handshake with a key from the pairing code or cluster token) through the `X-Peer-Id`, `X-Peer-Ts` and `X-Peer-Signature` headers. Failures return `401 {"error":"cluster auth failed","code":…}` and are written to the audit log.

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/cluster/handshake` | Peer (pairing code) | Pairing handshake. |
| `GET` | `/api/cluster/health` | Peer | Peer liveness. |
| `GET` | `/api/cluster/downloads/since` | Peer | Catalog rows since a cursor. |
| `GET` | `/api/cluster/catalog/changes` | Peer | Catalog change feed. |
| `GET` | `/api/cluster/search/peer` | Peer | Catalog search. |
| `GET` | `/api/cluster/groups/snapshot` | Peer | Chat snapshot. |
| `GET` | `/api/cluster/accounts/snapshot` | Peer | Account snapshot. |
| `GET` | `/api/cluster/files/{path}` | Peer | Media transfer with range requests. |
| `POST` | `/api/cluster/files/delete` | Peer | Delete a file of this library, for the peer that resolves a conflict. Not through the trash. |
| `GET` | `/api/cluster/peer-thumbs/{id}` | Peer | Thumbnail of one of this peer's files. |
| `GET` (upgrade) | `/ws/cluster` | Peer | Peer WebSocket. |

## AI: faces and people

Faces are found by the server itself, or by the `tgdl-faces` container when it is
set up. See [AI](AI.md#face-recognition).

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/ai/status` | Admin | Settings, `models.faces.builtIn`, counts and scan state. |
| `GET` | `/api/ai/doctor`, `/api/ai/health` | Admin | Diagnosis. |
| `GET` | `/api/ai/scan/status` | Admin | Face scan progress. |
| `POST` | `/api/ai/scan/start` | Admin | Start a face scan. |
| `POST` | `/api/ai/scan/cancel` | Admin | Cancel it. |
| `POST` | `/api/ai/auto-scan` | Admin | `{action}`: `start`, `pause` or `stop`. |
| `POST` | `/api/ai/faces/recluster` | Admin | Rebuild people from the stored faces; names carry over. |
| `POST` | `/api/ai/faces/restart` | Admin | Forget what is known about the container and ask it again. |
| `GET`, `POST` | `/api/ai/faces/health-test` | Admin | Test a container. |
| `GET` | `/api/ai/faces/provider-probe` | Admin | Execution providers the container offers. |
| `POST` | `/api/ai/detect-test` | Admin | `{downloadId}`: detect faces in one file. |
| `POST` | `/api/ai/preload-model/{model}` | Admin | Ask the container to load a model; `GET …/status` for progress. |
| `POST` | `/api/ai/backfill-quality` | Admin | Fill in missing face quality scores; `GET /api/ai/backfill-quality/status`. |
| `POST` | `/api/ai/faces/install-deps` | Admin | Kept for 2.x; there is nothing to install: answers `NOT_APPLICABLE`. |
| `GET` | `/api/ai/people` | Admin | People list. Query: `limit`, `offset`, `sort` (`face_count`, `name`, `avg_quality`), `dir`. |
| `GET` | `/api/ai/people/{id}/photos` | Admin | Photos of one person. |
| `GET` | `/api/ai/person/{id}/face` | Admin | Cover face crop for a person. |
| `GET` | `/api/ai/faces/by-download/{id}` | Admin | Faces found in one download. |
| `GET` | `/api/ai/faces/{id}/crop` | Admin | One face crop image. |
| `GET` | `/api/ai/group-by-person` | Admin | Downloads grouped by person. |
| `PATCH` | `/api/ai/people/{id}` | Admin | `{label}`: name a person. |
| `POST` | `/api/ai/people/{id}/merge` | Admin | `{otherId}`: merge that person into this one. |
| `POST` | `/api/ai/people/{id}/split` | Admin | `{faceIds, newLabel}`: make these faces a person of their own. |
| `POST` | `/api/ai/faces/{id}/reassign` | Admin | `{personId}`: move a face to another person. |
| `POST` | `/api/ai/faces/reindex` | Admin | **Deletes all faces and people** and marks every photo for a new scan. `409` while a scan runs. |
| `DELETE` | `/api/ai/people/{id}` | Admin | Delete a person. |

## NSFW review

Files are scored by the server itself, or by the `tgdl-nsfw` container when it
is set up; `builtIn` in the status says which. See [AI](AI.md#nsfw-review).

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/maintenance/nsfw/status` | Admin | Settings, `builtIn`, `model` and scan progress. |
| `POST` | `/api/maintenance/nsfw/scan` | Admin | Score unscanned files. |
| `POST` | `/api/maintenance/nsfw/scan/cancel` | Admin | Cancel the scan. |
| `POST` | `/api/maintenance/nsfw/preload` | Admin | Check that the container has its model loaded; the built-in one always is. |
| `GET` | `/api/maintenance/nsfw/model-status` | Admin | `builtIn` and the state of the model. |
| `POST` | `/api/maintenance/nsfw/sidecar-test` | Admin | Test a sidecar URL and token. |
| `DELETE` | `/api/maintenance/nsfw/cache` | Admin | Kept for 2.x; there is no model cache on the server, so nothing is removed. |
| `GET` | `/api/maintenance/nsfw/results` | Admin | The 2.x candidate list: scored files below `threshold` that are not whitelisted. |
| `POST` | `/api/maintenance/nsfw/delete` | Admin | Delete chosen files. |
| `POST` | `/api/maintenance/nsfw/whitelist` | Admin | Whitelist chosen files. |
| `GET` | `/api/maintenance/nsfw/v2/tiers-meta`, `/v2/tiers`, `/v2/histogram`, `/v2/list` | Admin | Review tiers, score histogram and paged lists. |
| `POST` | `/api/maintenance/nsfw/v2/bulk-delete`, `/v2/bulk-whitelist`, `/v2/unwhitelist`, `/v2/reclassify` | Admin | Bulk actions (background); `GET /api/maintenance/nsfw/v2/bulk/status`. |
| `GET` | `/api/maintenance/nsfw/blocklist/stats` | Admin | Hash blocklist size. |
| `DELETE` | `/api/maintenance/nsfw/blocklist` | Admin | Clear the hash blocklist, `{confirm: true}`. |

## Seekbar previews

Built in the server with ffmpeg. See [AI](AI.md#seekbar-previews).

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/maintenance/seekbar/build-all` | Admin | Build missing sprites for every video. |
| `POST` | `/api/maintenance/seekbar/build-group` | Admin | Build missing sprites for one chat. |
| `POST` | `/api/maintenance/seekbar/build/cancel` | Admin | Cancel the build. |
| `GET` | `/api/maintenance/seekbar/build/status`, `/build/stats` | Admin | Build progress. |
| `POST` | `/api/maintenance/seekbar/rebuild` | Admin | Rebuild every sprite; `GET …/rebuild/status`. |
| `POST` | `/api/maintenance/seekbar/regen/{id}` | Admin | Rebuild one video's sprite. |
| `GET` | `/api/maintenance/seekbar/stats`, `/queue/stats`, `/list` | Admin | Coverage, queue and sprite list. |
| `GET` | `/api/maintenance/seekbar/hwaccel-probe` | Admin | Graphics cards ffmpeg can use: `compiled` into it, and `available` on this machine. |

## Share links

| Method | Path | Access | Notes |
|---|---|---|---|
| `POST` | `/api/share/links` | Admin | `{downloadId, ttlSeconds?, label?}` → `{success, link}`. For an album: `{albumId, ttlSeconds?, label?, password?, live?}`; `live` also shows files that come later (default `false`). Without `ttlSeconds` the link lasts 7 days. Values are clamped to the configured range (default 60 s to 90 days), and `0` means the link never expires. |
| `GET` | `/api/share/links` | Admin | `{links, total, limit, offset, hasMore}`. Each link includes its `url`, `expiresAt`, `revokedAt`, `accessCount` and file details. Links to albums have `albumId`, `password` (whether there is one), `live`, and an `id` such as `a12`. Query: `downloadId`, `albumId`, `q`, `includeRevoked=0`. |
| `DELETE` | `/api/share/links/{id}` | Admin | Revoke a link → `{success, revoked}`. |
| `GET` | `/share/{id}?s=<sig>` | Public | Serves the file inline. Add `&download=1` to force a download. |
| `GET` | `/share/{id}/{name}?s=<sig>` | Public | Same, with a file name in the path. |
| `GET` | `/share/album/{token}` | Public | The page of a shared album. |
| `GET` | `/share/album/{token}/files?page=` | Public | `{name, total, bytes, more, files: [{id, name, type, size, duration}]}`, 60 at a time; `bytes` on the first page. |
| `GET` | `/share/album/{token}/thumb/{id}`, `/file/{id}` | Public | Thumbnail and file. Add `?download=1` to force a download. |
| `GET` | `/share/album/{token}/playable/{id}`, `/playable/{id}/file` | Public | A copy of a video of the album for browsers that cannot show it, as at `/api/playable/{id}`. `ready` comes without `url`, and the only reasons are `no_picture` and `failed`. |
| `GET` | `/share/album/{token}/zip` | Public | All files as one ZIP; up to 4 at a time are made, others wait. Files that cannot be read are named in `missing.txt`. |
| `POST` | `/share/album/{token}/unlock` | Public | `{password}` → a cookie for this link only. `401` for a wrong password. |

Link format: `https://<host>/share/<linkId>?s=<signature>`, where the signature is an HMAC-SHA256 of the link ID and expiry made with a server-side secret. Links made by 2.x (`?sig=…&exp=…`) keep working. Revoked, expired or tampered links get `401 {"error":"Share link is not valid","code":…}`, a link without a signature `400`. A file that is not in the downloads folder gets `404`, also while it is in an archive location (links to albums do open archived files). Links to albums carry their signature in `{token}` and answer `403` with the code `revoked`, `expired`, `not_found`, `bad_sig` or `password` (one is needed). The public routes are rate-limited (see [Rate limits](#rate-limits)).

## Update

One-click update uses the watchtower sidecar, as in 2.x. See [Deploy](DEPLOY.md).

| Method | Path | Access | Notes |
|---|---|---|---|
| `GET` | `/api/update/status` | Admin | `{available, inDocker, watchtowerConfigured, watchtowerUrl, overlayStallMs}`. |
| `POST` | `/api/update` | Admin | Ping watchtower, check the database, write a verified pre-update snapshot, then trigger the update. Only in Docker with the watchtower sidecar. |
| `GET` | `/api/auto-update/status` | Admin | Progress of the current update. |
| `GET` | `/api/update/history` | Admin | Past updates. |

## WebSocket

Connect to `ws://<host>:3000/ws` (or `wss://` behind TLS). An upgrade on `/` is accepted too. The upgrade needs a valid `tg_dl_session` cookie, otherwise it gets `401`; API tokens do not work here. Guest sessions may connect; they do not get the events marked *admin*.

- The socket is **server-push only**. Anything the client sends is read and ignored.
- The server pings every 30 seconds and drops the connection after 90 seconds without a pong. The socket closes when its session expires or is revoked (logout, password change, *Revoke all sessions*). Socket traffic does not extend the session.
- Events are not replayed, and a client that reads too slowly loses some (64 may wait for each). A client that reconnects, or wants to be sure it missed nothing, reads `GET /api/queue/snapshot` again; the dashboard does this after every reconnect and every 30 seconds while the Queue page is open.
- Each message is one JSON object with a `type`. Most events carry their data in `payload`, as in `{"type": "...", "payload": {...}}`. Some, mainly progress events, put their fields directly beside `type`.

| Area | Event types |
|---|---|
| Downloads & queue | `download_complete`, `queue_changed`, `queue_disk_status`, `stats_update`, `stats_push`, `file_deleted`, `bulk_delete`, `download_pinned`, `downloads_pinned` |
| Download jobs (`payload` uses the row shape of `GET /api/queue/snapshot`) | `download_start` (a worker picked the job up), `download_progress` (`{key, received, total, progress, bps, eta}` for every running job, once a second), `download_requeued` (`{key}`: back in the queue after a retry, flood wait or cancelled attempt), `download_finished` (`{key}`: the attempt ended successfully; `download_complete` carries the file when there is one), `download_skipped` (`{key}`: filtered out), `download_error` (`{job, error}`: failed for good) |
| Monitor | `monitor_state`, `monitor_status_push`, `resync_dialogs_progress`/`_done`, `restart_monitor_progress`/`_done`, `power_status` |
| Chats | `unseen_changed` (admin), `unsent` (no data; read `/api/unsent` again), `groups_refreshed`, `groups_refresh_info_progress`/`_done`, `groups_refresh_photos_progress`/`_done`, `chat_access_changed`, `chat_access_recheck_progress`/`_done`, `chat_leave_batch_progress`/`_done`, `group_files_deleted`, `group_purged`, `group_purge_progress`/`_done` |
| History backfill | `history_progress`, `history_done`, `history_error`, `history_cancelled`, `history_cancelling`, `history_deleted`, `history_cleared` |
| Maintenance | `integrity_swept`, `db_integrity_progress`/`_done`, `db_vacuum_progress`/`_done`, `files_verify_progress`/`_done`, `reindex_progress`/`_done`, `dedup_progress`/`_done`, `dedup_delete_progress`/`_done`, `similar_progress`/`_done`, `thumbs_progress`/`_done`, `thumbs_rebuild_progress`/`_done`, `faststart_progress`/`_done`, `recovery_bulk_progress`/`_done`, `disk_rotator_swept` (admin), `purge_all_progress`/`_done`, `purge_all` |
| Files and folders | `import_progress`, `relink_progress`, `archive_job`, `file_names_progress`/`_done`, `folder_names_progress`/`_done`, `trash_changed` (admin), `automations` (admin) |
| Rescue | `rescued`, `rescue_sweep_done` |
| Backup (admin sockets only) | `backup_progress`, `backup_done`, `backup_error`, `backup_queue_drained`, `backup_destination_added`, `backup_destination_updated`, `backup_destination_removed`, `log` |
| Cluster | `peer_catalog_update`, `cluster_sweep_progress`/`_done` |
| Auto-forward and TTL | `forward_error`, `forward_queue_changed` (no payload; reload `/api/forward-queue`), `processing_history_changed` (admin, at most once a second), `monitor_download` (self-destructing media queued) |
| NSFW | `nsfw_progress`, `nsfw_done`, `nsfw_bulk_progress`/`_done`, `nsfw_model_downloading`, `nsfw_blocklist_deleted` |
| Seekbar | `seekbar_progress`/`_done`, `seekbar_rebuild_progress`/`_done`, `seekbar_sprite_ready` |
| Faces | `ai_faces_status`, `ai_people_progress`/`_done`, `quality_backfill_progress`/`_done` |
| Speech, pictures and AI (admin) | `speech_status`, `transcript`, `picture_text`, `picture_text_status`, `picture_search`, `picture_search_status`, `assistant_status` |
| Settings & AI | `config_updated`, `ai_config_changed`, `ai_faces_reindexed`, `seekbar_config_changed` |
| Session & update | `sessions_revoked`, `update_started`, `update_done` |

## Internal routes

- **`/v1/db/*`** (`POST`, admin session or a `full` token) are read helpers that `tgdl-server` registers for its own use. The dashboard does not call them, and they are not a supported API.
- Other paths serve the embedded dashboard (HTML, JS, CSS, service worker); an unknown path is `404`.

## See also

- [Deploy](DEPLOY.md): ports, environment variables, reverse proxy, first password
- [Configuration](CONFIGURATION.md): settings and environment variables
- [Upgrading](UPGRADING.md): moving from 2.x to 3.x
- [Troubleshooting](TROUBLESHOOTING.md)
- [Architecture](ARCHITECTURE.md)
