package remote

import (
	"context"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// History 向绑定代次查询支持情况或补拉一页，保留随错误返回的记录。
func (i *instance) History(ctx context.Context, q *pb.HistoryRequest, discover bool) (*pb.HistoryPage, *pb.ErrorInfo) {
	rpc := wire.ServiceAdapterHistory
	if discover {
		rpc = wire.ServiceAdapterHistorySupport
	}
	q.InstanceGeneration = i.generation
	body, err := payload(q)
	if err != nil {
		return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
	}
	response, err := i.session.Call(ctx, wire.Request{Target: rpc, Payload: body})
	var page *pb.HistoryPage
	if response.Payload.SchemaID != "" {
		page = new(pb.HistoryPage)
		if e := decode(response.Payload, page); e != nil {
			return nil, &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: e.Error()}
		}
	}
	if response.Err != nil {
		return page, response.Err
	}
	if err != nil {
		return page, &pb.ErrorInfo{Code: wire.CodeOf(err), SafeMessage: err.Error()}
	}
	return page, nil
}
