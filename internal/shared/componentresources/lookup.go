package componentresources

const standaloneEntry = ""

// lookup 提供普通 Go 构建的空资源视图，组件构建通过 overlay 替换本文件。
func lookup(string) (Resources, bool) { return Resources{}, false }
