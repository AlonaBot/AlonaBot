# Unreleased

## Changed

- `GET /api/v2/tools/policies` now returns `default: "unknown"` when no default policy is declared. API clients should display this as undeclared; `override: "inherit"` continues to indicate no override.
- Matched path commands emit one INFO summary on completion. Other matchers and unmatched handlers use DEBUG, while errors and permission denials retain WARN logs.

## Fixed

- Sleeping plugins retain their suspended state, localized command catalog, and dynamic operation declarations across Core restarts. Future scheduled work wakes them on demand; offline changes to resident policies start them normally, and invalid package resources retain a specific failure reason.
