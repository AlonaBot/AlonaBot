// Package debugevent 保存调试事件跨 HTTP 传输时还原平台消息所需的身份。
package debugevent

import "github.com/AlonaBot/AlonaBot/contracts/debugapi"

// Reply 补充从可信目标取得的平台与账号，供 SDK 还原消息链。
type Reply struct {
	debugapi.Reply
	AdapterID string `json:"adapter_id"`
	AccountID string `json:"account_id"`
}

// Result 将分发结果与带账号身份的回复一并交给 SDK。
type Result struct {
	TraceIDs    []string              `json:"trace_ids"`
	Waiting     bool                  `json:"waiting"`
	Outcomes    []debugapi.Outcome    `json:"outcomes"`
	Diagnostics []debugapi.Diagnostic `json:"diagnostics"`
	Replies     []Reply               `json:"replies"`
}
