package manage

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/adminapi"
)

type jobSummary struct {
	ID        string     `json:"job_id"`
	Trigger   string     `json:"trigger"`
	Paused    bool       `json:"paused"`
	LastRunAt *time.Time `json:"last_run_at,omitempty"`
	NextRunAt *time.Time `json:"next_run_at,omitempty"`
}

// jobRoutes 注册已安装组件的任务列表查询。
func (s *Service) jobRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/jobs", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, err := s.installed(r.Context(), id); err != nil {
			respond(w, nil, err)
			return
		}
		result := make([]jobSummary, 0)
		for _, job := range s.opt.Scheduler.Jobs(id) {
			item := jobSummary{ID: job.ID, Trigger: job.Trigger, Paused: job.Paused}
			if !job.LastRunAt.IsZero() {
				item.LastRunAt = &job.LastRunAt
			}
			if !job.NextRunAt.IsZero() {
				item.NextRunAt = &job.NextRunAt
			}
			result = append(result, item)
		}
		respond(w, struct {
			Jobs []jobSummary `json:"jobs"`
		}{result}, nil)
	})
}

// setJobPaused 在路径规范化前读取不透明 job_id；Require 已完成认证和 CSRF 检查。
func (s *Service) setJobPaused(w http.ResponseWriter, r *http.Request, path string) bool {
	if r.Method != http.MethodPost {
		return false
	}
	parts := strings.Split(path, "/")
	if len(parts) != 4 || parts[1] != "jobs" || (parts[3] != "pause" && parts[3] != "resume") {
		return false
	}
	id, err := url.PathUnescape(parts[0])
	if err != nil {
		respond(w, nil, invalid("invalid plugin path"))
		return true
	}
	jobID, err := url.PathUnescape(parts[2])
	if err != nil {
		respond(w, nil, invalid("invalid job path"))
		return true
	}
	unlock := s.lock(id)
	defer unlock()
	if _, err := s.installed(r.Context(), id); err != nil {
		respond(w, nil, err)
		return true
	}
	respond(w, struct{}{}, s.opt.Scheduler.SetJobPaused(r.Context(), id, jobID, parts[3] == "pause"))
	return true
}
