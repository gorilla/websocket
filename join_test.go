// Copyright 2019 The Gorilla WebSocket Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package websocket

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestJoinMessages(t *testing.T) {
	messages := []string{"a", "bc", "def", "ghij", "klmno", "0", "12", "345", "6789"}
	for _, readChunk := range []int{1, 2, 3, 4, 5, 6, 7} {
		for _, term := range []string{"", ","} {
			var connBuf bytes.Buffer
			wc := newTestConn(nil, &connBuf, true)
			rc := newTestConn(&connBuf, nil, false)
			for _, m := range messages {
				_ = wc.WriteMessage(BinaryMessage, []byte(m))
			}

			var result bytes.Buffer
			_, err := io.CopyBuffer(&result, JoinMessages(rc, term), make([]byte, readChunk))
			if IsUnexpectedCloseError(err, CloseAbnormalClosure) {
				t.Errorf("readChunk=%d, term=%q: unexpected error %v", readChunk, term, err)
			}
			want := strings.Join(messages, term) + term
			if result.String() != want {
				t.Errorf("readChunk=%d, term=%q, got %q, want %q", readChunk, term, result.String(), want)
			}
		}
	}
}

func TestJoinMessagesEmptyFrames(t *testing.T) {
	var connBuf bytes.Buffer
	wc := newTestConn(nil, &connBuf, true)
	rc := newTestConn(&connBuf, nil, false)

	for i := 0; i < 101; i++ {
		if err := wc.WriteMessage(TextMessage, nil); err != nil {
			t.Fatalf("WriteMessage empty %d: %v", i, err)
		}
	}
	if err := wc.WriteMessage(TextMessage, []byte("hello\n")); err != nil {
		t.Fatalf("WriteMessage payload: %v", err)
	}

	br := bufio.NewReader(JoinMessages(rc, ""))
	got, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("ReadString: %v", err)
	}
	if got != "hello\n" {
		t.Fatalf("got %q, want %q", got, "hello\n")
	}
}
