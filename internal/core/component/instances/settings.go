package instances

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/config/apply"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

// InstanceConfigOwner 只允许当前安装且与配置归属一致的组件提供实例 Schema。
func (s *Editor) InstanceConfigOwner(ctx context.Context, instanceID string) (string, string, error) {
	bound, adapterID, err := s.instanceBinding(instanceID)
	if err != nil {
		return "", "", err
	}
	owner, err := s.AdapterPackage(ctx, adapterID, bound)
	return owner, adapterID, err
}

// AdapterPackage 查询平台当前安装的 Adapter，已绑定的配置须属于该组件。
func (s *Editor) AdapterPackage(ctx context.Context, adapterID, bound string) (string, error) {
	installs, err := s.Store.Component.Installs(ctx)
	if err != nil {
		return "", err
	}
	for _, in := range installs {
		if in.Role == component.RoleAdapter && in.AdapterID == adapterID && !in.Uninstalled {
			if bound != "" && bound != in.PluginID {
				return "", problem.Precondition("adapter configuration belongs to another component")
			}
			return in.PluginID, nil
		}
	}
	return "", &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter not found"}
}

// WriteInstance 校验并保存 Adapter 实例配置，保留请求中未替换的 secret。
func (s *Editor) WriteInstance(ctx context.Context, instanceID string, raw []byte) error {
	s.InstanceLock.Lock()
	defer s.InstanceLock.Unlock()
	owner, adapterID, err := s.InstanceConfigOwner(ctx, instanceID)
	if err != nil {
		return err
	}
	if s.Settings.CodeInstance(adapterID, instanceID) {
		return ErrCodeInstanceConfig
	}
	unlock := s.Locks.Lock(owner)
	defer unlock()
	schema, err := s.Projection.InstanceSchema(ctx, owner)
	if err != nil {
		return err
	}
	canonical, err := config.Canonical(raw)
	if err != nil {
		return err
	}
	var value map[string]any
	if err := apply.DecodeConfigObject(canonical, &value); err != nil {
		return err
	}
	if err := apply.RejectSecretMarkers(value); err != nil {
		return err
	}

	// 1. 从未展开的磁盘文档保留省略的 secret，完整引用始终按原文写回。
	original, err := s.originalInstance(adapterID, instanceID)
	if err != nil {
		return err
	}
	apply.OmitReplacedTemplates(value, original, schema.Fields())
	for _, path := range schema.SecretPaths() {
		apply.PreserveInstanceSecret(value, original, path)
	}
	schema.Complete(value)
	expanded, err := configenv.Expand(value)
	if err != nil {
		return err
	}
	if err := schema.Validate(expanded.(map[string]any)); err != nil {
		return err
	}

	// 2. 用磁盘当前文档试算，配置与安装包归属一起提交。
	err = s.Settings.Update(func(doc *settings.Document) error {
		found, problems, err := doc.EditInstance(adapterID, instanceID, owner, value, schema)
		if err != nil {
			return err
		}
		if !found {
			return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter instance not found"}
		}
		return instanceAttention(problems, instanceID)
	})
	if err != nil {
		return err
	}

	// 3. 刷新运行副本与默认选择，运行实例仍由统一启停入口管理。
	s.Adapters.SetDefaults(s.Settings.Settings().DefaultInstances())
	_, problems, err := s.Settings.PrepareInstances(adapterID, schema)
	if err != nil {
		return err
	}
	if err := instanceAttention(problems, instanceID); err != nil {
		return err
	}
	return s.InstanceControl.ForgetInstanceFailure(ctx, owner, instanceID)
}

// instanceAttention 只因目标实例的配置问题和未指明实例的问题返回错误，其他实例的问题不阻止逐个修复。
func instanceAttention(problems []settings.InstanceProblem, instanceID string) error {
	problems = slices.DeleteFunc(problems, func(problem settings.InstanceProblem) bool {
		return problem.InstanceID != "" && problem.InstanceID != instanceID
	})
	if len(problems) != 0 {
		return problem.Precondition(fmt.Sprintf("adapter instances require attention: %v", problems))
	}
	return nil
}

// originalInstance 从磁盘读取未经环境变量展开的实例配置。
func (s *Editor) originalInstance(adapterID, instanceID string) (map[string]any, error) {
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(s.PackageDir), settings.FileName))
	if err != nil {
		return nil, err
	}
	var document struct {
		Adapters map[string]struct {
			Instances map[string]json.RawMessage `json:"instances"`
		} `json:"adapters"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	original := make(map[string]any)
	if instance, ok := document.Adapters[adapterID].Instances[instanceID]; ok {
		if err := apply.DecodeConfigObject(instance, &original); err != nil {
			return nil, err
		}
	}
	return original, nil
}
