# 运行中的配置发布

`internal/core/manage` 拥有配置 apply 的逐组件操作，RPC 等待位于 Core 元数据运行循环外。`state/component` 在 `active_config` 一行保存当前代次、修订号和完整生效配置，在 `config_operation` 保存发布操作，代次提交同事务替换生效配置。运行读取经 `EffectiveGenerationConfig` 与 `EffectiveGenerationSecretPaths` 取当前值；回滚继续读取原始 `GenerationConfig`。GC 同时保护生效配置、Pending 和未完成操作的秘密引用。旧热更新内容随生效配置替换，代次初始配置仍由 `generation` 保留。

`contracts/configschema` 按准备后的实际变化分类；`sdk.config.prepare/apply/discard/status` 复用 REQUEST/RESPONSE，原 Session 按 operation ID 保存结果。SDK 通过一个原子快照发布基础配置、有效 Profile 覆盖及基础修订，所有 Context 在建立调用时只读一次。组件的资源切换归 `OnConfigChanged`，Profile 原有即时覆盖入口保持原义。
