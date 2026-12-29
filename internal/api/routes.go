// Package api 组合各业务的 HTTP 入口。插件 RPC 由宿主独立注册。
package api

import (
	"net/http"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	accessapi "github.com/AlonaBot/AlonaBot/internal/api/access"
	buildapi "github.com/AlonaBot/AlonaBot/internal/api/build"
	"github.com/AlonaBot/AlonaBot/internal/api/changelog"
	chatapi "github.com/AlonaBot/AlonaBot/internal/api/chats"
	"github.com/AlonaBot/AlonaBot/internal/api/configuration"
	dataapi "github.com/AlonaBot/AlonaBot/internal/api/data"
	debugapihttp "github.com/AlonaBot/AlonaBot/internal/api/debug"
	diagnosticapi "github.com/AlonaBot/AlonaBot/internal/api/diagnostics"
	instanceapi "github.com/AlonaBot/AlonaBot/internal/api/instances"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	jobapi "github.com/AlonaBot/AlonaBot/internal/api/jobs"
	liveapi "github.com/AlonaBot/AlonaBot/internal/api/live"
	logapi "github.com/AlonaBot/AlonaBot/internal/api/logs"
	packageapi "github.com/AlonaBot/AlonaBot/internal/api/packages"
	"github.com/AlonaBot/AlonaBot/internal/api/preferences"
	profileapi "github.com/AlonaBot/AlonaBot/internal/api/profiles"
	systemapi "github.com/AlonaBot/AlonaBot/internal/api/system"
	taskapi "github.com/AlonaBot/AlonaBot/internal/api/tasks"
	toolapi "github.com/AlonaBot/AlonaBot/internal/api/tools"
	usageapi "github.com/AlonaBot/AlonaBot/internal/api/usage"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	components "github.com/AlonaBot/AlonaBot/internal/core/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// Handler 认证管理请求，并为沙箱静态资源核对签发地址的管理会话。
func (s *Routes) Handler(authentication *auth.Auth) http.Handler {
	// 1. 在同一 ServeMux 中注册管理路由和未匹配时的响应。
	mux := http.NewServeMux()
	s.Configuration.Register(mux)
	s.Configuration.SecretRoutes(mux, authentication)
	s.Debug.Register(mux)
	s.Access.RegisterAccess(mux)
	s.Access.RegisterPolicies(mux)
	s.Configuration.OptionRoutes(mux)
	s.ToolPolicies.Register(mux)
	s.Preferences.Register(mux)
	s.Packages.SleepRoutes(mux)
	s.Instances.Register(mux)
	s.Chats.RegisterConversations(mux)
	s.Logs.Register(mux)
	s.Logs.RegisterTrace(mux)
	mux.HandleFunc("GET "+httpapi.Prefix+"/usage", s.Usage.Summary)
	s.Jobs.Register(mux)
	s.Data.Register(mux)
	s.Tasks.Register(mux)
	s.Live.Register(mux)
	s.Build.Register(mux)
	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/generations", s.Packages.Generations)
	mux.HandleFunc("GET "+httpapi.Prefix+"/instances", s.Instances.ListInstances)
	mux.HandleFunc("GET "+httpapi.Prefix+"/chats", s.Chats.List)
	mux.HandleFunc("DELETE "+httpapi.Prefix+"/chats", s.Chats.DeleteChat)
	s.Profiles.Register(mux)
	mux.HandleFunc("POST "+httpapi.Prefix+"/diagnostics", s.Diagnostics.Download)
	mux.HandleFunc("GET "+httpapi.Prefix+"/core", s.System.Info)
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/telemetry", s.System.TelemetryReport)
	s.System.RegisterLifecycle(mux)
	s.System.RegisterStorage(mux)
	mux.HandleFunc("GET "+httpapi.Prefix+"/core/changelog", s.Changelog.Core)
	mux.HandleFunc("GET "+httpapi.Prefix+"/packages/{id}/changelog", s.Changelog.Package)
	mux.HandleFunc("GET "+httpapi.Prefix+"/packages/{id}/icon", s.Packages.Icon)
	mux.HandleFunc("GET "+httpapi.Prefix+"/packages/{id}/examples/{path...}", s.Packages.Example)
	s.Packages.Register(mux, authentication)
	s.Access.RegisterAdmins(mux)
	s.Access.RegisterDenies(mux)
	s.Instances.RegisterLifecycle(mux)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "management endpoint not found"})
	})

	// 2. 统一认证后派发请求。依赖原始路径的入口先接管，其余请求通过路径校验后再交给 ServeMux。
	adminHandler := authentication.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path, ok := strings.CutPrefix(r.URL.EscapedPath(), httpapi.Prefix+"/plugins/"); ok {
			if s.Data.DataKVRequest(w, r, path) || s.Chats.DeleteConversation(w, r, path) || s.Jobs.SetJobPaused(w, r, path) {
				return
			}
		}

		// ServeMux 会清理路径并重定向；在此之前拒绝原始的越界或非规范路径。
		if !packageapi.ValidStaticPath(strings.TrimPrefix(r.URL.Path, "/")) {
			response.Respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "management endpoint not found"})
			return
		}
		mux.ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, components.PagePrefix) {
			s.Packages.ServePage(w, r, authentication)
			return
		}
		adminHandler.ServeHTTP(w, r)
	})
}

// Routes 汇集 HTTP 处理器，页面签发与管理员认证各自校验请求。
type Routes struct {
	Access        *accessapi.Handler
	Build         *buildapi.Handler
	Changelog     *changelog.Handler
	Chats         *chatapi.Handler
	Configuration *configuration.HTTPHandler
	Data          *dataapi.Handler
	Debug         *debugapihttp.Handler
	Diagnostics   *diagnosticapi.Handler
	Instances     *instanceapi.Handler
	Jobs          *jobapi.Handler
	Live          *liveapi.Handler
	Logs          *logapi.Handler
	Packages      *packageapi.HTTPHandler
	Preferences   *preferences.Handler
	Profiles      *profileapi.HTTPHandler
	System        *systemapi.Handler
	Tasks         *taskapi.Handler
	ToolPolicies  *toolapi.Handler
	Usage         *usageapi.Handler
}
