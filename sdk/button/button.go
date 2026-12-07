// Package button declares typed button actions and encodes values for signed clicks.
package button

import (
	"encoding/json"
	"reflect"

	internaldecl "github.com/AlonaBot/AlonaBot/sdk/internal/declaration"
	"github.com/AlonaBot/AlonaBot/sdk/internal/messagecodec"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Action binds a signed button action to its Go value type.
type Action[T any] internaldecl.Button[T]

// Button declares an action whose value has type T.
//
//	accept := button.Button[string]("accept")
//
// Non-pointer types can supply their schema version through SchemaVersion();
// otherwise the version is 1.
func Button[T any](name string) Action[T] {
	version := uint32(1)
	var value T
	if v, ok := any(value).(interface{ SchemaVersion() uint32 }); ok && reflect.TypeFor[T]().Kind() != reflect.Pointer {
		version = v.SchemaVersion()
	}
	return Action[T](internaldecl.NewButton[T](name, version))
}

// Button 编码按钮值；编码错误保留到 Send 发出请求前报告。
func (a Action[T]) Button(label string, value T) message.Button {
	encoded, err := json.Marshal(value)
	return messagecodec.NewButton(internaldecl.Button[T](a).Name(), label, string(encoded), err)
}
