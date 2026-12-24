package manage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

type downloadFailure struct {
	cause  error
	prefix string
}

// Error 返回已遮盖下载 URL 查询参数和镜像凭据的错误正文。
func (e downloadFailure) Error() string {
	return diagnostics.RedactText(redactDownloadQuery(diagnostics.OmitURLQueries(e.cause.Error()), e.prefix))
}

// Unwrap 保留下载失败的原始错误链。
func (e downloadFailure) Unwrap() error { return e.cause }

// githubClient 复制下载客户端，并在跨来源重定向时去除凭证。
func githubClient(base *http.Client) *http.Client {
	client := *base
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if base.CheckRedirect != nil {
			if err := base.CheckRedirect(req, via); err != nil {
				return err
			}
		} else if len(via) >= 10 { // 保留 net/http 默认的重定向次数上限。
			return errors.New("stopped after 10 redirects")
		}
		if req.URL.Scheme != "https" {
			return errors.New("GitHub redirects require HTTPS")
		}
		if !strings.EqualFold(req.URL.Host, via[len(via)-1].URL.Host) {
			req.Header.Del("Referer")
		}
		return nil
	}
	return &client
}

// githubHTTPError 收集限长的下载错误正文，并合并正文读取和关闭错误。
func (s *Service) githubHTTPError(address string, response *http.Response) error {
	raw, err := io.ReadAll(io.LimitReader(response.Body, s.opt.Tuning.InstallMaxHTTPError))
	return errors.Join(fmt.Errorf("download %s: %s: %s", address, response.Status, raw), err, response.Body.Close())
}

// parseAssetSHA256 解析发布资产的摘要，按配置决定是否接受缺失的摘要。
func parseAssetSHA256(rawDigest string, requireDigest bool) ([]byte, error) {
	if rawDigest == "" {
		if requireDigest {
			return nil, denied("GitHub asset has no digest; clear the download prefix and try again")
		}
		return nil, nil
	}
	algorithm, hexDigest, _ := strings.Cut(rawDigest, ":")
	if algorithm != "sha256" {
		return nil, denied("unsupported GitHub asset digest algorithm")
	}
	expected, err := hex.DecodeString(hexDigest)
	if err != nil || len(expected) != sha256.Size {
		return nil, denied("invalid GitHub asset digest")
	}
	return expected, nil
}

// copyGitHubArchive 共用 Release 资产与源码归档的请求期限，按调用方的上限传输，并保留 HTTP 状态供调用方解释 404。
func (s *Service) copyGitHubArchive(ctx context.Context, prefix, original string, dest io.Writer, maxBytes int64) (int64, int, error) {
	ctx, cancel := context.WithTimeout(ctx, s.opt.Tuning.InstallDownloadTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, prefix+original, nil)
	if err != nil {
		return 0, 0, err
	}
	response, err := s.opt.HTTPClient.Do(request)
	if err != nil {
		return 0, 0, err
	}
	if response.StatusCode != http.StatusOK {
		return 0, response.StatusCode, s.githubHTTPError(request.URL.String(), response)
	}
	n, err := io.Copy(dest, io.LimitReader(response.Body, maxBytes+1))
	if err := errors.Join(err, response.Body.Close()); err != nil {
		return n, response.StatusCode, err
	}
	if n > maxBytes {
		return n, response.StatusCode, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, Message: "archive exceeds the size limit"}
	}
	return n, response.StatusCode, nil
}

// readGitHubAPI 读取受限的 GitHub API 响应，保留 HTTP 状态供调用方解释 404。
func (s *Service) readGitHubAPI(ctx context.Context, address, accept string) ([]byte, int, error) {
	// 1. 在安装下载期限内发出带 Accept 的 HTTPS 请求，保留失败响应的 HTTP 状态。
	ctx, cancel := context.WithTimeout(ctx, s.opt.Tuning.InstallDownloadTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, err
	}
	if request.URL.Scheme != "https" {
		return nil, 0, invalid("GitHub API requires HTTPS")
	}
	request.Header.Set("Accept", accept)
	response, err := s.opt.HTTPClient.Do(request)
	if err != nil {
		return nil, 0, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, response.StatusCode, s.githubHTTPError(address, response)
	}

	// 2. 读取大小受限的元数据；恰好达到上限时，探测额外一字节以区别完整响应和超限。
	limited := &io.LimitedReader{R: response.Body, N: s.opt.Tuning.InstallMaxReleaseJSON}
	raw, readErr := io.ReadAll(limited)
	if readErr == nil && limited.N == 0 {
		var extra [1]byte
		_, readErr = io.ReadFull(response.Body, extra[:])
		switch readErr {
		case nil:
			readErr = &validate.Error{Code: pb.ErrorCode_ERROR_CODE_RESOURCE_EXHAUSTED, Message: "GitHub API metadata exceeds the size limit"}
		case io.EOF:
			readErr = nil
		}
	}
	return raw, response.StatusCode, errors.Join(readErr, response.Body.Close())
}

// redactDownloadQuery 同时遮盖镜像在响应正文中单独回显的凭据值。
func redactDownloadQuery(text, prefix string) string {
	_, query, _ := strings.Cut(prefix, "?")
	if query == "" {
		return text
	}
	var replacements []string
	for field := range strings.SplitSeq(query, "&") {
		_, value, hasValue := strings.Cut(field, "=")
		if !hasValue {
			value = field
		}
		if value != "" {
			replacements = append(replacements, value, "[REDACTED]")
			if decoded, err := url.QueryUnescape(value); err == nil && decoded != value {
				replacements = append(replacements, decoded, "[REDACTED]")
			}
		}
	}
	return strings.NewReplacer(replacements...).Replace(text)
}

// githubEndpoints 冻结本次下载所用设置，逐字段应用显式覆盖。
func (s *Service) githubEndpoints(req InstallRequest) (string, string, error) {
	current := s.opt.Settings.Settings()
	base, prefix := current.GitHubAPIBase, current.GitHubDownloadPrefix
	if req.GitHubAPIBase != nil {
		base = *req.GitHubAPIBase
		if err := settings.ValidateGitHubEndpoint(base, false); err != nil {
			return "", "", invalid("github_api_base: " + err.Error())
		}
	}
	if req.GitHubDownloadPrefix != nil {
		prefix = *req.GitHubDownloadPrefix
		if err := settings.ValidateGitHubEndpoint(prefix, true); err != nil {
			return "", "", invalid("github_download_prefix: " + err.Error())
		}
	}
	if base == "" {
		base = s.opt.ReleaseBaseURL
	}
	return base, prefix, nil
}

type githubSettings struct {
	APIBase        string `json:"github_api_base"`
	DownloadPrefix string `json:"github_download_prefix"`
}

// githubRoutes 注册 GitHub 发布预览与下载设置入口。
func (s *Service) githubRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/core/github/release", s.githubReleasePreview)

	mux.HandleFunc("GET "+adminapi.Prefix+"/core/github", func(w http.ResponseWriter, r *http.Request) {
		current := s.opt.Settings.Settings()
		w.Header().Set("Cache-Control", "no-store")
		respond(w, githubSettings{current.GitHubAPIBase, current.GitHubDownloadPrefix}, nil)
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/core/github", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			APIBase        *string `json:"github_api_base"`
			DownloadPrefix *string `json:"github_download_prefix"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if request.APIBase == nil || request.DownloadPrefix == nil {
			respond(w, nil, invalid("github_api_base and github_download_prefix are required"))
			return
		}
		if err := settings.ValidateGitHubEndpoint(*request.APIBase, false); err != nil {
			respond(w, nil, invalid("github_api_base: "+err.Error()))
			return
		}
		if err := settings.ValidateGitHubEndpoint(*request.DownloadPrefix, true); err != nil {
			respond(w, nil, invalid("github_download_prefix: "+err.Error()))
			return
		}

		err := s.opt.Settings.Update(func(doc *settings.Document) error {
			if err := doc.Set([]string{"github_api_base"}, *request.APIBase); err != nil {
				return err
			}
			return doc.Set([]string{"github_download_prefix"}, *request.DownloadPrefix)
		})
		respond(w, struct{}{}, err)
	})
}
