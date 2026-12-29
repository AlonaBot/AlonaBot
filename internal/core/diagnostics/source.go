// Package diagnostics 收集 Core 日志、设置、Active 配置和组件环境，写出诊断 zip。
//
// [Running] 读取 Core 已持有的状态，[Directory] 只读打开数据目录；两者通过 [Write]
// 共用分组、时间筛选与脱敏规则。归档只包含明确选择的文件。
package diagnostics

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	contractmanifest "github.com/AlonaBot/AlonaBot/contracts/manifest"
	componentstate "github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/core/state/migration"
	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Source 提供运行中 Core 或只读数据目录的诊断输入。
type Source interface {
	load(context.Context, Options) (snapshot, error)
}

// Directory 从 DataDir 只读收集诊断输入，Version 为当前 CLI 的构建版本。
// 收集期间独占已有的 core.lock；锁被占用或尚未创建时返回错误。
type Directory struct {
	DataDir string
	Version string
}

// Running 复用 Core 的状态库和运行登记；Schema 返回组件或 Adapter 实例的配置声明。
type Running struct {
	Directory
	Store  *componentstate.Store
	State  func(string) string
	Schema func(ctx context.Context, id string, instance bool) ([]byte, error)
}

type component struct {
	ID        string                `json:"id"`
	Role      contractmanifest.Role `json:"role"`
	Version   string                `json:"version"`
	Source    string                `json:"source"`
	Signed    bool                  `json:"signed"`
	Enabled   bool                  `json:"enabled"`
	State     string                `json:"state"`
	LastError string                `json:"last_error"`

	install componentstate.Install
	active  string
	config  []byte
	paths   []string
}

type snapshot struct {
	Directory
	components []component
	schema     func(context.Context, component, bool) ([]byte, error)
	secret     func(context.Context, string, string) (componentstate.Secret, error)
	close      func() error
}

// load 从运行中的 Core 获取诊断快照，按请求补充有效配置与 secret 路径。
func (s Running) load(ctx context.Context, opts Options) (snapshot, error) {
	// 1. 绑定运行中的 Schema 与秘密读取入口；只采集日志时无需读取安装记录。
	result := snapshot{Directory: s.Directory, components: []component{}, secret: s.Store.GetSecret, close: func() error { return nil }}
	result.schema = func(ctx context.Context, c component, instance bool) ([]byte, error) {
		return s.Schema(ctx, c.ID, instance)
	}
	if !opts.Settings && !opts.Components {
		return result, nil
	}

	// 2. 从未卸载的组件逐一收集启用意图、Active 和运行状态。
	installs, err := s.Store.Installs(ctx)
	if err != nil {
		return result, err
	}
	for _, install := range installs {
		if install.Uninstalled {
			continue
		}
		c := describe(install)
		c.Enabled, err = s.Store.Enabled(ctx, c.ID)
		if err != nil {
			return result, err
		}
		c.active, err = s.Store.Active(ctx, c.ID)
		if err != nil {
			return result, err
		}

		if current := s.State(c.ID); current != "" {
			c.State = current
		} else if c.Enabled && c.Role == contractmanifest.RoleWebUI {
			c.State = "Activated"
		} else if c.active == "" {
			c.State = "Installed"
		} else if c.Enabled {
			c.State = "Degraded"
		}

		// 3. 请求设置时，仅为有 Active 的非 WebUI 组件读取有效配置和秘密路径。
		if opts.Settings && c.active != "" && install.Role != componentstate.RoleWebUI {
			raw, err := s.Store.EffectiveGenerationConfig(ctx, c.active)
			if err != nil {
				return result, err
			}
			c.config = []byte(raw)
			c.paths, err = s.Store.EffectiveGenerationSecretPaths(ctx, c.active)
			if err != nil {
				return result, err
			}
		}

		result.components = append(result.components, c)
	}
	return result, nil
}

// describe 从安装记录生成基础诊断条目，运行状态缺省为 Stopped。
func describe(install componentstate.Install) component {
	return component{ID: install.PluginID, Role: install.Role, Version: install.Version,
		Source: install.Source, Signed: install.PublisherKeyID != "", State: "Stopped", install: install}
}

// load 在持有停机锁期间从状态库副本读取诊断快照，成功后由调用方关闭快照释放资源。
func (s Directory) load(ctx context.Context, opts Options) (result snapshot, err error) {
	result = snapshot{Directory: s, components: []component{}, close: func() error { return nil }}
	result.schema = func(_ context.Context, c component, instance bool) ([]byte, error) {
		if instance && c.Source == componentstate.DevelopmentSource {
			return nil, nil // 开发声明由运行 Core 持有；离线由 maskAdapter 完整遮盖实例值。
		}
		name := "plugin_config_schema.json"
		if instance {
			name = "adapter_config_schema.json"
		}
		digest := hex.EncodeToString(c.install.BuildDigest)
		const digestPrefix = 12 // 与不可变程序目录的命名一致。
		if len(digest) < digestPrefix {
			return nil, fmt.Errorf("invalid package digest for %s", c.ID)
		}
		path := filepath.Join(s.DataDir, "packages", c.ID, c.Version+"-"+digest[:digestPrefix], name)
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil // 没有配置声明的组件仍可能有 Active 配置。
		}
		return raw, err
	}

	// 1. 对只读句柄取得与 Core 相同的 OS 锁，确认并持续保持停机状态。
	lock, err := os.Open(filepath.Join(s.DataDir, database.LockFile))
	if err != nil {
		return result, fmt.Errorf("open existing Core instance lock: %w", err)
	}
	if err := lockDirectory(lock); err != nil {
		return result, errors.Join(fmt.Errorf("stop Core before offline diagnosis: %w", err), lock.Close())
	}
	result.close = lock.Close
	defer func() {
		if err != nil {
			err = errors.Join(err, result.close())
		}
	}()
	if !opts.Settings && !opts.Components {
		return result, nil
	}
	name, err := filepath.Abs(filepath.Join(s.DataDir, database.StateFile))
	if err != nil {
		return result, err
	}
	if _, err := os.Stat(name); errors.Is(err, os.ErrNotExist) {
		return result, nil // Core 首次启动失败时可能尚未创建状态库。
	} else if err != nil {
		return result, err
	}

	// 2. SQLite 的 mode=ro 仍会创建 WAL/SHM；在临时目录读取主库和 WAL。
	temporary, err := os.MkdirTemp("", "alonabot-diagnostics-state-*")
	if err != nil {
		return result, err
	}
	result.close = func() error { return errors.Join(os.RemoveAll(temporary), lock.Close()) }
	for _, suffix := range []string{"", "-wal"} {
		source, err := os.Open(name + suffix)
		if suffix == "-wal" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return result, err
		}
		if err := copyState(ctx, source, filepath.Join(temporary, database.StateFile+suffix)); err != nil {
			return result, err
		}
	}
	path := filepath.ToSlash(filepath.Join(temporary, database.StateFile))
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	uri := (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}).String()
	db, err := gorm.Open(sqlite.Open(uri), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return result, fmt.Errorf("open diagnostic state: %w", err)
	}
	connection, err := db.DB()
	if err != nil {
		return result, err
	}
	result.close = func() error { return errors.Join(connection.Close(), os.RemoveAll(temporary), lock.Close()) }
	result.secret = func(ctx context.Context, id, ref string) (componentstate.Secret, error) {
		var secret componentstate.Secret
		err := db.WithContext(ctx).Where(clause.Eq{Column: "plugin_id", Value: id}).
			Where(clause.Eq{Column: "ref_id", Value: ref}).Take(&secret).Error
		return secret, err
	}

	// 3. 按副本的 Schema 版本读取当前组件与有效配置。
	err = result.loadComponents(ctx, db, opts.Settings)
	return result, err
}

// loadComponents 将离线状态库中的组件加入快照。出错时保留已经加入的条目。
func (result *snapshot) loadComponents(ctx context.Context, db *gorm.DB, includeSettings bool) error {
	// 1. 读取安装清单和状态库版本，供后续按对应格式读取配置。
	var installs []componentstate.Install
	if err := db.WithContext(ctx).Table("install").Order(clause.OrderByColumn{Column: clause.Column{Name: "install_seq"}}).Find(&installs).Error; err != nil {
		return err
	}
	var version struct{ Version int }
	if err := db.WithContext(ctx).Table("schema_version").Take(&version).Error; err != nil {
		return err
	}

	// 2. 按安装顺序装入组件，按需附上 Active 配置；失败时保留已装入的条目。
	for _, install := range installs {
		if install.Uninstalled {
			continue
		}
		c := describe(install)
		var current struct {
			ActiveGeneration sql.NullString
			Enabled          bool
		}
		if err := db.WithContext(ctx).Table("plugin_state").Where(clause.Eq{Column: "plugin_id", Value: c.ID}).Take(&current).Error; err != nil {
			return err
		}
		c.Enabled, c.active = current.Enabled, current.ActiveGeneration.String

		if includeSettings && c.active != "" && install.Role != componentstate.RoleWebUI {
			if err := loadOfflineConfig(ctx, db, version.Version, &c); err != nil {
				return err
			}
		}
		result.components = append(result.components, c)
	}
	return nil
}

// loadOfflineConfig 为已选定的 Active 代次读取配置，兼容修订号引入前的状态库。
// 更新 c.config 和 c.paths，读取失败时可能仅更新了其中一个字段。
func loadOfflineConfig(ctx context.Context, db *gorm.DB, schemaVersion int, c *component) error {
	if schemaVersion >= migration.ConfigRevisionSchemaVersion {
		// 旧库只读诊断按当时的表结构取值，不依赖当前业务模型。
		var configuration struct{ ConfigJSON, SecretPaths string }
		query := db.WithContext(ctx).Table("active_config").Where(clause.Eq{Column: "plugin_id", Value: c.ID})
		if schemaVersion < migration.StateLayoutSchemaVersion {
			var head struct{ Revision uint64 }
			if err := query.Take(&head).Error; err != nil {
				return err
			}
			query = db.WithContext(ctx).Table("config_revision").Where(clause.Eq{Column: "plugin_id", Value: c.ID}).
				Where(clause.Eq{Column: "revision", Value: head.Revision})
		}
		if err := query.Take(&configuration).Error; err != nil {
			return err
		}
		c.config = []byte(configuration.ConfigJSON)
		if err := json.Unmarshal([]byte(configuration.SecretPaths), &c.paths); err != nil {
			return err
		}
	} else {
		var generation struct{ ConfigSnapshot string }
		if err := db.WithContext(ctx).Table("generation").Where(clause.Eq{Column: "generation_id", Value: c.active}).Take(&generation).Error; err != nil {
			return err
		}
		c.config = []byte(generation.ConfigSnapshot)
		if err := db.WithContext(ctx).Table("generation_secret_path").Where(clause.Eq{Column: "generation_id", Value: c.active}).Pluck("path", &c.paths).Error; err != nil {
			return err
		}
	}
	return nil
}

// copyState 以独占创建的方式复制状态库或 WAL，负责关闭源文件和目标文件。
func copyState(ctx context.Context, source *os.File, name string) (err error) {
	defer func() { err = errors.Join(err, source.Close()) }()
	target, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, target.Close()) }()
	const copyBufferBytes = 32 << 10
	buffer := make([]byte, copyBufferBytes)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := source.Read(buffer)
		if n > 0 {
			if _, err := target.Write(buffer[:n]); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// decodeJSON 解析单个诊断 JSON 值并保留数字原文，拒绝尾随内容。
func decodeJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber() // 设置中的大整数和配置数字保持原文。
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("expected one JSON value")
		}
		return nil, err
	}
	return value, nil
}
