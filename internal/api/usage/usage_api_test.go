package usage_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/internal/api/usage"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	coreusage "github.com/AlonaBot/AlonaBot/internal/core/usage"
)

// TestUsageMonthlyBuckets 验证 GET /api/v1/usage 按需维度聚合、自然月分桶与参数校验。
func TestUsageMonthlyBuckets(t *testing.T) {
	dir := t.TempDir()
	store, err := state.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	token, err := auth.InitToken(t.Context(), store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	endpoints := http.NewServeMux()
	endpoints.HandleFunc("GET /api/v1/usage", (&usage.Handler{Service: &coreusage.Service{Store: store}}).Summary)
	handler := authentication.Require(endpoints)

	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	input100, output50 := 100, 50
	for i, at := range []time.Time{
		time.Date(2025, 12, 15, 10, 0, 0, 0, zone),
		time.Date(2026, 2, 10, 8, 30, 0, 0, zone),
		// 2026-03-08 发生夏令时跳变，三月首尾请求应落在同一个自然月桶内。
		time.Date(2026, 3, 2, 9, 0, 0, 0, zone),
		time.Date(2026, 3, 25, 22, 0, 0, 0, zone),
	} {
		if err := store.RecordUsage(t.Context(), state.ModelUsage{
			ID:          fmt.Sprintf("req-%d", i),
			InstanceID:  "tg-main",
			UserID:      "u-1",
			ChatID:      "c-1",
			PluginID:    "alonabot-agent",
			StartedAtMS: at.UnixMilli(),
			DurationMS:  420,
			Status:      "succeeded",
			Attempt: execution.Attempt{
				Provider:     "openai",
				Model:        "gpt-4.1",
				InputTokens:  &input100,
				OutputTokens: &output50,
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	from := time.Date(2025, 12, 1, 0, 0, 0, 0, zone).UnixMilli()
	to := time.Date(2026, 4, 1, 0, 0, 0, 0, zone).UnixMilli()

	// 1. 按自然月统计 2025-12 至 2026-03 并只请求 model 维度，校验空月、跨夏令时与按需分组。
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/usage?from=%d&to=%d&bucket=month&timezone=America/New_York&group_by=model", from, to), nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("month usage: %d %s", rec.Code, rec.Body.String())
	}
	var result coreusage.Result
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Totals.Requests != 4 {
		t.Fatalf("totals requests = %d, want 4", result.Totals.Requests)
	}
	if len(result.Trend) != 4 {
		t.Fatalf("trend buckets = %d, want 4", len(result.Trend))
	}
	if len(result.Groups) != 1 || len(result.Groups[coreusage.DimensionModel]) != 1 || result.Groups[coreusage.DimensionModel][0].Model != "gpt-4.1" {
		t.Fatalf("groups = %+v, want only model gpt-4.1", result.Groups)
	}
	wantCounts := []int64{1, 0, 1, 2}
	for i, want := range wantCounts {
		if got := result.Trend[i].Requests; got != want {
			t.Fatalf("bucket[%d] (%s..%s) requests = %d, want %d",
				i,
				time.UnixMilli(result.Trend[i].FromMS).In(zone).Format(time.RFC3339),
				time.UnixMilli(result.Trend[i].ToMS).In(zone).Format(time.RFC3339),
				got, want,
			)
		}
	}
	if got := time.UnixMilli(result.Trend[3].ToMS).In(zone); !got.Equal(time.Date(2026, 4, 1, 0, 0, 0, 0, zone)) {
		t.Fatalf("march bucket end = %s, want 2026-04-01 00:00 EDT", got.Format(time.RFC3339))
	}

	// 2. 不传 bucket 与 group_by 时只返回 totals，省略 trend 与 groups。
	totalsReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/usage?from=%d&to=%d", from, to), nil)
	totalsReq.Header.Set("Authorization", "Bearer "+token)
	totalsRec := httptest.NewRecorder()
	handler.ServeHTTP(totalsRec, totalsReq)
	if totalsRec.Code != http.StatusOK {
		t.Fatalf("totals-only usage: %d %s", totalsRec.Code, totalsRec.Body.String())
	}
	var totalsOnly coreusage.Result
	if err := json.Unmarshal(totalsRec.Body.Bytes(), &totalsOnly); err != nil {
		t.Fatal(err)
	}
	if totalsOnly.Totals.Requests != 4 || len(totalsOnly.Trend) != 0 || len(totalsOnly.Groups) != 0 {
		t.Fatalf("unexpected totals-only result: %+v", totalsOnly)
	}

	// 3. 非法粒度或非法 group_by 维度返回 400。
	for _, query := range []string{
		fmt.Sprintf("/api/v1/usage?from=%d&to=%d&bucket=year", from, to),
		fmt.Sprintf("/api/v1/usage?from=%d&to=%d&group_by=model,unknown", from, to),
	} {
		bad := httptest.NewRequest(http.MethodGet, query, nil)
		bad.Header.Set("Authorization", "Bearer "+token)
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, bad)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400", query, badRec.Code)
		}
	}
}
