---
title: "AI: faces, NSFW and previews"
description: "Built-in NSFW review and video seekbar previews and face recognition: setup, settings and limits."
parent: Features
nav_order: 3
---

# AI: faces, NSFW and previews

Since 3.3 the analysis features of 2.x work again. Video seekbar previews are
made inside `tgdl-server` with ffmpeg. Since 3.69 it also scores NSFW pictures
itself, and since 3.70 it recognises faces. The companion containers `tgdl-nsfw`
and `tgdl-faces`, which did that before, are optional. Results made by 2.x (people, faces, NSFW scores,
sprites) are reused as they are.

Semantic search and auto-tagging were removed in 2.16 and are not part of 3.x
(`POST /api/ai/search` answers `501 SEARCH_UNAVAILABLE`).

## Overview

| Feature | Runs in | Needs | Default |
|---|---|---|---|
| **Seekbar previews** (hover thumbnails on the video scrub bar) | `tgdl-server` (since 3.2.0) | ffmpeg and ffprobe (in the Docker image) | On: `advanced.seekbar.enabled` and `autoOnDownload` default to `true` |
| **NSFW scoring and review** | `tgdl-server` (since 3.69.0), or the `tgdl-nsfw` container | Nothing | Off: scores new downloads only with `advanced.nsfw.enabled` |
| **Face detection, people** | `tgdl-server` (since 3.70.0), or the `tgdl-faces` container | Nothing | Off: `advanced.ai.enabled` |
| **Thumbnails** (for comparison) | `tgdl-server` | ffmpeg | On |
| Semantic search, auto tags | — | — | Removed in 2.16 |

## Seekbar previews

Sprites are built with ffmpeg in the server process, so no sidecar is needed.

- **After each video download**, when `advanced.seekbar.enabled` and
  `advanced.seekbar.autoOnDownload` are on (both are by default). Live
  downloads go ahead of history backfill in the sprite queue.
- **Maintenance → Seekbar**: build the backlog for every video (or one chat),
  rebuild all, regenerate one video, cancel, and view stats and health.
- Sprites keep the 2.x layout (`data/seekbar/<id>.webp` or `.jpg`, plus
  `<id>.json`), so previews made by 2.x keep working and are not rebuilt
  unless you ask (`overwrite`: `never`, `if-changed` (default) or `always`).
- Settings under `advanced.seekbar`: `intervalSec` (4), `tileWidth` (160),
  `columns` (10), `maxTiles` (240), `format` (`webp` or `jpeg`), `quality`
  (75), `concurrency` (4), `maxRetries` (3) and `hwaccel`.
- `advanced.seekbar.sidecarUrl` and `SEEKBAR_SIDECAR_URL` are ignored: the
  `seekbar-service` sidecar is not used any more.

To stop sprite generation, turn off `advanced.seekbar.enabled` (or only
`autoOnDownload` to keep the manual tools).

## Hardware acceleration

Thumbnails and seekbar sprites decode video with the backend set in
`FFMPEG_HWACCEL` (`vaapi`, `qsv`, `cuda`, `videotoolbox`, `d3d11va` or
`dxva2`), which wins over **Settings → Advanced** (`advanced.thumbs.hwaccel`).
`advanced.seekbar.hwaccel` can force `none` for sprites or pick its own
backend; empty means "same as thumbnails". When the backend can't start on
the host, that file is decoded on the CPU instead. In Docker, pass the device
through (for example `/dev/dri` for VAAPI/QSV, as the Synology compose file
does).

## NSFW review

A score from 0 to 1 says how likely a photo or video is for adults only. The
server works it out itself: no container, no download and no graphics card, and
no picture leaves it. Switch on **Maintenance → NSFW review → Check for adult
content** (`advanced.nsfw.enabled`); new files are scored as they arrive, and
**Scan** scores the ones already here.

![NSFW review with the built-in check](screenshots/nsfw-review.webp)

The model is
[nsfw-image-detection-384](https://huggingface.co/Marqo/nsfw-image-detection-384)
by Marqo (Apache 2.0), rounded to 8 bits and packed into the program
(`tools/nsfw-model/pack.py`, 6 MB). It was trained on photos,
drawings, memes and generated pictures. Of 1,000 everyday photos (COCO) it put 5 at
0.6 or above, the larger model of the container 9; of 84 classical paintings of
nudes 43, the other one 42. A photo takes about a tenth of a second on
four threads of a recent desktop processor. While speech is turned into text it
uses one thread. It can be wrong: soft shapes in skin
colours, for example, can score high. Look before you delete.

### What it does

- **Scan** scores every unscanned row whose type is in `fileTypes` (photos by
  default) and can be cancelled. A missing or unreadable file is marked checked
  with no score.
- **Long pictures** are looked at from end to end in up to three squares; the
  highest score counts.
- **Videos** (switch *Videos, too*) are scored from tiles of their seekbar
  sprite, up to `videoMaxTiles`, or from frames of the file when there is no
  sprite. The score is the mean of the three highest.
- **New downloads** are scored in the background. Downloads never wait for it;
  what it cannot keep up with is left for the next scan.
- **Keep deleted files out** (`blocklistEnabled`): a download whose SHA-256
  matches a file deleted from the review page is deleted again.
- **Review**: tiers by score, histogram, bulk delete, whitelist and
  un-whitelist, and reclassify, which clears the scores of a tier for the next scan.

Scores made earlier by the container or by 2.x stay as they are.

### With the tgdl-nsfw container

Before 3.69 this container was needed, and it still works: a server that has
its address keeps using it. It runs a larger model
(`AdamCodd/vit-base-nsfw-detector`, or any other set with `TGDL_NSFW_MODEL`)
and can use a graphics card. Source: `nsfw-service/`, image
`ghcr.io/botnick/tgdl-nsfw`.

The bundled `docker-compose.yml` and `docker-compose.synology.yml` contain a
commented `tgdl-nsfw` service. Uncomment it (and the `volumes:` block at the
end of the file), then add to `.env`:

```sh
TGDL_NSFW_SIDECAR_URL=http://tgdl-nsfw:8012
# TGDL_NSFW_API_TOKEN=a-long-random-value   # same value on both services
```

and run `docker compose up -d`. The first start downloads the model, which
takes a few minutes.

On another machine (for example a GPU box, image tag `gpu-latest`), run the
container there, set `TGDL_NSFW_API_TOKEN` on it, choose **Where it runs → In a
container of its own**, enter the address, press **Test** and then **Use this
address** (`advanced.nsfw.sidecarUrl`). The environment variable wins over the
dashboard value. Choose **On this server** to go back.

- It gets `concurrency` pictures at a time (1–4). If it is down or rejects the
  token, the scan stops and leaves the remaining rows for the next run.
- A video without a seekbar sprite stays unscanned until its sprite exists.
- **Transfer:** the server first sends the file path (rewritten through
  `TGDL_NSFW_PATH_MAP` / `pathMap`). If the container can't read it, the server
  uploads the image bytes. Path mode is optional and only saves bandwidth: it
  needs the downloads folder mounted in the container and `TGDL_NSFW_ALLOW_ROOTS`
  set there.

## Face recognition

Finds the faces in your photos and videos and puts those of one person
together, so that you can give them a name and see everything they are in. The
server does it itself: no container, no download and no graphics card, and no
picture leaves it. Switch on **Maintenance → Faces → Recognise people**
(`advanced.ai.enabled`) and press **Scan now**.

![People found in a library](screenshots/faces.webp)

Two small models are part of the program (`tools/face-model/pack.py`, 10 MB):
[YuNet](https://github.com/ShiqiYu/libfacedetection) by Shiqi Yu (MIT) finds
faces and [SFace](https://github.com/zhongyy/SFace) by Yaoyao Zhong (Apache 2.0)
turns each into 128 numbers that are close for the same person. On the 13,233
photos of the public benchmark LFW, the original models with the setting
*Normal* mixed practically no two people and brought 98 of 100 pairs of photos of
one person together. Faces of children, from the side, or
many years apart are harder. On your own library it can do worse: check a group
before you rely on it.

### What it does

- **Scan / Cancel** finds the faces in every photo not looked at yet, then puts
  them together. With **Videos, too** (`faces.scanVideos`) it looks at up to
  120 frames of each video and keeps the best view of each person.
- **New photos as they arrive** (`faceClustering`) are looked at in the
  background, and faces of people known already go to them at once. New people
  are put together by the next scan. **Auto-scan**
  (`advanced.ai.autoScan` = `running`) also works through the backlog in small
  batches.
- **How alike faces must be** (`faces.builtInEpsilon`: 0.75, 0.85 or 0.95):
  *Very* rather shows one person twice, *Less* rather puts two people together.
  **Photos that make a person** (`faces.minPoints`) leaves out who is seen less
  often. Both put the people together anew at once.
- **People**: browse, rename, merge, split, move a face, delete a person. Names
  stay when people are put together anew, and the search of the library finds
  them; everybody with a name also has a place on the page **Albums**. **Reindex** deletes every face and
  person, names included, and looks at everything again.

### With the tgdl-faces container

Before 3.70 this container was needed, and it still works: a server that has
its address keeps using it. It runs a larger model (insightface `buffalo_l`,
whose authors allow **non-commercial use only**) and can use a graphics card.
Source: `faces-service/`, image `ghcr.io/botnick/tgdl-faces`.

```yaml
  tgdl-faces:
    image: ghcr.io/botnick/tgdl-faces:latest
    container_name: telegram-downloader-faces
    restart: unless-stopped
    environment:
      # Optional path mode: read files directly instead of receiving uploads.
      - TGDL_FACES_ALLOW_ROOTS=/app/data/downloads
      # - TGDL_FACES_API_TOKEN=a-long-random-value
    volumes:
      - ./data/downloads:/app/data/downloads:ro
```

Then set `FACES_SERVICE_URL=http://tgdl-faces:8011` in the
`environment:` list of the `telegram-downloader` service and run
`docker compose up -d`, or choose **Where it runs → In a container of its own**,
enter the address, press **Test** and then **Use this address**.

The address is taken in this order: `TGDL_FACES_SIDECAR_URL`, the
dashboard's (`advanced.ai.faces.sidecarUrl`), then
`FACES_SERVICE_URL`. The token comes from `TGDL_FACES_SIDECAR_TOKEN` or
`advanced.ai.faces.sidecarToken` and must match the container's
`TGDL_FACES_API_TOKEN`. Files are sent by path when the container can read them
(rewritten through `TGDL_FACES_PATH_MAP` / `pathMap`), otherwise as uploaded
bytes. Videos are scanned only in path mode. Its model and graphics card are set
on the container (`TGDL_FACES_DETECTOR_MODEL`, `TGDL_FACES_PROVIDERS`).

### Changing from one to the other

The two models describe faces in different numbers, which cannot be compared.
After a change the next scan looks again at every file with faces the other one
found. People keep their names: a new face takes over the name of the old one in
the same place, in a video at the same second. A group gets a name when half of
its faces had it, or most of the faces of that name are in it. Named people stay
as they are when their files are archived or gone, or when the new model does
not find them again.

## Settings

| Block | Main keys | Used for |
|---|---|---|
| `advanced.seekbar` | `enabled`, `autoOnDownload`, `intervalSec`, `tileWidth`, `columns`, `maxTiles`, `format`, `quality`, `concurrency`, `maxRetries`, `overwrite`, `hwaccel` | Built-in sprite generation |
| `advanced.nsfw` | `enabled`, `threshold` (0.1–0.99, default 0.6), `fileTypes`, `concurrency`, `batchSize`, `videoMaxTiles`, `sidecarUrl`, `apiToken`, `pathMap`, `blocklistEnabled` | NSFW review |
| `advanced.ai` | `enabled`, `faceClustering`, `autoScan`, `autoScanIntervalMs`, `autoScanBatchSize`, `faces.*` (`sidecarUrl`, `sidecarToken`, `pathMap`, `scanVideos`, `detectorModel`, `providers`, `minDetectionScore`, `minFaceSizePx`, `epsilon`, `builtInEpsilon`, `minPoints`, …) | Face recognition |
| `advanced.thumbs` | `autoOnDownload`, `warnMisses`, `hwaccel` | Thumbnails |

Tokens (`advanced.ai.faces.sidecarToken`, `advanced.nsfw.apiToken`,
`advanced.seekbar.apiToken`) are redacted when you view or export the
configuration. The environment variables are listed in
[Configuration](CONFIGURATION.md#ai-sidecars).

## Sidecar projects

| Folder | Image | Default port | Used by 3.x |
|---|---|---|---|
| `faces-service/` | `ghcr.io/botnick/tgdl-faces` | 8011 | Optional: the server has its own models |
| `nsfw-service/` | `ghcr.io/botnick/tgdl-nsfw` (`gpu-latest` for CUDA) | 8012 | Optional: the server has its own model |
| `seekbar-service/` | — | 8089 | No: sprites are built in the server |

Each sidecar reads its own environment variables:

- **tgdl-faces:** `TGDL_FACES_HOST`, `TGDL_FACES_PORT`, `TGDL_FACES_PROVIDERS`
  (`auto`, `cpu`, `cuda`, `coreml`, `directml`), `TGDL_FACES_DETECTOR_MODEL`,
  `TGDL_FACES_DET_SIZE`, `TGDL_FACES_ALLOW_ROOTS` (folders it may read by
  path) and `TGDL_FACES_API_TOKEN`. Without Docker: `pip install -e
  faces-service/` (`[gpu]` for NVIDIA) and `python -m tgdl_faces`; on Windows
  `run-faces-gpu.bat` starts it with CUDA.
- **tgdl-nsfw:** `TGDL_NSFW_HOST`, `TGDL_NSFW_PORT`, `TGDL_NSFW_MODEL`,
  `TGDL_NSFW_ALLOW_ROOTS`, `TGDL_NSFW_API_TOKEN` and `TGDL_NSFW_MAX_UPLOAD_MB`.
  Without Docker: `cd nsfw-service && pip install -r requirements.txt && python
  main.py`.

On any network other than a private Docker network or localhost, set the
sidecar's API token. Every route except `/health` then requires it.

## Not available in 3.x

- **Semantic search and auto-tags** of 2.x (removed in 2.16);
  [Search by picture](CONFIGURATION.md#search-by-picture) took their place.

## Troubleshooting

**The sidecar answers 401.** The token differs: `TGDL_NSFW_API_TOKEN` (or
`TGDL_FACES_SIDECAR_TOKEN` for faces) on the server must equal the token set
on the sidecar.

**Videos are never NSFW-scored.** Switch on *Videos, too*. With the `tgdl-nsfw`
container they also need their seekbar sprite: build sprites under Maintenance →
Seekbar first.

**New videos have no hover preview.** Check that `advanced.seekbar.enabled`
and `autoOnDownload` are on and that Maintenance → Seekbar → health finds
ffmpeg.

**Some face avatars are blank.** The face comes from a video or a WebP image;
see [Not available in 3.x](#not-available-in-3x).

For other problems see [Troubleshooting](TROUBLESHOOTING.md).
