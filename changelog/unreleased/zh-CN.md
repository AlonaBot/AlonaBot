# 未发布

## 新增

- 新部署首次登录时可保留或自定义管理令牌。在线更换时也可选择自定义令牌。
- 管理接口可返回组件上报的工具描述。
- 插件与 Agent 需同步重新编译。用 `Message.Content` 和 `decide.Request.State` 传入有序图文，用 `Text()` 提取文字或 `Chain()` 发送整链。工具审批可交给模型，保留强制人工确认，判断不明时询问用户。 [#597](https://github.com/AlonaBot/AlonaBot/pull/597)
- 通过安装预览再次安装同 ID 插件时，Core 会保留配置和数据并执行更新。同版本可以直接更新，降级需要确认。 ([#600](https://github.com/AlonaBot/AlonaBot/pull/600))
