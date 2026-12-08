package inproc

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
)

type ownerKey struct {
	typ reflect.Type
	ptr uintptr
}

var componentOwners sync.Map // Go 对象身份；各 Core 停止后释放登记。

// ClaimComponents 为本次 Core 独占有对象身份的组件，失败时释放已经取得的登记。
func ClaimComponents(owners []any) (func(), error) {
	var claimed []ownerKey
	var problems []error
	release := func() {
		for _, key := range claimed {
			componentOwners.Delete(key)
		}
	}
	for _, owner := range owners {
		value := reflect.ValueOf(owner)
		switch value.Kind() {
		case reflect.Pointer, reflect.Map, reflect.Slice:
			if value.IsNil() {
				continue
			}
		default:
			continue
		}
		key := ownerKey{typ: value.Type(), ptr: value.Pointer()}
		if _, busy := componentOwners.LoadOrStore(key, owner); busy {
			problems = append(problems, fmt.Errorf("component object %T is already registered with a Core", owner))
			continue
		}
		claimed = append(claimed, key)
	}
	if err := errors.Join(problems...); err != nil {
		release()
		return nil, err
	}
	return release, nil
}
