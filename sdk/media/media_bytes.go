package media

import (
	"bytes"
	"context"
	"encoding/base64"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Image returns an image segment holding data.
//
//	img, err := media.Image(c, png)
//	if err != nil {
//		return err
//	}
//	return c.Reply("Your chart", img)
//
// Data up to 1 MiB is embedded in the message. Larger data goes through [Upload]
// first, so its limits and errors apply. Empty data fails with
// [errcode.InvalidArgument]. On error it returns a zero image segment.
func Image(ctx context.Context, data []byte) (message.ImageSegment, error) {
	source, err := bytesSource(ctx, data, "")
	if err != nil {
		return message.ImageSegment{}, err
	}
	return message.Image(source), nil
}

// Video returns a video segment holding data.
//
//	video, err := media.Video(c, mp4)
//
// Data up to 1 MiB is embedded in the message. Larger data goes through [Upload]
// first, so its limits and errors apply. Empty data fails with
// [errcode.InvalidArgument]. On error it returns a zero video segment.
func Video(ctx context.Context, data []byte) (message.VideoSegment, error) {
	source, err := bytesSource(ctx, data, "")
	if err != nil {
		return message.VideoSegment{}, err
	}
	return message.Video(source), nil
}

// File returns a file segment holding data.
//
//	file, err := media.File(c, []byte("buy milk\n"), "todos.txt", "text/plain")
//
// filename is the name shown to recipients, and mime is the content type recorded
// on the segment. Size handling and errors are the same as for [Image].
// On error it returns a zero file segment.
func File(ctx context.Context, data []byte, filename, mime string) (message.FileSegment, error) {
	source, err := bytesSource(ctx, data, mime)
	if err != nil {
		return message.FileSegment{}, err
	}

	file := message.File(source, filename)
	file.MIME = mime
	return file, nil
}

// bytesSource returns an inline source for data within the inline limit and
// uploads larger data to Core. Empty data is an error.
func bytesSource(ctx context.Context, data []byte, mime string) (message.MediaSource, error) {
	if len(data) == 0 {
		return message.MediaSource{}, errcode.InvalidArgument.New("media bytes are empty")
	}
	if len(data) <= validate.MaxInlineMediaBytes {
		return message.MediaSource{InlineBase64: base64.StdEncoding.EncodeToString(data)}, nil
	}
	ref, err := Upload(ctx, bytes.NewReader(data), mime)
	if err != nil {
		return message.MediaSource{}, err
	}
	return ref.Source(), nil
}
