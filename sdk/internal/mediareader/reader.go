// Package mediareader provides a sequential reader shared by the plugin and
// adapter transports. It validates chunk ranges but leaves token authorization
// and token lifetime to the transport. [Open] starts the read; [Fetch] defines
// the boundary with Core's media service.
package mediareader

import (
	"context"
	"io"

	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Fetch reads up to length bytes starting at offset. The returned next
// offset must equal offset plus the number of returned bytes. Set eof only
// when no more data remains after this chunk.
type Fetch func(ctx context.Context, token string, offset uint64, length uint32) (data []byte, next uint64, eof bool, err error)

// Open fetches the first chunk so authorization and malformed-range errors
// precede a successful open. Subsequent reads use ctx; the reader does not
// support concurrent Read and Close.
func Open(ctx context.Context, token string, fetch Fetch) (io.ReadCloser, error) {
	r := &reader{ctx: ctx, token: token, fetch: fetch}
	if err := r.nextChunk(); err != nil {
		return nil, err
	}
	return r, nil
}

type reader struct {
	ctx         context.Context
	token       string
	fetch       Fetch
	data        []byte // Unread bytes of the last validated chunk.
	next        uint64 // Next absolute byte offset to request; consuming data does not change it.
	eof, closed bool   // eof can coexist with buffered data; closed prevents reads immediately.
}

// nextChunk fetches bytes starting at r.next. It changes the buffer and
// offset only if the returned range is valid. If ctx is canceled during
// the fetch, it returns that error and ignores the fetched bytes.
func (r *reader) nextChunk() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	data, next, eof, err := r.fetch(r.ctx, r.token, r.next, wire.MaxMediaChunk)
	if cancelled := r.ctx.Err(); cancelled != nil {
		return cancelled
	}
	if err != nil {
		return err
	}
	// A zero-byte nonfinal chunk cannot advance the offset. Reject it
	// instead of repeatedly fetching from the same position.
	if next < r.next || next-r.next != uint64(len(data)) || len(data) > wire.MaxMediaChunk || len(data) == 0 && !eof {
		return errcode.ProtocolError.New("invalid media read range")
	}
	r.data, r.next, r.eof = data, next, eof
	return nil
}

// Read returns the next bytes in order. Once the last chunk has been read,
// it returns [io.EOF]. After Close, it returns [io.ErrClosedPipe]. If the
// context is canceled, it returns the context error even with bytes buffered.
func (r *reader) Read(p []byte) (int, error) {
	// 1. Honor close and cancellation before returning any buffered bytes.
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}

	// 2. Fetch another chunk only after the current buffer is exhausted and the stream is not done.
	if len(r.data) == 0 {
		if r.eof {
			return 0, io.EOF
		}
		if err := r.nextChunk(); err != nil {
			return 0, err
		}
	}

	// 3. Copy what fits in p and keep the rest for the next read.
	n := copy(p, r.data)
	r.data = r.data[n:]
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

// Close discards the buffer without changing the lease maintained by the send operation.
func (r *reader) Close() error {
	r.closed = true
	r.data = nil
	return nil
}
