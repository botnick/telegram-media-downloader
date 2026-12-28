---
title: "Choosing a Telegram downloader"
description: "Command-line tools, bots or a self-hosted web dashboard: how Telegram downloaders differ, and when Telegram Media Downloader is the right one."
parent: "Guides"
nav_order: 3
---

# Choosing a Telegram downloader

There are three kinds of Telegram downloaders. They solve different problems.

| | Command-line tools (for example [tdl](https://github.com/iyear/tdl), the Python `telegram_media_downloader` scripts) | Downloader bots | **Telegram Media Downloader** |
|---|---|---|---|
| How you use it | Commands or a config file | Forward a message to a bot | Web dashboard (also on the phone, installable as an app) |
| Private channels and groups | Yes (your account) | Usually no | Yes (your account) |
| File size | Telegram's limit | Bot API limit (20 MB download) | Telegram's limit, parallel parts |
| Keeps running for new posts | Run it again or schedule it | No | Yes, live monitor |
| Browse what you saved | File manager | No | Gallery, search (also in speech and pictures), albums, seek previews, saved conversations |
| Duplicates across chats | Varies | No | Skipped before download |
| Several accounts | Varies | No | Yes, each chat is read by one of them |
| Runs on | Your machine | Someone else's server | Your server, NAS or PC (Docker or one binary) |

**Pick a command-line tool** for a one-off export from a terminal, or
scripting.

**Pick Telegram Media Downloader** when you want something that keeps running:
a set of channels saved continuously, a library you can browse from your other
devices, backups to the cloud, and people in your household or team who may look
at the chats you choose.

It is free, open source (MIT) and has no paid tier.
[Install it](../DEPLOY.md) or read [all features](../FEATURES.md).
