---
title: "Cluster internals"
description: "Engineering note on Go cluster pairing, peer authentication, durable catalog sync and ranged media proxying."
parent: "Developer notes"
nav_order: 6
sitemap: false
noindex: true
---

# Cluster internals

> **Engineering note.** The user guide is [Cluster mode](CLUSTER.md).

The server pairs two instances, authenticates peer HTTP requests, reconciles
added/edited/deleted catalog rows and proxies ranged media and thumbnails from a
paired instance. Authenticated WebSockets announce changes; a durable revision
feed provides recovery after disconnection. Discovery, relay, config replication
and failover are not implemented.

## Pairing and identity

Identity and bootstrap tokens live in the existing SQLite `kv` table. New
instances generate a UUID and 32 random bytes encoded as hex. Existing valid
identities are retained; corrupt persisted identities/tokens fail startup.
The dashboard requires an admin session for identity, token, pairing-code,
peer-registry, probe, audit and manual-sync operations.

Pairing uses either an explicitly supplied bootstrap token or an eight-character
code issued by the destination. Codes expire after five minutes; at most 32
active codes are retained. The code-derived key signs the handshake containing
a newly generated per-pair secret. Code consumption, replay receipt, remote
identity, per-pair secret and audit commit in one transaction. A failed write
does not consume the code. The outbound instance saves its registry only after
the response acknowledges exactly the secret it proposed.

There is no distributed transaction between the two machines. If the receiving
machine commits and the acknowledgement is lost, or the caller's local commit
fails, the receiving registry can contain a one-sided pair. The caller reports
failure; pair again with a new code to install a common secret.

`PUBLIC_URL`, when set, supplies the caller's callback URL. Otherwise the
request's host and trusted HTTPS resolution supply it. URLs require HTTP(S),
a hostname, and no embedded credentials, query or fragment. The peer client
does not follow redirects or inherit environment HTTP proxies. HTTP is
supported for local networks; confidentiality requires HTTPS or an encrypted
network. HTTPS uses normal certificate verification.

Established requests use only the stored per-pair key. A bootstrap token does
not authenticate a paired request. Legacy rows without a valid per-pair key
remain visible with `migrationRequired:true` and need pairing again. Rotating
the bootstrap token clears issued codes but retains existing per-pair keys.
Revocation removes the registry row, cached catalogs/metadata/jobs and sync
cursor atomically. It prevents subsequent authentication and stale sync/probe
results from restoring the peer. Transfers that are already running are not
cancelled.

## Signed HTTP protocol

Headers are `X-Peer-Id`, `X-Peer-Ts` and `X-Peer-Signature`. The timestamp is
integer epoch milliseconds. The signature is lowercase hex HMAC-SHA256 over:

```text
METHOD + "\n" + escaped_request_target_with_query + "\n" +
timestamp_ms + "\n" + hex_sha256(raw_body)
```

The hex-encoded secret is used as its UTF-8 bytes, not decoded to binary.
Escaping, query order and body whitespace are significant. Verification uses
constant-time MAC comparison and a 60-second clock window. Accepted signatures
are persisted for 120 seconds in `tgdl_cluster_replay`; replay rejection survives
restart. Entries expire during later accepted requests. The sender gives each
request a unique millisecond timestamp and permits at most one second of lead;
bursts or clock rollback wait with context cancellation rather than producing
invalid future timestamps. This protocol limits sustained timestamp allocation
to approximately 1,000 requests per second per client.

Handshake bootstrap verification is separate from the paired-request gate.
Header and body peer IDs must agree. Requests and JSON responses are bounded
to 1 MiB; response headers are bounded to 64 KiB. JSON requests have a ten-second
deadline (a sync pass and a conflict resolve one minute) and each peer transport permits eight connections per host. Request
contexts and workers are owned by the application and joined before SQLite
closes. Audit strings have bounded length; audit rows are not pruned.

Signed endpoints:

| Endpoint | Behavior |
| --- | --- |
| `POST /api/cluster/handshake` | Atomic pairing and secret acknowledgement |
| `GET /api/cluster/health` | Identity/version and committed peer liveness |
| `GET /api/cluster/downloads/since` | Ordered local catalog after `sinceId` |
| `GET /api/cluster/catalog/changes` | Revision pages with epoch/reset and tombstones |
| `GET /api/cluster/search/peer` | Bounded local filename/group search |
| `GET /api/cluster/groups/snapshot` | Whitelisted group metadata |
| `GET /api/cluster/accounts/snapshot` | Account ID/label/phone/disabled metadata |
| `GET`, `HEAD /api/cluster/files/*` | Confined media reads with HTTP ranges; archived files are not served |
| `POST /api/cluster/files/delete` | Moves one catalogued file, by ID or path, into the trash (deletes it while the trash is off) |
| `GET /api/cluster/peer-thumbs/{id}` | Thumbnail of one file |

Snapshots omit sessions and credentials; nested custom metadata also strips
credential-bearing field names. They are read surfaces, not account/session
replication. Failed probes retain the last successful contact time, and a probe's
status and audit commit together against the current endpoint and secret.

## Catalog and media

Downloads triggers update `tgdl_cluster_catalog` and its global revision in the
same SQLite transaction as the original mutation. Each download ID retains its
latest published row or deletion tombstone, including ID changes. A row whose
local file is gone (archived, or deleted after a forward) counts as deleted.
Repeated edits replace that entry. Tombstones remain; deleting them safely would
need an epoch reset.

`GET /api/cluster/catalog/changes?after=<revision>&epoch=<epoch>&limit=500`
returns a consistent read snapshot: peer ID, random epoch, head, next revision,
reset/more flags and changes. Invalid query bounds return 400. Each page is
limited to 500 entries and 512 KiB of encoded changes; source payload projection
is also byte-limited before scanning into Go. JSON escaping expansion counts
against the encoded limit. A single oversized record is an explicit sync error.
The response envelope remains below the client's 1 MiB cap. Revisions, rather
than row IDs, ensure an old row edited during paging is visited again.

A single-flight pass uses up to four peer workers and a one-minute deadline.
Each peer consumes up to ten bounded pages before yielding. More pages schedule
another pass; connection/change notifications also wake the same loop, and a
30-second timer provides periodic reconciliation. This is one protocol and one
cursor, with no ID-only fallback. Peers lacking the changes endpoint fail
explicitly. Manual `POST /api/cluster/sync/run` shares the guard and returns 409
while a pass is active.

Cache writes, reset, revision cursor, success status and audit commit together.
The writer rechecks the current peer URL, secret and cursor; stale responses and
failed writes cannot advance them. Valid pages require strictly increasing
revisions, positive row IDs, paths and nonnegative sizes. Failed syncs persist
and return their error. Successful cache changes, including a reset to an empty
catalog, notify dashboards. Once a revision cursor owns the cache, unversioned
socket row events are only hints and cannot resurrect deleted rows.

Ordinary restarts retain the epoch and cursor. An epoch mismatch or a cursor
beyond the source head resets the receiver cache. The reset and first page are
atomic; subsequent pages progressively repopulate the cache, so this is not an
atomic whole-library replacement. Native `backup-restore` rotates the epoch in
its private staged database before publication. This detects divergent restore
history even if its new head has overtaken the old receiver cursor. Manual
replacement of database files bypasses this safeguard. Media files are not included in snapshot archives.

### Peer WebSockets

`GET /ws/cluster` uses its own per-pair authentication before dashboard setup or
cookie checks. Connect query parameters are `peer`, `ts`, and hex HMAC-SHA256 of
`connect|<timestamp_ms>`. Messages contain `type`, `payload`, `ts`, `sig`; the MAC
covers `type|ts|hex_sha256(JSON.stringify(payload || {}))`. A native bounded JSON
encoder preserves non-integer property order, numeric-key ordering, decoded
strings including surrogate escapes, and binary64 number formatting. Independent
signature fixtures cover Thai, HTML escapes, U+2028, exponent forms and key order.
Both connect and event receipts use the durable clock/replay checks. A failed
cache mutation rolls back its receipt so the same event can be retried.

One application supervisor polls catalog revision and pairing membership each
second. There is one outbound reconnect worker per peer (maximum 128), up to
256 established sockets total, and at most two inbound or outbound sessions per
peer/direction. Each socket has one reader and one writer, a 1 MiB frame limit,
512 KiB payload limit, depth-64 JSON limit, 15-second signed heartbeat/control
ping, 40-second read deadline and 10-second write deadline. Reconnect backoff
caps at 30 seconds. A silent handshake is interruptible on shutdown. Application
cancellation closes sockets and joins workers before database closure.

Connections send signed `catalog_changed` hints at startup and on local revision
changes. They wake durable HTTP reconciliation; they are not the data journal.
Current pairing is checked for every accepted event and by the supervisor;
revocation or endpoint/key changes close existing links on the next membership
check. Failed storage reads also close links. HTTP media transfers already in
flight are still not actively revoked. The sender does not mark a peer online
merely because an unauthenticated WebSocket upgrade succeeded.

Legacy unversioned download events can populate a cache before revision sync
has initialized it. Known group/config/failover workflows reject explicitly and close the
socket rather than reporting that the change was applied. Unknown extension
messages are authenticated liveness messages without workflow effects. Browser
and peer sockets are separate authorization/lifecycle paths.

The admin media routes `GET /files/*?peer=<id>` and
`GET /files/_clusterref/<peer-id>/<remote-id>` fetch the bytes from the peer. Ghost
references resolve through the stored peer catalog. Guests cannot use this
bridge. File paths are decoded once and opened through the existing confined
media APIs; literal percent/plus filenames retain their meaning. Ghosts cannot
recursively proxy other ghosts.

Range/conditional headers are forwarded; browser cookies and authorization
headers are not. Responses use `private, no-store`. Transfers use a 32 KiB copy
buffer, ten-second connection/header limits and a rolling 30-second inactivity
deadline, with no ten-second whole-file timeout. Peer streaming uses HTTP/1
so socket deadlines belong to one active response. Shutdown cancels blocked
transfers. A truncated upstream body aborts the downstream response rather than
producing a clean, incomplete chunked response. There is no direct streaming: a
peer set to direct mode gets a 501.

Gallery thumbnails of peer files: the admin-only
`/api/cluster/thumbs/{peer}/{id}` proxy signs a request to the peer's
`/api/cluster/peer-thumbs/{id}`, passes on only real WebP/PNG/JPEG bytes and
answers an offline, unknown or older peer with a 1x1 PNG cached for 60 seconds.

## Dedup sweep and conflicts

`POST /api/cluster/sweep/run` starts a single-flight background pass (409
`ALREADY_RUNNING` otherwise) that groups own downloads and every peer's cached
catalog by `(file_hash, file_size)` (default `minSize` 1024, at most 500
groups). Groups with more than one copy are stored as conflicts in the
`cluster_sweep_conflicts` / `cluster_sweep_stats` keys shared with 2.x, so a
migrated database keeps its pending list. Two entries of one instance count as
two copies, also when they share one file. Progress and completion use the
`cluster_sweep_progress` / `cluster_sweep_done` events. A cancelled pass keeps the
previous list.

`POST /api/cluster/conflicts/{id}/resolve` keeps one copy and removes the rest.
Local copies are deleted only when the row still has the conflict's hash and
size; the file is unlinked once no other row references it, and does not go to
the trash. Peer copies are deleted through the signed
`POST /api/cluster/files/delete` (audited as `cross_delete` on the peer); an unreachable or older peer gets a pending
`peer_delete_jobs` row instead. A keeper that is not one of the group's copies is
rejected. Pending delete jobs are recorded, but nothing works them off.

## Tests

The tests in `core-service/internal/cluster` and the `cluster_*_test.go` files in
`internal/app` pair two real HTTP applications in one process and cover signature
vectors from an independent implementation, clock and replay checks, one-time
codes, rollback, revocation, 502 rows over several pages, cursor resets after a
restore, socket authentication, range bytes, truncated streams and shutdown. They
run over loopback, not between hosts or through TLS proxies. `BenchmarkPeerStream`
shows that the memory of a transfer does not grow with its size.

## Remaining cluster work

Not implemented: LAN discovery, relay, direct streaming, config replication and
failover, stopping transfers of a removed peer,
pruning the audit log. A mixed 2.x/3.x cluster is not tested.

References: [Go HMAC comparison](https://pkg.go.dev/crypto/hmac),
[HTTP clients and transports](https://pkg.go.dev/net/http#Client),
[HTTP response control](https://pkg.go.dev/net/http#ResponseController),
[SQLite transactions](https://www.sqlite.org/lang_transaction.html),
[SQLite trigger semantics](https://www.sqlite.org/lang_createtrigger.html),
[Gorilla concurrency and control frames](https://pkg.go.dev/github.com/gorilla/websocket#hdr-Concurrency),
[ECMAScript JSON serialization](https://tc39.es/ecma262/multipage/structured-data.html#sec-json.stringify).
