package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"

	"github.com/AlonaBot/AlonaBot/internal/core/component/launch"
	"github.com/AlonaBot/AlonaBot/internal/core/gc"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// startup 持有各启动阶段之间的参数和恢复记录，完成启动后由 Core 接管运行资源。
type startup struct {
	options Options
	core    *Core

	dir            string
	initialEnviron []string
	executablePath string
	webUI          fs.FS
	values         tune.Values
	overrides      []tune.Override
	stderrLevel    *slog.Level

	file          *settings.File
	configuration settings.Settings
	baseURL       *url.URL
	nonLoopback   bool
	containerHTTP bool
	installs      []component.Install
	components    []launch.Development
	environment   map[string]string

	recovery           []component.Journal
	blocked            []string
	configuredAdapters map[string]bool
	writesReady        chan struct{}
}

// start 装配 Core，状态库接管前的失败由入口清理临时目录。
func start(ctx context.Context, options Options, temporary bool) (_ *Core, err error) {
	var c *Core
	defer func() {
		if options.Embedded && c == nil && err != nil && err != context.Canceled {
			slog.Error(fmt.Sprintf("Core startup failed: %v", err), "error", err)
		}
		if c == nil && temporary {
			if removeErr := os.RemoveAll(options.DataDir); removeErr != nil {
				err = errors.Join(err, removeErr)
			}
		}
	}()

	// 1. 解析参数并冻结可执行文件与环境快照，供进程重启复用。
	s, err := parseStartupOptions(ctx, options)
	if err != nil {
		return nil, err
	}

	// 2. 先建立日志输出。嵌入模式在取得状态目录锁前检查只读输入。
	if err := s.bootstrapCore(); err != nil {
		return nil, err
	}
	s.core.temporary = temporary
	defer func() {
		if c == nil {
			if s.core.releaseOwners != nil {
				s.core.releaseOwners()
			}
			if closeErr := s.core.output.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	if s.options.ValidateBeforeOpen {
		if err := s.validateStartupSources(true); err != nil {
			return nil, err
		}
	}
	store, err := state.Open(ctx, s.dir)
	if err != nil {
		if ctx.Err() == context.Canceled && launch.StartupCleanupError(err) == nil {
			return nil, context.Canceled
		}
		return nil, err
	}
	c = s.core
	c.store = store

	// 3. 从开库成功起，所有失败都走同一条停机路径，保留启动与清理两侧的错误。
	if err := s.initialize(ctx); err != nil {
		c.err = err
		if ctx.Err() == context.Canceled && launch.StartupCleanupError(err) == nil {
			c.err = nil
		}
		shutdownErr := c.shutdown()
		if c.err == nil && shutdownErr == nil {
			return nil, context.Canceled
		}
		return nil, errors.Join(err, shutdownErr)
	}
	c.startLoop(ctx)
	return c, nil
}

// initialize 从已上锁的状态目录恢复组件。所有阶段成功后才开放写入。
func (s *startup) initialize(ctx context.Context) error {
	// 1. 用状态库中的安装身份核对开发组件，同时校验监听条件。
	installs, err := s.core.store.Component.Installs(ctx)
	if err != nil {
		return err
	}
	s.installs = installs
	if err := s.validateStartupSources(false); err != nil {
		return err
	}

	// 2. 应用实际日志、认证和代理设置，再构造会继承环境的运行服务。
	if err := s.applyStartupSettings(ctx); err != nil {
		return err
	}

	// 3. 装配业务服务并发布本次运行配置，供恢复流程使用。
	if err := s.assembleCore(ctx); err != nil {
		return err
	}

	// 4. 清理 Journal 候选并确认旧进程状态，后续操作只读取恢复后的状态。
	if err := s.recoverStartup(ctx); err != nil {
		return err
	}

	// 5. 注册插件服务并处理预装，按启动选项开放 HTTP 读取。
	if err := s.prepareComponents(ctx); err != nil {
		return err
	}

	// 6. 恢复已启用安装包，再激活开发 Adapter 与其余开发组件。
	if err := s.startComponents(ctx); err != nil {
		return err
	}

	// 7. 先回收资源，再发布路由并接纳元数据写入。
	return s.collectAndOpenWrites(ctx)
}

// startComponents 先恢复已启用安装包，再按开发组件的依赖顺序启动。
func (s *startup) startComponents(ctx context.Context) error {
	if err := s.restoreInstalled(ctx); err != nil {
		return err
	}
	return s.core.startDevelopmentComponents(ctx, s.components, s.blocked)
}

// collectAndOpenWrites 完成启动回收后发布路由并接纳元数据写入。
// 进入回收前 ctx 已取消，或回收返回错误时，保留元数据写入门禁。
func (s *startup) collectAndOpenWrites(ctx context.Context) error {
	// 1. 检查进入回收前的上下文状态，再回收未引用资源。
	if err := ctx.Err(); err != nil {
		return err
	}
	c := s.core
	if _, err := gc.Collect(ctx, c.store, secret.New(c.store.Component), filepath.Join(s.dir, "packages")); err != nil {
		return err
	}

	// 2. 路由接管派发后，才允许元数据写入进入运行队列。
	c.assembly.router.Start()
	close(s.writesReady)
	return nil
}
