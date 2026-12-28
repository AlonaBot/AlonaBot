# Unreleased

### Added

- Adapter authors can use `Permission(...)` on an action definition to declare which users may have the Agent run that platform action. The `permissions` that an administrator sets in the tool policies can only restrict it further. Platform permissions such as `chat_admin` count only for the conversation that triggered the call, so an administrator of one group cannot have the Agent act on another group. ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- In a call triggered by a Core administrator, plugins can use `packages.Update(ctx, id)` to update an installed component to its latest GitHub release. A component that is already up to date is not restarted. Core rejects the update if the latest release is older, if the new version would break components that depend on it, or if the component is handling the current call. ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))

### Changed

- By default, the Agent can now run only read-only platform actions. Actions that change something, such as muting or removing members and leaving a group, and actions without a declared effect are disabled by default. Saved policies stay unchanged. If you have not set a policy for such an action and still want the Agent to use it, enable it in the WebUI under **Profiles → Tools**. This also applies to actions for which you set only user permissions. Direct calls from plugins are not affected. ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- Platform permissions in the `permissions` that an administrator sets for a platform action also count only for the conversation that triggered the call. ([#560](https://github.com/AlonaBot/AlonaBot/pull/560))
- Disabling the Agent for a profile now also blocks requests from other plugins on behalf of its chats. With a compatible Agent, administrators can restore access with `/agent on`. ([#564](https://github.com/AlonaBot/AlonaBot/pull/564))
