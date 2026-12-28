---
title: "Rescue retention"
description: "Engineering note on rescue mode: retention deadlines, source-deletion receipts and expiry sweeps."
parent: "Developer notes"
nav_order: 14
sitemap: false
noindex: true
---

# Rescue retention and live dashboard status

With rescue on, files are removed after a while unless their post was deleted on
Telegram. The deadline is recorded before a message enters the download queue,
received source-deletion events are kept through transfer and restart, and
expired entries go through the durable file-cleanup journal, not to the trash.
This applies to live messages, history and explicit URL downloads; stories are
excluded.

## Retention and source deletion

The global `rescue.enabled` setting supplies the default. A group's `rescueMode`
can explicitly select `on` or `off`. Positive `rescueRetentionHours` overrides
global `rescue.retentionHours`; the default is 48 hours and the effective range
is 1–720 hours. Numeric strings are accepted.

`tgdl_rescue_messages` stores the first observed deadline, source account and
channel, keyed by group/message. Queue transactions include this receipt, so a
source-delete update can mark the message while it is still waiting to download.
Replay and edits do not extend the deadline. Enabling rescue does not convert
an already permanent catalog entry into an expiring one.

The account update observer persists deletion receipts before returning to the
Telegram update manager. Persistence failure prevents cursor acknowledgement.
It also runs for accounts connected only to execute history or URL jobs.

Channel deletions match channel/message identity across accounts. Ordinary
message deletions have no peer identifier, so matching is confined to the
original account's non-channel receipts. An identically numbered message in
another account or channel is not rescued accidentally. Existing legacy channel
rows can match an exact raw or marked channel group ID. Legacy ordinary rows
without source-account provenance cannot be matched safely and remain subject
to their stored retention deadlines.

Catalog publication applies the receipt in the same SQLite transaction that
registers the file. A deletion received during transfer clears `pending_until`
and persists `rescued_at` when the file is published. The publication journal
uses the same registration path after restart. Dedup siblings keep separate
retention states even when they reference the same physical bytes.

Group recovery moves receipt keys with catalog/work/history keys in one
transaction. A conflicting destination receipt prevents the remap; original
source-account/channel provenance and timestamps are preserved. Group and full
purges remove their corresponding receipts.

## Expiration and file safety

The first sweep runs five seconds after startup. Subsequent sweeps use
`rescue.sweepIntervalMin`, default 10 minutes, bounded to 1–1440 minutes.
Saving rescue settings reschedules the next pass for five seconds later.
Already pending rows are still processed if rescue is subsequently disabled;
the switch controls which new messages receive retention deadlines.

Each pass selects at most 500 expired, unrescued, unpinned catalog rows. The
catalog deletion, derived-asset invalidation, physical-file cleanup requests
and last nonempty batch count commit together. Rollback leaves files intact.
When a full batch succeeds, the next pass runs after one second to drain large
backlogs without occupying the SQLite writer for one unbounded transaction.
Only one sweep runs at a time, with a one-minute attempt context.

Physical cleanup follows the committed outbox and rechecks remaining path
owners under the database writer lock. A rescued, pinned or permanent sibling
retains shared bytes. Directory-handle containment and existing alias checks
also apply. Failed unlink operations remain in the journal for later passes or
startup recovery; they do not restore the already deleted catalog row. The
reported sweep count therefore means catalog entries removed, not confirmed
physical files or disk bytes reclaimed.

Pinned rows are preserved. `/api/rescue/stats` counts all unrescued pending rows,
including expired rows awaiting cleanup, and retains the last nonempty batch
count across process restarts. An empty pass does not erase that count. Query
errors return an error instead of invented zero counters.

Rescue receipts currently remain until group/full purge. Their on-disk history
grows with observed messages; this is not an in-memory identity cache. Dedicated
receipt compaction is not implemented.

## Browser updates and worker lifetime

One application-owned loop publishes `monitor_status_push` every three seconds
using the same projection as `GET /api/monitor/status`. Another publishes
`stats_push` every 30 seconds with local catalog counts and total declared file
size. These totals count references, not unique allocated disk blocks or peer
catalog entries. Both events retain the `{type,payload}` shape and reach admin
and guest clients. The loops skip snapshot construction without subscribers,
use two-second query contexts and never overlap attempts.

The rescue sweep emits ordered flat `file_deleted` frames followed by a flat
`rescue_sweep_done` count and a stats update. One internal queue item carries
the deletion batch; the writer expands it into ordinary individual JSON
frames. A 500-row sweep therefore takes one place in the 64-item queue of a
socket. Role filtering applies to every frame, and a batch's writes
share a ten-second deadline bounded by session expiry. Revocation/shutdown
cancellation is checked between frames and closes a blocked transport.

The event hub remains bounded and nonblocking: batches are capped at 512 frames
per item, and a full subscriber queue can still drop later items. It is not a
durable event log or an acknowledged delivery protocol; pages read their state
again after a reconnect.

Application shutdown cancels and joins the periodic workers before closing
SQLite.

## Tests and limits

`rescue_test.go` covers a deletion during a blocked transfer, expiry of a duplicate
without deleting the rescued shared file, receipts for live/history/URL work,
account isolation of message IDs, retention overrides, pinned and shared rows,
500-row batches, rollback, cleanup retry after a restart and recovery remapping.
Telegram is injected.

A deletion the server does not hear about before the file expires cannot rescue
it: when the server or the account was off for too long, or when the chat was
left. Private chats and basic groups number their messages per account, so old
catalog rows without a source account cannot be matched.

## References

- [Telegram channel deletion update](https://core.telegram.org/constructor/updateDeleteChannelMessages)
- [Telegram ordinary deletion update](https://core.telegram.org/constructor/updateDeleteMessages)
- [Telegram update sequencing and difference recovery](https://core.telegram.org/api/updates)
- [SQLite transactions](https://www.sqlite.org/lang_transaction.html)
- [Go directory-confined file operations](https://pkg.go.dev/os#Root)

