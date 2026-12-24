# 插件数据

本页说明插件会话记录、数据表、KV 与文件的浏览、导出和清理端点，面向管理员与管理客户端作者。
更新时机：插件数据端点、键编码或清理范围变化时。

## 会话记录

`GET /api/v1/plugins/{id}/conversations` 返回摘要；`DELETE /api/v1/plugins/{id}/conversations/{key}` 清除完整不透明键。

会话历史使用组件提供的不透明键。将完整键百分号编码为一个路径段，服务端只解码一次，保留斜杠、冒号、反斜杠与点段；键须为 1～256 字节 UTF-8。

## 数据端点

`/api/v1/plugins/{id}/data/` 下的 tables/rows、kv、files、export、clear，见[数据处理器](../../../../internal/core/manage/data_api.go)

## 数据浏览与清理

数据浏览可选择只读保留代次。`/data/clear` 必须带 `{"confirm":true}`，删除可写表行（含 KV）和插件文件，保留表结构、迁移与目录。KV 遵循[存储规则](https://alonabot.github.io/docs/tutorial/storage#键值存储)，键编码为不透明路径段。文件路径保持相对路径，拒绝穿越和符号链接；清理或编辑文件独立于代次回退。
