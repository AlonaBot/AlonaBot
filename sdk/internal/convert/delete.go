package convert

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const maxDeleteMessages = 100

// DeleteRequestToProto requires 1 to 100 references with the same full SID,
// including the adapter instance and any topic. It preserves input order and
// duplicate message IDs.
func DeleteRequestToProto(refs []string) (*pb.DeleteRequest, error) {
	if len(refs) == 0 || len(refs) > maxDeleteMessages {
		return nil, errcode.InvalidArgument.New("delete requires 1 to 100 message references")
	}
	request := &pb.DeleteRequest{}
	var session string
	for i, ref := range refs {
		target, id, err := RefToProto(ref)
		if err != nil {
			return nil, err
		}
		current := SessionFromProto(target)
		if i == 0 {
			request.To, session = target, current
		} else if current != session {
			return nil, errcode.InvalidArgument.New("delete references must share the same session and adapter instance")
		}
		request.PlatformMessageIds = append(request.PlatformMessageIds, id)
	}
	return request, nil
}

// DeleteResultFromProto copies per-message statuses and errors in order and uses the actual target for the result SID.
func DeleteResultFromProto(in *pb.DeleteResult) *message.DeleteResult {
	out := &message.DeleteResult{Session: SessionFromProto(in.Target)}
	for _, item := range in.Items {
		out.Items = append(out.Items, message.DeleteItemResult{PlatformMessageID: item.GetPlatformMessageId(), Status: message.PartStatus(item.GetStatus()), Error: ErrorFromProto(item.GetError())})
	}
	return out
}

// DeleteResultToProto encodes the adapter's receipt with the validated request target. A nil receipt stays nil.
func DeleteResultToProto(in *message.DeleteResult, target *pb.Target) *pb.DeleteResult {
	if in == nil {
		return nil
	}
	out := &pb.DeleteResult{Target: target}
	for _, item := range in.Items {
		out.Items = append(out.Items, &pb.DeleteItemResult{PlatformMessageId: item.PlatformMessageID, Status: pb.PartStatus(item.Status), Error: ErrorToProto(item.Error)})
	}
	return out
}
