package github

import (
	"net/http"
	"sync"

	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// Client 负责GitHub 发布查询、下载和限额协调。
type Client struct {
	HTTPClient         *http.Client
	ReleaseBaseURL     string
	Running            *sync.WaitGroup
	Settings           *settings.File
	Stopping           <-chan struct{}
	Tuning             *tune.Values
	githubRateLimits   map[githubQuota]*RateLimited
	githubRateMu       sync.Mutex
	githubReleaseCache map[githubReleaseQuery]*ReleaseCall
	githubReleaseMu    sync.Mutex
}

// New 将同一 Core 的限额和在途查询绑定到同一个下载客户端。
func New(settingsFile *settings.File, client *http.Client, base string, tuning *tune.Values, stopping <-chan struct{}, running *sync.WaitGroup) *Client {
	if base == "" {
		base = "https://api.github.com"
	}
	if client == nil {
		client = http.DefaultClient
	}
	if tuning == nil {
		defaults := tune.Defaults()
		tuning = &defaults
	}
	return &Client{Settings: settingsFile, HTTPClient: githubClient(client), ReleaseBaseURL: base, Tuning: tuning, Stopping: stopping, Running: running, githubRateLimits: make(map[githubQuota]*RateLimited), githubReleaseCache: make(map[githubReleaseQuery]*ReleaseCall)}
}
