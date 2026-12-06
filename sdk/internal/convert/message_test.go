package convert

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// TestContentToProtoEncodingError 验证本地消息编码失败保留 SDK 错误码与原始 JSON 错误。
func TestContentToProtoEncodingError(t *testing.T) {
	segment := message.Extension("test", "sample", 1, make(chan int))
	_, err := ContentToProto(segment, nil)
	if code := errcode.Of(err); code != errcode.InvalidArgument {
		t.Fatalf("encoding error code=%s want=%s, error=%v", code, errcode.InvalidArgument, err)
	}

	var cause *json.UnsupportedTypeError
	if !errors.As(err, &cause) || cause.Type != reflect.TypeFor[chan int]() {
		t.Fatalf("expected the unsupported channel type in the encoding error: %v", err)
	}
}
