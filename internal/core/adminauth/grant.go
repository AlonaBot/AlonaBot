package adminauth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"sync"
)

const adminGrantBytes = 32

type pageGrant struct {
	token         string
	pluginID      string
	generationID  string
	afterFinished func()
}

// PageGrants 保存代理请求期间有效的管理页凭证；零值可直接使用。
type PageGrants struct {
	mu     sync.Mutex
	active []pageGrant
}

// Issue 签发绑定插件与代次的随机凭证，并返回请求结束时调用的注销函数。
func (g *PageGrants) Issue(pluginID, generationID string) (string, func()) {
	raw := make([]byte, adminGrantBytes)
	_, _ = rand.Read(raw) // crypto/rand.Read 保证填满缓冲区，随机源故障时终止进程。
	token := hex.EncodeToString(raw)
	g.mu.Lock()
	g.active = append(g.active, pageGrant{token: token, pluginID: pluginID, generationID: generationID})
	g.mu.Unlock()
	return token, func() {
		g.mu.Lock()
		var callback func()
		for i, grant := range g.active {
			if grant.token == token {
				callback = grant.afterFinished
				g.active = append(g.active[:i], g.active[i+1:]...)
				break
			}
		}
		g.mu.Unlock()
		if callback != nil {
			callback()
		}
	}
}

// Check 校验凭证仍有效且属于调用方的插件与当前代次。
func (g *PageGrants) Check(token, pluginID, generationID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	valid := 0
	for _, grant := range g.active {
		match := subtle.ConstantTimeCompare([]byte(grant.token), []byte(token))
		match &= subtle.ConstantTimeCompare([]byte(grant.pluginID), []byte(pluginID))
		match &= subtle.ConstantTimeCompare([]byte(grant.generationID), []byte(generationID))
		valid |= match
	}
	return token != "" && valid == 1
}

// AfterFinished 登记凭证注销后的回调，已登记的首个回调保留。凭证不存在时立即在锁外执行。
func (g *PageGrants) AfterFinished(token string, callback func()) {
	g.mu.Lock()
	for i := range g.active {
		if subtle.ConstantTimeCompare([]byte(g.active[i].token), []byte(token)) == 1 {
			if g.active[i].afterFinished == nil {
				g.active[i].afterFinished = callback
			}
			g.mu.Unlock()
			return
		}
	}
	g.mu.Unlock()
	callback()
}
