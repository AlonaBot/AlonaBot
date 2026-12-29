# 用量统计

本页说明模型用量的管理查询端点、统计字段含义和组件内的本人用量查询，面向管理客户端作者与维护用量契约的贡献者。
更新时机：用量查询参数、统计字段或 `core.agent.usage` 契约变化时。

用量来自组件上报的[模型请求事件](executions.md#模型请求)，保存在状态库中。关闭文件日志或清理执行记录后仍可查询。

## 管理端查询

`GET /api/v1/usage` 按请求开始时间统计。响应始终包含合计 `totals`，时间趋势 `trend` 和分组 `groups` 只在请求时返回，各部分出自同一份快照。

| 参数 | 说明 |
| --- | --- |
| `from`、`to` | 必填，Unix 毫秒，包含 `from`、不含 `to` |
| `bucket` | 趋势的时段粒度：`hour`、`day` 或 `month`。填写后返回 `trend` |
| `trend` | 可选，`true` 或 `false`，缺省时由是否填写 `bucket` 决定。为 `true` 时必须填写 `bucket`；为 `false` 时不返回 `trend` |
| `group_by` | 可选，`model`、`user`、`chat`、`plugin`、`key`，多个用逗号分隔。填写后返回 `groups` |
| `timezone` | IANA 时区名，缺省为 Core 本地时区；趋势按当地整点、零点或自然月分段 |
| `instance`、`user`、`chat`、`plugin`、`provider`、`model` | 可选，精确筛选 |

参数无效时返回 `400`。

以下是 `bucket=hour&group_by=model,user,chat,plugin,key` 的响应：

```json
{
  "totals": {
    "requests": 2,
    "succeeded": 1,
    "fallbacks": 1,
    "rate_limited": 1,
    "cooldowns": 1,
    "first_delta_ms": 40,
    "first_delta_samples": 1,
    "duration_ms": 30,
    "duration_samples": 2,
    "tokens": {
      "input": 10,
      "output": 0,
      "reasoning": 0,
      "cache_read": 0,
      "cache_write": 0,
      "input_reported": 1,
      "output_reported": 0,
      "reasoning_reported": 0,
      "cache_read_reported": 0,
      "cache_write_reported": 0
    }
  },
  "trend": [{"from": 1797580800000, "to": 1797584400000, "requests": 2}],
  "groups": {
    "model": [{"provider": "p", "model": "m", "requests": 2}],
    "user": [{"instance_id": "one", "user_id": "1", "requests": 2}],
    "chat": [{"instance_id": "one", "chat_id": "9", "requests": 2}],
    "plugin": [{"plugin_id": "example", "requests": 2}],
    "key": [{"provider": "p", "key_id": "key-1", "requests": 2}]
  }
}
```

`trend` 和各分组的每一项都带有与 `totals` 相同的统计字段，示例只保留 `requests`。

### 统计字段

- **平均值**：`first_delta_ms` 和 `duration_ms` 是平均值，样本数为 `first_delta_samples` 和 `duration_samples`；没有样本时平均值为 `null`。
- **`cooldowns`**：报告了 `cooldown_ms` 的请求数。
- **成功率与回退率**：用 `succeeded`、`fallbacks` 分别除以 `requests`，`requests` 为 0 时不计算。
- **Token**：推理属于输出，缓存读写属于输入，不要与总量相加。
- **`*_reported`**：上游报告了该项的请求数。小于 `requests` 时，对应的合计不完整。

### 趋势

`trend` 覆盖整个查询区间，没有请求的时段 `requests` 为 0。夏令时回拨时，重复的小时按 Unix 毫秒区分；被跳过的日期不生成时段。

### 分组

`groups` 只包含 `group_by` 指定的维度。每个维度按请求数降序列出全部分组，没有数据时为 `[]`。

- `model` 按实际处理请求的模型统计，失败的请求也计入 `requests`。
- 后台任务没有用户或会话时，省略对应的 ID。

## 组件查询本人用量

任何已安装的组件都可以在活跃的父调用内调用 `core.agent.usage`，查询请求者本人的用量，字段定义见 [Go 契约](../../../../contracts/execution/usage.go)。

- **请求**只接受 `from_ms` 和 `to_ms`，包含起点、不含终点。
- **响应**为 `requests`、`tokens` 和按实际供应商与模型分组的 `models`。
- **用户与平台实例**由 Core 从父调用取得，组件不能指定其他用户。没有请求者时返回 `FAILED_PRECONDITION`。
