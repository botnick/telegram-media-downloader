---
title: "Dialog pagination"
description: "Engineering note on how the Go server pages Telegram dialogs so no chat is skipped."
parent: "Developer notes"
nav_order: 7
sitemap: false
noindex: true
---

# Native dialog pagination

How the server reads the chat list of an account (`messages.getDialogs`), so
that no chat is left out:

- Requests at most 100 entries per RPC and continues sliced responses until a
  full/empty response or the requested total limit. Short slices still continue.
- Selects active and archived folders explicitly. The zero folder value has its
  optional-field flag set, so active browsing does not implicitly query both.
- Uses the last unpinned dialog's peer, top-message ID and matching message date
  as the next offset. Message IDs alone do not identify a channel's message.
  Telegram leaves out the top message of some dialogs (for example of a channel
  that became private); the cursor then goes back to the last one that has it.
  A first page containing only pinned dialogs is followed by an unpinned request
  with an empty offset. Repeated dialogs are emitted once.
- Stops at missing cursor data, repeated/cyclic offsets, unexpected responses and
  failed pages. For the chat list of the dashboard a failed account or folder
  does not fail the whole request: the chats that did load are returned with
  `incomplete: true`, and the stored access states are left as they were.
- Bounds each RPC to 30 seconds and the multi-account list to two minutes.
  Account shutdown cancels an active list, and stopped accounts cannot be queried.
- Saves complete channel access hashes in one SQLite transaction per page,
  scoped to the account and authenticated user. Minimal entities cannot overwrite
  reusable hashes. This cache operation never advances message/update cursors;
  cancelling a browser request does not latch an ingestion failure.

`GET /api/dialogs` reads the whole list of each account, not a first part: a cap
could hide the one account that can still read a chat. More than 100,000 dialogs
in one folder of an account is an error. The [recovery workflow](GO-RECOVERY.md)
uses the same pager, but takes a list only when it is complete; name and photo
refreshes take what could be read and report the rest.

## Tests

`core-service/internal/telegram/dialogs_test.go` covers several pages, pinned-only
and short first pages, overlap, peer-scoped offsets, total limits, missing and
minimal hashes, cyclic pagination, RPC failures and cancellation, with injected
Telegram answers.

## References

- [Telegram messages.getDialogs](https://core.telegram.org/method/messages.getDialogs)
  specifies folder, pinned exclusion and offset fields.
- [Telegram pagination](https://core.telegram.org/api/offsets) describes request
  limits and offset navigation.
- [Telegram minimal entities](https://core.telegram.org/api/min) explains why
  their hashes require context instead of unrestricted reuse.
- [gotd dialog iterator](https://github.com/gotd/td/blob/v0.180.0/telegram/query/dialogs/iter.go):
  the peer/date/ID pagination of the library in use.
