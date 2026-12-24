package convert

import (
	"context"
	"reflect"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// FormatBinding carries the erased registry metadata and optional standalone sender.
type FormatBinding struct {
	Format       message.Format
	Inbound      bool
	Outbound     bool
	InstanceType reflect.Type // Nil when the registry does not bind a standalone receiver.
	// Prepare decodes the extension and returns a function that can send it.
	// Prepare itself does not send. If nil, the plan or whole-chain sender
	// converts the extension instead.
	Prepare func(message.Segment) (func(any, context.Context, string) (*message.SendResult, *errcode.Error), *errcode.Error)
}
