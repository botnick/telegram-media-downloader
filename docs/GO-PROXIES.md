---
title: "Proxy routing"
description: "Engineering note on how configured SOCKS and MTProxy proxies reach Telegram logins, updates and media downloads."
parent: "Developer notes"
nav_order: 11
sitemap: false
noindex: true
---

# Telegram proxy routing

A configured Telegram proxy is used by the login wizard and by the accounts of
the engine: live updates, dialog/history/URL/Stories requests, avatars and media
DC pools use those clients and their resolver. Web requests that are not
Telegram (update check, webhooks, AI services, backups, cluster) do not use it.
The bot of the alerts uses a SOCKS proxy, too; MTProxy cannot carry its HTTPS
requests, so with it the bot connects directly.

## Configuration and application

The `proxy` block of the settings:

```json
{
  "proxy": {
    "type": "socks5",
    "host": "proxy.example.com",
    "port": 1080,
    "username": "alice",
    "password": "example-password"
  }
}
```

Set `proxy` to `null` for direct connections. The settings editor allows partial
saves; the block is validated before a client is made. An incomplete object,
invalid port, unknown type or invalid credential is an error, not "no proxy".

Restart the monitor after changing the proxy, as the dashboard says.
Running account connections retain their original snapshot until restart.
Manual jobs starting a new jobs-only pool use the current settings; jobs sharing
an existing pool use its snapshot. A login flow captures the settings at its
begin step and retains them through phone/code/password submission, even if an
administrator edits settings meanwhile. A new flow uses the new settings.
The setting applies to all accounts; this does not introduce per-account proxy
configuration or change explicit account pins.

Both proxy passwords and MTProxy secrets are write-only in the normal config
response and masked in the raw-config view. A configured MTProxy secret exposes
`secretSet`, and a redacted config round trip retains the saved secret. Neither
parse errors nor authentication failures contain the submitted credential.

## Supported protocols

| Type | Native behavior |
| --- | --- |
| `socks5` | IPv4, IPv6 and remote hostnames; optional RFC 1929 username/password authentication |
| `socks4` | IPv4 and SOCKS4a remote hostnames; optional user ID, no password or IPv6 destination support |
| `mtproxy` | Plain 16-byte, `dd` padded and `ee` FakeTLS secrets; hex or base64url encoding |

An omitted type defaults to SOCKS5. SOCKS5 credentials require both fields,
each 1–255 bytes, or neither. SOCKS4 rejects a supplied password with an
instruction to use SOCKS5. FakeTLS secrets must include a valid cloak hostname.
HTTP proxies are not supported; type `http` is a configuration error.

The resolver handles primary, media-only and CDN destinations. SOCKS connects
only to the configured proxy; destination hostnames are passed to it for remote
resolution. MTProxy encodes the destination DC in the obfuscation handshake,
including negative media DC IDs. Changing DC or reconnecting retains the same
proxy configuration. A refused connection or failed authentication does not cause
a direct connection attempt. Environment proxy variables do not override this
explicit Telegram routing policy.

Multiple Telegram DC candidates can connect concurrently through the same
proxy. Each attempt owns its socket through its handshake; selecting a winner
cancels and joins the losing attempts without closing the returned connection.
The complete TCP/proxy/MTProto transport handshake has a 30-second limit or the
caller's earlier deadline. Cancellation closes a stalled socket, including
FakeTLS reads. Successful handshakes clear temporary deadlines and transfer
socket ownership to gotd for normal operation.

The gotd FakeTLS parser assumes the initial server records contain its
32-byte digest at offset 11. A Go connection wrapper checks record types and
lengths before handing that prefix to the parser, so malformed responses fail
before digest processing. Each of the three records is bounded to 18,432 bytes;
a wrong digest remains a protocol error. This guard does not alter or implement
Telegram's encryption or authentication algorithms.

`POST /api/proxy/test` is a five-second TCP reachability probe. It does not
perform SOCKS authentication or MTProxy negotiation. Its public-target rule is
specific to this probe; an administrator may deliberately configure a local or
private proxy for Telegram connections.

## Tests

`core-service/internal/telegram/proxy_test.go` and `proxy_tls_test.go` use real
protocol bytes over in-memory sockets and loopback TCP: SOCKS4/5 addressing and
authentication, plain, `dd` and `ee` MTProxy, malformed and oversized answers,
stalled handshakes, losing attempts, the login client's first transport and
secret redaction. They show routing and lifecycle, not a login or download
through a public proxy on Telegram's network.

## References

- [gotd transport and proxy configuration](https://gotd.dev/docs/advanced/transports-and-proxy/)
- [gotd DC resolver](https://github.com/gotd/td/tree/v0.180.0/telegram/dcs)
- [gotd FakeTLS parser](https://github.com/gotd/td/blob/v0.180.0/mtproxy/faketls/server_hello.go)
- [Telegram transports and obfuscation](https://core.telegram.org/mtproto/mtproto-transports)
- [SOCKS5 protocol, RFC 1928](https://www.rfc-editor.org/rfc/rfc1928)
- [SOCKS5 username/password authentication, RFC 1929](https://www.rfc-editor.org/rfc/rfc1929)
- [Go SOCKS5 dialer](https://pkg.go.dev/golang.org/x/net/proxy#SOCKS5)
