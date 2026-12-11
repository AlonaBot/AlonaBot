## [0.6.1] - 2026-12-11

### Added

- Component developers can use constants from `sdk/message` for the message-sending capability, chat scene names, and the `send_message` media sources and part fields ([#436](https://github.com/AlonaBot/AlonaBot/pull/436)).

### Changed

- Core consolidates active configuration, Profile properties, and adapter access modes into their owning tables, reducing the state database from 38 tables to 34. Released v0.6.0 databases upgrade on startup while preserving active settings, drafts, and permissions. Development databases that already applied the earlier unreleased migration 6 must be rebuilt or upgraded again from a schema 5 copy ([#438](https://github.com/AlonaBot/AlonaBot/pull/438)).

- `GET /api/v2/tools/policies` now returns `default: "unknown"` when no default policy is declared. API clients should display this as undeclared; `override: "inherit"` continues to indicate no override.
- Matched path commands emit one INFO summary on completion. Other matchers and unmatched handlers use DEBUG, while errors and permission denials retain WARN logs.

### Fixed

- Sleeping plugins retain their suspended state, localized command catalog, and dynamic operation declarations across Core restarts. Future scheduled work wakes them on demand; offline changes to resident policies start them normally, and invalid package resources retain a specific failure reason.

[0.6.1]: https://github.com/AlonaBot/AlonaBot/releases/tag/v0.6.1
