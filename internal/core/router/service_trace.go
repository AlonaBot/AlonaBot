package router

import (
	"github.com/AlonaBot/AlonaBot/contracts/execution"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// ServiceResult 把调用方响应与 Core 内部的准入、路由和平台结果一并交回入口。
type ServiceResult struct {
	wire.Response
	Provider     string
	Name         string
	AccessHidden bool
	Receipt      proto.Message // 仅包含实际平台回执，不含 Core 构造的拒绝。
}

type serviceCapture struct {
	category tracing.Category
	read     func(ServiceResult) tracing.Outcome
	skip     bool
	adapter  bool // Adapter 只在提前拒绝时记录，不采集正常投递。
	delta    bool
}

const forwardedService = "service.call"

var serviceCaptures = map[string]serviceCapture{
	wire.ServiceSend:               {category: tracing.Send, read: sendOutcome},
	wire.ServiceEdit:               {category: tracing.Send, read: sendOutcome},
	wire.ServiceDelete:             {category: tracing.Send, read: deleteOutcome},
	wire.ServiceContinuationStart:  {category: tracing.Continuation},
	wire.ServiceWait:               {category: tracing.Wait},
	wire.ServiceToolInvoke:         {category: tracing.Tool, read: toolOutcome},
	wire.ServiceToolConfirm:        {category: tracing.Tool},
	wire.ServiceToolTerminate:      {category: tracing.Tool},
	wire.ServiceStreamCall:         {category: tracing.Service, read: brokerOutcome},
	wire.ServiceStreamEmit:         {category: tracing.Service, skip: true, delta: true},
	wire.ServiceCoreAdapterDeliver: {category: tracing.Service, skip: true, adapter: true},
	wire.ServiceCoreAdapterCursor:  {category: tracing.Service, skip: true, adapter: true},
	wire.ServiceCoreAdapterStatus:  {category: tracing.Service, skip: true, adapter: true},
	wire.ServiceBusPublish:         {skip: true},
	execution.Service:              {skip: true},
	execution.UsageService:         {skip: true},
	execution.VoidConfirmations:    {skip: true},
	execution.LiveTasksService:     {skip: true},
	execution.CancelTaskService:    {skip: true},
	forwardedService:               {category: tracing.Service, read: brokerOutcome},
}

// captureFor 查询固定服务与转发共用的规则，并保留历史提前拒绝的覆盖边界。
func captureFor(target string, fixed, forwarded, rejected bool) (string, serviceCapture) {
	if rule := serviceCaptures[target]; rule.adapter && rejected {
		return target, rule
	}
	if !fixed && forwarded {
		return forwardedService, serviceCaptures[forwardedService]
	}
	if rule, exists := serviceCaptures[target]; exists {
		return target, rule
	}
	return target, serviceCapture{category: tracing.Service, skip: !fixed || (!wire.IndependentBusiness(target) && !rejected)}
}

// outcome 根据所登记的方式读取结果，普通服务只读取响应终态。
func (r serviceCapture) outcome(result ServiceResult) tracing.Outcome {
	if r.read != nil {
		return r.read(result)
	}
	return tracing.Result(result.Response, nil)
}

// sendOutcome 区分平台回执与发送前的 Core 拒绝。
func sendOutcome(result ServiceResult) tracing.Outcome {
	receipt, _ := result.Receipt.(*pb.SendResult)
	return tracing.Receipt(result.Response, receipt)
}

// deleteOutcome 保留实际逐项撤回的计数，包括部分成功。
func deleteOutcome(result ServiceResult) tracing.Outcome {
	out := tracing.Result(result.Response, nil)
	if receipt, ok := result.Receipt.(*pb.DeleteResult); ok {
		out.Target = tracing.Target(receipt.GetTarget())
		for _, entry := range receipt.GetItems() {
			out.Part(entry.GetStatus())
		}
		out.Partial = out.Accepted > 0 && (result.Err != nil || out.Rejected+out.Unknown+out.NotAttempted > 0)
	}
	return out
}

// brokerOutcome 用实际解析的目标组件及 Service 名补齐结果。
func brokerOutcome(result ServiceResult) tracing.Outcome {
	out := tracing.Result(result.Response, nil)
	out.Source, out.Name = result.Provider, result.Name
	return out
}

// toolOutcome 区分真实缺失与对外隐藏的访问拒绝。
func toolOutcome(result ServiceResult) tracing.Outcome {
	out := tracing.Result(result.Response, nil)
	out.Name = result.Name
	if result.AccessHidden && out.Status == tracing.Failed {
		out.Status = tracing.Denied
	}
	return out
}
