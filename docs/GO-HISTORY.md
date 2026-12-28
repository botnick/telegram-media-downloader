---
title: "History jobs"
description: "Engineering note on durable Telegram history backfill jobs: modes, limits, account selection and restart resumption."
parent: "Developer notes"
nav_order: 8
sitemap: false
noindex: true
---

# History jobs

How backfills (`/api/history`) run. Accepted requests persist in `tgdl_history_jobs` before acknowledgement. Only one
enumerator per group can run; the database also enforces this constraint.
Shutdown preserves running jobs and their committed account, bounds and cursor.
Startup resumes them after database and purge recovery.

History uses the same authenticated accounts, durable work queue, workers and
identity/content deduplication as live updates. Starting a history job while the
monitor is stopped creates a jobs-only run: live updates are ignored and live
queue rows are not claimed. Starting the
monitor promotes the existing run without creating another account client.
Stopping the live subscription keeps explicit history work alive. Internal
account changes, purge and application shutdown still stop the whole run; an
interrupted request reports an error, while application shutdown preserves it
for restart. Accounts opened only for jobs close after enumeration and queued
manual transfers have drained.

Purge always joins the account engine, including jobs-only transfers. Its
transaction also removes resumable history for the purged group (all groups for
reset), and concurrent unresolved jobs whose destination cannot yet be proven.
Those requests cannot auto-register a removed group after purge or restart.

## Filtering, bounds and progress

- History may download a disabled group without enabling its live subscription.
  Media, user and topic filters, account pins, suspension and peer ownership
  still apply. A previously unconfigured dialog is registered disabled.
- A pinned account is authoritative. An unpinned request selects the first
  account in stable ID order and persists that choice. Lookup never switches
  accounts after an RPC error. Numeric peers without a reusable hash are looked
  up in that same account's complete active/archive dialog index.
- `pull-older` starts below the catalog's smallest positive message ID.
  `catch-up` reads descending from newest, above the largest catalog ID.
  `rescan` starts at newest, or below an explicitly supplied offset. Synthetic
  negative catalog IDs do not determine history bounds.
  `from-first` walks the other way, oldest to newest, so files are queued in
  the order they were posted. It starts at the chat's first message, at a
  "start from message" (that message included), or after an explicit
  `offsetId`, and its cursor rises. Telegram only lists history
  newest-first, so each page asks for the window just after the cursor with a
  negative `add_offset`. It cannot be combined with date bounds; when it is
  only the saved default, a request with dates runs as `pull-older`.
- Limit defaults to 100 and is bounded to 1–50,000; zero means unlimited.
  Service/deleted placeholders count as processed messages and advance the
  cursor. Short pages continue; wrong peers and nonadvancing cursors fail.
- When a job starts, the failed downloads of the chat that still hold their
  message are put back into the queue, whatever the mode; the walk also takes
  again a message whose last download failed.
- Each accepted queue row and the job's next cursor/counters commit in the same
  SQLite transaction. A failed checkpoint cannot leave an uncounted accepted
  message, or skip a message that never reached the queue.
- The `downloaded` field counts accepted queue work, not finished byte
  transfers. Terminal history status means enumeration ended. Queue progress
  and `download_complete` report actual file completion separately.
- Rescan rechecks completed and skipped work, too, for the same current identity.
  The library reuses a verified existing file or downloads missing/changed
  bytes. Requeued verification is counted as accepted work even when no new
  bytes are needed. Delayed older versions cannot replace a newer attachment.
- Cancellation stops enumeration; already accepted work remains in the normal
  queue and can be controlled through its pause/cancel endpoints.

Queue claims prioritize live/URL work over history. History respects the
configured backpressure cap (bounded to 1–10,000), maximum wait and short/long
break cadences. Zero disables a cadence; enabled breaks use deterministic
2-second/60-second pauses. Per-page RPCs are bounded to 30 seconds. A FloodWait
is waited out. A page lost with its connection is asked for again after 2, 5,
10, 20, 30 and 60 seconds before the run counts as stopped. With the scan route
`direct` or `both`, the forward queue counts towards the cap, too.

A run that stops on an error (for example the queue staying full past the
maximum wait while forwards are held up by Telegram) starts again by itself
from its saved cursor after 1, 2, 4, 8, then 15 minutes, up to
`advanced.history.autoRetries` failures in a row without progress (default
5, 0 turns it off). While it waits, the job stays running and carries
`retry: {attempt, max, at, error}`, also sent in `history_progress`. A
removed, suspended, re-pinned or Backup completed chat is not retried.

A chat marked **Backup completed** (`groups[].completed`, #156) refuses
`POST /api/history` with `409 CHAT_COMPLETED`; marking it cancels the
chat's running backfills and its waiting downloads. The monitor filter and
the download step both skip its messages, whatever their origin (live,
history, link, stories, retry).

Finished history projects to the existing `history_jobs` KV value. Native
completion and this projection commit together; retention bounds persisted
finished entries. Live entries remain available for five minutes, while
`/api/history/jobs` merges persisted/live entries and returns the running jobs
and 30 recent ones. Persisted entries go after `advanced.history.retentionDays`
(default 30). Deletion preserves running jobs.

## Tests and dependency

Tests run HTTP start through account fixtures, message metadata, SQLite, queue,
file bytes and deduplication; disabled subscriptions; cancel and single-flight;
monitor promotion; bounds and auto-registration; checkpoint rollback;
backpressure timeout; rescan reuse and repair; shutdown and resumption at the
committed cursor. Telegram is injected.

Cancelling a statement leaked it in `modernc.org/sqlite` v1.36.0, and an immediate
reopen could fail with `SQLITE_BUSY`
([upstream fix](https://gitlab.com/cznic/sqlite/-/merge_requests/81)). Do not go
back below v1.60.1. Pool DSNs apply busy timeout, synchronous mode and foreign
keys to each new connection.

Protocol references: [messages.getHistory](https://core.telegram.org/method/messages.getHistory),
[Telegram pagination](https://core.telegram.org/api/offsets).

`BenchmarkAtomicHistoryEnqueue` measures one queue row plus its cursor checkpoint
in one SQLite transaction, without the network:

```sh
go test ./internal/engine -run '^$' -bench '^BenchmarkAtomicHistoryEnqueue$' -benchtime=1000x
```

Direct message links use the same pool and queue; see [URL downloads](GO-URL-DOWNLOADS.md).
