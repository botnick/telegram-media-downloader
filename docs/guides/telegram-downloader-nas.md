---
title: "Telegram downloader on a NAS or Raspberry Pi"
description: "Run a Telegram channel downloader 24/7 on Synology, Unraid, TrueNAS, any Docker NAS or a Raspberry Pi; save videos straight to your NAS shares."
parent: "Guides"
nav_order: 6
---

# Telegram downloader on a NAS or Raspberry Pi

A downloader that watches channels should run all the time, so a NAS or a
small board is the natural home. The Docker image is multi-arch
(**amd64 and arm64**) and downloading alone runs on a host with 1 GB of RAM.
Speech to text, search in pictures and faces need more while they work, and a
language model on the same machine needs 4 to 6.5 GB.

## Synology (Container Manager)

1. Create a folder, for example `/volume1/docker/telegram-media-downloader`.
2. Download
   [`docker-compose.synology.yml`](https://github.com/botnick/telegram-media-downloader/blob/main/docker-compose.synology.yml)
   and adjust the data path.
3. Container Manager → **Project** → **Create**, point it at the folder and the
   file, and start it. A NAS without `/dev/dri` cannot start it until you delete
   the `devices:` lines.
4. Set the [first password](../DEPLOY.md#first-dashboard-password) over SSH, then
   open `http://<nas>:3000`.

## Unraid

**Apps** (Community Applications) → search for *telegram-media-downloader* →
**Install**. Data goes to `/mnt/user/appdata/telegram-media-downloader`, media to
`/mnt/user/media/telegram` (change it in the template). Set the first password in
the container's **Console**: put it into a file and run
`tgdl-server setup --password-stdin < file`, then delete the file.

## TrueNAS SCALE, OpenMediaVault, CasaOS, Portainer

Use the standard
[`docker-compose.yml`](https://github.com/botnick/telegram-media-downloader/blob/main/docker-compose.yml)
as a custom app / stack. Mount a dataset at `/app/data`, or keep the database
there and put media on another share with `TGDL_DOWNLOADS_DIR`.

## Raspberry Pi and other small boards

Raspberry Pi 4/5 with a 64-bit OS runs the same image. For 1 GB boards see
[Small hosts](../LOW-MEMORY-BUILDS.md). There is no Docker image for 32-bit systems;
use the native `linux-arm` binary of the [release](../DEPLOY.md#release-binary) there.

## Media on another disk

```yaml
    volumes:
      - ./data:/app/data
      - /mnt/media/telegram:/downloads
    environment:
      - TGDL_DOWNLOADS_DIR=/downloads
```

The database and thumbnails stay in the data folder; only media moves. Set a
**total size** with *Auto-rotate when full* to delete the oldest files above it.
The size counts this library only; new downloads also pause when less than 1 GB is
free on the disk (*Minimum free disk space*).

## Related

- [Download all videos from a channel](download-telegram-channel.md)
- [Install and deploy](../DEPLOY.md)
