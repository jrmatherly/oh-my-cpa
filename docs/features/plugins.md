# Plugins

## Plugin store

The plugin store reads CPA's built-in `official` registry plus `plugins.store-sources`.
The [OMC-Community plugin registry](https://github.com/omc-community/omc-plugins) is
managed through **Console Settings → Updates & plugins** or the plugin sources list
(`omc_plugin_source_enabled`, on by default). Both default registries also list external
community code, so the console names each entry by who listed it and who maintains its
repository: plugins published directly under a default registry's own GitHub organization
(`omc-community` for the OMC-Community registry, `router-for-me` for CPA's official
registry) install after one confirmation. So do the plugins of this console's own publisher, which
show as **Trusted**: the registry must be `registry.json` on the `main` branch of a repository of
the GitHub account `jrmatherly`, and the code repository must belong to that account. Every other
entry requires typing the plugin ID to confirm running code inside the gateway.

A source that you add from `https://raw.githubusercontent.com/` is named after its repository,
such as `jrmatherly/cpa-gateway-identity`, when its address names a branch: `main`, `master` or
`refs/heads/<branch>`. Every other source that you add is named after its host, because GitHub
also serves pull requests and the commits of forks under the address of the original repository.

## Plugin pages

Installed plugin pages open through OMC's authenticated same-origin host; CPA does not
need to be reachable from the browser. Treat installation as granting trusted code access:
native management responses can include configuration credentials, and a page written for
CPAMC reads the gateway credential from browser storage, where the console mirrors it
before the page loads. Sign-out, a refused session check, the next sign-in, and a console
opened by another person or by a role other than Admin withdraw it.
Configuration-affecting
calls through the Plugin Host are audited, serialized and backed up. See
[Architecture](../dev/architecture.md#trusted-plugin-pages) for fixed-origin and header boundaries.
