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
// Pass the executing operation's context rather than the startup context.
// OpenMedia reads the first chunk before it returns, so it must not be called
// while merely planning. Reads stop on cancellation even when bytes remain
// buffered. Use the reader sequentially and close it when finished; Close
// discards buffered bytes but does not release the operation's lease.
//
// See [Send messages].
//
// [Send messages]: https://alonabot.github.io/en/docs/develop/adapter-messaging#send-messages-segment-chain-or-plan
func (c *Context) OpenMedia(ctx context.Context, token string) (io.ReadCloser, error) {
	return OpenMedia(ctx, c.Core, token)
}

// OpenMedia opens a media token for a sender that retains only the [Core] capability.
//
//	reader, err := adapter.OpenMedia(ctx, core, token)
//
// An empty token returns [errcode.InvalidArgument]. If the first chunk
// cannot be fetched or has an invalid byte range, it returns no reader and
// the corresponding error. See [Context.OpenMedia] for lease and lifetime
// rules.
func OpenMedia(ctx context.Context, core Core, token string) (io.ReadCloser, error) {
	if token == "" {
		return nil, errcode.InvalidArgument.New("media source requires a token")
	}
	return mediareader.Open(ctx, token, core.ReadMedia)
}
