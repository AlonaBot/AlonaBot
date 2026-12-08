package message

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// Button carries a label and either an action with its callback value or a URL.
type Button = native.Button

// ButtonsSegment carries rows of buttons attached to a message.
type ButtonsSegment = native.ButtonsSegment

// ExtensionSegment carries a platform-defined segment as raw JSON.
type ExtensionSegment = native.ExtensionSegment

// Buttons attaches rows of buttons to a message.
//
//	keyboard := message.Buttons([]message.Button{message.URLButton("Guide", "https://example.com/guide")})
//
// Supply at least one row and at least one button per row. Send the keyboard
// alongside standalone content such as text. The SDK reports any preserved
// button encoding error when serializing the message.
func Buttons(rows ...[]Button) Segment { return native.Buttons(rows...) }

// Extension builds a segment for a declared adapter format.
//
//	part := message.Extension("shop", "shop.receipt", 1, Receipt{Count: 1})
//
// Use the adapter ID, full format name and version from its declaration. The SDK keeps a payload encoding error in the returned segment and reports it on send. Use [ExtensionDefinition.Segment] when you have a typed definition.
func Extension(adapterID, name string, version uint32, payload any) Segment {
	return native.Extension(adapterID, name, version, payload)
}

// URLButton makes a link button without a callback action.
//
//	guide := message.URLButton("Guide", "https://example.com/guide")
//
// Use a nonempty label and an absolute HTTPS or tg URL with a host.
// See [Link buttons].
//
// [Link buttons]: https://alonabot.github.io/en/docs/advanced/buttons#link-buttons
func URLButton(label, url string) Button { return native.URLButton(label, url) }
