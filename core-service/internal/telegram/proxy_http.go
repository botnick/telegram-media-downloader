package telegram

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/net/proxy"
)

// ProxyHTTPClient returns an HTTP client for Telegram's HTTPS Bot API that
// uses the same SOCKS proxy as the accounts. MTProxy only carries MTProto,
// so with it (and without a proxy) the connection is direct.
func ProxyHTTPClient(p *ProxyConfig, timeout time.Duration) (*http.Client, error) {
	direct := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         direct.DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 15 * time.Second,
		DisableKeepAlives:   true, // a few messages a day: no idle sockets
	}
	client := &http.Client{Timeout: timeout, Transport: transport}
	if p == nil || p.Type == "mtproxy" {
		return client, nil
	}
	address := net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	transport.Proxy = nil
	switch p.Type {
	case "socks5":
		var auth *proxy.Auth
		if p.Username != "" {
			auth = &proxy.Auth{User: p.Username, Password: p.Password}
		}
		dialer, err := proxy.SOCKS5("tcp", address, auth, contextProxyDialer{direct.DialContext})
		if err != nil {
			return nil, errors.New("SOCKS5 configuration is invalid")
		}
		transport.DialContext = dialer.(proxy.ContextDialer).DialContext
	case "socks4":
		transport.DialContext = func(ctx context.Context, _, target string) (net.Conn, error) {
			c, err := direct.DialContext(ctx, "tcp", address)
			if err != nil {
				return nil, err
			}
			deadline := time.Now().Add(15 * time.Second)
			if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
				deadline = d
			}
			if err = c.SetDeadline(deadline); err == nil {
				err = socks4Connect(c, target, p.Username)
			}
			if err == nil {
				err = c.SetDeadline(time.Time{})
			}
			if err != nil {
				_ = c.Close()
				return nil, err
			}
			return c, nil
		}
	}
	return client, nil
}
