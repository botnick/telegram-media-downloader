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
removed and accounts get banned. Telegram Media Downloader keeps a
browsable copy of what your account can read on hardware you control.

## What gets saved

| What | How |
|---|---|
| Photos, videos, files, voice, stickers | Downloaded with their name on Telegram and a random code, or names of your own form; identical files are stored once |
| Old posts | History backfill per chat, resumable |
| New posts | Live monitor, as they arrive |
| Message text | Optional **message archive** per chat: text, formatting, replies, forwards, edits; export as HTML or JSON |
| Deleted posts | Files you have stay when their post is deleted on Telegram, and **Albums → Deleted on Telegram** lists them; the message archive keeps the words. Self-destructing media is downloaded first |
| Chats you left or lost | Import of a **Telegram Desktop export** (HTML or JSON) |
| Stories | **Download Telegram Stories** in the header, by username, while they are active |

## Set it up

1. [Install and sign in](download-telegram-channel.md#1-install-5-minutes).
2. In **Chats**, turn on monitoring for the chats to keep and run a **Backfill** on each.
3. In a chat's settings, turn on **Save all messages** to keep the text too.
4. Press **Start engine** so new posts keep coming.

{: .warning }
Leave **Rescue mode** off for a chat you want to back up. It keeps only files
whose post is deleted within a time you set (48 hours by default) and removes all
others from your server.

## Copies off the machine

**Settings → Tools → Backup & sync → Backup** sends the library to one or more destinations on a
schedule: **local disk, S3-compatible storage, SFTP, FTP/FTPS, Google Drive or
Dropbox**, as a mirror of the files or as snapshots of the database and settings with
retention, encrypted if you like. The whole app
(settings, accounts, database) can be backed up and restored from the dashboard
too. Details: [Backup](../BACKUP.md).

## Keep the disk in check

Set a total library size and turn on **Auto-rotate when full** to delete the
oldest unpinned files first (they do not go to the trash), or set a maximum video and image size, with
exceptions for the chats that matter. See
[Configuration](../CONFIGURATION.md).

## Related

- [Download all videos from a Telegram channel](download-telegram-channel.md)
- [Several machines sharing one library](../CLUSTER.md)
