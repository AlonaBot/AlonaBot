package session

// Identity 绑定 Core 认证的组件、安装代次和单次连接。同一代次重新连接也会更换 SessionKey。
type Identity struct {
	PluginID     string
	GenerationID string
	SessionKey   string // 每次启动唯一，资源所有权按本次 Session 绑定
}
