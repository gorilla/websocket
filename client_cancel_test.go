// Copyright 2026 The Gorilla WebSocket Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package websocket

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDialContextCancelHandshake(t *testing.T) {
	for _, timeout := range []time.Duration{0, 30 * time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			received := make(chan error, 1)
			peer := make(chan net.Conn, 1)
			go func() {
				c, err := l.Accept()
				if err != nil {
					received <- err
					return
				}
				peer <- c
				_, err = http.ReadRequest(bufio.NewReader(c))
				received <- err
			}()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			d := Dialer{HandshakeTimeout: timeout}
			go func() {
				ws, _, err := d.DialContext(ctx, "ws://"+l.Addr().String(), nil)
				if ws != nil {
					ws.Close()
				}
				result <- err
			}()
			var c net.Conn
			select {
			case c = <-peer:
				defer c.Close()
			case <-time.After(3 * time.Second):
				t.Fatal("no connection")
			}
			select {
			case err := <-received:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no request")
			}
			cancel()
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("dial error: %v; want context.Canceled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("dial still waiting for upgrade after cancellation")
			}
			if err := c.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
				t.Fatalf("peer read: %v; want EOF", err)
			}
		})
	}
}

func TestDialContextCancelAfterHandshake(t *testing.T) {
	s := newServer(t)
	defer s.Close()
	for _, timeout := range []time.Duration{0, 30 * time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			d := cstDialer
			d.HandshakeTimeout = timeout
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ws, _, err := d.DialContext(ctx, s.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			// Do not reset any deadlines after cancellation: a watcher that
			// survives the handshake could still poison the returned socket.
			deadline := time.Now().Add(3 * time.Second)
			ws.SetReadDeadline(deadline)
			ws.SetWriteDeadline(deadline)
			cancel()
			const message = "hello"
			if err := ws.WriteMessage(TextMessage, []byte(message)); err != nil {
				t.Fatal(err)
			}
			_, data, err := ws.ReadMessage()
			if err != nil || string(data) != message {
				t.Fatalf("echo: %q, %v", data, err)
			}
		})
	}
}

func TestDialContextCancelTLSUpgrade(t *testing.T) {
	received := make(chan struct{})
	release := make(chan struct{})
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(received)
		<-release
	}))
	defer s.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	d := Dialer{TLSClientConfig: &tls.Config{RootCAs: rootCAs(t, s)}}
	go func() {
		ws, _, err := d.DialContext(ctx, makeWsProto(s.URL), nil)
		if ws != nil {
			ws.Close()
		}
		result <- err
	}()
	select {
	case <-received:
	case <-time.After(3 * time.Second):
		t.Fatal("TLS upgrade request not received")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("TLS dial error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("TLS dial still waiting for upgrade after cancellation")
	}
}

type handshakeWriteConn struct {
	net.Conn
	writing chan struct{}
}

func (c *handshakeWriteConn) Write(p []byte) (int, error) {
	close(c.writing)
	return c.Conn.Write(p)
}

func TestDialContextCancelHandshakeWrite(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	writing := make(chan struct{})
	d := Dialer{NetDialContext: func(context.Context, string, string) (net.Conn, error) {
		return &handshakeWriteConn{Conn: client, writing: writing}, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		ws, _, err := d.DialContext(ctx, "ws://localhost", nil)
		if ws != nil {
			ws.Close()
		}
		result <- err
	}()
	select {
	case <-writing:
	case <-time.After(3 * time.Second):
		t.Fatal("handshake write not started")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("dial error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("dial still writing upgrade after cancellation")
	}
}
