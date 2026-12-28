---
title: "Backup internals"
description: "Engineering note on the Go backup transports (local, S3, SFTP, FTP/FTPS, Google Drive, Dropbox), TGDB encrypted archives, publication checks, crash recovery."
parent: "Developer notes"
nav_order: 5
sitemap: false
noindex: true
---

# Backup internals

> **Engineering note.** The user guide is [Backup](BACKUP.md).

Destination management and the local, S3, SFTP, FTP/FTPS, Google Drive and
Dropbox transports, TGDB v1 encrypted uploads, offline decryption and restore.
Configuration and stored credentials of 2.x remain readable, including Google
Drive and Dropbox refresh tokens. A destination whose provider cannot be opened
(for example invalid configuration), or that is locked, keeps its uploads pending
with an error at the destination; those jobs do not use up attempts and are not
sent as plaintext.

## Behavior

The `/api/backup/*` routes are admin-only. They cover provider
metadata, destination create/update/delete, redacted config, connection tests,
status, jobs/recent activity, retry, pause/resume, manual runs, and encryption
key management. `GET /api/backup/cleanup?limit=50&offset=0` lists transfer
cleanup records (at most 200 per page), including their state, error and next
retry time. It returns no credentials or multipart upload IDs. Backup
WebSocket events and logs are flat and administrator-only.

Provider credentials use the TGDC v1 layout of 2.x:
`TGDC | version=1 | IV[12] | AES-256-GCM ciphertext | tag[16]`.
The key is PBKDF2-HMAC-SHA256 with 200,000 iterations, decoded 32-byte share
secret and `tgdl-cred-v1` zero-padded to 16 bytes. Config reads expose only
schema-defined non-secret fields; empty secret edits preserve the old value.
A share-secret rotation invalidates old blobs and requires credential re-entry.

SQLite triggers enqueue live mirror work in the same transaction that publishes
a download row, including edits of existing rows. Rollback leaves no orphan job.
A persisted job revision prevents an old transfer from marking a newer edit
complete or failed. Workers wake after ingestion and poll persisted work every
second, so a missed notification or restart cannot lose an accepted file.
Manual catch-up inserts missing jobs in one set-based SQL statement, without
materializing the catalog in Go. Large catalogs can hold the SQLite writer for
that statement. Existing finished/failed jobs are not duplicated by repeated catch-up.

There is one transfer worker per enabled destination, with different destinations
running concurrently. This serializes shared-path aliases and retention. Pause is
persisted and cancels/joins the active transfer before returning. Controlled
shutdown returns that job to pending without spending an attempt; crash recovery
resets `uploading` rows to pending while retaining their attempt
history. Transfer failures wake automatically for exponential retry; missing
sources fail explicitly. Configuration changes stop and join the old worker
before opening a new provider.

A destination can have an upload limit (`throttle_bps` in
`backup_destinations`). Neither the form nor the API sets it; it applies to
destinations that got one in 2.x. The worker shares one token bucket across files
and concurrent multipart requests. The burst is at most 32 KiB or one tenth of the
configured bytes/second, with a minimum of one byte. Only upload-body reads are
paced; source hashing, destination verification and request signing are not.
Retries consume bandwidth again without double-counting completed progress.
Cancellation interrupts pacing promptly. Network write deadlines apply while
writing; HTTP response headers and blocked body reads have separate deadlines.
SFTP tracks outstanding protocol requests and clears its read deadline when
none remain. Waiting for the next file or for the rate limiter does not count
as a silent remote; genuinely unanswered requests still time out.

Local uploads operate through `os.Root`, stream in 64 KiB buffers to exclusively
created private temporary files, sync, close and rename only complete files.
Equal size is only a candidate: both source and destination are SHA-256 hashed
before skipping, including zero-byte files. Path escapes and outside-root
symlinks are rejected. Connection probes use unique names and cannot overwrite
an existing probe file. File sync/rename and SQLite WAL provide process-restart
recovery; this is not a guarantee against every filesystem/power-loss scenario.

## S3

The official AWS Go v2 S3 client signs requests with SigV4. Credentials are
explicitly supplied from the encrypted destination config; no environment,
instance metadata or default credential chain is used. The optional
`sessionToken` config value is secret and empty edits preserve it, although the
current form only exposes access key ID and secret. Use HTTPS for remote
endpoints; explicit HTTP supports local gateways. Redirects are refused rather
than forwarding signed requests to another host. The configured region, bucket,
prefix, endpoint and path-style addressing control all requests.

Files up to 8 MiB use PutObject. Larger files use at most four concurrent
UploadPart requests; part sizes grow to keep the total at or below 10,000.
ReaderAt/SectionReader and 64 KiB inspection buffers avoid retaining full parts
in memory. One inspection pass computes the full SHA-256 identity and per-part
Content-MD5 values. MD5 is a protocol integrity check, not a dedup identity or
authentication algorithm. A compliant server rejects changed bytes; completion
is checked against the returned ETag and object length. This targets general
purpose buckets and compatible gateways, not S3 directory buckets.

An existing equal-sized object is read and SHA-256 checked with an ETag condition
before skipping. Object metadata or a multipart ETag alone is not taken as proof
of identical content. Listing validates prefix ownership and continuation
tokens. Delete failures propagate. SDK requests allow at most three attempts;
progress callbacks are serialized and monotonic across retries. Progress counts
unique source bytes read by the final HTTP transport, not remotely acknowledged
durability. Signing/checksum passes do not advance upload progress.

Failed/canceled multipart uploads join all part requests, then attempt Abort
using a fresh 30-second context. Abort errors are reported together with the
transfer error. Before sending parts, the native manager durably records the
returned upload ID and original destination. Failed aborts and process death
are recovered by the cleanup workers described below. After an accepted Abort,
ListParts must confirm an empty or absent upload before the journal is removed;
late parts or verification errors retain ownership for another attempt. The
destination credentials therefore also need permission to list multipart parts.
There is still a remote
transaction boundary: CreateMultipartUpload may succeed before its upload ID
is received or committed locally. No part bytes have been sent at that point,
but an empty multipart reservation can remain. An abort lifecycle policy can
collect that metadata; the application does not guess ownership of unknown
upload IDs.

## SFTP

SFTP inspects the source before connecting, uses Go SSH directly, reuses one authenticated connection per destination,
and sends at most sixteen concurrent 32 KiB file requests. It does not invoke
an SSH executable, agent, or global SSH configuration. Password or private-key
authentication is explicit; when both are supplied, the key takes precedence.
Encrypted private keys accept the configured passphrase.

The optional **SSH host key fingerprint** field accepts `SHA256:...`. Verify it
through a trusted channel before entering it to authenticate the first
connection. If blank, the first observed key is persisted in
`native_backup_host_keys` by host/port (trust on first use). This does **not**
authenticate an unknown first server. Subsequent changed keys are rejected
before sending a password or authenticating a client key, including after
restart. Entering a separately verified new fingerprint authorizes rotation of
that host's stored key. Connection-test results show the observed fingerprint.

Uploads verify existing bytes with SHA-256, create exclusive random temporary
files, set private permissions before writing, check the source hash again
during transfer, and verify remote length. Servers advertising fsync are synced.
Replacing an existing file requires `posix-rename@openssh.com`; a server without
it can create a new file using standard SFTP rename but receives an explicit
error on replacement. The old file is not deleted to make space for a rename.

Cancellation closes the socket and joins the transfer. Temporary cleanup uses
a new connection to the same trusted endpoint with a separate 30-second limit;
failure is reported. Later operations reconnect with the same authentication
and host-key rules. The native manager records each temporary name before
creating it, so process death or a lost OpenFile reply can be cleaned on restart.
SSH diagnostic output is drained without retention or logging so it cannot
exhaust the shared channel window and block file responses.
Path components are checked with Lstat and symlinks rejected. SFTP v3 does not
provide directory-handle-relative opens, so this cannot prevent an untrusted
server/account from swapping paths between checks; use a trusted remote account
and, where appropriate, a server-side chroot.

## FTP/FTPS

The provider uses Go TCP/TLS directly, without an FTP library. It reuses a healthy control connection and requires RFC 3659 MLST/MLSD
support. Directory facts are parsed strictly; malformed or duplicate entries
fail the operation. A directory is limited to 100,000 entries, 64 MiB of listing
data and 8 KiB per line; a recursive listing also stops at 100,000 entries.
Reported symbolic links cannot become upload targets or path components.
A 550 response remains an error, since it cannot distinguish a missing object
from denied access. Absence is established only by a successful parent listing.

The `secure` setting follows the existing form labels:

| Value | Mode | Default port |
| --- | --- | --- |
| `false` | Plain FTP | 21 |
| `control` | Explicit FTPS, AUTH TLS before credentials | 21 |
| `true` | Implicit FTPS, TLS before greeting | 990 |

Boolean `true`/`false` settings are also accepted. 2.x treated `true` as explicit
TLS despite the form's implicit label; such a destination must select `control`.
The provider does not infer the TLS mode from the port or retry with weaker
encryption. TLS requires version 1.2 or later, validates the host
and certificate, and protects both control and data connections using PROT P.
An optional PEM `tlsCA` replaces the system trust roots for this destination;
hostname verification remains enabled. Plain FTP does not encrypt credentials
or files unless payload encryption is separately enabled.

`passiveMode=auto` chooses PASV for IPv4 and EPSV for IPv6. The explicit `pasv`
and `epsv` values select one command; a rejected command is an error, not a
trigger to try another transport. Data connections always use the actual
control peer IP, ignoring the IP advertised by PASV. Control commands have a
whole-command deadline, including slow replies. Data reads/writes have network
deadlines; local rate-limiter waits do not consume them. Cancellation closes
the sockets, and provider shutdown joins active work and cleanup.

Uploads hash the source before connecting. Equal-size destinations are read
back and SHA-256 compared before a skip. Because STOR cannot exclusively create
a file, a random directory is reserved with MKD before writing its fixed
`payload` member. Durable ownership is recorded before MKD. Streaming hashing
detects source mutation, and the staged file is read back and checked before
RNFR/RNTO publishes it. The provider does not delete the old target to make rename
succeed; the server must support replacement by rename on the same filesystem.
Normal completion removes the empty staging directory and confirms absence.
Failures and restart cleanup use the original endpoint and remove only the
owned directory's expected regular payload. Unexpected members retain an error
and journal record rather than being recursively deleted.

FTP cannot prove server-side atomic rename, disk synchronization, or path
containment against a hostile server or concurrent path swaps. Some servers
report a symbolic link's target as a regular file in MLSD; only reported links
can be rejected. Use a trusted server/account and an appropriate server-side
chroot. If an MKD reply is lost, the remote server might create the empty
reservation after cleanup has observed absence. No payload is sent before that
reply, so at worst an empty folder stays.

## Google Drive and Dropbox

Both providers use plain `net/http` against the official REST APIs (Drive v3,
Dropbox API v2); no Google or Dropbox SDK is linked. Configuration keys are those
of 2.x: `clientId`, `clientSecret`, `refreshToken`, `folderName`,
`folderId` for `gdrive`, and `appKey`, `appSecret`, `refreshToken`,
`remoteRoot` for `dropbox`. Secrets are flagged in the provider schema, so they
are TGDC-encrypted, redacted from config reads and preserved on empty edits
like every other credential. A 2.x destination therefore opens unchanged.

**Tokens.** Each provider instance exchanges the stored refresh token at the
provider's token endpoint (RFC 6749 `refresh_token` grant, form-encoded client
credentials) and caches the access token until one minute before `expires_in`.
A 401 from the API discards that token and retries the request once with a
fresh one. `invalid_grant`/`invalid_client` responses surface as explicit
"refresh token rejected" errors. Neither provider is expected to rotate refresh
tokens on this grant; a returned replacement is ignored, so the stored token
remains authoritative. `tgdl-server backup-oauth gdrive|dropbox` replaces the
2.x `scripts/setup-*.js` helpers: it builds a PKCE (S256) authorization URL,
accepts the pasted code (or, for Google's loopback redirect, the whole
redirected address), exchanges it and prints the refresh token. It opens no
listener and needs no data directory, so it works on headless servers.

**HTTP behaviour.** Requests share the S3 transport conventions: connection
write deadlines, a 90-second response-header deadline, per-read body deadlines,
the destination's shared upload pacer and progress accounting on upload bodies
only. Redirects are refused, so a bearer token is not forwarded to another
origin. Responses are bounded to 8 MiB. Errors report only the operation, HTTP
status and a charset-restricted protocol code (Drive `errors[].reason`, Dropbox
`error_summary` without its random suffix, OAuth `error`); service messages,
URLs (Drive session URIs are capabilities) and credentials never reach logs or
the dashboard. Each request is retried at most five times on transport errors,
5xx, 429, Drive `rateLimitExceeded`/`userRateLimitExceeded` 403s and Dropbox
`too_many_write_operations`/`too_many_requests`, with jittered exponential
backoff (1 s doubling, 30 s cap) or the server's `Retry-After`. A Retry-After
above two minutes returns the error to the durable queue instead of holding the
worker. Close cancels and joins in-flight requests.

**Google Drive.** Paths map onto folders below the root folder: `folderId`
when configured (validated as a non-trashed folder), otherwise `folderName`
found or created under My Drive, which is the folder 2.x created. Lookups use
`files.list` queries with quoted, backslash/quote-escaped names; folder IDs are
validated as `[A-Za-z0-9_-]` before entering a query. When duplicate folders
exist, the oldest is used consistently. Folder creation is not retried
blindly: a lookup precedes every attempt, so a lost create reply does not
produce a second folder. Resolved IDs are cached per provider instance. Created
files and folders carry the `appProperties` `tgdl-backup=1` stamp.
`supportsAllDrives` is set so shared-drive folders work.

Uploads hash the source once (SHA-256 and MD5) before remote IO. A same-named
file is skipped only when its size and Drive's server-computed
`sha256Checksum` match. Otherwise a resumable session is started: POST for a
new file, PATCH on the existing file ID for a replacement, so updates become a
new revision rather than a duplicate name. The session URI must share the
configured upload origin. Content is sent in 8 MiB chunks (a multiple of the
256 KiB unit) with `Content-Range`; `308 Resume Incomplete` and its `Range`
header drive the next offset. After a transport error, 5xx or 429 on a chunk,
the client waits and asks the session for its committed range
(`bytes */size`) and resumes from there, so a stored chunk whose reply was lost
is not resent. Five consecutive failures without progress fail the job. An
expired session (404/410) starts a new one, at most twice. Drive publishes the
file only when the last byte is accepted. The final metadata must report the
exact size and the source SHA-256 (or MD5 when Drive omits SHA-256); a
mismatching new file is deleted and the job fails. Failed sessions are
cancelled best-effort; abandoned sessions never publish and expire on Google's
side, so no transfer journal is needed. Listing walks folders with paginated
queries (page tokens must advance, 100,000 entries at most) and skips names
that cannot form a backup path. Delete removes every same-named file in the
folder and treats absence as success. Test reports the authorized account and
root folder ID.

**Dropbox.** The remote root is normalized as in 2.x (`/a/b`, `/` meaning the
app folder or account root) and rejects `..`. `Dropbox-API-Arg` headers are
ASCII-escaped JSON (`\uXXXX`, surrogate pairs for astral characters), which
the API requires for non-ASCII paths. One inspection pass computes the source
SHA-256 and Dropbox's content hash (SHA-256 over 4 MiB block digests),
retaining block digests so every call can send the `content_hash` of exactly
its own bytes; Dropbox rejects altered bytes per call. An existing file is
skipped when size and server-computed `content_hash` match.

Files up to the chunk size (8 MiB, or
`BACKUP_DROPBOX_CHUNK_BYTES` clamped to 4–148 MiB and 4 MiB aligned) use
`files/upload` in overwrite mode. Larger files use
`upload_session/start`, `append_v2` and `finish`; the commit publishes the
file atomically and parents are created implicitly. A retried append whose
first attempt was stored receives `incorrect_offset` with `correct_offset`;
the client resumes there only when that offset lies on its own chunk
boundary. A lost `finish` reply followed by `lookup_failed` is accepted only
when the committed file's metadata matches the full content hash. The committed
metadata must match size and content hash. Uncommitted sessions expire after
seven days without creating a file, so no transfer journal is needed. Listing
uses recursive `list_folder` with cursors (cursors must advance, 100,000
entries at most); entries must lie inside the root (compared
case-insensitively, as Dropbox paths are). `path/not_found` lists empty and
`path_lookup/not_found` deletes succeed. Test reports the account and creates
the root folder when missing.

**Limits.** Drive uploads are sequential per file; Dropbox sessions are
sequential by protocol. Drive's equality check relies on Google computing
`sha256Checksum`; when it is absent the file is re-uploaded rather than
skipped. Dropbox's displayed path casing is guaranteed only for the last
component, so a parent folder renamed only by case lists under its stored
casing.

## Durable remote transfer cleanup

`native_backup_transfers` records ownership before S3 part data, SFTP temporary
files, or FTP staging reservations are written. Failure to persist ownership stops the transfer. Active and
interrupted cleanup records become pending on startup. Four workers claim rows
atomically and retry failures with exponential backoff from five seconds up to
thirty minutes, with a 30-second limit per cleanup operation. Shutdown joins
workers and connection probes. Completed uploads and successful cleanup remove
their journal records; database failures remain recoverable.

Each record retains the original TGDC-encrypted configuration independently of
destination edits or deletion. Those encrypted credentials remain in SQLite
until cleanup succeeds, allowing removal from the original endpoint rather
than a replacement. Rotating the share secret can make these records
undecryptable; the error remains visible and the record is retained. SFTP uses
the same host-key checks as uploads. Cleanup validates the configured root or
prefix and removes only the recorded random temporary name or exact multipart
ID. It does not sweep unowned files, abort unrelated uploads or delete completed
S3 objects. This journal covers S3/SFTP/FTP transfers; Google Drive and Dropbox
upload sessions cannot publish partial files and expire remotely, so they are
not journaled. Temporary files of a local destination (`.tgdl-part-*`) and of an
interrupted snapshot (`.snapshot-archive-*`, `.snapshot-stage-*` in
`data/backups/`) are not cleaned up at startup.

## Snapshots and restart recovery

Manual/snapshot runs persist their job before archive construction or HTTP
acknowledgement. A consistent `VACUUM INTO` database copy is archived as
`tar.gz`, along with `config.json` when present,
`sessions/**`, and **`secret.key`**, which is needed to reopen the encrypted
sessions. Session symlinks/non-regular files are rejected. The application config
mutex protects account/config replacement while assembling the archive.

Archives are named `snapshot-YYYYMMDD-HHMMSS.tar.gz`, with distinct
reserved names across simultaneous jobs. A crash during construction rebuilds
from the persisted reservation. Staging files and archive members use private
permissions. An unencrypted backup contains the full restore credentials and
must be stored at the administrator's chosen trusted destination.

Five-field cron supports wildcards, steps, comma lists and ranges. Invalid
expressions are rejected. Day-of-month/weekday use cron OR semantics when both
are restricted; scheduling uses the server's local timezone. The last accepted
minute and scheduled job commit together, preventing duplicate runs after
restart. Missed minutes while the application is stopped are not replayed.

After confirmed snapshot upload, retention lists only recognized files directly
under `snapshots/`, keeps the newest configured count, and leaves other objects
alone. Completed upload and cleanup intent commit in one transaction. A
persisted retention outbox retries remote pruning/local staging removal after
restart or failure. Manual archives have staging cleanup but no remote retention.
Totals count completed transfers for mirrors; snapshot totals reflect retained
remote snapshots.

Encryption controls derive keys with the PBKDF2 parameters below, retain
keys in memory only, and persist a keyed verifier for future unlock attempts.
An incorrect passphrase is rejected once a verifier exists. An imported legacy
destination has no verifier: its first accepted passphrase cannot be independently
confirmed without decrypting an old payload. Disabling encryption preserves its
salt/verifier so older objects remain recoverable; changing that passphrase is
not silently treated as key rotation.

## TGDB v1 encrypted uploads and offline recovery

The payload format is that of 2.x:
`TGDB | version=1 | nonce[12] | AES-256-GCM ciphertext | tag[16]`, without AAD.
The key uses the exact UTF-8 passphrase and the destination salt with
PBKDF2-HMAC-SHA256, 200,000 iterations. Each encryption generates a new random
96-bit nonce. This format limits one plaintext file to **64 GiB minus 32 bytes**;
larger inputs are rejected. This is the GCM limit, not a memory limit.

The project has a small streaming GCM adapter using Go AES/CTR and the
`ericlagergren/polyval` package for polynomial multiplication. GHASH conversion
follows RFC 8452 Appendix A; counter, padding and length/tag handling follow
NIST SP 800-38D. This is project-owned cryptographic composition, not Go's
high-level AEAD implementation. Neither this adapter nor the dependency has an
independent security audit. Differential tests, known vectors and fuzzing are
correctness evidence, not an audit or a proof of side-channel resistance.

A reusable 64 KiB buffer encrypts to a private ciphertext staging file before
provider upload. This gives checksum/seek/retry code stable bytes and prevents
reusing a nonce against a source that changes on a second read. It needs free
local disk for one ciphertext copy per active destination; snapshots also need
their archive/database staging space. Remote filenames remain unchanged. Upload
progress and byte totals include the 33-byte TGDB overhead. Fresh nonces mean
identical plaintext is not skipped by comparing ciphertext from an earlier run.

`native_backup_staging` records ownership before creating ciphertext files.
Normal completion/error removes them. Startup removes only recorded names in
batches of 256, preserving unrelated files; failed cleanup retains ownership.
There is no general directory sweep. Unlock keys remain in memory;
after restart an encrypted destination waits without spending attempts until an
administrator unlocks it. It does not upload plaintext to get around a missing
key.

**Save recovery parameters before deleting a destination or losing its database.**
TGDB v1 contains no salt. The administrator endpoint
`GET /api/backup/destinations/{id}/recovery` returns a JSON object containing
`recovery` with format, version, KDF, iterations and `saltHex`. It contains no
passphrase or derived key. It remains available after disabling encryption.
Save that response separately from the backup and retain the exact passphrase.
Existing databases retain the original salt in `backup_destinations.encryption_salt`.

The server executable also runs offline commands without any server
configuration. Passphrase files are read as exact bytes: a trailing
newline is part of the password. Use a private file prepared without adding an
unintended newline. The output parent must already exist; the output itself
must not exist.

```sh
# Decrypt an individual mirrored file or a snapshot archive.
tgdl-server backup-decrypt --input saved-backup --output new-file \
  --passphrase-file private-passphrase --recovery-info saved-recovery.json

# Authenticate, validate and extract a snapshot into a new inactive directory.
tgdl-server backup-restore --input saved-snapshot --output restored-data \
  --passphrase-file private-passphrase --recovery-info saved-recovery.json

# An unencrypted archive requires an explicit flag.
tgdl-server backup-restore --input snapshot.tar.gz --output restored-data --plaintext
```

`--salt-hex` may replace `--recovery-info`; the command rejects ambiguous or
unsupported recovery parameters. Restore defaults to 16 GiB extracted bytes and
100,000 entries, adjustable using `--max-bytes` and `--max-files`. These limits
bound extraction; encrypted archive staging can still reach the TGDB file-size
limit. Verify adequate disk capacity before restoring large archives.

Decryption stages plaintext with private permissions and authenticates the
entire payload before publishing it or giving it to the archive parser. A bad
key, tag, length or version fails without a final output. Snapshot restore
allows only the database, config, secret and sessions; rejects traversal,
links, special files and duplicate files; verifies gzip checksums, JSON shape
and SQLite integrity/schema; and requires a session key for native sessions.
Before publication, native restore rotates an existing cluster catalog epoch in
the staged database. Other instances therefore replace their cached catalog even
when restored history advances beyond their old cursor. Ordinary server restarts
retain that epoch. Relative and absolute restore destinations are covered.
It publishes the completed directory using the same OS-level exclusive rename
as file downloads. An existing destination, including an empty directory,
cannot be replaced. A forced process kill can leave a private restore staging
file/directory; offline restore has no persistent cleanup service. After such
an interruption, remove only the abandoned `.tgdb-restore-*` or
`.tgdb-restore-dir-*` entry from that command's output parent after confirming
no restore process still owns it. It has not been authenticated or published.

Snapshots contain state and sessions, **not downloaded media**. Restore media
from the corresponding mirror separately. Stop the original server before
starting its restored copy: account sessions and queued remote cleanup work
must not run simultaneously from two copies. Successful extraction does not
prove a live Telegram login or provider connection.


## Whole-app backup

`POST /api/backup/full` builds one file: `TGDLFULL`, version 1, salt length and
salt, then a TGDB v1 payload with the state archive and a `manifest.json` (app and
schema version, SHA-256 per file). A restore is verified into
`data/restore/pending/` while the server runs and swapped in at the next start,
before the database opens. The swap is two rounds of renames, journaled in
`data/restore/apply.json`: the current state to `previous-<time>/`, then the new
one into place. An error puts the previous state back. A backup with a newer
database schema than the server is refused.

## Tests and limits

The tests in `core-service/internal/backup` run against servers over loopback: an S3
fixture that checks SigV4 and checksums, real SSH/SFTP and FTP/FTPS servers in the
test process, and `httptest` servers for the REST surface of Drive, Dropbox and
their token endpoints. They cover multipart retries and aborts, changed sources,
equal-size corruption, host keys, lost replies, expired sessions, rate limits,
cancellation, redaction, and a killed child process that leaves partial uploads
behind. TGDB is checked against Go's own AEAD, an independent vector and a file
made by 2.x, and by a fuzz test. No commercial provider account or NAS takes part.

Known gaps: an empty S3 multipart reservation or FTP folder can stay after a crash
at the wrong moment, the leftovers named under
[transfer cleanup](#durable-remote-transfer-cleanup), and completed jobs are not
uploaded again when a destination gets another root or bucket.

The benchmarks `BenchmarkFTPVerifiedUpload1MiB`, `BenchmarkLocalMirrorVerify1MiB`,
`BenchmarkS3SourceInspection` and `BenchmarkTGDBEncryption` measure local work, not
upload speed; their memory use does not grow with the file size.

## References

- [RFC 959](https://www.rfc-editor.org/rfc/rfc959.html): FTP commands, replies,
  data connections and rename sequence.
- [RFC 2428](https://www.rfc-editor.org/rfc/rfc2428.html): extended passive mode.
- [RFC 3659](https://www.rfc-editor.org/rfc/rfc3659.html): machine-readable
  directory facts and MLST/MLSD negotiation.
- [RFC 4217](https://www.rfc-editor.org/rfc/rfc4217.html): AUTH TLS, PBSZ and
  protection of data connections.
- [Go traversal-resistant file APIs](https://go.dev/blog/osroot): directory handles
  prevent ordinary path/symlink traversal during file operations.
- [SQLite VACUUM INTO](https://www.sqlite.org/lang_vacuum.html): produces a consistent
  database copy while retaining the existing database.
- [SQLite CREATE TRIGGER](https://www.sqlite.org/lang_createtrigger.html): download
  publication and mirror enqueue are implemented in database transactions.
- [NIST SP 800-38D](https://csrc.nist.gov/pubs/sp/800/38/d/final): GCM profile,
  authentication lengths and per-invocation plaintext limit.
- [RFC 8452 Appendix A](https://www.rfc-editor.org/rfc/rfc8452.html#appendix-A):
  relationship between GHASH and POLYVAL; the payload remains AES-GCM, not GCM-SIV.
- [POLYVAL package](https://pkg.go.dev/github.com/ericlagergren/polyval): pinned
  multiplication implementation with architecture assembly and generic Go paths.
- [Go cipher AEAD](https://pkg.go.dev/crypto/cipher#AEAD): used for the bounded TGDC
  configuration blobs, not a whole-file streaming substitute.
- [AWS PutObject integrity](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutObject.html)
  and [UploadPart](https://docs.aws.amazon.com/AmazonS3/latest/API/API_UploadPart.html):
  request checksums and multipart upload semantics.
- [AWS AbortMultipartUpload](https://docs.aws.amazon.com/AmazonS3/latest/API/API_AbortMultipartUpload.html):
  late parts can require repeated aborts; ListParts confirms removal.
- [Cloudflare S3 compatibility](https://developers.cloudflare.com/r2/api/s3/api/):
  Content-MD5 support for PutObject/UploadPart informed the protocol choice.
- [Go SSH host-key callback](https://pkg.go.dev/golang.org/x/crypto/ssh#ClientConfig)
  and [SHA256 fingerprints](https://pkg.go.dev/golang.org/x/crypto/ssh#FingerprintSHA256).
- [SFTP PosixRename](https://pkg.go.dev/github.com/pkg/sftp#Client.PosixRename),
  concurrent file requests and advertised extensions.
- [Go rate limiter](https://pkg.go.dev/golang.org/x/time/rate#Limiter.WaitN):
  a shared, cancellable token bucket controls actual upload reads.
- [Drive resumable uploads](https://developers.google.com/drive/api/guides/manage-uploads#resumable),
  [files.list search queries](https://developers.google.com/drive/api/guides/search-files)
  and [Drive usage limits](https://developers.google.com/drive/api/guides/limits).
- [Dropbox HTTP API](https://www.dropbox.com/developers/documentation/http/documentation)
  (upload sessions, `Dropbox-API-Arg` encoding, error format) and the
  [content hash](https://www.dropbox.com/developers/reference/content-hash).
- [RFC 6749](https://www.rfc-editor.org/rfc/rfc6749.html) refresh-token grant and
  [RFC 7636](https://www.rfc-editor.org/rfc/rfc7636.html) PKCE.
- [HTTP Transport](https://pkg.go.dev/net/http#Transport): response-header
  timeout starts after the request body has been written.
- [SSH OpenChannel](https://pkg.go.dev/golang.org/x/crypto/ssh#Client.OpenChannel)
  and [SFTP NewClientPipe](https://pkg.go.dev/github.com/pkg/sftp#NewClientPipe):
  request framing is observed for deadlines while pkg/sftp owns the protocol.
