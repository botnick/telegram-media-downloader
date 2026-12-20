#!/bin/sh
# Container entrypoint, kept at the 2.x path (/app/scripts/docker-entrypoint.sh)
# so Synology patch scripts that exec it keep working after the Go cutover.
#
# As root it prepares the bind-mounted data folder and GPU device groups,
# then drops to the unprivileged `node` user (uid 1000, unchanged from 2.x)
# before running the command. Started as a non-root user it just runs it.
set -e

if [ "$(id -u)" = "0" ]; then
    # PUID/PGID (Unraid uses 99/100) run the app as the host's media user, so
    # downloads on a share belong to that user. Unset keeps node (1000:1000).
    # The passwd/group files are edited directly: usermod would also walk
    # every file under /app, and the data folder is chowned below anyway.
    _valid_id() {
        case "$1" in
            ''|*[!0-9]*) return 1 ;;
        esac
        [ "$1" -gt 0 ] && [ "$1" -lt 4294967295 ]
    }
    if [ -n "${PGID:-}" ]; then
        if _valid_id "$PGID"; then
            sed -i "s/^node:x:[0-9]*:/node:x:$PGID:/" /etc/group
            sed -i "s/^\(node:x:[0-9]*\):[0-9]*:/\1:$PGID:/" /etc/passwd
        else
            echo "[entrypoint] ignoring PGID='$PGID': use a number above 0"
        fi
    fi
    if [ -n "${PUID:-}" ]; then
        if _valid_id "$PUID"; then
            sed -i "s/^node:x:[0-9]*:/node:x:$PUID:/" /etc/passwd
        else
            echo "[entrypoint] ignoring PUID='$PUID': use a number above 0"
        fi
    fi
    chown node:node /app 2>/dev/null || true
    # After a PUID/PGID change the existing files still belong to the old
    # user: hand them over once, even with FAST_BOOT=1.
    _owned_by_app() {
        [ "$(stat -c '%u:%g' "$1" 2>/dev/null)" = "$(id -u node):$(id -g node)" ]
    }
    for dir in /app/data "${TGDL_DOWNLOADS_DIR:-}"; do
        # A share that refuses chown (NFS root squash) is left alone.
        if [ -n "$dir" ] && [ -d "$dir" ] && ! _owned_by_app "$dir" \
            && chown node:node "$dir" 2>/dev/null; then
            echo "[entrypoint] giving $dir to $(id -u node):$(id -g node)"
            chown -R node:node "$dir" 2>/dev/null || true
        fi
    done

    if [ "${FAST_BOOT:-0}" != "1" ]; then
        mkdir -p \
            /app/data \
            /app/data/downloads \
            /app/data/logs \
            /app/data/sessions \
            /app/data/backups
        chown -R node:node /app/data 2>/dev/null || true
        chmod -R u+rwX,g+rwX,o+rX /app/data 2>/dev/null || true
        # The broad chmod above is meant for the media folders. Keys, sessions
        # and the database stay private to the app user, so re-tighten them.
        for item in secret.key config.json db.sqlite db.sqlite-wal db.sqlite-shm db.sqlite-journal; do
            if [ -e "/app/data/$item" ]; then chmod 600 "/app/data/$item" 2>/dev/null || true; fi
        done
        # data/watchtower stays readable: the updater container reads its
        # token from there (mounted read-only) and may not run as this user.
        for dir in sessions backups; do
            if [ -d "/app/data/$dir" ]; then chmod -R go-rwx "/app/data/$dir" 2>/dev/null || true; fi
        done
        if [ -n "${TGDL_DOWNLOADS_DIR:-}" ]; then
            mkdir -p "${TGDL_DOWNLOADS_DIR}"
            chown node:node "${TGDL_DOWNLOADS_DIR}" 2>/dev/null || true
            chmod u+rwX,g+rwX,o+rX "${TGDL_DOWNLOADS_DIR}" 2>/dev/null || true
        fi
    fi

    _gpu_log() {
        if [ "${ENTRYPOINT_DEBUG_GPU:-0}" = "1" ]; then
            echo "[entrypoint:gpu] $*"
        fi
    }
    # Join whatever group owns the passed-through render device; its GID
    # differs between hosts (and between Synology DSM versions).
    _add_node_to_gid() {
        gid="$1"
        device="$2"
        if [ -z "$gid" ] || [ "$gid" = "0" ]; then
            _gpu_log "$device owned by root — skipping"
            return 0
        fi
        if id -G node 2>/dev/null | tr ' ' '\n' | grep -qx "$gid"; then
            return 0
        fi
        existing="$(getent group "$gid" 2>/dev/null | cut -d: -f1 || true)"
        if [ -z "$existing" ]; then
            existing="hostgpu_$gid"
            groupadd -g "$gid" "$existing" 2>/dev/null || {
                _gpu_log "could not create group with gid=$gid for $device"
                return 0
            }
        fi
        usermod -a -G "$existing" node 2>/dev/null || {
            _gpu_log "could not add node to group $existing"
            return 0
        }
        echo "[entrypoint] node added to group '$existing' (gid=$gid) for $device"
    }
    if [ -d /dev/dri ]; then
        for dev in /dev/dri/renderD* /dev/dri/card*; do
            [ -e "$dev" ] || continue
            gid="$(stat -c '%g' "$dev" 2>/dev/null || echo '')"
            _add_node_to_gid "$gid" "$dev"
        done
    else
        _gpu_log "/dev/dri not present — host did not pass the GPU through (ffmpeg will use CPU)"
    fi
    # Some hosts bind these 0640 root:root; the app user must resolve DNS.
    chmod a+r /etc/hosts /etc/resolv.conf /etc/hostname 2>/dev/null || true
    exec gosu node "$@"
fi
exec "$@"
