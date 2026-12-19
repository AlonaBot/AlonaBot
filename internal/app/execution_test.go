package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// TestExecutionCaptureIsolation 验证单独关闭一组时，快照和错误都无法绕过采集策略。
func TestExecutionCaptureIsolation(t *testing.T) {
	for _, tc := range []struct {
		capture          settings.ExecutionCapture
		hidden, retained string
	}{
		{settings.ExecutionCapture{Response: true, Tools: true}, "private-input", "private-output"},
		{settings.ExecutionCapture{Context: true, Tools: true}, "private-output", "private-tool"},
		{settings.ExecutionCapture{Context: true, Response: true}, "private-tool", "private-input"},
	} {
		const snapshot = `{"context":"private-input","response":"private-output","arguments":"private-tool","headers":{"Authorization":"Bearer private-secret"},"nested":[{"media_ref":"private-secret"}]}`
		r := execution.Report{Status: "failed", Body: &execution.Body{Context: "private-input", Response: "private-output", Arguments: "private-tool", Request: snapshot, Error: snapshot, Result: `{"output":"private-tool","x-auth-token":"private-secret"}`, Reasoning: "private-output", Delivery: "https://example.org/image?sig=private-secret"}, Preview: "AQ=="}
		diagnostics.FilterExecution(&r, tc.capture)
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		got := string(raw)
		if strings.Contains(got, tc.hidden) || strings.Contains(got, "private-secret") || !strings.Contains(got, tc.retained) || (!tc.capture.Tools && r.Preview != "") {
			t.Fatal(got)
		}
	}
}
