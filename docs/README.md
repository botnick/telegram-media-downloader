---
title: "Documentation"
description: "Documentation for Telegram Media Downloader 3.x, a self-hosted Telegram channel and group media downloader: one Go binary or Docker image with a dashboard."
nav_order: 1
permalink: /docs/
---

# Documentation

Telegram Media Downloader is a self-hosted web app that downloads and backs up
media from Telegram channels, groups and private chats using your own account.
Version 3.x is a single Go program, `tgdl-server`, with the dashboard built in.
Run it with Docker or as a native binary on Linux, Windows or macOS.

## Get started

| Page | Read it when you want to |
|---|---|
| [Install and deploy](DEPLOY.md) | Install with Docker Compose, a release binary or a git checkout; set the first password; add a reverse proxy; update |
| [Upgrading from 2.x](UPGRADING.md) | Move an existing 2.x install to 3.x, see what changed and what came back, roll back |
| [Configuration](CONFIGURATION.md) | Look up dashboard settings and how each feature works, environment variables and the data folder layout |
| [Guides](guides/index.md) | Follow a task step by step: a whole channel, a backup, Windows, a NAS |
| [Troubleshooting](TROUBLESHOOTING.md) | Fix a problem with start-up, sign-in, Telegram accounts, downloads or updates |

## Features

| Page | Covers |
|---|---|
| [Features](FEATURES.md) | What 3.x does, and what is still missing |
| [Backup](BACKUP.md) | Local, S3, SFTP, FTP/FTPS, Google Drive and Dropbox backups, encryption, whole-app backup and restore in the dashboard, offline restore |
| [Cluster mode](CLUSTER.md) | Pair several instances into one library |
| [Forward queue](GO-FORWARD-QUEUE.md) | Auto-forward jobs: states, retries, FloodWait, restart recovery, uncertain deliveries |
| [Small hosts](LOW-MEMORY-BUILDS.md) | Running on a Raspberry Pi and building the image with little memory |
| [AI: faces, NSFW and previews](AI.md) | Seekbar previews, NSFW review and face recognition, all built in |
| [API reference](API.md) | HTTP and WebSocket endpoints |

## Under the hood

| Page | Covers |
|---|---|
| [Architecture](ARCHITECTURE.md) | How the Go server, queue, storage and dashboard fit together |
| [Developer notes](DEVELOPER-NOTES.md) | Engineering notes on each subsystem of the Go server |
| [Contributing](https://github.com/botnick/telegram-media-downloader/blob/main/CONTRIBUTING.md) | Build, test and send a pull request |
| [Security policy](https://github.com/botnick/telegram-media-downloader/blob/main/SECURITY.md) | Report a vulnerability |
| [Changelog](https://github.com/botnick/telegram-media-downloader/blob/main/CHANGELOG.md) | Release notes |

AI assistants can use [`llms.txt`](https://botnick.github.io/telegram-media-downloader/llms.txt), a short curated index of these
pages.
