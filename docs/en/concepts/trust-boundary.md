# Trust boundaries

- **Plugins are trusted code**: they run as the same OS user as Core and can do anything that user can. Process isolation limits faults; it is not a security sandbox, so install only components you trust.
- **Plugin pages are untrusted**: plugin HTTP responses get a forced sandbox CSP, Core strips cookies the plugin sets, and management credentials are removed before forwarding.
- **Platform users are untrusted**: identity and permissions come only from trusted Adapter metadata and Core settings.
- **Management entry**: the management API is served only under the `base_url` host and uses the management token, cookies and CSRF; when listening on a non-loopback address, `base_url` must be https or trusted reverse proxies must be configured. See the [management reference](../reference/management/settings.md#core-settings-and-http-entry-point).
