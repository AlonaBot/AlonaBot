package router

import (
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// ToolCall 收集工具及其派生调用的平台回执，只有工具回调自身可以请求结束本轮。
type ToolCall struct {
	parent    *ToolCall   // 外层工具只接收回执。
	owner     *Invocation // 工具回调的父附件，关闭后置 nil。
	mu        sync.Mutex  // 保护回执、结束请求和关闭状态。
	receipts  []*pb.SendResult
	terminate bool
}

// NewToolCall 为 owner 建立独立记录，嵌套调用的回执同时写入外层工具。
func NewToolCall(parent, owner *Invocation) *ToolCall {
	return &ToolCall{parent: parent.ToolCall, owner: owner}
}

// TerminateTool 仅接受仍在执行的工具回调自身的请求，重复请求同样成功。
func (inv *Invocation) TerminateTool() bool {
	d := inv.ToolCall
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.owner != inv {
		return false
	}
	d.terminate = true
	return true
}

// Close 结束记录并交出回执。仅成功的工具可向调用方请求结束本轮。
func (d *ToolCall) Close(success bool) ([]*pb.SendResult, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	receipts := d.receipts
	d.receipts, d.owner = nil, nil
	return receipts, success && d.terminate
}

// RecordDelivery 将平台回执归入发起本次调用的各层工具；工具之外的发送和缺少回执的失败不记录。
// 回执由多个读取方共用，记录后不得修改。
func (inv *Invocation) RecordDelivery(receipt *pb.SendResult) {
	if receipt != nil && inv.ToolCall != nil {
		inv.ToolCall.record(receipt)
	}
}

// record 持有本层锁写完各外层，本层工具不会在两次写入之间返回，保证内外层回执一致。
func (d *ToolCall) record(receipt *pb.SendResult) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.parent != nil {
		d.parent.record(receipt)
	}
	if d.owner != nil {
		d.receipts = append(d.receipts, receipt)
	}
}
