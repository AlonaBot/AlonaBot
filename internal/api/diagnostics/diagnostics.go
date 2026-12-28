// Package diagnostics 提供诊断包的管理入口。
package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// Download 在校验管理请求后生成诊断归档，并通过下载响应交付。
func (s *Handler) Download(w http.ResponseWriter, r *http.Request) {
	// 1. 在生成文件之前校验参数；省略的字段使用 API 规定的缺省值。
	request := struct {
		Since      string `json:"since"`
		Logs       bool   `json:"logs"`
		Settings   bool   `json:"settings"`
		Components bool   `json:"components"`
		Redact     bool   `json:"redact"`
	}{"24h", true, true, true, true}
	if err := response.Decode(r, &request); err != nil {
		response.Respond(w, nil, err)
		return
	}
	since, err := time.ParseDuration(request.Since)
	if err != nil {
		response.Respond(w, nil, problem.Invalid("invalid since: "+err.Error()))
		return
	}
	if since <= 0 {
		response.Respond(w, nil, problem.Invalid("since must be a positive duration"))
		return
	}
	if !request.Logs && !request.Settings && !request.Components {
		response.Respond(w, nil, problem.Invalid("select at least one diagnostic group"))
		return
	}
	version, _, _ := s.CoreInfo()
	source := diagnostics.Running{
		Directory: diagnostics.Directory{DataDir: filepath.Dir(s.PackageDir), Version: version},
		Store:     s.Store.Component,
		State:     s.Projection.State,
		Schema: func(ctx context.Context, id string, instance bool) ([]byte, error) {
			if instance {
				schema, err := s.Projection.InstanceSchema(ctx, id)
				if err != nil {
					return nil, err
				}
				return schema.Canonical(), nil
			}
			return s.Config.Schema(ctx, id)
		},
	}

	// 2. 完整生成临时归档后才发送响应，生成错误仍返回标准 JSON 错误。
	f, err := os.CreateTemp("", "alonabot-diagnostics-*.zip")
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	defer func() {
		if err := errors.Join(f.Close(), os.Remove(f.Name())); err != nil {
			slog.Error(fmt.Sprintf("Failed to clean up the diagnostic archive: %v", err), "error", err)
		}
	}()
	opts := diagnostics.Options{Since: since, Logs: request.Logs, Settings: request.Settings, Components: request.Components, Redact: request.Redact}
	if err := diagnostics.Write(r.Context(), f, source, opts); err != nil {
		response.Respond(w, nil, err)
		return
	}
	name := "alonabot-diagnostics-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, time.Time{}, f)
}
