package sdk_test

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ExamplePlugin_OnStart validates the config, opens a client on start and releases it on stop.
func ExamplePlugin_OnStart() {
	p := sdk.NewPlugin()
	var client *http.Client

	p.OnStart(func(ctx context.Context) error {
		if p.Config().String("api_key") == "" {
			return errors.New("api_key is required")
		}
		client = &http.Client{Timeout: 10 * time.Second}
		return nil
	})
	p.OnStop(func(ctx context.Context) error {
		client.CloseIdleConnections()
		return nil
	})
}

// ExampleMessageContext_GetSegments reads inline images from the current message.
func ExampleMessageContext_GetSegments() {
	p := sdk.NewPlugin()
	p.OnMessage().Handle(func(c *sdk.MessageContext) error {
		images, err := c.GetSegments[message.ImageSegment]()
		if err != nil {
			return err
		}
		if len(images) == 0 {
			return nil
		}
		return c.Reply(c.Text(), images[0])
	})
}
