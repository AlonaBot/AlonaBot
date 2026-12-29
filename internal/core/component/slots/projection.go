package slots

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/process"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/telemetry"
)

// projection 保存运行槽对加锁队列外读者发布的只读引用。
type projection struct {
	role      component.Role
	instance  *host.Instance
	process   *process.Process
	startedAt time.Time
	phase     string
}

// publish 发布本次资源及 Session 的只读投影。
func (c *Registry) publish(r *runningComponent) {
	v := &projection{role: r.install.Role, instance: r.instance, startedAt: r.startedAt, phase: "Preparing"}
	switch {
	case r.process != nil:
		v.process, v.startedAt = r.process.Process, r.process.StartedAt
	case r.prepared != nil:
		v.process = r.prepared.Process()
	}
	if r.cleanupErr != nil {
		v.phase = host.StateStopping.String()
	}
	r.view.Store(v)
}

// State 返回当前生命周期阶段，已经清理的提交失败继续显示 Degraded。
func (c *Registry) State(id string) string {
	if running := c.current(id); running != nil {
		return running.view.Load().state()
	}
	if _, failed := c.failures.Load(id); failed {
		return host.StateDegraded.String()
	}
	return ""
}

// ActiveCount 返回当前已激活的组件数量，exclude 指定的组件 ID 不计入。
func (c *Registry) ActiveCount(exclude ...string) int {
	count := 0
	c.slots.Range(func(key, value any) bool {
		id, _ := key.(string)
		if slices.Contains(exclude, id) {
			return true
		}
		if running, ok := value.(*runningComponent); ok && running.view.Load().state() == host.StateActivated.String() {
			count++
		}
		return true
	})
	return count
}

// state 读取宿主状态和传输状态；断链后的运行端仍在等待退出证据。
func (v *projection) state() string {
	if v.instance == nil {
		return v.phase
	}
	if current := v.instance.State(); current != host.StateActivated {
		return current.String()
	}
	if !router.FromInstance(v.instance).Activated() {
		return host.StateStopping.String()
	}
	return host.StateActivated.String()
}

// Instance 返回当前槽发布的 Session，可在队列外读取其不可变声明。
func (c *Registry) Instance(id string) *host.Instance {
	if running := c.current(id); running != nil {
		return running.view.Load().instance
	}
	return nil
}

// Descriptor 返回当前可用 Adapter 的能力声明。
func (c *Registry) Descriptor(id string) *pb.AdapterDescriptor {
	if in := c.Instance(id); in != nil && router.FromInstance(in).Activated() {
		return in.Adapter
	}
	return nil
}

// target 读取当前资源，Session 已断开但资源尚未归还的实例也会报告。
func (v *projection) target(id string) telemetry.Target {
	return telemetry.Target{ID: id, Role: v.role, State: v.state(), Process: v.process,
		InProcess: v.process == nil, StartedAt: v.startedAt, Running: true}
}

// schemaFor 返回本次绑定已发布的选项声明。
func (c *Registry) schemaFor(id string) componentOptionSchemas {
	value, _ := c.schemas.Load(id)
	schema, _ := value.(componentOptionSchemas)
	return schema
}

// DevelopmentConfig 返回当前开发描述中的配置声明与文案。
func (c *Registry) DevelopmentConfig(id string) (json.RawMessage, map[string][]byte, error) {
	entry, ok := c.Development(id)
	if !ok {
		return nil, nil, fmt.Errorf("component %s is not a development component", id)
	}
	return entry.Binding.Resources.ConfigSchema, entry.Binding.Resources.I18n, nil
}

// InstanceSchema 返回 Adapter 当前开发描述或已安装包的实例配置声明。
func (c *Registry) InstanceSchema(ctx context.Context, id string) (*configschema.Schema, error) {
	if entry, ok := c.Development(id); ok && entry.Binding.Resources.AdapterConfigSchema != nil {
		return parseInstanceSchema(entry.Binding.Resources.AdapterConfigSchema)
	}
	install, err := c.store.Component.GetInstall(ctx, id)
	if err != nil {
		return nil, err
	}
	return c.installedInstanceSchema(install)
}

// InstanceSchemaForInstall 按已取得的安装记录读取实例声明，不查询状态库。
func (c *Registry) InstanceSchemaForInstall(in component.Install) (*configschema.Schema, error) {
	if in.Source == component.DevelopmentSource {
		if entry, ok := c.Development(in.PluginID); ok && entry.Binding.Resources.AdapterConfigSchema != nil {
			return parseInstanceSchema(entry.Binding.Resources.AdapterConfigSchema)
		}
	}
	return c.installedInstanceSchema(in)
}

func (c *Registry) installedInstanceSchema(install component.Install) (*configschema.Schema, error) {
	directory, err := launch.InstalledDirectory(c.dir, install)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(directory, "adapter_config_schema.json"))
	if err != nil {
		return nil, err
	}
	return parseInstanceSchema(raw)
}

func parseInstanceSchema(raw []byte) (*configschema.Schema, error) {
	schema, problems := configschema.Parse(raw)
	if len(problems) != 0 {
		return nil, fmt.Errorf("adapter instance schema: %v", problems)
	}
	return schema, nil
}

// CodeConfig 读取 SDK 准备过的代码配置，准备前返回登记的原文，未登记时返回 nil。
func (c *Registry) CodeConfig(id string) json.RawMessage {
	if raw, ok := c.codeConfigs.Load(id); ok {
		return raw.(json.RawMessage)
	}
	return c.pluginConfigs[id]
}
