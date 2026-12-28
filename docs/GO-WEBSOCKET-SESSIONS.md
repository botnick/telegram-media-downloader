---
title: "Sessions and WebSockets"
description: "Engineering note on dashboard session revocation and WebSocket lifetime in the Go server."
parent: "Developer notes"
nav_order: 17
sitemap: false
noindex: true
---

# Dashboard session and WebSocket lifetime

The server closes established sockets when their sessions lose access. Password
changes also end the previous admin sessions.

## Revocation scopes

| Successful operation | Invalidated sessions and sockets |
| --- | --- |
| Logout | All tabs/connections using that cookie token |
| Change admin password, or confirm two-step sign-in | Every previous admin session; the response issues a new admin cookie |
| Change, clear or disable guest password | Every guest session |
| Save `web.guestEnabled=false` through the config API | Every guest session |
| Save `web.enabled=false` through the config API | Every session; login remains disabled |
| Operator-token password reset | Every session; the response issues a new admin cookie |
| Maintenance revoke-all | Every session |
| Change, new code for, or removal of a [person](CONFIGURATION.md#people) | Their sessions (a change keeps them, with the new rights); an open socket, which carries nothing for them, closes at the next heartbeat |

"Every session" includes those of people. Admin password changes leave guest
access intact. Logout leaves other tokens,
including other sessions with the same role, intact. Failed credential/config
transactions preserve both the old credentials and the existing sessions and
sockets. If issuing the replacement cookie fails after a successful credential
commit, the new password remains authoritative; sign in with it.

## Ownership and ordering

Registration revalidates the token and dashboard policy under the same
credential mutex used for login, config saves and revocation. A session cached
by the HTTP gateway cannot register after a concurrent reset. Sensitive auth,
config and revoke-all handlers similarly recheck the admin session after
acquiring that mutex. Duplicate cookies use the same last-value selection as
the HTTP gateway.

The event subscription exists before HTTP 101 becomes observable. A response
wrapper registers the raw hijacked connection before the handshake is written;
this closes the interval where revocation could otherwise miss an upgrade
still in progress. The handshake has a ten-second timeout, further limited by
the session's current expiry.

After the database commits revocation, the application cancels each matching
subscriber, removes it from the event hub and closes its transport before
returning the successful credential response. Closing the transport interrupts
a blocked writer. Buffered application events are discarded, not drained.
Bytes already handed to the network before revocation cannot be recalled.
This is database atomicity plus ordered transport shutdown, not a distributed
transaction between SQLite and the browser.

Revocation closes the transport directly and does not promise a WebSocket close
code or a final `sessions_revoked` event to the revoked socket. Waiting for a
peer to read a close frame must not keep privileged data flowing. The browser's
existing reconnect attempts use the current cookie and are subject to HTTP
authentication again; this change does not add an immediate login-screen
redirect on disconnect.

## Expiry and shutdown

Each socket has one reusable expiry timer. At the deadline it checks persisted
state again so an HTTP renewal can extend an already-open connection. WebSocket
messages, pings and pongs never renew a session. Events check expiry before
sending, and each write deadline is the earlier of ten seconds and the known
session expiry. One reader and one writer own the WebSocket protocol state.

The thirty-second heartbeat rechecks the session, role and dashboard policy.
Database/config errors fail closed; revalidation has a two-second context
timeout. Normal application revocations notify the registry immediately.
Direct out-of-band SQL changes have no immediate notification and are detected
at the next heartbeat or expiry check. Do not edit the live database as an
alternative to the authenticated application endpoints.

`App.Close` prevents new registrations, closes owned transports, and joins both
the writer handlers and reader goroutines before closing SQLite. Registration
validation is also counted while using the database. This explicitly covers
hijacked connections that `http.Server.Shutdown` does not own.

## Tests

`websocket_session_test.go` and `websocket_handshake_test.go` use loopback
HTTP/WebSocket connections: logout across several tabs, role isolation, password,
guest, config, reset and revoke-all changes, replacement cookies, expiry and HTTP
renewal, duplicate cookies, shutdown, revocation while HTTP 101 is written, and a
stalled event writer.

## References

- [Gorilla WebSocket concurrency contract](https://pkg.go.dev/github.com/gorilla/websocket@v1.5.3#hdr-Concurrency)
  permits one reader and one writer, with Close allowed concurrently.
- [Go HTTP server shutdown](https://pkg.go.dev/net/http#Server.Shutdown) excludes
  hijacked connections; applications must manage their lifetime.
- [Go network connection contract](https://pkg.go.dev/net#Conn) defines concurrent
  method calls, deadlines and unblocking pending I/O on Close.
