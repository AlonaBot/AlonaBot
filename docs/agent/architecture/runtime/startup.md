# 启动装配

本页说明 CLI 与库模式如何装配 Core、选择组件资源入口并接线管理服务与插件测试，面向修改启动流程、构建入口或测试套件装配的贡献者。
更新时机：启动阶段、资源入口、管理服务接线或 Harness 装配变化时。

## 启动阶段与停机

CLI 根入口和 `run` 共用信号 context，覆盖开发构建、Core 和热重载。`internal/core/app/start.go` 编排启动阶段，`assembly.go` 装配业务服务，`management.go` 接线管理服务与 HTTP，`settings.go` 发布和重载 Core 设置，`lifecycle.go` 负责运行循环、停机与重启交接。开发 Adapter 先完成 REGISTER，app 再按实际能力检查其余开发组件。热重载产物在独立目录构建，app 在 组件运行队列内核对当前身份和依赖，通过后才换槽。Core 停机停止管理接纳并取消、等待管理任务，排空 Router 和 Hook，再按同一个起点停止各组件。CLI 在 Core.Wait 返回后取消并等待轮询，最后消费 app 的 RestartSpec。

## 组件资源入口

单组件构建选择一个资源入口，库应用合并依赖图中的组件入口。构建器按所选 SDK 的依赖图定位 `internal/shared/componentresources/lookup.go`，旧 SDK 沿用 `internal/componentresources/lookup.go`，作者入口可继续使用 `sdk.Run`、`adapter.Run` 或 `embedded`。本地 SDK 直接走 overlay，缓存 SDK 在临时模块视图中使用原版本源码的副本。库模式在验证组件身份后传递绑定；插件在运行锁内绑定资源、冻结登记并收集路由，随后进入握手。Adapter 保留 Session 描述的认证诊断路径，正常启动时将相同绑定交给配置对象。

## 管理服务接线

`internal/core/app/management.go` 装配安装、启停、配置生效和实例管理，用同一组逐组件锁协调 HTTP、插件 RPC 与预装。`slots.Registry` 提供当前组件和遥测读视图，`slots.Queue` 串行接纳变更。请求在接纳后即使取消，也要等待操作交回资源。`slots.Controller.RestartManaged` 在同一次操作内停止旧实例并重新启用组件。`NotifyLogLevel` 向已激活的 Session 发送 `ServiceLogSetLevel` 并校验回包。

## 插件测试 Harness

`plugintest` 通过 `app.Options.Harness` 传入本次启动的 `*inproc.Harness`。app 接入时钟、调度和分发观察，回填调试地址与凭证，并通过 `slots.Startup.Harness` 将同一对象交给组件启动流程，供开发组件读取测试资源与实例许可。
