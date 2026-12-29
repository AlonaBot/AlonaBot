# 插件数据

本页说明插件会话记录、数据表、KV 与文件的浏览、修改、导出和清理端点，面向管理客户端作者与维护这些接口的贡献者。
更新时机：插件数据端点、键编码或清理范围变化时。

本页的路径都以 `/api/v1/plugins/{id}` 开头。

## 会话记录

| 端点 | 作用 |
| --- | --- |
| `GET /conversations` | 列出会话记录，每项包含 `key`、`entries` 和 `updated_at` |
| `DELETE /conversations/{key}` | 清除一个会话的记录 |

`key` 由组件决定，管理端不应解析它。它是 1～256 字节的 UTF-8 文本，使用时把完整的键百分号编码为**一个**路径段。服务端只解码一次，斜杠、冒号、反斜杠和点段都原样保留。

## 选择代次

数据端点都可以带 `?generation=<代次 ID>`，省略时使用当前代次。保留的旧代次只能读取。

文件不属于某个代次，修改或清理文件不会随代次回退而恢复。

## 数据表

| 端点 | 作用 |
| --- | --- |
| `GET /data/tables` | 列出表、行数、列定义和是否可写 |
| `GET /data/tables/{table}/rows` | 分页读取行，返回 `rows` 和 `total` |
| `POST /data/tables/{table}/rows` | 插入一行，返回 `rowid` |
| `PATCH /data/tables/{table}/rows/{rowid}` | 修改一行 |
| `DELETE /data/tables/{table}/rows/{rowid}` | 删除一行 |

- 查询参数：`where.<列名>=` 按值筛选，`order=<列名>` 排序，`desc=1` 倒序，`offset` 与 `limit` 分页。
- 写入时发送 `{"values":{"列名":值}}`，二进制值写作 `{"$base64":"…"}`。
- `_alonabot_` 开头的内部表、视图、虚拟表和没有 `rowid` 的表只能读取。

表与 KV 的列表每页缺省 50 条，最多 500 条。

## KV

| 端点 | 作用 |
| --- | --- |
| `GET /data/kv?prefix=` | 按前缀分页列出 `key`、`size` 和 `updated_at` |
| `GET /data/kv/{key}` | 读取 `value_base64`，内容是 UTF-8 时另有 `text` |
| `PUT /data/kv/{key}` | 写入，`value_base64` 与 `text` 二选一 |
| `DELETE /data/kv/{key}` | 删除 |

键同样编码为一个路径段。键和值的限制见[键值存储](https://alonabot.github.io/docs/tutorial/storage#键值存储)。

## 文件

| 端点 | 作用 |
| --- | --- |
| `GET /data/files?path=` | 列出目录，`path` 省略时为根目录 |
| `GET /data/files/content?path=` | 下载文件 |
| `PUT /data/files/content?path=` | 上传文件，请求体为文件内容。`overwrite=1` 允许覆盖 |
| `POST /data/files/mkdir` | 新建目录，`{"path":"…"}` |
| `POST /data/files/rename` | 重命名或移动，`{"from":"…","to":"…"}`，不覆盖已有的文件 |
| `POST /data/files/delete` | 删除，`{"path":"…","recursive":true}` |

路径必须是数据目录内的相对路径，不能包含 `..`、反斜杠和符号链接。

## 导出与清理

- `GET /data/export` 下载 ZIP，包含数据库的快照和全部文件。
- `POST /data/clear` 清空数据，必须带 `{"confirm":true}`。它删除可写表中的行、全部 KV 和插件文件，保留表结构与迁移记录。

清理先处理数据库，再处理文件。文件清理失败时返回错误，已清空的数据库行不会恢复。
