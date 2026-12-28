---
title: "Download from a private Telegram channel or group"
description: "How to download videos and files from private Telegram channels and groups, including restricted chats and t.me/c links, with a self-hosted downloader that uses your own account."
parent: "Guides"
nav_order: 4
---

# Download from a private Telegram channel or group

Bots and websites cannot see private channels. Telegram Media Downloader signs
in as **your own account** (the same MTProto API the Telegram apps use), so a
private channel, group, forum or chat that account has joined can be
downloaded like a public one. Secret chats never reach the server.

## Steps

1. **Join the chat in Telegram first.** Use the invite link (`t.me/+…` or
   `t.me/joinchat/…`) in the Telegram app. The downloader does not join it
   for you; pasting an invite link shows the chat and reminds you to join.
2. [Install the server and sign in](download-telegram-channel.md#1-install-5-minutes)
   with the account that joined.
3. In **Chats**, the private channel now appears in the list. Turn on
   monitoring, choose media types, and press **Backfill** for old posts and
   **Start engine** for new ones.

## Single posts from private chats

Private message links look like `https://t.me/c/1234567890/42`. Paste them in
**Download from Telegram Link** in the header; an account that can read the chat downloads it.

## Channels with "Restrict saving content"

Channels can turn on Telegram's *Restrict saving content* switch, which hides
the save and forward buttons in the Telegram apps. Respect the channel's terms:
only keep content you have the right to keep.

## Several accounts

Add more Telegram accounts in **Settings → Telegram Accounts**. Each chat can be
pinned to the account that is a member. When Telegram makes one account wait, the
chats of the others go on.

## Related

- [Download all videos from a channel](download-telegram-channel.md)
- [Back up Telegram channels, groups and chats](backup-telegram.md)
