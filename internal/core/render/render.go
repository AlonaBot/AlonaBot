// Package render 管理 HTML 渲染服务的连接设置，并检查服务状态与试渲染结果。
package render

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

const (
	// healthPath 是渲染服务公开的健康检查路径。
	healthPath = "/healthz"
	// requestPath 是渲染服务的图片请求路径。
	requestPath = "/v1/render"
	// restrictedCapability 是健康检查声明的受限渲染能力。
	restrictedCapability = "restricted"
	// redacted 替换错误正文中的凭据原文。
	redacted = "[REDACTED]"

	statusReady                 = "ready"
	statusDisabled              = "disabled"
	statusUnconfigured          = "unconfigured"
	statusRestrictedUnsupported = "restricted_unsupported"
	statusUnavailable           = "unavailable"

	stageConfig     = "config"
	stageConnect    = "connect"
	stageHealth     = "health"
	stageResponse   = "response"
	stageCapability = "capability"
	stageAuth       = "auth"
	stageInput      = "input"
	stageRender     = "render"
	stageRequest    = "request"

	widthHeader    = "X-Render-Width"
	heightHeader   = "X-Render-Height"
	engineHeader   = "X-Render-Engine"
	durationHeader = "X-Render-Duration"

	chromium = "chromium"
	sample   = `{"engine":"` + chromium + `","restricted":true,"options":{"selector":"article"},
 "html":"<article style='width:360px;padding:24px;background:#0f172a;color:#f8fafc;font:18px sans-serif'><svg width='24' height='24'><circle cx='12' cy='12' r='10' fill='#38bdf8'/></svg> Restricted rendering</article>"}`
)

// Service 读写渲染设置，并用当前保存的地址和令牌访问渲染服务。
type Service struct {
	HTTPClient *http.Client
	Settings   *settings.File
}

// Config 表示渲染服务的开关、地址与令牌设置状态。
type Config struct {
	Enabled  bool            `json:"enabled"`
	Endpoint string          `json:"endpoint"`
	Token    map[string]bool `json:"token"`
}

// Health 表示渲染服务 /healthz 的响应结构。
type Health struct {
	Version      string                  `json:"version"`
	Capabilities []string                `json:"capabilities"`
	Engines      map[string]EngineStatus `json:"engines"`
}

// EngineStatus 保留渲染服务报告的单个引擎状态。
type EngineStatus struct {
	State       string `json:"state"`
	Concurrency int    `json:"concurrency"`
	Error       string `json:"error,omitempty"`
}

// State 表示渲染服务当前可用性与探测状态。
type State struct {
	Status     string  `json:"status"`
	Enabled    bool    `json:"enabled"`
	Endpoint   string  `json:"endpoint"`
	Configured bool    `json:"configured"`
	Service    *Health `json:"service,omitempty"`
	ErrorStage string  `json:"error_stage,omitempty"`
	Error      string  `json:"error,omitempty"`
}

// TestImage 表示试渲染成功返回的预览图。
type TestImage struct {
	MediaType  string `json:"media_type"`
	DataBase64 string `json:"data_base64"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
}

// TestResult 表示试渲染的结果或带阶段的失败说明。
type TestResult struct {
	OK         bool       `json:"ok"`
	Image      *TestImage `json:"image,omitempty"`
	DurationMS *int64     `json:"duration_ms,omitempty"`
	Engine     string     `json:"engine,omitempty"`
	ErrorStage string     `json:"error_stage,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// Config 读取当前的渲染开关、地址与令牌设置状态。
func (s *Service) Config() Config {
	enabled, endpoint, token := s.Settings.RenderSettings()
	return Config{Enabled: enabled, Endpoint: endpoint, Token: apply.SecretState(token)}
}

// Update 保存指定的渲染设置，省略 token 时保留，显式 null 时删除，关闭开关保留地址和令牌。
func (s *Service) Update(enabled *bool, endpoint *string, rawToken json.RawMessage) error {
	// 1. 校验本次提供的环境变量引用和运行地址。
	if endpoint != nil {
		expanded, err := configenv.Expand(*endpoint)
		if err != nil {
			return err
		}
		if err := settings.ValidateRenderEndpoint(expanded.(string)); err != nil {
			return problem.Invalid(err.Error())
		}
	}
	var token *string
	if rawToken != nil {
		if err := json.Unmarshal(rawToken, &token); err != nil {
			return problem.Invalid("render.token must be a string or null")
		}
		if token != nil {
			if _, err := configenv.Expand(*token); err != nil {
				return err
			}
		}
	}

	// 2. 通过设置发布路径持久化原文，下一次渲染即可读取。
	return s.Settings.Update(func(doc *settings.Document) error {
		if err := doc.SetRenderEnabled(enabled); err != nil {
			return err
		}
		if endpoint != nil {
			if err := doc.Set([]string{"render", "endpoint"}, *endpoint); err != nil {
				return err
			}
		}
		if rawToken != nil {
			key := []string{"render", "token"}
			if token == nil {
				return doc.Delete(key)
			}
			return doc.Set(key, *token)
		}
		return nil
	})
}

// Status 读取当前渲染配置并查询渲染服务健康状态，停用或未配置时不访问服务。
func (s *Service) Status(ctx context.Context) State {
	enabled, endpoint, token := s.Settings.RenderSettings()
	state := State{Enabled: enabled, Endpoint: endpoint, Configured: endpoint != ""}
	switch {
	case !enabled:
		state.Status = statusDisabled
		return state
	case endpoint == "":
		state.Status = statusUnconfigured
		return state
	}

	health, stage, err := fetchHealth(ctx, s.httpClient(), endpoint)
	if err != nil {
		state.Status = statusUnavailable
		state.ErrorStage = stage
		state.Error = redactError(err.Error(), token)
		return state
	}
	for name, engine := range health.Engines {
		engine.Error = redactError(engine.Error, token)
		health.Engines[name] = engine
	}
	state.Service = health
	if !slices.Contains(health.Capabilities, restrictedCapability) {
		state.Status = statusRestrictedUnsupported
		return state
	}
	state.Status = statusReady
	return state
}

// Test 使用当前保存的地址和令牌执行一次受限渲染并返回预览图、耗时或带阶段的错误。
func (s *Service) Test(ctx context.Context) TestResult {
	enabled, endpoint, token := s.Settings.RenderSettings()
	if !enabled {
		return TestResult{ErrorStage: stageConfig, Error: "rendering is disabled"}
	}
	if endpoint == "" {
		return TestResult{ErrorStage: stageConfig, Error: "render.endpoint is not configured"}
	}

	// 1. 先查询服务能力，缺失受限渲染的后端在提交真实文档前返回明确阶段。
	client := s.httpClient()
	health, stage, err := fetchHealth(ctx, client, endpoint)
	if err != nil {
		return TestResult{ErrorStage: stage, Error: redactError(err.Error(), token)}
	}
	if !slices.Contains(health.Capabilities, restrictedCapability) {
		return TestResult{ErrorStage: stageCapability, Error: "render service does not support restricted rendering"}
	}

	// 2. 提交内置受限文档并读取服务返回的图片与元数据。
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL(endpoint, requestPath), strings.NewReader(sample))
	if err != nil {
		return TestResult{ErrorStage: stageRequest, Error: redactError(err.Error(), token)}
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return TestResult{ErrorStage: stageConnect, Error: redactError(err.Error(), token)}
	}
	data, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return TestResult{ErrorStage: stageResponse, Error: redactError(err.Error(), token)}
	}
	if response.StatusCode != http.StatusOK {
		stage := stageRender
		switch response.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			stage = stageAuth
		case http.StatusBadRequest:
			stage = stageInput
		}
		message := fmt.Sprintf("render service returned HTTP %d: %s", response.StatusCode, errorText(data))
		return TestResult{ErrorStage: stage, Error: redactError(message, token)}
	}

	// 3. 核对成功响应的元数据头，缺失或无效时作为响应阶段错误返回。
	return successResult(response, data, token)
}

// successResult 完整解码 PNG，核对响应头尺寸和耗时后返回预览。
func successResult(response *http.Response, data []byte, token string) TestResult {
	fail := func(err error) TestResult {
		return TestResult{ErrorStage: stageResponse, Error: redactError(err.Error(), token)}
	}
	if response.Header.Get(engineHeader) != chromium {
		return fail(errors.New("expected a Chromium preview"))
	}
	preview, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return fail(fmt.Errorf("decode render preview: %w", err))
	}
	size := preview.Bounds().Size()
	for _, dimension := range []struct {
		header string
		pixels int
	}{{widthHeader, size.X}, {heightHeader, size.Y}} {
		raw := response.Header.Get(dimension.header)
		if value, err := strconv.Atoi(raw); err != nil || value != dimension.pixels {
			return fail(fmt.Errorf("invalid %s %q: expected %d", dimension.header, raw, dimension.pixels))
		}
	}
	elapsed, err := time.ParseDuration(response.Header.Get(durationHeader))
	if err != nil || elapsed < 0 {
		return fail(fmt.Errorf("invalid render duration header %q", response.Header.Get(durationHeader)))
	}
	return TestResult{
		OK: true,
		Image: &TestImage{
			MediaType:  "image/png",
			DataBase64: base64.StdEncoding.EncodeToString(data),
			Width:      size.X,
			Height:     size.Y,
		},
		DurationMS: new(elapsed.Milliseconds()),
		Engine:     response.Header.Get(engineHeader),
	}
}

// httpClient 复用管理服务出站传输，不继承 GitHub 下载的重定向限制。
func (s *Service) httpClient() *http.Client {
	return &http.Client{Transport: s.HTTPClient.Transport}
}

// endpointURL 拼接渲染服务基址与固定路径。
func endpointURL(endpoint, path string) string {
	return strings.TrimRight(endpoint, "/") + path
}

// fetchHealth 请求渲染服务健康检查并解析版本、能力与引擎状态。
func fetchHealth(ctx context.Context, client *http.Client, endpoint string) (*Health, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpointURL(endpoint, healthPath), nil)
	if err != nil {
		return nil, stageConfig, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, stageConnect, err
	}
	data, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, stageResponse, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, stageHealth, fmt.Errorf("render service health check returned HTTP %d: %s", response.StatusCode, errorText(data))
	}
	var health *Health
	if err := json.Unmarshal(data, &health); err != nil {
		return nil, stageResponse, fmt.Errorf("decode render service health: %w", err)
	}
	if health == nil {
		return nil, stageResponse, errors.New("render service health is null")
	}
	return health, "", nil
}

// errorText 读取 htmlrender 的错误文本。其他 JSON 重新编码，使令牌只剩一种转义形式供脱敏匹配；非 JSON 保留原文。
func errorText(data []byte) string {
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &body) == nil && body.Error != "" {
		return body.Error
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var other any
	if json.Valid(data) && decoder.Decode(&other) == nil {
		if normalized, err := json.Marshal(other); err == nil {
			return string(normalized)
		}
	}
	return strings.TrimSpace(string(data))
}

// redactError 隐藏错误正文中的当前令牌并应用诊断脱敏规则。
func redactError(message, token string) string {
	if token != "" {
		encoded, _ := json.Marshal(token) // 字符串始终可编码，去掉外层引号后匹配损坏正文中的转义值。
		message = strings.ReplaceAll(message, string(encoded[1:len(encoded)-1]), redacted)
		message = strings.ReplaceAll(message, token, redacted)
	}
	return diagnostics.RedactText(diagnostics.OmitURLQueries(message))
}
