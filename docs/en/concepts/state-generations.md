# State, generations and updates

**State ownership**: Core metadata (installs, generations, policies, profiles and more) lives in `state.sqlite`, read and written only by Core. Each plugin's business data lives in its own managed SQLite and is read and written by the plugin; Core copies candidates, admits them, and offers browse, export and clear operations to the management interface. The full list is in the [architecture map](../../zh-CN/architecture/state-ownership.md#状态归属).

**Generation**: one committed combination of program, initial configuration and data. Program updates, explicit reloads and configuration changes requiring a restart go through a candidate generation ([`internal/core/journal`](../../../internal/core/journal), [`internal/core/candidate`](../../../internal/core/candidate)):

1. Stop the old process, confirm its process tree exited, and copy the managed database into a candidate.
2. Start a new Session on the candidate and bring it to `PREPARED`.
3. At the single commit point, switch the Active generation and record COMMITTED in one transaction, then activate.
4. If any step fails before commit, discard the candidate and resume the old generation; if a failure happens after commit, keep the new generation marked Degraded for diagnosis.

**Configuration revisions**: fields declare `reload: hot | restart`, defaulting to `restart`. Applying configuration compares effective values after transformation, completion, correction and Secret resolution. Hot changes publish the base configuration, Profile views and base revision together within the current Session; in-flight Contexts retain their original snapshots. Mixed changes restart with the complete new configuration. Unchanged effective values preserve both revision and process. See [configuration management](../reference/management/config-updates.md#component-configuration-updates).

Normal restarts, hibernation wakeups and Core recovery use the current confirmed configuration revision. Rollback restores a retained generation's initial configuration and data: if G1 starts with A, hot-updates to B and is later replaced by G2, rolling back to G1 restores A.

**Installation**: a package is preflighted (controlled extraction, manifest, platform and build-info checks) and then moved into an immutable package directory. Online installs bind the source repository and verify the archive against the digest from the GitHub Release; later updates keep checking source and identity ([`internal/core/packages`](../../../internal/core/packages), [management reference](../reference/management/install.md#component-installation)).

**Why**: a failed update returns to a complete, consistent old state instead of "new program, half-migrated data". Core state schema changes are added as ordered migrations; see [coding standards](../standards/compatibility.md#versioning-and-compatibility).
