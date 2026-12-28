---
title: "Monitor maintenance"
description: "Engineering note on dialog resync, monitor restart and group info/photo refresh in the Go server."
parent: "Developer notes"
nav_order: 10
sitemap: false
noindex: true
---

# Monitor maintenance

Dialog resync, monitor restart, group information refresh and group photo
refresh. They share the authenticated account pool.

## Public operations

| Operation | Behavior |
| --- | --- |
| `POST /api/maintenance/resync-dialogs` | Enumerates all active and archived dialogs for every account, then refreshes known config/catalog groups and cached avatars. Missing credentials return 503; missing accounts return 409. With `{"renamed":true}` it also takes the new names of chats renamed on Telegram. |
| `POST /api/maintenance/restart-monitor` | Requires `{"confirm":true}`; cancels and joins a running monitor before starting fresh accounts with current config. With a stopped monitor it does nothing and says so. |
| `POST /api/groups/refresh-info` | Refreshes names and avatars for the union of configured groups and catalog group IDs. |
| `POST /api/groups/refresh-photos` | Refreshes avatars for configured groups only. |

Each path has a `/status` GET. Mutations and maintenance status are admin-only;
guests may read the status of the group refreshes. Per-kind
single-flight guards return 409 for a duplicate active request. Attempts/successes/failures accumulate
across reruns; the last successful result remains available if a later run fails.
Workers register before launch, cancel and join during shutdown. These small job
snapshots are in memory; interrupted cache refreshes can be rerun.

The group refresh buttons answer from cached data when credentials or
accounts are absent: information refresh reports zero updates and photo refresh
reports existing cache URLs. Other errors are reported. With accounts configured,
both buttons perform Telegram reads. A chat that cannot be refreshed is listed in
`failed` with the reason, and the others still are; `warnings` name accounts and
folders whose list was not complete.

## Account and data boundaries

Enumeration holds a lease on one account run. A jobs-only run keeps live
monitoring disabled and closes after leases and accepted manual work drain.
Starting the monitor promotes the same pool. A folder that Telegram does not page
to its end keeps the chats read so far; only when no list at all could be read
does the job fail. The index has a ten-minute context tied to its account
run; individual Telegram page/photo/username calls have 30-second deadlines.

Configured account pins select the photo's account-bound peer and access hash.
An unpinned group uses the first matching account in stable order. A signed ID
that is in no list is looked up by the access hash an account remembers.
Ambiguous historical unsigned IDs are rejected. A configured username lookup must still
resolve to the same group ID. Suspended/foreign-owned groups and known blocked
chat states are skipped. Legacy access flags apply when there is no
chat-access row. Dialogs that are not in the library or the settings are not added.

Information refresh fills empty/`Unknown`/ID-based names; config names beginning
with `Group ` are also treated as placeholders. Other names stay, except with
`renamed`. The `updated` counter means resolved named targets; it is not a count
of changed text values. Each batch
rereads config under its lock, preserving concurrent name/filter edits and
skipping removed groups, changed ownership, suspension or a conflicting pin.

Names commit with config in one SQLite transaction per batch. Batches contain
at most 64 groups and 8 MiB of encoded photo payload; the next pending photo can
temporarily add up to 2 MiB before a previous batch flushes. Config is decoded and
saved once per batch instead of once per group. The full target/index/result
lists and decoded JPEG memory are additional to this payload bound.

Avatars use Telegram's small `inputPeerPhotoFileLocation`, exact 64-bit photo ID
and matching data center. When the photo cannot be read, a name refresh keeps the
cached one and a photo refresh lists the chat in `failed`; an explicit no-photo
result removes stale cached bytes.
Encoded photos are capped at 2 MiB, dimensions at 4096 per side, and must fully
decode as JPEG. Publication writes/syncs a random temporary file and renames it
under confined directory handles. Outside symlinks are rejected. A purge epoch
plus media locks prevents late results recreating a purged cache/config group.

SQLite and avatar files are not one transaction. A failed photo write can leave
that batch's names committed and earlier avatars updated; the job reports an
error and is safe to rerun. Earlier completed batches also remain committed.

While the monitor is meant to run (`monitor.autoStart`), a watchdog looks once a
minute and starts it again when something other than *Stop* ended it.

Maintenance restart preserves auto-start intent and durable accepted queue
rows. It joins the old byte transfer before replacement accounts start. When
live monitoring is off, the no-op does not interrupt a jobs-only download.
Restarting an active monitor is a hard account restart: an in-progress manual
history enumeration is cancelled by the existing account-run lifecycle; it is
not transparently continued by this endpoint. Already accepted media work
remains durable. Application shutdown/reopen still uses history checkpoints.

## Tests

`monitor_maintenance_test.go` covers name and JPEG transport, chosen names,
groups that are only in the catalog, removed photos, pinned accounts, concurrent
edits, duplicate requests, shutdown, SQL rollback, late results after a purge,
symlinks, oversized photos and a queued transfer across a monitor restart.
Telegram is injected. `BenchmarkResync1000Groups` measures the local part:

```sh
go test ./internal/app -run '^$' -bench '^BenchmarkResync1000Groups$' -benchtime=3x -benchmem
```

## Protocol references

- [Telegram peer photo file location](https://core.telegram.org/constructor/inputPeerPhotoFileLocation)
- [Chat photo ID and data center](https://core.telegram.org/constructor/chatPhoto)
- [User profile photo](https://core.telegram.org/constructor/userProfilePhoto)
- [Dialog pagination](GO-DIALOGS.md) and [account-bound recovery](GO-RECOVERY.md)
- [Directory-confined Go operations](https://pkg.go.dev/os#Root)
