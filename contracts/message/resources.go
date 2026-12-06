package message

// ResourceAnnotation 标识定义 Schema 上的原生资源节点。
const ResourceAnnotation = "x-alonabot-resource"

// ResourceVersion 固定原生资源 JSON 的版本。
const ResourceVersion uint32 = 1

// ResourceType 指定由对应消息模型解释的资源类别。
type ResourceType string

const (
	// ResourceMedia 标识媒体来源。
	ResourceMedia ResourceType = "media"
	// ResourceReference 标识消息引用。
	ResourceReference ResourceType = "reference"
	// ResourceButtons 标识按钮键盘。
	ResourceButtons ResourceType = "buttons"
	// ResourceChain 标识嵌套消息链。
	ResourceChain ResourceType = "chain"
)

// Resource 保存 Schema 资源注解的类别与编码版本。
type Resource struct {
	Type    ResourceType `json:"type"`
	Version uint32       `json:"version"`
}
