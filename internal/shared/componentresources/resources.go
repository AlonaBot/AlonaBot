// Package componentresources 提供组件构建资源的只读查找与 Session 绑定。
package componentresources

import "io/fs"

// Resources 保存组件声明及扫描得到的资源。
type Resources struct {
	Manifest            []byte              // 入口目录 plugin.yaml 的原文。
	ConfigSchema        []byte              // 规范 JSON；没有声明时为 nil。
	AdapterConfigSchema []byte              // Adapter 实例的规范 JSON Schema；插件为 nil。
	ServiceSchemas      map[string][]byte   // schema_id 对应的规范 JSON Service Schema。
	I18n                map[string][]byte   // i18n 文件名对应的原文。
	ParamNames          map[string][]string // Handler 全名或包路径:文件名:行号对应的参数名。
	PageRoot            fs.FS               // 声明页面时保留组件资源根，路径相对于 plugin.yaml。
	Assets              fs.FS               // 同进程组件的 assets 目录内容。
	InferSchemas        bool                // 普通构建在 SDK 收集时推导载荷 Schema。
	Err                 error               // 资源读取失败与登记失败合并返回。
}

// Binding 关联入口与其构建资源；发布后切片和映射保持只读。
type Binding struct {
	Entry     string
	DefaultID string // 普通构建推导的身份，空串表示显式声明。
	Resources Resources
}

// Lookup 按组件入口返回资源绑定，区分缺失与显式零值资源。
func Lookup(entry string) (Binding, bool) {
	resources, ok := lookup(entry)
	if !ok {
		return Binding{}, false
	}
	return Binding{Entry: entry, Resources: resources}, true
}

// Standalone 返回单组件构建选定的入口绑定。
func Standalone() (Binding, bool) { return Lookup(standaloneEntry) }
