package adapter

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Send sends content to the account's SID and returns the platform receipt.
//
//	result, err := bot.Send(ctx, event.Session, message.Text("Hello"))
//
// The SID must identify this bot's instance. Media must use an HTTPS URL or
// inline base64 supported by the adapter. Use link buttons for standalone sends.
// Keep any receipt returned with an error because some operations may have succeeded.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *Bot) Send(ctx context.Context, sid string, content message.Content) (*message.SendResult, error) {
	ctx, finish, safe := b.begin(ctx)
	if safe != nil {
		return nil, safe
	}
	defer finish()
	return b.sendContent(ctx, sid, content)
}

// sendContent encodes the caller's content and sends it on an admitted call.
func (b *Bot) sendContent(ctx context.Context, sid string, content message.Content) (*message.SendResult, error) {
	target, err := b.chatTarget(sid)
	if err != nil {
		return nil, err
	}
	chain, err := convert.EncodeOutboundContent(content, target)
	if err != nil {
		return nil, err
	}

	return b.send(ctx, target, chain)
}

// chatTarget parses the SID and binds the running bot's platform and account.
func (b *Bot) chatTarget(sid string) (*pb.Target, error) {
	target, err := convert.TargetToProto(sid)
	if err != nil {
		return nil, err
	}
	if err := b.completeTarget(target); err != nil {
		return nil, err
	}
	return target, nil
}

// completeTarget verifies the target belongs to this bot and fills its platform and account.
func (b *Bot) completeTarget(target *pb.Target) error {
	account := *b.accountID.Load()
	if target.AdapterInstanceId != b.instanceID ||
		(target.AdapterId != "" && target.AdapterId != b.adapterID) ||
		(target.AccountId != "" && target.AccountId != account) {
		return errcode.InvalidArgument.Errorf("target does not match bot instance %q", b.instanceID)
	}

	target.AdapterId, target.AccountId = b.adapterID, account
	return nil
}

// send prepares standalone resources and dispatches through the same chain sender used by adapter Sessions.
func (b *Bot) send(ctx context.Context, target *pb.Target, chain *pb.MessageChain) (*message.SendResult, error) {
	if err := b.prepareChain(target, chain); err != nil {
		return nil, err
	}

	receipt, safe := b.binding.sendChain(b.instance, ctx, target, chain, false)
	if safe != nil {
		return receipt, safe
	}
	return receipt, nil
}

// prepareChain binds explicit reference targets and rejects resources that require a Core session.
func (b *Bot) prepareChain(target *pb.Target, chain *pb.MessageChain) error {
	err := b.definitions.WalkChain(chain, target, validate.ResourceVisitor{
		Chain: func(current *pb.MessageChain, _ *pb.Target) error {
			for _, segment := range current.GetSegments() {
				if text := segment.GetText(); text != nil {
					text.CoreMarkdown = false
				}
			}
			return nil
		},
		Media: func(source *pb.MediaSource) error {
			switch source.GetSource().(type) {
			case *pb.MediaSource_MediaRef, *pb.MediaSource_IncomingRef, *pb.MediaSource_PlatformFile:
				return unsupportedBotMedia()
			}
			return nil
		},
		Reference: func(ref *pb.ReferenceSegment, _ *pb.Target) error {
			if explicit := ref.GetTarget(); explicit != nil {
				if _, _, _, _, err := message.ParseSID(convert.SessionFromProto(explicit)); err != nil {
					return err
				}
				return b.completeTarget(explicit)
			}
			return nil
		},
		Buttons: func(keyboard *pb.ButtonsSegment) error {
			for _, row := range keyboard.GetRows() {
				for _, button := range row.GetButtons() {
					if button.GetActionId() != "" {
						return errcode.Unsupported.New("callback buttons require Core to issue a token; use a link button instead")
					}
					if button != nil {
						button.CoreToken = nil
					}
				}
			}
			return nil
		},
	})
	if err == nil {
		return nil
	}
	var public *errcode.Error
	if errors.As(err, &public) {
		return err
	}
	return registryValidationError(err)
}
