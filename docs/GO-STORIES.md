---
title: "Stories internals"
description: "Engineering note on Telegram Stories listing and downloads, and the proxy connection probe."
parent: "Developer notes"
nav_order: 15
sitemap: false
noindex: true
---

# Stories and proxy probe

`/api/stories/user`, `/api/stories/all`, `/api/stories/download` and
`/api/proxy/test` are admin POST routes. Stories use the same accounts, durable
queue, media transport and library as messages.

## Story reads and downloads

User listing resolves the selected peer and calls `stories.getPeerStories`.
All-stories listing follows `stories.getAllStories` state tokens to completion
for the selected default account, merges overlapping peer/story entries, and
keeps users and channels with the same raw ID distinct internally. A failed
page, missing/repeated continuation token or unexpected not-modified response
fails the request rather than returning a partial successful list. Bounds are
1,000 pages, 10,000 peers and 100,000 collected stories. Each RPC has a 30-second
deadline inside a two-minute HTTP operation tied to application shutdown.

Access hashes and file references stay private. Story IDs in list responses
and download requests remain the original positive signed 32-bit Telegram IDs.
Download accepts at most 100 IDs, rejects fractional/out-of-range values and
deduplicates repeated IDs; `requested` counts the original input entries.

Selected downloads fetch full current objects through `stories.getStoriesByID`.
Deleted, skipped or media-less objects do not enter the queue. Unexpected IDs,
duplicates, incomplete objects and protected stories that disallow saving fail
the request. Fresh document/photo identities and file references feed the same
deduplication path used by messages. Existing verified bytes are reused; missing
bytes can be repaired through another explicit request.

An explicit story download bypasses subscription/media/topic/user selections,
while suspension, account pins, library ownership and *Backup completed* remain enforced. A known
blocked target is rejected before connection. Pins also apply when username
resolution reveals a configured numeric group. An RPC/access failure never
silently selects another account. Unpinned requests use the stable first
account; all-stories reads that account's visible active set, not a union of
every account or the user's hidden/archive set.

The jobs-only account pool does not enable live monitoring. A lease protects
the account while the HTTP operation runs, and the shared drainer keeps accepted
work alive until it finishes. The entire requested batch and any disabled group
registration commit in one SQLite transaction before acknowledgement. A later
insert failure rolls back earlier inserts in that batch. `queued` means accepted
durable work, not completed file transfers. Purge epochs and media/config locks
reject late results after deletion. Shutdown joins requests; accepted work is
recovered after reopening the application.

Stories refresh stale references using the story RPC, never a message RPC with
the same number. Complete user access hashes persist by account and signed-in
user, alongside the existing channel cache. Minimal hashes are excluded; numeric
user resolution can use this cache after reopening. Removing an account removes
its cached user hashes. Reassignment still forces a fresh read through the new
account rather than borrowing the previous account's credentials.

## Identifier and data compatibility

Stories and ordinary messages have independent Telegram ID spaces, and the unique
key of the catalog is `(group_id, message_id)`. Story work/catalog/generation keys use `4294967296 + story_id`. This is
outside the positive int32 message range and remains exactly representable by
JavaScript numbers. The encoded MTProto message-shaped payload retains the real
story ID; the synthetic catalog key is never sent to Telegram.

The queue origin and catalog media type are `stories`. Queue/complete-event keys
and catalog `message_id` expose the namespaced key; list/request IDs stay native.
Consumers needing the story ID can subtract 4294967296 from that catalog key for
a `stories` row. Group history bounds exclude stories, including old rows, so
catch-up never mistakes a story for the newest message. Physical media identity
is unchanged, allowing a story and message to retain separate catalog references
to one verified file.

On database open, `file_type='stories'` rows of 2.x with IDs
in 1..2147483647 move to this key range. Row IDs, file paths, hashes, labels and
other metadata remain intact. The update is idempotent and rejects a key
collision without overwriting either row. Ambiguous old rows labelled as another
media type cannot be identified by this migration.

Explicit story-download reads serialize before queue acceptance. Because stories
do not carry message PTS, a durable per-work sequence orders accepted observations
inside the enqueue transaction. It is independent of wall-clock adjustments and
does not advance Telegram update cursors. A concurrent worker refresh still uses
the existing generation check, so it cannot overwrite a newer accepted edit.

## Proxy reachability

The probe validates host/port and applies a five-second total DNS/connect deadline.
It blocks local names, private/loopback/link-local/multicast/unspecified targets,
IPv4-mapped private IPv6, CGNAT and IPv4 zero/reserved high ranges. It validates
every DNS answer, then connects to one literal validated IP. The dial cannot
perform a second hostname lookup that changes the target. Success returns
`{ok:true,ms}` and closes the socket; resolver/socket failures return
`{ok:false,error}`. A blocked target returns 400.

This checks TCP reachability only, not the SOCKS or MTProxy negotiation; see
[proxy routing](GO-PROXIES.md).

## Tests and references

`stories_test.go` and `proxy_probe_test.go` cover shared story/message bytes
without ID collision, batch rollback, repair of missing files, reopening, story
reference refresh, pins, late lookups after a purge, pagination, input bounds,
private DNS answers and cancellation. Telegram and the network are injected.
`BenchmarkStoriesBatch100` measures accepting 100 stories.

References:

- [Get a peer's active stories](https://core.telegram.org/method/stories.getPeerStories)
- [Read full stories by ID](https://core.telegram.org/method/stories.getStoriesByID)
- [Paginated active story list](https://core.telegram.org/method/stories.getAllStories)
- [Story fields and save restrictions](https://core.telegram.org/constructor/storyItem)
- [gotd protocol implementation](https://github.com/gotd/td/tree/v0.180.0/tg)
- [Go IP address classification](https://pkg.go.dev/net/netip#Addr)
- [Go context-aware network dialing](https://pkg.go.dev/net#Dialer.DialContext)
