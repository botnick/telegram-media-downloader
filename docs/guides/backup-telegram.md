---
title: "Back up Telegram channels, groups and chats"
description: "Self-hosted backup of Telegram channels, groups and private chats: media, message text and deleted posts, with copies to S3, SFTP, FTP, Google Drive or Dropbox."
parent: "Guides"
nav_order: 2
alternates:
  en: /guides/backup-telegram.html
  th: /th/backup-telegram/
---

# Back up Telegram channels, groups and chats

Telegram keeps your chats on its servers, but channels get deleted, posts get
removed and accounts get banned. Telegram Media Downloader keeps a complete,
browsable copy on hardware you control.

## What gets saved

| What | How |
|---|---|
| Photos, videos, files, voice, stickers | Downloaded with their original names, deduplicated across chats |
| Old posts | History backfill per chat, resumable |
| New posts | Live monitor, within seconds |
| Message text | Optional **message archive** per chat: text, formatting, replies, forwards, edits; export as HTML or JSON |
| Deleted posts | **Rescue mode** keeps messages deleted from Telegram; self-destructing media is captured first |
| Stories | From **Download from link** or the stories page |

## Set it up

1. [Install and sign in](download-telegram-channel.md#1-install-5-minutes).
2. In **Chats**, enable the chats to keep and run a **Backfill** on each.
3. In a chat's settings, turn on **Save all messages** to keep the text too.
4. Turn on **Rescue mode** for chats where posts tend to disappear.
5. Press **Start** so new posts keep coming.

## Copies off the machine

**Settings → Backup** sends the library to one or more destinations on a
schedule: **local disk, S3-compatible storage, SFTP, FTP/FTPS, Google Drive or
Dropbox**, as a mirror or as encrypted snapshots with retention. The whole app
(settings, accounts, database) can be backed up and restored from the dashboard
too. Details: [Backup](../BACKUP.md).

## Keep the disk in check

Set a total library size and turn on **Auto-rotate when full** to delete the
oldest unpinned files first, or set a maximum video and image size, with
exceptions for the chats that matter. See
[Configuration](../CONFIGURATION.md).

## Related

- [Download all videos from a Telegram channel](download-telegram-channel.md)
- [Several machines sharing one library](../CLUSTER.md)
