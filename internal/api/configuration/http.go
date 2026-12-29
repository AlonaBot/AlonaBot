// Package configuration 通过 [HTTPHandler] 编辑配置、读取秘密与选项，通过 [RPCHandler] 接受插件自身的配置补丁。
package configuration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
	"golang.org/x/text/language"
)

// Register 注册配置读取、编辑、应用和秘密原值读取入口。
func (s *HTTPHandler) Register(mux *http.ServeMux) {
	s.configApplyRoutes(mux)
	s.secretRoutes(mux)

	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/config", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.Config.ReadConfig(r.Context(), r.PathValue("id"))
		response.RespondCached(w, r, result, err)
	})
	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/i18n", s.pluginTranslations)
	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/resources", s.pluginResources)

	mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/config/prune", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.Config.PruneConfig(r.Context(), r.PathValue("id"))
		response.Respond(w, result, err)
	})

	for _, method := range []string{"PUT", "PATCH"} {
		mux.HandleFunc(method+" "+httpapi.Prefix+"/plugins/{id}/config/pending", func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				BaseGeneration *string         `json:"base_generation"`
				BaseRevision   *uint64         `json:"base_revision"`
				Config         json.RawMessage `json:"config"`
				Patch          json.RawMessage `json:"patch"`
			}
			if err := response.Decode(r, &request); err != nil {
				response.Respond(w, nil, err)
				return
			}
			if request.BaseGeneration == nil {
				response.Respond(w, nil, problem.Invalid("base_generation is required"))
				return
			}

			raw := request.Config
			if method == "PATCH" {
				raw = request.Patch
			}
			result, err := s.Config.WriteConfig(r.Context(), r.PathValue("id"), request.BaseGeneration, raw, method == "PATCH", request.BaseRevision)
			response.Respond(w, result, err)
		})
	}

	mux.HandleFunc("DELETE "+httpapi.Prefix+"/plugins/{id}/config/pending", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		unlock := s.Locks.Lock(id)
		defer unlock()
		if s.Projection.CodeConfig(id) != nil {
			response.Respond(w, nil, apply.ErrCodeComponentConfig)
			return
		}
		_, err := s.Catalog.Installed(r.Context(), id)
		if err == nil {
			err = s.Config.Configurations().Discard(r.Context(), id)
		}
		response.Respond(w, struct{}{}, err)
	})

	mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/reload", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct{}{}, s.Config.Reload(r.Context(), r.PathValue("id"), false))
	})
	mux.HandleFunc("POST "+httpapi.Prefix+"/plugins/{id}/config/import", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.Config.WriteConfig(r.Context(), r.PathValue("id"), nil, nil, false, nil)
		response.Respond(w, result, err)
	})
}

// pluginTranslations 按请求语言返回单个组件的翻译。
func (s *HTTPHandler) pluginTranslations(w http.ResponseWriter, r *http.Request) {
	raw, err := s.readTranslations(r.Context(), r.PathValue("id"), r.Header.Get("Accept-Language"))
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	w.Header().Add("Vary", "Accept-Language")
	response.ServeCachedJSON(w, r, raw)
}

// readTranslations 在组件锁内读取同一版本的文案，静态 WebUI 也可独立提供翻译。
func (s *HTTPHandler) readTranslations(ctx context.Context, id, acceptLanguage string) ([]byte, error) {
	// 1. 开发组件沿用当前发布的内存资源，安装组件读取对应版本目录。
	unlock := s.Locks.Lock(id)
	defer unlock()
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return nil, err
	}
	_, files, err := s.Config.TranslationFiles(in)
	if err != nil {
		return nil, err
	}

	// 2. 同语种有多个候选时按文件名字典序选择。
	locales := make([]string, 0, len(files))
	for name := range files {
		locales = append(locales, strings.TrimSuffix(name, ".json"))
	}
	slices.Sort(locales)
	tags, _, _ := language.ParseAcceptLanguage(acceptLanguage)
	locale := response.MatchLocale(locales, tags)

	// 3. 先解码英文，再用选中语言逐键覆盖消息、整体替换配置译文。
	var text struct {
		Config   json.RawMessage   `json:"config"`
		Messages map[string]string `json:"messages"`
	}
	text.Config = json.RawMessage(`{}`)
	text.Messages = make(map[string]string)
	for _, tag := range slices.Compact([]string{"en-US", locale}) {
		name := tag + ".json"
		if content, ok := files[name]; ok {
			if err := json.Unmarshal(content, &text); err != nil {
				return nil, fmt.Errorf("read translations %s: %w", name, err)
			}
		}
	}
	return json.Marshal(struct {
		Locale   string            `json:"locale"`
		Config   json.RawMessage   `json:"config"`
		Messages map[string]string `json:"messages"`
	}{locale, text.Config, text.Messages})
}

// OptionRoutes 注册配置选项查询与解析，按字段声明选择选项源。
func (s *HTTPHandler) OptionRoutes(mux *http.ServeMux) {
	for _, method := range []string{"GET", "POST"} {
		suffix := ""
		if method == "POST" {
			suffix = "/resolve"
		}

		mux.HandleFunc(method+" "+httpapi.Prefix+"/plugins/{id}/config/options"+suffix, func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			if _, err := s.Catalog.Installed(r.Context(), id); err != nil {
				response.Respond(w, nil, err)
				return
			}

			path, q, err := s.optionQuery(r)
			if err != nil {
				response.Respond(w, nil, err)
				return
			}
			result, err := s.Options.Query(r.Context(), id, options.ConfigSchema, path, q)
			response.Respond(w, resolveOptionsPage(r, q, result), err)
		})

		mux.HandleFunc(method+" "+httpapi.Prefix+"/instances/{id}/options"+suffix, func(w http.ResponseWriter, r *http.Request) {
			id, _, err := s.InstanceEditor.InstanceConfigOwner(r.Context(), r.PathValue("id"))
			if err != nil {
				response.Respond(w, nil, err)
				return
			}

			path, q, err := s.optionQuery(r)
			if err != nil {
				response.Respond(w, nil, err)
				return
			}
			result, err := s.Options.Query(r.Context(), id, options.AdapterInstanceSchema, path, q)
			response.Respond(w, resolveOptionsPage(r, q, result), err)
		})

		mux.HandleFunc(method+" "+httpapi.Prefix+"/core/options/{source}"+suffix, func(w http.ResponseWriter, r *http.Request) {
			_, q, err := s.optionQuery(r)
			if err != nil {
				response.Respond(w, nil, err)
				return
			}

			filter := make(map[string]string)
			for key, values := range r.URL.Query() {
				if strings.HasPrefix(key, "filter[") && strings.HasSuffix(key, "]") {
					filter[strings.TrimSuffix(strings.TrimPrefix(key, "filter["), "]")] = values[0]
				}
			}

			result, err := s.Options.QueryBuiltin(r.Context(), r.PathValue("source"), filter, q)
			response.Respond(w, resolveOptionsPage(r, q, result), err)
		})
	}
}

// optionQuery 解析选项字段路径、搜索条件与语言偏好，支持 GET 查询和 POST 解析。
func (s *HTTPHandler) optionQuery(r *http.Request) (string, options.Query, error) {
	q := options.Query{Search: r.URL.Query().Get("q"), Locale: s.Settings.Settings().DefaultLocale}
	if tags, _, err := language.ParseAcceptLanguage(r.Header.Get("Accept-Language")); err == nil && len(tags) > 0 {
		q.Locale = tags[0].String()
	}
	path := r.URL.Query().Get("path")
	if r.Method == http.MethodPost {
		var request struct {
			Path   string   `json:"path"`
			Values []string `json:"values"`
		}
		if err := response.Decode(r, &request); err != nil {
			return "", q, err
		}
		path, q.Values = request.Path, request.Values
	}
	return path, q, nil
}

// resolveOptionsPage 保留空 resolve 的空集合语义；Service 的空 Values 默认表示列出。
func resolveOptionsPage(r *http.Request, q options.Query, page options.Page) options.Page {
	if r.Method == http.MethodPost && len(q.Values) == 0 {
		return options.Page{Options: []options.Option{}}
	}
	return page
}
