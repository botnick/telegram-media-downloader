---
title: "HTTP policy"
description: "Engineering note on reverse-proxy trust, HTTPS enforcement, CSP, API quotas and response compression in the Go server."
parent: "Developer notes"
nav_order: 9
sitemap: false
noindex: true
---

# HTTP policy and compression

The server applies reverse-proxy trust, HTTPS enforcement, live CSP, optional API
quotas and text compression before route dispatch. The same resolved client
address and scheme are used for the sign-in limits and for share URLs. This is
not a security audit.

## Configuration

| Setting | Behavior |
| --- | --- |
| `TRUST_PROXY` absent | Trust immediate loopback proxies and subsequent loopback hops only |
| `TRUST_PROXY=` or `0` | Ignore forwarded addresses and schemes |
| `TRUST_PROXY=1` | Trust exactly one hop; values from 0 through 256 are accepted |
| `TRUST_PROXY=10.2.0.0/16,loopback` | Trust listed addresses/networks; `linklocal` and `uniquelocal` are also supported |
| `TGDL_SECURE_COOKIES=1` | Set Secure on session and logout cookies; use with HTTPS |
| `TGDL_CSP=off` | Explicit recovery setting that disables CSP generation |
| `COMPRESSION_LEVEL=6` | gzip/zlib-deflate/Brotli quality 1–9; 6 is the default; 0 disables compression |

Invalid proxy specifications and compression levels stop startup with an error.
The bundled Compose files set `TRUST_PROXY=1` when `.env` does not say otherwise,
because Docker's own gateway is the first hop; an explicit empty `TRUST_PROXY=`
remains empty. Without Compose, a container proxy usually has a non-loopback
address: configure the real source IP/network or hop count. A trusted proxy
must overwrite incoming forwarding headers. Hop-count trust assumes clients
cannot bypass part of the configured proxy chain.

The immediate TCP peer is authoritative unless trusted. The application walks
`X-Forwarded-For` from the nearest hop toward the client and stops at the first
untrusted address. IPv4-mapped IPv6 is normalized. Invalid addresses in the
trusted portion fail with 400; the chain is bounded to 8 KiB and 256 entries.
Untrusted peers cannot select their quota bucket or HTTPS state with forwarded
headers. `X-Forwarded-Proto: https` is honored only from an immediate trusted
peer; native TLS remains secure. `Forwarded` and `X-Forwarded-Host` are not
used to choose client identity, host or scheme.

First-admin bootstrap remains stricter: a direct loopback connection is needed,
and any Forwarded/X-Forwarded-For header prevents treating it as local.
The server does not terminate TLS itself; HTTPS deployment needs an external
TLS proxy. This change does not deploy or configure that proxy.

## Live web settings

Each request reads a narrow SQLite projection of `web.forceHttps`, `web.csp`
and `web.rateLimit` from the reader pool. A per-application cache avoids rebuilding
unchanged policies; it does not delay observing committed config changes.
Database or policy decoding failures return 503 instead of silently applying an
older policy. The SQLite projection preserves JSON booleans using `->`.

With `web.forceHttps=true`, insecure remote GET/HEAD requests receive a 308
redirect preserving the host, escaped path and query. Other remote methods
receive 403 without executing the mutation. Direct/effective loopback clients
retain HTTP access for recovery. With it on, secure responses receive one-year HSTS with
includeSubDomains and CSP upgrade-insecure-requests. Disabling forceHttps sends
`Strict-Transport-Security: max-age=0`.
Secure cookie flags remain the explicit process option described above.

`web.csp` supports `enabled`, `reportOnly` and a `directives` object. Saving this
object replaces the previous custom CSP; omitted directives use the shipped
defaults, empty source arrays remove a directive, and `csp:null` restores all
defaults. Sources are deduplicated. Custom frame-ancestors removes the otherwise
default SAMEORIGIN X-Frame-Options header to avoid contradictory policies.
The validator rejects malformed names, header separators, control characters,
embedded whitespace, invalid UTF-8, excessive source lengths/counts, more than
64 directives or over 16 KiB of custom policy. Rejected writes leave the saved
policy unchanged. `TGDL_CSP=off` also permits recovery from invalid saved CSP.
The shipped policy still allows the browser bundle's existing inline scripts.
Since 3.46.0 nothing is loaded from other sites, except a font chosen from
Google Fonts.

`web.rateLimit={"enabled":true,"perMinute":10000}` enables a fixed 60-second
window per resolved client IP on `/api/` paths, including public API routes.
Values below 10 use the shipped 10,000 default; valid values are capped at
1,000,000. Responses expose RateLimit/RateLimit-Policy, and rejected requests
receive 429 plus Retry-After. Non-API routes are outside this optional limiter.
Login/setup/share quotas remain independent; disabling the global limit does
not disable authentication throttling.

Each limiter has at most 10,000 live client buckets. Capacity is refused rather
than evicting active buckets and granting a fresh quota. An expiry min-heap
reclaims each expired bucket once, replacing a full map scan for every new IP.
These are process-local limits, reset by restart; this is not a distributed
anti-abuse service. IPv6 clients count by their `/64` network, since one
connection has a whole one to ask from.

## Compression and resource bounds

gzip and zlib-wrapped deflate use Go's standard library; Brotli uses the pinned
pure-Go `github.com/andybalholm/brotli`. Accept-Encoding weights and q=0
exclusions are honored, with br/gzip/deflate priority for equal weights. An
explicit higher-priority identity encoding keeps the response uncompressed.
Lack of an acceptable supported
encoding leaves the existing representation; this layer does not generate 406.

Eligible text/JSON/XML/script responses are compressed from 1,024 bytes on. Only
that prefix is buffered to make the decision, after which encoding streams.
The downstream JSON handler may still marshal its full response: the 1 KiB
bound describes this middleware, not all application allocations. Existing
Content-Encoding, no-transform, partial responses, byte-range requests,
X-No-Compression, image/audio/video types, event streams and the raw file/share/
photo/cluster-file mounts retain their bytes. HEAD and protocol upgrades bypass
encoding. Flush before the threshold preserves prompt streaming. Strong ETags
become weak when representation bytes change, and stale Content-Length is
removed. Go may add the correct compressed length for small buffered output.

Each application permits at most eight active encoders, retaining at most two
idle writers per encoding. Brotli's window is fixed to 256 KiB. A full encoder
pool waits at most 30 seconds or until request cancellation, then reports 503.
Encoder socket writes and flushes have
30-second deadlines. Those deadlines are cleared between writes, so local
application pauses do not count as a stalled client. Shutdown, failed writes
and handler panics release encoders; incomplete streams abort the connection.
These bounds do not replace the HTTP server's overall connection limits.

## Tests

`http_policy_test.go` and `http_compression_test.go` in
`core-service/internal/app` cover proxy chains, CIDRs and hop counts, spoofed
headers, IPv4-mapped addresses, malformed chains, policy changes through the
HTTP handlers, invalid CSP writes and reset, denied insecure changes, quota
isolation and capacity, sign-in throttling on its own, recovery from a corrupt
saved CSP, all three encodings, range and media behaviour, WebSocket upgrade,
early flush and stalled clients. They run over loopback, not behind a real proxy.

Changes that close WebSockets are in
[session lifetime](GO-WEBSOCKET-SESSIONS.md). `BenchmarkHTTPCompression` and
`BenchmarkRateLimiterManyClients` measure the encoders and the quota check.

## References

- [RFC 9110, Accept-Encoding](https://www.rfc-editor.org/rfc/rfc9110.html#name-accept-encoding)
  describes quality weights and representation negotiation.
- [Go ResponseController](https://pkg.go.dev/net/http#ResponseController)
  documents deadline, flushing and wrapper behavior.
- [Go compress/gzip](https://pkg.go.dev/compress/gzip) and
  [compress/zlib](https://pkg.go.dev/compress/zlib) provide native encoders.
- [Brotli source](https://github.com/andybalholm/brotli)
  documents its Go encoder options and streaming API.
- [SQLite JSON operators](https://www.sqlite.org/json1.html#the_and_operators)
  distinguish preserving JSON values from scalar SQL extraction.
- [Express: behind proxies](https://expressjs.com/en/guide/behind-proxies/)
  describes the right-to-left trust boundary that 2.x had and this keeps.
- [Compose variable interpolation](https://docs.docker.com/compose/how-tos/environment-variables/variable-interpolation/)
  distinguishes an unset variable from an explicitly empty value.
