package remote

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

const mediaReadCapability = "media.read"

// mediaInstance 只包装明确声明读取能力的实例，其他可选接口沿用 instance。
type mediaInstance struct{ *instance }

var (
	_ adapter.MediaReader  = (*mediaInstance)(nil)
	_ adapter.MediaSession = (*instance)(nil)
)

// eventChains 返回事件中的当前与历史消息链，未携带的链以 nil 保留。
func eventChains(ev *pb.Event) []*pb.MessageChain {
	payload := ev.GetEventPayload()
	return []*pb.MessageChain{ev.GetMessage().GetChain(), payload.GetMessageCreated().GetChain(), payload.GetMessageEdited().GetChain(), payload.GetMessageEdited().GetOldChain()}
}

// MediaSessionKey 返回实例创建时绑定的 Adapter Session 身份。
func (entry *instance) MediaSessionKey() string { return entry.sessionKey }

// ReadMedia 经实例创建时的 Session 按需读取平台文件，不自动重试。
func (entry *mediaInstance) ReadMedia(ctx context.Context, fileID string, offset uint64, length uint32) ([]byte, uint64, bool, error) {
	p := entry.process
	p.mu.Lock()
	running := entry.running
	p.mu.Unlock()
	if !running {
		return nil, 0, false, failure(pb.ErrorCode_ERROR_CODE_UNAVAILABLE, "adapter instance is unavailable")
	}
	request, err := payload(&pb.AdapterMediaReadRequest{InstanceId: entry.id, InstanceGeneration: entry.generation, FileId: fileID, Offset: offset, Length: length})
	if err != nil {
		return nil, 0, false, err
	}
	response, callErr := entry.session.Call(ctx, wire.Request{Target: wire.ServiceAdapterMediaRead, Payload: request})
	result := &pb.AdapterMediaReadResponse{}
	if response.Payload.SchemaID != "" {
		if err := decode(response.Payload, result); err != nil {
			return nil, 0, false, err
		}
	}
	return result.Data, result.NextOffset, result.Eof, callErr
}
