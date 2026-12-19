package diagnostics

import (
	"encoding/base64"
	"regexp"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// ValidExecution 核对请求与事件的一一对应关系及用量的取值范围，拒绝长期保存的名称中出现凭据。
func ValidExecution(r execution.Report) bool {
	if _, err := base64.StdEncoding.DecodeString(r.Preview); err != nil {
		return false
	}
	if !machineCode.MatchString(r.Status) || !machineCode.MatchString(r.ID) || !machineCode.MatchString(r.RunID) || r.StartedAtMS <= 0 || r.DurationMS < 0 {
		return false
	}
	for _, value := range []string{r.TurnID, r.ErrorCode} {
		if value != "" && !machineCode.MatchString(value) {
			return false
		}
	}
	names := []string{r.Name}
	if m := r.Attempt; m != nil {
		names = append(names, m.TargetProvider, m.TargetModel, m.Provider, m.Model)
	}
	for _, name := range names {
		if RedactCredentials(name) != name {
			return false
		}
	}
	switch r.Stage {
	case "queue", "context", "tool", "confirmation", "delivery", "run":
		return r.Attempt == nil
	case "model":
		m := r.Attempt
		if m == nil || (m.FallbackReason != "" && !machineCode.MatchString(m.FallbackReason)) || (m.KeyID != "" && !keyAlias.MatchString(m.KeyID)) || m.Provider == "" || m.Model == "" || m.TargetProvider == "" || m.TargetModel == "" {
			return false
		}
		for _, v := range []*int{m.InputTokens, m.OutputTokens, m.ReasoningTokens, m.CacheReadTokens, m.CacheWriteTokens} {
			if v != nil && *v < 0 {
				return false
			}
		}
		return (m.FirstDeltaMS == nil || *m.FirstDeltaMS >= 0) && (m.CooldownMS == nil || *m.CooldownMS >= 0)
	}
	return false
}

var machineCode = regexp.MustCompile(`^[a-zA-Z0-9_.:-]+$`)
var keyAlias = regexp.MustCompile(`^key-[0-9]+$`)

// FilterExecution 在执行报告和管理审计写入前应用采集策略；混合快照和错误可能回显任一组正文。
func FilterExecution(r *execution.Report, s settings.ExecutionCapture) {
	if !s.Tools {
		r.Preview = ""
	}
	if b := r.Body; b != nil {
		if !s.Context {
			b.Context = ""
		}
		if !s.Response {
			b.Response, b.Reasoning, b.Candidate = "", "", ""
		}
		if !s.Tools {
			b.Arguments, b.Result, b.Delivery, b.Confirmed = "", "", "", ""
		}
		if !s.Context || !s.Response || !s.Tools {
			b.Request, b.Error = "", ""
		}
		if *b == (execution.Body{}) {
			r.Body = nil
			return
		}
		for _, field := range []*string{&b.Context, &b.Request, &b.Response, &b.Reasoning, &b.Candidate, &b.Confirmed, &b.Arguments, &b.Result, &b.Delivery, &b.Error} {
			*field = RedactCredentials(*field)
		}
	}
}
