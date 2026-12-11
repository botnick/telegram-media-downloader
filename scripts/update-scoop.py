#!/usr/bin/env python3
"""Write bucket/tgdl-server.json for a published release.

Usage: scripts/update-scoop.py 3.9.0 [SHA256SUMS]

Reads the hashes from the release's SHA256SUMS (downloaded from GitHub when
no file is given), so run it after the release workflow has finished.
"""
import json
import pathlib
import sys
import urllib.request

REPO = "botnick/telegram-media-downloader"
ROOT = pathlib.Path(__file__).resolve().parent.parent
ARCHES = {"64bit": "amd64", "arm64": "arm64"}


def main() -> int:
    if len(sys.argv) not in (2, 3):
        print(__doc__.strip(), file=sys.stderr)
        return 2
    version = sys.argv[1].lstrip("v")
    base = f"https://github.com/{REPO}/releases/download/v{version}"
    if len(sys.argv) == 3:
        sums = pathlib.Path(sys.argv[2]).read_text()
    else:
        with urllib.request.urlopen(f"{base}/SHA256SUMS", timeout=30) as r:
            sums = r.read().decode()
    hashes = {}
    for line in sums.splitlines():
        parts = line.split()
        if len(parts) == 2:
            hashes[parts[1].lstrip("*")] = parts[0].lower()
    architecture = {}
    for scoop_arch, goarch in ARCHES.items():
        name = f"tgdl-server-v{version}-windows-{goarch}.tar.gz"
        if name not in hashes:
            print(f"{name} is not in SHA256SUMS", file=sys.stderr)
            return 1
        architecture[scoop_arch] = {"url": f"{base}/{name}", "hash": hashes[name]}
    manifest = {
        "version": version,
        "description": "Telegram Media Downloader: download, organize and back up media from Telegram chats, with a web dashboard.",
        "homepage": f"https://github.com/{REPO}",
        "license": "MIT",
        "notes": [
            "Start it with: tgdl-server",
            "Then open http://localhost:3000 and set the dashboard password.",
            "Data (settings, database, Telegram sessions, downloads) is kept in:",
            "  $persist_dir\\data",
            "It survives updates and uninstall (unless --purge).",
            "Run it in the background with the notification-area icon: Start menu > tgdl-server (tray).",
            "Keep other startup settings with: tgdl-server config set KEY=VALUE",
        ],
        "suggest": {"FFmpeg (thumbnails and video previews)": "ffmpeg"},
        "architecture": architecture,
        "bin": "tgdl-server.exe",
        "shortcuts": [["tgdl-server.exe", "tgdl-server (tray)", "--tray"]],
        "env_set": {"TGDL_DATA_DIR": "$persist_dir\\data"},
        "checkver": {"github": f"https://github.com/{REPO}"},
        "autoupdate": {
            "architecture": {
                scoop_arch: {"url": f"https://github.com/{REPO}/releases/download/v$version/tgdl-server-v$version-windows-{goarch}.tar.gz"}
                for scoop_arch, goarch in ARCHES.items()
            },
            "hash": {"url": f"https://github.com/{REPO}/releases/download/v$version/SHA256SUMS"},
        },
    }
    out = ROOT / "bucket" / "tgdl-server.json"
    out.parent.mkdir(exist_ok=True)
    out.write_text(json.dumps(manifest, indent=4) + "\n")
    print(f"wrote {out.relative_to(ROOT)} for {version}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
