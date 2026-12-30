# Unreleased

## Added

- Administrators can keep or customize the initial token and choose a custom token during rotation.
- The management API now returns tool descriptions reported by components.
- Breaking change: Rebuild plugins and the Agent together. Use `Message.Content`, `decide.Request.State`, `Text()` and `Chain()` for ordered text and media. Model-assisted tool approval preserves mandatory confirmation and falls back to the user when uncertain. [#597](https://github.com/AlonaBot/AlonaBot/pull/597)
