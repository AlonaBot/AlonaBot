# 开发教训

这里记录 AlonaBot 已发生的问题、漏检原因和现行防护。修复同类问题或审查相关改动时，可以先找一篇对照。

## 收录标准

收录确实发生过、原因不明显且可能再犯的问题，以及维护者在审查中反复纠正的做法。每篇链接到实际 PR、提交或 CI 运行。尚未发生的风险不单独收录。

## 怎么写

- 每个主题一篇，文件名用小写英文单词和短横线，不加编号或日期。
- 固定五节：摘要、发生了什么、为什么没拦住、现在靠什么防住、教训。用可核对的事实写清因果，控制在一分钟内读完。没有代码或自动检查兜底时，写「目前靠审查」。
- 规则以[编码规范](../standards/README.md)为准。条目说明经过与原因，链接到规则。缺少规则时在对应规范页补齐。
- 符合标准的条目随修复 PR 一起提交，无需另行征求同意。同类问题更新原有条目。
- 只用可公开的证据。省略个人姓名、维护者聊天原话、真实用户数据、私有地址和本机路径。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`activation-log-matching.md`](activation-log-matching.md) | Core 改了启动日志，仍等旧正文的端到端用例在发行时超时 |
| [`configuration-service-compatibility.md`](configuration-service-compatibility.md) | 旧 SDK 没有准备服务，Core 直接调用导致配置无法应用 |
| [`transaction-cancellation.md`](transaction-cancellation.md) | 异步回滚留下 `sql.ErrTxDone`，导致 Core 把取消记成严重故障 |
| [`test-only-nil-checks.md`](test-only-nil-checks.md) | 代理为测试检查登记表是否为空，正式装配始终提供该表 |
| [`sdk-public-api-changes.md`](sdk-public-api-changes.md) | 未经同意更换命令参数写法并新增方法，审查指出后在合并前撤回 |
| [`tracing-in-business-code.md`](tracing-in-business-code.md) | 采集调用步骤时逐个修改业务函数，并沿用层层传递的 `trace` 参数 |
