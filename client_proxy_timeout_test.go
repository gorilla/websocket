package websocket

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	xproxy "golang.org/x/net/proxy"
)

// deadlineClearingProxyDialer simulates proxies such as x/net's SOCKS5 client,
// which clear the connection deadline after completing their own handshake.
type deadlineClearingProxyDialer struct {
	forward xproxy.Dialer
}

func (d *deadlineClearingProxyDialer) Dial(network, addr string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, addr)
}

func (d *deadlineClearingProxyDialer) DialContext(_ context.Context, network, addr string) (net.Conn, error) {
	conn, err := d.forward.Dial(network, addr)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

var registerDeadlineClearingProxy sync.Once

func registerDeadlineClearingProxyScheme() {
	registerDeadlineClearingProxy.Do(func() {
		xproxy.RegisterDialerType("deadline-clearing", func(_ *url.URL, forward xproxy.Dialer) (xproxy.Dialer, error) {
			return &deadlineClearingProxyDialer{forward: forward}, nil
		})
	})
}

func TestHandshakeTimeoutAfterProxyClearsDeadline(t *testing.T) {
	registerDeadlineClearingProxyScheme()

	d := Dialer{
		HandshakeTimeout: 100 * time.Millisecond,
		Proxy: http.ProxyURL(&url.URL{
			Scheme: "deadline-clearing",
			Host:   "proxy.invalid",
		}),
	}

	serverConnCh := make(chan net.Conn, 1)
	d.NetDial = func(_, _ string) (net.Conn, error) {
		client, server := net.Pipe()
		serverConnCh <- server
		go func() {
			_, _ = io.Copy(io.Discard, server)
			_ = server.Close()
		}()
		return client, nil
	}

	errCh := make(chan error, 1)
	go func() {
		_, _, err := d.Dial("ws://backend.invalid/", nil)
		errCh <- err
	}()

	server := <-serverConnCh
	select {
	case err := <-errCh:
		_ = server.Close()
		if err == nil {
			t.Fatal("Dial succeeded, want a handshake timeout")
		}
		netErr, ok := err.(net.Error)
		if !ok || !netErr.Timeout() {
			t.Fatalf("Dial error = %v, want a timeout", err)
		}
	case <-time.After(time.Second):
		_ = server.Close()
		<-errCh
		t.Fatal("Dial did not honor HandshakeTimeout after the proxy cleared the deadline")
	}
}
