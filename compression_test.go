package websocket

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"testing"
	"time"
)

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func TestTruncWriter(t *testing.T) {
	const data = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijlkmnopqrstuvwxyz987654321"
	for n := 1; n <= 10; n++ {
		var b bytes.Buffer
		w := &truncWriter{w: nopCloser{&b}}
		p := []byte(data)
		for len(p) > 0 {
			m := len(p)
			if m > n {
				m = n
			}
			_, _ = w.Write(p[:m])
			p = p[m:]
		}
		if b.String() != data[:len(data)-len(w.p)] {
			t.Errorf("%d: %q", n, b.String())
		}
	}
}

func textMessages(num int) [][]byte {
	messages := make([][]byte, num)
	for i := 0; i < num; i++ {
		msg := fmt.Sprintf("planet: %d, country: %d, city: %d, street: %d", i, i, i, i)
		messages[i] = []byte(msg)
	}
	return messages
}

func BenchmarkWriteNoCompression(b *testing.B) {
	w := io.Discard
	c := newTestConn(nil, w, false)
	messages := textMessages(100)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = c.WriteMessage(TextMessage, messages[i%len(messages)])
	}
	b.ReportAllocs()
}

func BenchmarkWriteWithCompression(b *testing.B) {
	w := io.Discard
	c := newTestConn(nil, w, false)
	messages := textMessages(100)
	c.enableWriteCompression = true
	c.newCompressionWriter = compressNoContextTakeover
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = c.WriteMessage(TextMessage, messages[i%len(messages)])
	}
	b.ReportAllocs()
}

func TestValidCompressionLevel(t *testing.T) {
	c := newTestConn(nil, nil, false)
	for _, level := range []int{minCompressionLevel - 1, maxCompressionLevel + 1} {
		if err := c.SetCompressionLevel(level); err == nil {
			t.Errorf("no error for level %d", level)
		}
	}
	for _, level := range []int{minCompressionLevel, maxCompressionLevel} {
		if err := c.SetCompressionLevel(level); err != nil {
			t.Errorf("error for level %d", level)
		}
	}
}

type fixedErrorWriter struct {
	err error
}

func (w fixedErrorWriter) Write(p []byte) (int, error) {
	return 0, w.err
}

func TestFlateWriteCloseFlushError(t *testing.T) {
	// Generate deterministic incompressible data that fits in flate's internal
	// buffer during Write but exceeds Conn's 1024-byte write buffer on Flush.
	incompressible := func(n int) []byte {
		b := make([]byte, n)
		rng := rand.New(rand.NewSource(1))
		for i := range b {
			b[i] = byte(rng.Intn(256))
		}
		return b
	}

	payload := incompressible(4096)

	t.Run("WriteMessage underlying write error", func(t *testing.T) {
		writeErr := errors.New("write failed")
		c := newTestConn(nil, fixedErrorWriter{err: writeErr}, false)
		c.newCompressionWriter = compressNoContextTakeover
		c.enableWriteCompression = true

		err := c.WriteMessage(BinaryMessage, payload)
		if !errors.Is(err, writeErr) {
			t.Fatalf("WriteMessage returned %v, want %v", err, writeErr)
		}
	})

	t.Run("Close after concurrent WriteControl close", func(t *testing.T) {
		var buf bytes.Buffer
		c := newTestConn(nil, &buf, false)
		c.newCompressionWriter = compressNoContextTakeover
		c.enableWriteCompression = true

		w, err := c.NextWriter(BinaryMessage)
		if err != nil {
			t.Fatalf("NextWriter returned %v", err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatalf("Write returned %v", err)
		}
		if err := c.WriteControl(CloseMessage, FormatCloseMessage(CloseNormalClosure, ""), time.Now().Add(time.Second)); err != nil {
			t.Fatalf("WriteControl returned %v", err)
		}
		if err := w.Close(); err != ErrCloseSent {
			t.Fatalf("Close returned %v, want %v", err, ErrCloseSent)
		}
	})

	t.Run("Close after Write error", func(t *testing.T) {
		writeErr := errors.New("write failed")
		c := newTestConn(nil, fixedErrorWriter{err: writeErr}, false)
		c.newCompressionWriter = compressNoContextTakeover
		c.enableWriteCompression = true

		w, err := c.NextWriter(BinaryMessage)
		if err != nil {
			t.Fatalf("NextWriter returned %v", err)
		}
		// Exceed flate's internal buffer so Write itself fails.
		_, err = w.Write(incompressible(128 * 1024))
		if !errors.Is(err, writeErr) {
			t.Fatalf("Write returned %v, want %v", err, writeErr)
		}
		if err := w.Close(); !errors.Is(err, writeErr) {
			t.Fatalf("Close returned %v, want %v", err, writeErr)
		}
	})

	t.Run("WriteBufferPool cleanup and flate writer reuse", func(t *testing.T) {
		writeErr := errors.New("write failed")
		var pool simpleBufferPool
		wc := newConn(fakeNetConn{Writer: fixedErrorWriter{err: writeErr}}, true, 1024, 1024, &pool, nil, nil)
		wc.newCompressionWriter = compressNoContextTakeover
		wc.enableWriteCompression = true

		err := wc.WriteMessage(BinaryMessage, payload)
		if !errors.Is(err, writeErr) {
			t.Fatalf("WriteMessage returned %v, want %v", err, writeErr)
		}
		if wc.writeBuf != nil {
			t.Fatal("writeBuf not nil after failed WriteMessage")
		}
		if wc.writer != nil {
			t.Fatal("writer not nil after failed WriteMessage")
		}
		if _, ok := pool.v.(writePoolData); !ok {
			t.Fatal("writeBuf not returned to pool after failed WriteMessage")
		}

		// Verify a pooled flate writer returned after a flush error works cleanly
		// on a subsequent compressed message.
		var wire bytes.Buffer
		okWriter := newTestConn(nil, &wire, true)
		okWriter.newCompressionWriter = compressNoContextTakeover
		okWriter.enableWriteCompression = true
		okReader := newTestConn(&wire, nil, false)
		okReader.newDecompressionReader = decompressNoContextTakeover

		want := []byte("hello compressed world")
		if err := okWriter.WriteMessage(TextMessage, want); err != nil {
			t.Fatalf("subsequent WriteMessage returned %v", err)
		}
		mt, got, err := okReader.ReadMessage()
		if err != nil {
			t.Fatalf("subsequent ReadMessage returned %v", err)
		}
		if mt != TextMessage || !bytes.Equal(got, want) {
			t.Fatalf("ReadMessage = (%d, %q), want (%d, %q)", mt, got, TextMessage, want)
		}
	})
}
