package usage

import (
	"errors"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// TestUserUsageIsolation 验证本人用量按实例和用户隔离，任一身份缺失时拒绝查询。
func TestUserUsageIsolation(t *testing.T) {
	store, err := state.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	rows := []state.ModelUsage{{ID: "a", InstanceID: "one", UserID: "1"}, {ID: "b", InstanceID: "one", UserID: "2"}, {ID: "c", InstanceID: "two", UserID: "1"}}
	for _, row := range rows {
		row.Model = row.ID
		if err := store.RecordUsage(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	service := &Service{Store: store}
	request := execution.UsageRequest{ToMS: 1}
	for _, row := range rows {
		got, err := service.UserUsage(t.Context(), row.InstanceID, row.UserID, request)
		if err != nil || got.Requests != 1 || len(got.Models) != 1 || got.Models[0].Model != row.ID {
			t.Fatalf("%s: %+v, %v", row.ID, got, err)
		}
	}
	for _, id := range [][2]string{{"one", ""}, {"", "1"}, {"", ""}} {
		if _, err := service.UserUsage(t.Context(), id[0], id[1], request); !errors.Is(err, ErrUserIdentity) {
			t.Fatalf("%v: %v", id, err)
		}
	}
}
