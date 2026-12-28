package response

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
)

// RespondTask 以 202 返回新任务的 ID。
func RespondTask(w http.ResponseWriter, id string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	if err := json.NewEncoder(w).Encode(struct {
		TaskID string `json:"task_id"`
	}{id}); err != nil {
		slog.Error(fmt.Sprintf("Failed to write the management response: %v", err), "error", err)
	}
}
