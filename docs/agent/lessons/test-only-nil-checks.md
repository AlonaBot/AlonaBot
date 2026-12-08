# 为测试在生产代码里加判空

## 摘要

管理页代理为测试加了判空，正式装配始终提供凭证登记表。

## 发生了什么

[#379](https://github.com/AlonaBot/AlonaBot/pull/379) 为私有插件管理页增加了请求期凭证。开发中的 `ServeWithIsolation` 在签发前检查 `s.AdminGrants != nil`。[收尾提交](https://github.com/AlonaBot/AlonaBot/commit/3b4e87848191f6af472b7e19980cad894b26332c) 删除了这处仅供测试的判空和冗余的 CRUD 测试。

## 为什么没拦住

`TestCRUDMainPaths` 给管理服务和代理注入了同一张登记表，并用代理签发的凭证发起替换。用例走的是正常签发路径。判空留下了另一条路径：若登记表缺失，代理会跳过签发。

## 现在靠什么防住

Core 启动时创建 `PageGrants`，由 HTTP 代理和管理服务共用。代理在私有插件管理页请求中直接使用它签发凭证。生产代码里是否加了只供测试的分支，目前靠审查。

## 教训

只为测试加的判空不是多一层保险。它留下一条正式装配走不到的路径，装配真的出错时还会掩盖问题。规则见[边界检查](../standards/code-structure.md#只在边界做检查不做防御性编程)与[测试提交规则](../standards/tests.md#测试提交规则)。
