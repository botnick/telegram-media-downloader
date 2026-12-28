---
title: "Purge internals"
description: "Engineering note on group purge, delete-files and factory reset: what is removed and how it survives restarts."
parent: "Developer notes"
nav_order: 12
sitemap: false
noindex: true
---

# Purge

Group purge, delete-files and factory reset. Requests are persisted before returning `{success:true,started:true}`. Status remains
available after restart through the group/all status endpoints. Unlike files
deleted in the library, purged files do not go to the trash.

## What is removed

| Request | Downloads and queue | Config group | Shared physical file | Avatar |
| --- | --- | --- | --- | --- |
| `POST /api/groups/{id}/delete-files` | Selected group's records | Kept | Kept if another group owns a reference | Kept |
| `DELETE /api/groups/{id}/purge` | Selected group's records | Removed | Kept if another group owns a reference | Removed |
| `DELETE /api/purge/all` with `{"confirm":"DELETE ALL"}` | All local records | All removed | Removed with the local library | All removed |

For the selected scope, the work queue, the forward queue, the processing history,
running backfills, saved messages, unsent messages, rescue receipts, what is in
the trash and the queue-history entries go, too. Faces, texts, share links and
derived caches follow the deleted downloads. Telegram credentials, web
credentials, sessions and remote peer catalogs are outside factory-reset scope.
Files in an [archive location](BACKUP.md#archive-locations) stay on that drive;
only their entries are removed.

## Recovery and concurrency

The purge plan, download/queue deletion, config changes and cleanup outboxes
commit in one SQLite transaction. Source-file and derived-cache cleanup are
repeatable. The original counts and remaining cleanup scope survive a crash
between catalog commit and unlink. Startup finishes outstanding purges before
starting Telegram monitoring. Failed cleanup retains its plan and reports an
error; it does not silently mark the operation complete.

The monitor is stopped and active transfers are joined before the purge takes
the media mutation lock. Independent group requests may queue, but destructive
work is serialized; full reset cannot overlap a group purge. The monitor resumes
after successful work when the operation had stopped it. A pending failed purge
blocks monitor startup, ingestion and reindexing so that files cannot acquire
new catalog owners halfway through cleanup.

Thumbnail generation, reindexing and file optimization share the media lock.
Background maintenance workers are registered before launch and joined before
SQLite closes. The group/file job claims are made before HTTP acknowledgement,
closing the double-click race. Status readers receive independent snapshots,
so polling cannot race the worker's progress-map updates.

Directory-relative filesystem operations confine cleanup to the data directory
and the media roots. Factory reset removes loose files at the downloads root as
well as group directories. Symlinks are unlinked without following their targets.
Stored cleanup plans and `io/fs` traversal paths use forward slashes on every OS.

Files are found by their stored paths, so a chat whose folder is named differently
is purged as well. The factory reset counts files and symlinks, not folders.

## Tests

[Native tests](../core-service/internal/app/purge_test.go) exercise authenticated
HTTP requests and the actual SQLite/filesystem boundary:

- renamed directories and shared-file owners;
- files-only versus group removal;
- loose files, symlink containment and retained authentication;
- committed catalog state reopened before cleanup;
- transaction rollback, retry counts and durable terminal state;
- overlapping requests, shutdown after acknowledgement and restart;
- cancellation/join of an active Telegram fixture transfer before queue removal;
- blocked reindex/ingestion while a committed purge is unfinished;
- concurrent reindex progress/status reads under the Go race detector.

The Telegram transport in these tests is a fixture.

`BenchmarkPurgeGroup1000Files` measures one purge with 1,000 rows on local
storage.

Implementation: [purge jobs](../core-service/internal/app/purge_api.go),
[source-file outbox](../core-service/internal/app/file_cleanup.go),
[derived-cache outbox](../core-service/internal/download/derived.go),
[maintenance lifetime](../core-service/internal/app/maintenance_lifecycle.go).
