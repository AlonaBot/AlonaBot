package idle

import (
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// TestResolveDistinguishesDevelopmentAndInProcess 验证开发子进程组件与同进程组件返回各自准确的不可休眠原因。
func TestResolveDistinguishesDevelopmentAndInProcess(t *testing.T) {
	sleep := settings.Sleep{Mode: "auto", IdleTimeout: 5 * time.Minute}
	m := &manifest.Manifest{ID: "alonabot-plugin-demo", Role: manifest.RolePlugin, SleepCapable: true}

	dev := Resolve(sleep, m, ModeDevelopment, nil)
	if dev.Eligible || dev.Suspension.Eligible || dev.Reason != ReasonDevelopment || dev.Suspension.Reason != ReasonDevelopment {
		t.Fatalf("development policy = %+v, want reason %q", dev, ReasonDevelopment)
	}

	inProc := Resolve(sleep, m, ModeInProcess, nil)
	if inProc.Eligible || inProc.Suspension.Eligible || inProc.Reason != ReasonInProcess || inProc.Suspension.Reason != ReasonInProcess {
		t.Fatalf("in-process policy = %+v, want reason %q", inProc, ReasonInProcess)
	}

	installed := Resolve(sleep, m, ModeInstalled, nil)
	if !installed.Eligible || !installed.Suspension.Eligible || installed.Reason != "" || installed.Suspension.Reason != "" {
		t.Fatalf("installed policy = %+v, want eligible", installed)
	}
}
