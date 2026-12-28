# 启动装配

本页说明 CLI 与库模式如何装配 Core、选择组件资源入口并接线管理服务与插件测试，面向修改启动流程、构建入口或测试套件装配的贡献者。
更新时机：启动阶段、资源入口、HTTP 与插件 RPC 接入或 Harness 装配变化时。

## 启动阶段与停机

CLI 根入口和 `run` 共用信号 context，覆盖开发构建、Core 和热重载。`internal/core/app/app.go` 提供 `Start`、`Core.Wait` 和嵌入模式的 `Core.Handler`，`start.go` 编排内部启动阶段。`options.go` 解析参数，`settings.go` 校验启动输入并发布设置，`outbound.go` 准备出站环境。`state.Open` 成功前由启动入口释放临时目录、组件登记和日志输出，成功后由 `Core.shutdown` 负责清理。

`restore.go` 先恢复 Journal 和运行状态，再按启用记录恢复组件。`development.go` 先让开发 Adapter 完成 REGISTER，再按实际能力检查其余开发组件。热重载产物在独立目录构建，运行队列核对当前身份和依赖后才换槽。`lifecycle.go` 停止接纳请求并等待后台任务，排空 Router 和 Hook，再按同一个起点停止各组件。CLI 在 `Core.Wait` 返回后取消并等待轮询，最后按 `restart.go` 提供的 `RestartSpec` 交接进程。

## 组件资源入口

单组件构建选择一个资源入口，库应用合并依赖图中的组件入口。构建器按所选 SDK 的依赖图定位 `internal/shared/componentresources/lookup.go`，旧 SDK 沿用 `internal/componentresources/lookup.go`，作者入口可继续使用 `sdk.Run`、`adapter.Run` 或 `embedded`。本地 SDK 直接走 overlay，缓存 SDK 在临时模块视图中使用原版本源码的副本。库模式在验证组件身份后传递绑定；插件在运行锁内绑定资源、冻结登记并收集路由，随后进入握手。Adapter 保留 Session 描述的认证诊断路径，正常启动时将相同绑定交给配置对象。

## HTTP 与插件 RPC

`components.go` 构建安装器、配置编辑器和 Profile 编辑器。预装、插件 RPC 和 HTTP 共用同一组逐组件锁。`assembly.go` 在组件启动前注册配置补丁、包操作和 Profile 服务，并为每个 Adapter 单独绑定私有服务和连接身份。

`http.go` 先接入组件代理。无监听的嵌入宿主只取得公开处理器，插件 RPC 仍可用。启用监听时，`api.go` 组装后台路由，`http.go` 挂载登录、受保护的接口、页面和 WebUI。启动回收完成且 Router 开始派发后，`writesReady` 开放写入。元数据写入及写后回收串行执行，调试调用、进程生命周期和自更新沿用各自的并发控制。

`slots.Registry` 提供当前组件和遥测读视图，`slots.Queue` 串行接纳变更。请求在接纳后即使取消，也要等待操作交回资源。`slots.Controller.RestartManaged` 在同一次操作内停止旧实例并重新启用组件。`NotifyLogLevel` 向已激活的 Session 发送 `ServiceLogSetLevel` 并校验回包。

## 插件测试 Harness

`plugintest` 通过 `app.Options.Harness` 传入本次启动的 `*inproc.Harness`。app 接入时钟、调度和分发观察，回填调试地址与凭证，并通过 `slots.Startup.Harness` 将同一对象交给组件启动流程，供开发组件读取测试资源与实例许可。
