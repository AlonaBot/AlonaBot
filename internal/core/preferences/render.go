package preferences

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
	// renderHealthPath 是渲染服务公开的健康检查路径。
	renderHealthPath = "/healthz"
	// renderRequestPath 是渲染服务的图片请求路径。
	renderRequestPath = "/v1/render"
	// renderRestrictedCapability 是健康检查声明的受限渲染能力。
	renderRestrictedCapability = "restricted"
	// renderRedacted 替换错误正文中的凭据原文。
	renderRedacted = "[REDACTED]"

	renderStatusReady                 = "ready"
	renderStatusDisabled              = "disabled"
	renderStatusUnconfigured          = "unconfigured"
	renderStatusRestrictedUnsupported = "restricted_unsupported"
	renderStatusUnavailable           = "unavailable"

	renderStageConfig     = "config"
	renderStageConnect    = "connect"
	renderStageHealth     = "health"
	renderStageResponse   = "response"
	renderStageCapability = "capability"
	renderStageAuth       = "auth"
	renderStageInput      = "input"
	renderStageRender     = "render"
	renderStageRequest    = "request"

	renderWidthHeader    = "X-Render-Width"
	renderHeightHeader   = "X-Render-Height"
	renderEngineHeader   = "X-Render-Engine"
	renderDurationHeader = "X-Render-Duration"

	renderChromium = "chromium"
	renderSample   = `{"engine":"` + renderChromium + `","restricted":true,"options":{"selector":"article"},
 "html":"<article style='width:360px;padding:24px;background:#0f172a;color:#f8fafc;font:18px sans-serif'><svg width='24' height='24'><circle cx='12' cy='12' r='10' fill='#38bdf8'/></svg> Restricted rendering</article>"}`
)

// RenderConfig 表示渲染服务的开关、地址与令牌设置状态。
type RenderConfig struct {
	Enabled  bool            `json:"enabled"`
	Endpoint string          `json:"endpoint"`
	Token    map[string]bool `json:"token"`
}

// RenderHealth 表示渲染服务 /healthz 的响应结构。
type RenderHealth struct {
	Version      string                        `json:"version"`
	Capabilities []string                      `json:"capabilities"`
	Engines      map[string]RenderEngineStatus `json:"engines"`
}

// RenderEngineStatus 保留渲染服务报告的单个引擎状态。
type RenderEngineStatus struct {
	State       string `json:"state"`
	Concurrency int    `json:"concurrency"`
	Error       string `json:"error,omitempty"`
}

// RenderServiceState 表示渲染服务当前可用性与探测状态。
type RenderServiceState struct {
	Status     string        `json:"status"`
	Enabled    bool          `json:"enabled"`
	Endpoint   string        `json:"endpoint"`
	Configured bool          `json:"configured"`
	Service    *RenderHealth `json:"service,omitempty"`
	ErrorStage string        `json:"error_stage,omitempty"`
	Error      string        `json:"error,omitempty"`
}

// RenderTestImage 表示试渲染成功返回的预览图。
type RenderTestImage struct {
	MediaType  string `json:"media_type"`
	DataBase64 string `json:"data_base64"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
}

// RenderTestResult 表示试渲染的结果或带阶段的失败说明。
type RenderTestResult struct {
	OK         bool             `json:"ok"`
	Image      *RenderTestImage `json:"image,omitempty"`
	DurationMS *int64           `json:"duration_ms,omitempty"`
	Engine     string           `json:"engine,omitempty"`
	ErrorStage string           `json:"error_stage,omitempty"`
	Error      string           `json:"error,omitempty"`
}

// RenderConfig 读取当前的渲染开关、地址与令牌设置状态。
func (s *Service) RenderConfig() RenderConfig {
	enabled, endpoint, token := s.Settings.RenderSettings()
	return RenderConfig{Enabled: enabled, Endpoint: endpoint, Token: apply.SecretState(token)}
}

// UpdateRender 保存指定的渲染设置，省略 token 时保留，显式 null 时删除，关闭开关保留地址和令牌。
func (s *Service) UpdateRender(enabled *bool, endpoint *string, rawToken json.RawMessage) error {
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

// RenderStatus 读取当前渲染配置并查询渲染服务健康状态，停用或未配置时不访问服务。
func (s *Service) RenderStatus(ctx context.Context) RenderServiceState {
	enabled, endpoint, token := s.Settings.RenderSettings()
	state := RenderServiceState{Enabled: enabled, Endpoint: endpoint, Configured: endpoint != ""}
	switch {
	case !enabled:
		state.Status = renderStatusDisabled
		return state
	case endpoint == "":
		state.Status = renderStatusUnconfigured
		return state
	}

	health, stage, err := fetchRenderHealth(ctx, s.renderHTTPClient(), endpoint)
	if err != nil {
		state.Status = renderStatusUnavailable
		state.ErrorStage = stage
		state.Error = redactRenderError(err.Error(), token)
		return state
	}
	for name, engine := range health.Engines {
		engine.Error = redactRenderError(engine.Error, token)
		health.Engines[name] = engine
	}
	state.Service = health
	if !slices.Contains(health.Capabilities, renderRestrictedCapability) {
		state.Status = renderStatusRestrictedUnsupported
		return state
	}
	state.Status = renderStatusReady
	return state
}

// TestRender 使用当前保存的地址和令牌执行一次受限渲染并返回预览图、耗时或带阶段的错误。
func (s *Service) TestRender(ctx context.Context) RenderTestResult {
	enabled, endpoint, token := s.Settings.RenderSettings()
	if !enabled {
		return RenderTestResult{ErrorStage: renderStageConfig, Error: "rendering is disabled"}
	}
	if endpoint == "" {
		return RenderTestResult{ErrorStage: renderStageConfig, Error: "render.endpoint is not configured"}
	}

	// 1. 先查询服务能力，缺失受限渲染的后端在提交真实文档前返回明确阶段。
	client := s.renderHTTPClient()
	health, stage, err := fetchRenderHealth(ctx, client, endpoint)
	if err != nil {
		return RenderTestResult{ErrorStage: stage, Error: redactRenderError(err.Error(), token)}
	}
	if !slices.Contains(health.Capabilities, renderRestrictedCapability) {
		return RenderTestResult{ErrorStage: renderStageCapability, Error: "render service does not support restricted rendering"}
	}

	// 2. 提交内置受限文档并读取服务返回的图片与元数据。
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, renderEndpointURL(endpoint, renderRequestPath), strings.NewReader(renderSample))
	if err != nil {
		return RenderTestResult{ErrorStage: renderStageRequest, Error: redactRenderError(err.Error(), token)}
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return RenderTestResult{ErrorStage: renderStageConnect, Error: redactRenderError(err.Error(), token)}
	}
	data, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return RenderTestResult{ErrorStage: renderStageResponse, Error: redactRenderError(err.Error(), token)}
	}
	if response.StatusCode != http.StatusOK {
		stage := renderStageRender
		switch response.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			stage = renderStageAuth
		case http.StatusBadRequest:
			stage = renderStageInput
		}
		message := fmt.Sprintf("render service returned HTTP %d: %s", response.StatusCode, renderErrorText(data))
		return RenderTestResult{ErrorStage: stage, Error: redactRenderError(message, token)}
	}

	// 3. 核对成功响应的元数据头，缺失或无效时作为响应阶段错误返回。
	return renderSuccessResult(response, data, token)
}

// renderSuccessResult 完整解码 PNG，核对响应头尺寸和耗时后返回预览。
func renderSuccessResult(response *http.Response, data []byte, token string) RenderTestResult {
	fail := func(err error) RenderTestResult {
		return RenderTestResult{ErrorStage: renderStageResponse, Error: redactRenderError(err.Error(), token)}
	}
	if response.Header.Get(renderEngineHeader) != renderChromium {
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
	}{{renderWidthHeader, size.X}, {renderHeightHeader, size.Y}} {
		raw := response.Header.Get(dimension.header)
		if value, err := strconv.Atoi(raw); err != nil || value != dimension.pixels {
			return fail(fmt.Errorf("invalid %s %q: expected %d", dimension.header, raw, dimension.pixels))
		}
	}
	elapsed, err := time.ParseDuration(response.Header.Get(renderDurationHeader))
	if err != nil || elapsed < 0 {
		return fail(fmt.Errorf("invalid render duration header %q", response.Header.Get(renderDurationHeader)))
	}
	return RenderTestResult{
		OK: true,
		Image: &RenderTestImage{
			MediaType:  "image/png",
			DataBase64: base64.StdEncoding.EncodeToString(data),
			Width:      size.X,
			Height:     size.Y,
		},
		DurationMS: new(elapsed.Milliseconds()),
		Engine:     response.Header.Get(renderEngineHeader),
	}
}

// renderHTTPClient 复用管理服务出站传输，不继承 GitHub 下载的重定向限制。
func (s *Service) renderHTTPClient() *http.Client {
	return &http.Client{Transport: s.HTTPClient.Transport}
}

// renderEndpointURL 拼接渲染服务基址与固定路径。
func renderEndpointURL(endpoint, path string) string {
	return strings.TrimRight(endpoint, "/") + path
}

// fetchRenderHealth 请求渲染服务健康检查并解析版本、能力与引擎状态。
func fetchRenderHealth(ctx context.Context, client *http.Client, endpoint string) (*RenderHealth, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, renderEndpointURL(endpoint, renderHealthPath), nil)
	if err != nil {
		return nil, renderStageConfig, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, renderStageConnect, err
	}
	data, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, renderStageResponse, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, renderStageHealth, fmt.Errorf("render service health check returned HTTP %d: %s", response.StatusCode, renderErrorText(data))
	}
	var health *RenderHealth
	if err := json.Unmarshal(data, &health); err != nil {
		return nil, renderStageResponse, fmt.Errorf("decode render service health: %w", err)
	}
	if health == nil {
		return nil, renderStageResponse, errors.New("render service health is null")
	}
	return health, "", nil
}

// renderErrorText 读取 htmlrender 的错误文本。其他 JSON 重新编码，使令牌只剩一种转义形式供脱敏匹配；非 JSON 保留原文。
func renderErrorText(data []byte) string {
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

// redactRenderError 隐藏错误正文中的当前令牌并应用诊断脱敏规则。
func redactRenderError(message, token string) string {
	if token != "" {
		encoded, _ := json.Marshal(token) // 字符串始终可编码，去掉外层引号后匹配损坏正文中的转义值。
		message = strings.ReplaceAll(message, string(encoded[1:len(encoded)-1]), renderRedacted)
		message = strings.ReplaceAll(message, token, renderRedacted)
	}
	return diagnostics.RedactText(diagnostics.OmitURLQueries(message))
}
