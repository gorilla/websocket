// Copyright 2014 The Gorilla WebSocket Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package websocket

import (
	"context"
	"io"
	"net"
	"net/url"
	"testing"
)

var hostPortNoPortTests = []struct {
	u                    *url.URL
	hostPort, hostNoPort string
}{
	{&url.URL{Scheme: "ws", Host: "example.com"}, "example.com:80", "example.com"},
	{&url.URL{Scheme: "wss", Host: "example.com"}, "example.com:443", "example.com"},
	{&url.URL{Scheme: "ws", Host: "example.com:7777"}, "example.com:7777", "example.com"},
	{&url.URL{Scheme: "wss", Host: "example.com:7777"}, "example.com:7777", "example.com"},
}

func TestHostPortNoPort(t *testing.T) {
	for _, tt := range hostPortNoPortTests {
		hostPort, hostNoPort := hostPortNoPort(tt.u)
		if hostPort != tt.hostPort {
			t.Errorf("hostPortNoPort(%v) returned hostPort %q, want %q", tt.u, hostPort, tt.hostPort)
		}
		if hostNoPort != tt.hostNoPort {
			t.Errorf("hostPortNoPort(%v) returned hostNoPort %q, want %q", tt.u, hostNoPort, tt.hostNoPort)
		}
	}
}

func TestHTTPProxyStatusWithoutReasonPhrase(t *testing.T) {
	proxyURL, err := url.Parse("http://proxy.example:8080")
	if err != nil {
		t.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer serverConn.Close()

	go func() {
		buf := make([]byte, 1024)
		_, _ = serverConn.Read(buf)
		_, _ = io.WriteString(serverConn, "HTTP/1.1 407\r\n\r\n")
		_ = serverConn.Close()
	}()

	d := &httpProxyDialer{
		proxyURL: proxyURL,
		forwardDial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return clientConn, nil
		},
	}
	conn, err := d.DialContext(context.Background(), "tcp", "example.com:80")
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil {
		t.Fatal("expected error for 407 proxy response")
	}
	if err.Error() != "407" {
		t.Fatalf("got error %q, want %q", err.Error(), "407")
	}
}
