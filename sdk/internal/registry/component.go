package registry

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// Translate 连接组件翻译快照，沿 Core 默认语言回退。
var Translate = func(ctx context.Context, key string, args ...any) string {
	return FormatTranslation(ctx, nil, "", &sync.Map{}, "", key, args)
}

// DataDir 返回已就绪组件的数据目录。
var DataDir = func(context.Context) string { panic("plugin session is not ready") }

// PackageDir 返回已就绪组件的包目录，库模式为空。
var PackageDir = func(context.Context) string { panic("plugin session is not ready") }

// ProfileOverrides 读取当前 Profile 覆盖的独立副本。
var ProfileOverrides = func(context.Context) (map[string]map[string]json.RawMessage, error) {
	return nil, errcode.FailedPrecondition.New("plugin session is not ready")
}
