// Package adminapi 维护 Core 与本仓工具共用的管理 HTTP 版本和内部载荷。
package adminapi

import "github.com/AlonaBot/AlonaBot/contracts/debugapi"

// Major 标识当前管理 HTTP 契约的主版本。
const Major uint32 = 2

// EventReply 补充从可信目标取得的平台与账号，供 SDK 还原消息链。
type EventReply struct {
	debugapi.Reply
	AdapterID string `json:"adapter_id"`
	AccountID string `json:"account_id"`
}

// EventResult 同时返回事件分发结果和带解码元数据的回复。
type EventResult struct {
	debugapi.EventResult
	Replies []EventReply `json:"replies"` // HTTP 使用带平台与账号的回复。
}
