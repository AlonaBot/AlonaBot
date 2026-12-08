package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Overrides 保存随 Core 生命周期生效的代码配置。
type Overrides struct {
	BaseURL   string
	Instances []InstanceOverride
}

// InstanceOverride 把实例账号配置和所属组件叠加到磁盘配置之上。
type InstanceOverride struct {
	Platform, ID string
	Package      string
	Config       json.RawMessage
}

// ValidateEmbeddedBaseURL 校验宿主入口地址，允许路径前缀和尾斜杠，错误省略地址及其输入片段。
func ValidateEmbeddedBaseURL(raw string) error {
	u, err := baseURL(raw)
	if err != nil {
		var escapeErr url.EscapeError
		var hostErr url.InvalidHostError
		var parseErr *url.Error
		var portErr *strconv.NumError
		switch {
		case errors.As(err, &escapeErr):
			return errors.New("invalid URL escape")
		case errors.As(err, &hostErr):
			return errors.New("invalid URL host")
		case errors.As(err, &parseErr):
			// net/url 的端口格式错误没有独立类型，错误正文带有端口原值。
			if strings.HasPrefix(parseErr.Err.Error(), "invalid port ") {
				return errors.New("invalid port format")
			}
			return errors.New("invalid URL syntax")
		case errors.As(err, &portErr):
			return errors.New("invalid port: expected a decimal number from 1 to 65535")
		default:
			return err
		}
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("base URL must omit credentials, query and fragment")
	}
	return nil
}

// ValidateInstances 核对代码实例名以及与磁盘实例之间的归属。
func (o Overrides) ValidateInstances(file Settings) error {
	var problems []error
	seen := make(map[string]bool)
	platforms := make(map[string]string)
	for platform, group := range file.Adapters {
		for id := range group.Instances {
			platforms[id] = platform
		}
	}
	for _, instance := range o.Instances {
		switch {
		case len(instance.ID) > maxInstanceNameBytes || !instanceName.MatchString(instance.ID):
			problems = append(problems, fmt.Errorf("invalid adapter instance name %q", instance.ID))
		case seen[instance.ID]:
			problems = append(problems, fmt.Errorf("duplicate adapter instance name %q", instance.ID))
		}
		if platform, exists := platforms[instance.ID]; exists && platform != instance.Platform {
			problems = append(problems, fmt.Errorf("adapter instance %q is already configured for platform %q; cannot also register it for %q", instance.ID, platform, instance.Platform))
		}
		seen[instance.ID] = true
	}
	return errors.Join(problems...)
}

// ApplyOverrides 发布首次启动时的有效配置，保持底层文档原样。
func (f *File) ApplyOverrides(overrides Overrides) error {
	effective, current, err := overrides.apply(f.document)
	if err != nil {
		return err
	}
	f.overrides, f.effective, f.current = overrides, effective, current
	return nil
}

// withOverrides 基于磁盘文档生成一份供运行时读取的设置文档。
func (f *File) withOverrides(raw *Document) (*Document, Settings, error) {
	return f.overrides.apply(raw)
}

// apply 叠加代码设置并保留文件配置组的所有者，发布前核对合并后的实例名。
func (o Overrides) apply(raw *Document) (*Document, Settings, error) {
	file, err := raw.settings()
	if err != nil {
		return nil, Settings{}, err
	}
	if o.BaseURL == "" && len(o.Instances) == 0 {
		return raw, file, nil
	}
	if err := o.ValidateInstances(file); err != nil {
		return nil, Settings{}, err
	}
	draft, err := parseDocument(raw.root.encode())
	if err != nil {
		return nil, Settings{}, err
	}

	// 1. 应用本次宿主的 HTTP 入口。
	if o.BaseURL != "" {
		if err := draft.Set([]string{"base_url"}, o.BaseURL); err != nil {
			return nil, Settings{}, err
		}
	}

	// 2. 账号按平台和实例名覆盖，其他文件账号仍沿原生启动路径。
	for _, instance := range o.Instances {
		fileGroup := file.Adapters[instance.Platform]
		if fileGroup.Package != "" && fileGroup.Package != instance.Package {
			return nil, Settings{}, fmt.Errorf("adapter %q configuration belongs to component %q, not %q", instance.Platform, fileGroup.Package, instance.Package)
		}
		if fileGroup.Package == "" && len(fileGroup.Instances) == 0 {
			if err := draft.Set([]string{"adapters", instance.Platform, "package"}, instance.Package); err != nil {
				return nil, Settings{}, err
			}
		}
		if err := draft.Set([]string{"adapters", instance.Platform, "instances", instance.ID}, instance.Config); err != nil {
			return nil, Settings{}, err
		}
	}
	current, err := draft.settings(len(o.Instances) != 0)
	return draft, current, err
}

// CodeInstance 报告配置是否由宿主提供，避免将其校正原值写入日志。
func (f *File) CodeInstance(platform, id string) bool {
	for _, instance := range f.overrides.Instances {
		if instance.Platform == platform && instance.ID == id {
			return true
		}
	}
	return false
}
