# Versioning and compatibility

v0.1.0 is the first released interface/state baseline. Maintain later migrations/public changes as follows:

- Keep published Core state migrations unchanged, including internal/core/state/schema.sql. New tables/columns/constraints use new SQL migrations appended to migrations. Verify previous-release upgrades preserve data and fresh databases reach the final schema.
- Update all callers together for internal signatures/fields/meaning. Explain SDK/protocol/component version effects and upgrade procedures in changelog.
- Compatibility measures target released callers/formats, preserving error handling/data meaning without zero-value reinterpretations.
- Maintain managed SQLite migration APIs; configuration formats have no version/migrations; effective revisions track concurrent edits and runtime recovery. Sources/generators own generated files.
