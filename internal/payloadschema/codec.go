package payloadschema

import (
	"encoding"
	"encoding/json"
	"reflect"
)

// Codec 保存编码接口及其声明路径。反射类型可能暴露别名背后的包路径。
type Codec struct {
	Package string
	Type    reflect.Type
}

// CustomCodecs 返回基线 Service 规则检查的接口，供源码和反射共用。
func CustomCodecs() []Codec {
	return []Codec{
		{"encoding/json", reflect.TypeFor[json.Marshaler]()},
		{"encoding/json", reflect.TypeFor[json.Unmarshaler]()},
		{"encoding", reflect.TypeFor[encoding.TextMarshaler]()},
		{"encoding", reflect.TypeFor[encoding.TextUnmarshaler]()},
	}
}

// reflectCodec 返回类型或其指针实现的首个自定义编码契约。
func reflectCodec(typ reflect.Type) string {
	pointer := reflect.PointerTo(typ)
	for _, codec := range CustomCodecs() {
		if typ.Implements(codec.Type) || pointer.Implements(codec.Type) {
			return codec.Package + "." + codec.Type.Name()
		}
	}
	return ""
}
