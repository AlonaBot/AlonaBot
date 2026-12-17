package adapter

import (
	"context"
	"io"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/mediareader"
)

// OpenMedia streams a read-only media token leased to the current send operation.
//
//	body, err := instance.OpenMedia(ctx, token)
//	if err != nil {
//		return err
//	}
//	defer body.Close()
//	_, err = io.Copy(destination, body)
//	return err
//
// Pass the send operation's context, not the startup context. OpenMedia fetches
// the first chunk to verify the token; subsequent reads receive the same context.
// Close discards the buffer without releasing the operation's lease.
// See https://alonabot.github.io/en/docs/develop/adapter.
func (c *Context) OpenMedia(ctx context.Context, token string) (io.ReadCloser, error) {
	return OpenMedia(ctx, c.Core, token)
}

// OpenMedia opens a media token for a sender that retains only the [Core] capability.
//
//	reader, err := adapter.OpenMedia(ctx, core, token)
//
// See [Context.OpenMedia] for the operation lifetime and lease contract.
func OpenMedia(ctx context.Context, core Core, token string) (io.ReadCloser, error) {
	if token == "" {
		return nil, errcode.InvalidArgument.New("media source requires a token")
	}
	return mediareader.Open(ctx, token, core.ReadMedia)
}
