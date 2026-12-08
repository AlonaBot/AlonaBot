package message

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// Readability reports whether the platform allows the incoming media to be read.
type Readability = native.Readability

// IncomingMedia contains an inbound read token, metadata and expiry.
type IncomingMedia = native.IncomingMedia

// MediaSource selects exactly one origin for media. Leave MIME empty on outbound
// sources. Core fills it from trusted metadata for uploaded or inbound media
// when available. HTTPS URLs and inline base64 keep an empty MIME.
type MediaSource = native.MediaSource

// MediaRef contains a token for uploaded media, its allowed scope and expiry.
type MediaRef = native.MediaRef

const (
	// Readable indicates an incoming token can be read.
	Readable = native.Readable
	// Unreadable indicates the platform does not support reading the media.
	Unreadable = native.Unreadable
)
