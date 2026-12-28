// Package inproc 在 Core 运行时与 SDK 之间传递同进程组件的显式启动参数。
//
// 参数仅描述一次经 loopback TCP 建立的 Session，携带组件本次使用的构建资源。
package inproc

import (
	"log/slog"

	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// Launch 绑定一个组件本次启动的身份、认证信息与锁位置。
type Launch struct {
	Binding         componentresources.Binding
	PluginID        string
	Secret          []byte
	Addr            string
	BuildDigest     []byte
	RuntimeLockPath string          // <data_dir>/plugins/<id>/runtime.lock 的绝对路径。
	AdapterFixture  *AdapterFixture // 仅由测试套件装配账号能力和声明。
	Log             slog.Handler    // 已带组件来源属性、不过滤级别的日志目标。
}
