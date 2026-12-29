# Changelog

Version directories contain `en.md` and `zh-CN.md`. Add user-visible changes to `unreleased/`; prepare the version directory before building a release. Keep entries under Added, Changed, Deprecated, Removed, Fixed or Security, omitting empty sections. Put linked PR numbers in parentheses at the end of the relevant entry, one space after the final punctuation, e.g. `Fixed sign-in. (#115)`.

Each changelog covers changes shipped by its own repository. Other components document their versions, features and fixes in their own repositories. Mention a dependency only when it changes how readers use a feature shipped here.

Write each entry as a complete sentence. Start with what users or developers can do, or what works differently. Use API names when they help readers find the change. Keep implementation details in the source PR. If a change requires readers to update a command, configuration or component, say who needs to act and what to do in that entry. Leave routine deployment steps to the deployment guide. For changes that need no action, describe the result and omit compatibility boilerplate.

Each `v<SemVer>/{en,zh-CN}.md` file contains one Keep a Changelog version section headed by `## [<SemVer>] - YYYY-MM-DD`, using the actual release date, with `###` subsections. Keep these source headings: the Core API extracts versions and dates from them. The GitHub Release renderer replaces them with `## English` and `## 简体中文`; the Release title supplies the version.

`go run ./scripts/release-notes --version 0.1.0` renders English followed by Simplified Chinese and strips HTML comments. `scripts/dist` writes the same text to `release-notes.md`. Release creation uses that generated file through `--notes-file`; generated GitHub commit summaries are not the release body. When correcting published notes, update the repository first and regenerate the GitHub Release body from the merged text.

[简体中文](README.zh-CN.md) · [v0.8.0](v0.8.0/en.md) · [v0.7.0](v0.7.0/en.md) · [v0.6.1](v0.6.1/en.md) · [v0.6.0](v0.6.0/en.md) · [v0.1.0](v0.1.0/en.md)
