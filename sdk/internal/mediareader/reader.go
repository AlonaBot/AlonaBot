// Package mediareader implements the sequential reader shared by plugin and adapter media transports.
package mediareader

import (
	"context"
	"io"

	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Fetch reads a bounded chunk from the transport and returns the next byte offset and EOF.
type Fetch func(ctx context.Context, token string, offset uint64, length uint32) (data []byte, next uint64, eof bool, err error)

// Open validates the token by fetching the first chunk and binds subsequent reads to ctx.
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
	data        []byte
	next        uint64
	eof, closed bool
}

// nextChunk fetches the current offset and only publishes the chunk on success.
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
	if next < r.next || next-r.next != uint64(len(data)) || len(data) > wire.MaxMediaChunk || len(data) == 0 && !eof {
		return errcode.ProtocolError.New("invalid media read range")
	}
	r.data, r.next, r.eof = data, next, eof
	return nil
}

// Read returns sequential media bytes and stops on cancellation even with buffered data.
func (r *reader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.data) == 0 {
		if r.eof {
			return 0, io.EOF
		}
		if err := r.nextChunk(); err != nil {
			return 0, err
		}
	}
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
