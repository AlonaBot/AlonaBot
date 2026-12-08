# 运行中的配置发布

`internal/core/manage` 拥有配置 apply 的逐组件操作，RPC 等待位于 Core 元数据运行循环外。`state/component` 持有不可变 `config_revision`、`active_config` 指针和 `config_operation`，代次提交同事务创建有效修订。运行读取经 `EffectiveGenerationConfig` 与 `EffectiveGenerationSecretPaths` 取当前值；回滚继续读取原始 `GenerationConfig`。GC 同时保护当前修订、Pending 和未完成操作，清除脱离当前指针的修订。

`contracts/configschema` 按准备后的实际变化分类；`sdk.config.prepare/apply/discard/status` 复用 REQUEST/RESPONSE，原 Session 按 operation ID 保存结果。SDK 通过一个原子快照发布基础配置、有效 Profile 覆盖及基础修订，所有 Context 在建立调用时只读一次。组件的资源切换归 `OnConfigChanged`，Profile 原有即时覆盖入口保持原义。
