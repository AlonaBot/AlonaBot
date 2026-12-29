package settings

import (
	"errors"
	"regexp"
)

const maxInstanceNameBytes = 64

// 长度单独检查，避免编译展开有界重复。
var instanceName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ValidInstanceName 检查 Adapter 实例名的字符集和长度；唯一性由设置整体校验。
func ValidInstanceName(name string) bool {
	return len(name) <= maxInstanceNameBytes && instanceName.MatchString(name)
}

// HasInstance 检查设置快照中是否登记了指定实例，实例可以处于停止状态。
func (s Settings) HasInstance(instance string) bool {
	for _, group := range s.Adapters {
		if _, ok := group.Instances[instance]; ok {
			return true
		}
	}
	return false
}

// validateNames 检查 Adapter 实例名格式及全局唯一性，失败时返回配置位置。
func validateNames(s Settings, locations map[string]*node) error {
	seen := make(map[string]bool)
	for id, adapter := range s.Adapters {
		path := "adapters." + id
		for name := range adapter.Instances {
			key := path + ".instances." + name
			if !ValidInstanceName(name) {
				return at(locations, key, errors.New("invalid adapter instance name"))
			}
			if seen[name] {
				return at(locations, key, errors.New("duplicate adapter instance name"))
			}
			seen[name] = true
		}
		if adapter.DefaultInstance != "" {
			if _, ok := adapter.Instances[adapter.DefaultInstance]; !ok {
				return at(locations, path+".default_instance", errors.New("default_instance must name an instance of this adapter"))
			}
		}
	}
	return nil
}

// DefaultInstances 返回各 Adapter 的缺省实例新表，显式设置优先于唯一实例。
func (s Settings) DefaultInstances() map[string]string {
	defaults := make(map[string]string)
	for id, adapter := range s.Adapters {
		if adapter.DefaultInstance != "" {
			defaults[id] = adapter.DefaultInstance
		} else if len(adapter.Instances) == 1 {
			for name := range adapter.Instances {
				defaults[id] = name
			}
		}
	}
	return defaults
}
