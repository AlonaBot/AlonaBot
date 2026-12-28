// Package media uploads, reads and shares media, and turns in-memory bytes into
// message segments.
//
// Pass the context of an active handler or lifecycle callback to every function.
// Tokens and uploads belong to the plugin session behind that context.
//
// # Sending
//
// [Image], [Video] and [File] build a segment from bytes already in memory.
// [Upload] reads from an [io.Reader], which suits content too large to hold in
// memory. See [Send images and files].
//
// # Receiving
//
// [Open] reads the media attached to an incoming message. See [Receive images].
//
// # Sharing
//
// Only the plugin that owns a token can read it. [Grant] issues a token for
// another plugin. See [Share with another plugin].
//
// [Send images and files]: https://alonabot.github.io/en/docs/advanced/media#send-images-and-files
// [Receive images]: https://alonabot.github.io/en/docs/advanced/media#receive-images
// [Share with another plugin]: https://alonabot.github.io/en/docs/advanced/media#share-with-another-plugin
package media

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/mediareader"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// Open returns a sequential reader over the media behind src.
//
// Read an incoming attachment without retaining it in memory.
//
//	r, err := media.Open(c, img.Source)
//	if err != nil {
//		return err
//	}
//	defer r.Close()
//	n, err := io.Copy(io.Discard, r)
//	if err != nil {
//		return err
//	}
//	return c.Reply(fmt.Sprintf("%d bytes", n))
//
// Read the content behind an upload reference you already hold.
//
//	r, err := media.Open(ctx, ref.Source())
//	if err != nil {
//		return err
//	}
//	defer r.Close()
//	_, err = io.Copy(destination, r)
//	return err
//
// src must carry exactly one token: Incoming, taken from a received segment, or
// MediaRef, returned by [Upload] or [Grant]. Any other source fails with
// [errcode.InvalidArgument].
//
// Open fetches the first chunk before returning, so an unknown or expired token
// fails here with [errcode.NotFound] instead of on the first Read. Media the
// platform cannot serve fails with [errcode.Unsupported].
//
// The reader keeps using ctx. Cancellation stops reads even with bytes
// buffered. A malformed response range fails with [errcode.ProtocolError]
// instead of letting the reader skip bytes or repeat an offset. Use the
// reader sequentially and close it when finished. Closing it leaves the
// token valid and makes subsequent reads return [io.ErrClosedPipe].
func Open(ctx context.Context, src message.MediaSource) (io.ReadCloser, error) {
	if src.InlineBase64 != "" || src.HTTPSURL != "" || src.PlatformFile != "" || (src.Incoming != nil && src.MediaRef != "") {
		return nil, errcode.InvalidArgument.New("media source must contain only an incoming or media_ref token")
	}
	token := src.MediaRef
	if src.Incoming != nil {
		token = src.Incoming.Token
	}
	if token == "" {
		return nil, errcode.InvalidArgument.New("media source requires a token")
	}
	return mediareader.Open(ctx, token, readChunk)
}

// readChunk requests an authorized byte range through the active plugin
// invocation. The shared reader, not this transport call, checks whether
// the returned offset, data length and end marker are consistent.
func readChunk(ctx context.Context, token string, offset uint64, length uint32) ([]byte, uint64, bool, error) {
	result, err := registry.Proto[*pb.ReadRequest, *pb.ReadResponse](wire.ServiceMediaRead).Call(ctx, &pb.ReadRequest{Token: token, Offset: offset, Length: length})
	return result.GetData(), result.GetNextOffset(), result.GetEof(), err
}

// Grant gives another plugin a token to read media and optionally send it to
// specific chats.
//
// Let a preview plugin read an incoming attachment.
//
//	shared, err := media.Grant(c, img.Source.Incoming.Token, "alonabot-plugin-preview")
//	if err != nil {
//		return err
//	}
//	return sendPreviewToken(c, shared)
//
// Let the preview plugin read your upload and send it to the current chat.
//
//	shared, err := media.Grant(c, ref.Token, "alonabot-plugin-preview", c.Session())
//	if err != nil {
//		return err
//	}
//	return sendPreviewToken(c, shared)
//
// token must belong to the calling plugin, and granteePluginID must name a
// running plugin. Pass sessions in the format returned by [message.SID]. For
// your own upload, specify the chats you want the recipient to use. For
// incoming media, choose chats already allowed by token. With no sessions, the
// token only allows reading. The recipient's normal send permissions still apply.
//
// The new token has the same expiry as the original. A grant for an upload
// stays valid after the uploader's session ends, until the recipient's session
// ends or the token expires. Grant returns [errcode.PermissionDenied] if the
// token cannot be shared, the recipient cannot receive it, or the incoming
// media's scope does not cover the requested chats. Upload grant tokens and
// Adapter read leases cannot be shared again.
//
// See [Share with another plugin].
//
// [Share with another plugin]: https://alonabot.github.io/en/docs/advanced/media#share-with-another-plugin
func Grant(ctx context.Context, token, granteePluginID string, sessions ...string) (string, error) {
	var targets []*pb.Target
	for _, s := range sessions {
		t, err := convert.TargetToProto(s)
		if err != nil {
			return "", err
		}
		targets = append(targets, t)
	}
	result, err := registry.Proto[*pb.GrantRequest, *pb.GrantResponse](wire.ServiceMediaGrant).Call(ctx, &pb.GrantRequest{Token: token, GranteePluginId: granteePluginID, Targets: targets})
	if err != nil {
		return "", err
	}
	return result.Token, nil
}

// Upload stores the content of r in Core and returns a reference to it.
//
// Upload a file and attach the returned reference to a reply.
//
//	f, err := os.Open("backup.zip")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	ref, err := media.Upload(c, f, "application/zip")
//	if err != nil {
//		return err
//	}
//	return c.Reply("Backup", message.File(ref.Source(), "backup.zip"))
//
// Let the SDK detect the MIME type for a reader supplied by your builder.
//
//	ref, err := media.Upload(c, reportReader, "")
//	if err != nil {
//		return err
//	}
//	return c.Reply("Report", message.File(ref.Source(), "report.txt"))
//
// Pass ref.Source() to [message.Image], [message.Video] or [message.File] to
// send the result. When mime is empty, it is detected from the start of the
// content.
//
// Upload reads the content twice: once to compute its size and digest, and once
// to send it. An [io.Seeker] is read from its current position and rewound for
// the second pass; any other reader is spooled to a temporary file, which Upload
// removes before returning. Upload never closes r.
//
// Empty or oversized content fails with [errcode.InvalidArgument], and an
// exhausted upload quota with [errcode.ResourceExhausted]. The reference expires
// at ref.ExpiresAt.
func Upload(ctx context.Context, r io.Reader, mime string) (ref *message.MediaRef, err error) {
	// 1. Record the reader's starting position or create a temporary file for the second pass.
	session, err := registry.WireSession(ctx)
	if err != nil {
		return nil, err
	}
	input := r
	var spool *os.File
	var seeker io.Seeker
	var start int64
	if s, ok := r.(io.Seeker); ok {
		seeker = s
		start, err = s.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, fmt.Errorf("seek media upload: %w", err)
		}
	} else {
		spool, err = os.CreateTemp("", "alonabot-upload-*")
		if err != nil {
			return nil, fmt.Errorf("create media upload: %w", err)
		}
		defer func() {
			if cleanup := errors.Join(spool.Close(), os.Remove(spool.Name())); cleanup != nil {
				err = errors.Join(err, cleanup)
			}
		}()
		seeker = spool
		input = spool
	}

	// 2. Read once to measure and hash the content. Spool non-seekable input during this pass.
	// Detect MIME only if omitted, then rewind before asking Core to start the upload.
	hash := sha256.New()
	var writer io.Writer = hash
	if spool != nil {
		writer = io.MultiWriter(hash, spool)
	}
	buffer := make([]byte, wire.MaxMediaChunk)
	// sniffBytes matches the maximum input examined by http.DetectContentType.
	const sniffBytes = 512
	var prefix []byte
	var size uint64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, readErr := r.Read(buffer)
		if n > 0 {
			if len(prefix) < sniffBytes {
				take := min(n, sniffBytes-len(prefix))
				prefix = append(prefix, buffer[:take]...)
			}
			if _, err := writer.Write(buffer[:n]); err != nil {
				return nil, fmt.Errorf("prepare media upload: %w", err)
			}
			size += uint64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("read media upload: %w", readErr)
		}
	}
	if mime == "" {
		mime = http.DetectContentType(prefix)
	}
	if _, err := seeker.Seek(start, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewind media upload: %w", err)
	}
	call := func(target string, request, result proto.Message) error {
		encoded, err := proto.Marshal(request)
		if err != nil {
			return errcode.InvalidArgument.New("encode media request: " + err.Error())
		}
		response, err := session.Call(ctx, wire.Request{Target: target, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: registry.SchemaVersion, Bytes: encoded}})
		if err != nil {
			info := err.(*wire.CallError).ErrorInfo
			return &errcode.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
		}
		if err := registry.Decode(response.Payload, result); err != nil {
			return errcode.Internal.New(err.Error())
		}
		return nil
	}

	// 3. Open the upload using that metadata, then write chunks at the offsets Core confirms.
	begin := &pb.BeginUploadResponse{}
	if err := call(wire.ServiceMediaBeginUpload, &pb.BeginUploadRequest{Size: size, Mime: mime, Sha256: hash.Sum(nil)}, begin); err != nil {
		return nil, err
	}

	var offset uint64
	for {
		n, readErr := io.ReadFull(input, buffer)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return nil, fmt.Errorf("read media upload: %w", readErr)
		}
		if n > 0 {
			chunk := &pb.WriteChunkResponse{}
			if err := call(wire.ServiceMediaWriteChunk, &pb.WriteChunkRequest{UploadId: begin.UploadId, Offset: offset, Data: buffer[:n]}, chunk); err != nil {
				return nil, err
			}
			offset = chunk.NextOffset
		}
		if readErr != nil {
			break
		}
	}

	// 4. Commit the upload and return its reference. Only this reply confirms that the uploaded bytes matched the stated size and digest.
	commit := &pb.CommitUploadResponse{}
	if err := call(wire.ServiceMediaCommitUpload, &pb.CommitUploadRequest{UploadId: begin.UploadId}, commit); err != nil {
		return nil, err
	}
	return convert.MediaRefFromProto(commit.Ref), nil
}
