package adapter

import "encoding/json"

// ActionResult 保存动作的类型化结果与平台 JSON 原文。转交结果时优先使用非空的 Raw。
type ActionResult[R any] struct {
	Value R
	Raw   json.RawMessage
}

// ActionDefinition 提供动作声明与双向类型化编解码。
type ActionDefinition[P, R any] interface {
	Declaration() ActionDeclaration
	EncodeParams(params P) (json.RawMessage, error)
	DecodeParams(data json.RawMessage) (P, error)
	EncodeResult(result R) (json.RawMessage, error)
	DecodeResult(data json.RawMessage) (R, error)
}

// EventDefinition 提供扩展事件的注册声明。
type EventDefinition interface {
	Declaration() EventDeclaration
}

// PermissionDefinition 提供平台权限的注册声明。
type PermissionDefinition interface {
	Declaration() PermissionDeclaration
}
