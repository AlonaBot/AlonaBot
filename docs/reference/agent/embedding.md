# 向量生成

本页说明 `llm.Embed` 的请求、响应与 Schema，面向需要文本向量的组件作者。
更新时机：Embed 服务目标、字段或 Schema 版本变化时。

## `llm.Embed`

llm.Embed(ctx context.Context, req llm.EmbedRequest) (llm.EmbedResponse, error) 直接调用 EmbedService，目标为 @agent/llm.embed（EmbedServiceName = "llm.embed"）。

## 请求与响应

EmbedRequest 包含 Inputs []string（inputs，至少一条）与 Model string（model,omitempty，空值使用 Agent 全局 embedding_model）。

EmbedResponse 包含 Vectors [][]float32（vectors，与输入同序）、Model string（model，实际模型配置名）、InputTokens *int（input_tokens,omitempty，Provider 未提供时缺失，提供零时保留）。

## 校验与 Schema

输入校验归 Agent。Schema ID 分别为 github.com/AlonaBot/AlonaBot/sdk/llm.EmbedRequest 与 github.com/AlonaBot/AlonaBot/sdk/llm.EmbedResponse，版本均为 1。
