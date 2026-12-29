# 开发运行与热部署

本页说明怎样用源码构建的 CLI 运行示例和开发中的组件，面向在本机调试 Core 的贡献者。
更新时机：`alonabot run` 的启动方式或热重载行为变化时。

命令都在仓库根目录执行。先[构建 CLI](environment.md#准备环境)。

## 运行示例

```fish
bin/alonabot run ./examples/plugins/lifecycle --data-dir ./data
```

在同一个终端输入 `/ping`，收到 `pong`。按 Ctrl-C 停止。

同时运行多个 Core 时，每个 Core 使用自己的数据目录和监听端口。

## 新建组件并热重载

```fish
bin/alonabot init ./alonabot-plugin-hello
bin/alonabot run ./alonabot-plugin-hello
```

输入 `/hello`，收到 `Hello AlonaBot`。保持运行，修改源码、翻译或配置后再次输入 `/hello`，就能看到新的回复。

- 新程序构建失败时，原来的组件继续运行。
- 组件的 SDK 与当前 Core 的协议不兼容时，`run` 与 `test` 在创建状态库之前拒绝。重载时遇到不兼容会报告原因，原来的组件继续运行。
- `--reload=false` 关闭热重载。

不经过终端注入消息，或在同一个进程中调试 Core 与组件，见 [devbot 示例](../../examples/devbot/README.zh-CN.md)。

## 组件作者的文档

下列用法由文档站维护：

- 命令与参数：[CLI 参考](https://alonabot.github.io/docs/reference/cli)
- 用 `plugintest` 测试插件：[测试](https://alonabot.github.io/docs/tutorial/testing)与[测试进阶](https://alonabot.github.io/docs/advanced/testing)
- 在 Go 程序中运行 Core：[嵌入与独立运行](https://alonabot.github.io/docs/tutorial/embedded)

修改 `plugintest` 或 `embedded` 本身时，对应的测试见[已有测试入口](verification.md#已有测试入口)。
