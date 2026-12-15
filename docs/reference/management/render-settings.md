# 渲染服务设置

本页说明 Core 保存的独立渲染服务地址与凭据，以及插件如何访问渲染服务，面向部署渲染服务的运维者。
更新时机：`render` 设置字段、校验或管理端点变化时。

## 部署与设置

按 [htmlrender 部署指南](https://github.com/AlonaBot/htmlrender/blob/v0.1.0/docs/deployment.zh-CN.md) 启动服务。在 Core 的 `core_config.json` 填入插件进程可访问的地址：

```json
{"render":{"endpoint":"http://127.0.0.1:8999","token":"${RENDER_TOKEN}"}}
```

两个字段缺省均为空。空地址停用渲染，空 token 适用于无需鉴权的服务。地址须为带主机的 HTTP(S) 基址，省略用户名、密码、查询和片段。手工文件中的无效地址在运行时校正为空，管理接口写入无效地址时返回 400。token 支持完整的环境变量引用。使用管理接口更新设置，或编辑文件后重读 Core 设置，下一次渲染立即使用新值。

## 管理端点

`GET`/`PUT /api/v2/core/render`。GET 返回 `{"endpoint":"http://renderer:8999","token":{"$secret_set":true}}`。PUT 返回 `{}`。

省略字段即保留，`endpoint: null` 也保留地址。token 接受字符串或完整环境变量引用，显式 `null` 或空串清除。非法地址和提交占位对象返回 400。保存后下一次渲染生效。

## 插件访问

插件直接向受信任的服务发出 HTTP 请求。跨容器部署时填写插件容器可访问的服务名。HTTP 客户端沿用进程的 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，局域网渲染地址需直连时加入 `NO_PROXY`。Core 只向已就绪的组件提供设置。图片、素材和文档内容由插件与渲染服务直接交换。

插件用法见[渲染图片](../sdk/rendering.md)，协议见[渲染设置服务](../protocol/render-settings.md)。
