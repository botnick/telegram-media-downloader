---
title: "Developer notes"
description: "Engineering notes on the Telegram Media Downloader 3.x Go server: design decisions and per-feature behaviour."
nav_order: 8
has_children: true
sitemap: false
noindex: true
---

# Developer notes

These pages record design decisions, edge cases and test evidence for
contributors. Most were written while the backend moved from Node.js to Go
(3.0), so test counts in them are from that time; for how the current release
behaves, start with the user guides: [Install and deploy](DEPLOY.md),
[Configuration](CONFIGURATION.md), [Features](FEATURES.md) and
[Architecture](ARCHITECTURE.md).

| Note | Topic |
|---|---|
| [Backups](GO-BACKUP.md) | Transport details, TGDB archives, crash recovery |
| [Cluster](GO-CLUSTER.md) | Pairing, catalog sync and media proxy internals |
| [Dialogs](GO-DIALOGS.md) | Chat list pagination |
| [History jobs](GO-HISTORY.md) | Backfill semantics, bounds and resumption |
| [HTTP policy](GO-HTTP-SECURITY.md) | Proxy trust, HTTPS, CSP, quotas and compression |
| [Monitor maintenance](GO-MONITOR-MAINTENANCE.md) | Dialog resync, monitor restart, group refresh |
| [Proxies](GO-PROXIES.md) | Telegram proxy routing |
| [Purge](GO-PURGE.md) | Group purge, delete-files and factory reset |
| [Recovery](GO-RECOVERY.md) | Maintenance recovery page |
| [Rescue mode](GO-RESCUE.md) | Retention and source-deletion handling |
| [Stories](GO-STORIES.md) | Stories and the proxy probe |
| [Message links](GO-URL-DOWNLOADS.md) | `t.me` link downloads |
| [Sessions and WebSockets](GO-WEBSOCKET-SESSIONS.md) | Dashboard session revocation |
| [Forward queue](GO-FORWARD-QUEUE.md) | Forward jobs, retries, FloodWait and restart recovery |
| [Live large-file test](LIVE-DOWNLOAD-TESTING.md) | Opt-in download test against a real Telegram account |
