package router

import (
	"sync"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// Deliveries 收集一次工具调用及其派生调用的平台发送回执，可由并发的派生调用写入。
type Deliveries struct {
	parent   *Deliveries // 外层工具调用，内层的发送也属于它。
	mu       sync.Mutex  // 保护 receipts 和 closed。
	receipts []*pb.SendResult
	closed   bool // 工具已返回，仍在运行的派生调用只写入未返回的外层工具。
}

// NewDeliveries 为 parent 发起的工具调用建立回执记录，嵌套调用的回执同时写入外层工具。
func NewDeliveries(parent *Invocation) *Deliveries {
	return &Deliveries{parent: parent.Deliveries}
}

// Close 在工具返回时结束记录并交出全部回执，此后完成的发送不再写入。
func (d *Deliveries) Close() []*pb.SendResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	receipts := d.receipts
	d.receipts, d.closed = nil, true
	return receipts
}

// RecordDelivery 将平台回执归入发起本次调用的各层工具；工具之外的发送和缺少回执的失败不记录。
// 回执由多个读取方共用，记录后不得修改。
func (inv *Invocation) RecordDelivery(receipt *pb.SendResult) {
	if receipt != nil && inv.Deliveries != nil {
		inv.Deliveries.record(receipt)
	}
}

// record 持有本层锁写完各外层，本层工具不会在两次写入之间返回，保证内外层回执一致。
func (d *Deliveries) record(receipt *pb.SendResult) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.parent != nil {
		d.parent.record(receipt)
	}
	if !d.closed {
		d.receipts = append(d.receipts, receipt)
	}
}
