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
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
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
// The reader keeps using ctx: once ctx is done, Read returns its error. The
// caller must close the reader; closing it leaves the token valid.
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
	r := &mediaReader{ctx: ctx, token: token}
	if err := r.nextChunk(); err != nil {
		return nil, err
	}
	return r, nil
}

type mediaReader struct {
	ctx         context.Context
	token       string
	data        []byte
	next        uint64
	eof, closed bool
}

// nextChunk fetches the chunk at the current offset and updates data, next and
// eof. On failure it leaves all three unchanged.
func (r *mediaReader) nextChunk() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	result, err := registry.Proto[*pb.ReadRequest, *pb.ReadResponse](wire.ServiceMediaRead).Call(r.ctx, &pb.ReadRequest{Token: r.token, Offset: r.next, Length: wire.MaxMediaChunk})
	if err != nil {
		if cancelled := r.ctx.Err(); cancelled != nil {
			return cancelled
		}
		return err
	}
	r.data, r.next, r.eof = result.Data, result.NextOffset, result.Eof
	return nil
}

// Read implements [io.Reader]. It returns [io.ErrClosedPipe] after Close, and the
// context's error once the context passed to [Open] is done.
func (r *mediaReader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	for len(r.data) == 0 {
		if r.eof {
			return 0, io.EOF
		}
		if err := r.nextChunk(); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

// Close discards buffered data and makes later reads return [io.ErrClosedPipe].
// It always returns nil.
func (r *mediaReader) Close() error { r.closed = true; r.data = nil; return nil }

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
	// 1. Check that the session is ready, then prepare a source that can be read twice.
	session, err := registry.Session(ctx)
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

	// 2. Compute the digest and size in one pass, keeping only the prefix that MIME detection needs.
	hash := sha256.New()
	var writer io.Writer = hash
	if spool != nil {
		writer = io.MultiWriter(hash, spool)
	}
	buffer := make([]byte, wire.MaxMediaChunk)
	const sniffBytes = 512 // http.DetectContentType considers at most 512 bytes.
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
			return &sdk.Error{Code: errcode.Code(validate.PublicCode(info.GetCode())), Message: info.GetSafeMessage()}
		}
		if err := registry.Decode(response.Payload, result); err != nil {
			return errcode.Internal.New(err.Error())
		}
		return nil
	}
	begin := &pb.BeginUploadResponse{}
	if err := call(wire.ServiceMediaBeginUpload, &pb.BeginUploadRequest{Size: size, Mime: mime, Sha256: hash.Sum(nil)}, begin); err != nil {
		return nil, err
	}

	// 3. Send the second pass at the offsets Core confirms; Core rejects content that changed in between.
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
	commit := &pb.CommitUploadResponse{}
	if err := call(wire.ServiceMediaCommitUpload, &pb.CommitUploadRequest{UploadId: begin.UploadId}, commit); err != nil {
		return nil, err
	}
	return convert.MediaRefFromProto(commit.Ref), nil
}
