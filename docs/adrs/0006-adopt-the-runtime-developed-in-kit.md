# 0006: Adopt the runtime developed in Kit

## Status

Accepted

Supersedes [0003](./0003-optional-compaction-hook.md).

## Context

[Kit](https://github.com/akonwi/kit) seeded its agent runtime from this
repository at commit `69dc707` and developed it in Kit's repository, where it
was published as `github.com/akonwi/kit/droids`. There it became an autonomous
runtime: a droid owns admission, its model and tool loop, queued prompts,
steering, retries, built-in compaction, durable questions, and settlement,
behind a revision-checked Store contract with in-memory and SQLite adapters.
Its API differs from this repository's v0.4.0 facade (`New`, `Send`,
`Execute`, `Events`, and a `Load`/`Append` storage seam), which it replaced.

That API is now stable, and Kit consumes it only through its public packages.
Keeping it inside Kit ties its versions to Kit's releases, while two diverging
copies of droids would leave this module's users on the older design.

## Decision

This repository is the home of the runtime developed in Kit. Its source, tests,
and specification move here unchanged in behavior, under the module path
`github.com/akonwi/droids`:

- `droids` for the runtime, domain types, providers, tools, and MemoryStore;
- `droids/alarm` for opt-in durable alarms;
- `droids/sqlitestore` for the CGO-free SQLite Store;
- `droids/droidstest` for the scripted fake and Store conformance support;
- `droids/mcp` for MCP namespace tools and transport contracts;
- `droids/anthropicoauth` and `droids/openaicodex` for OAuth protocol helpers.

[`docs/spec.md`](../spec.md) is the normative specification. The architecture
decisions Kit recorded while developing the runtime remain in Kit's repository
and are linked from the specification; new decisions about the runtime are
recorded here.

No package in this module imports Kit. Kit depends on tagged versions of this
module, and changes it needs are made and released here first.

The runtime's built-in automatic compaction replaces the application-managed
compaction hook proposed in [0003](./0003-optional-compaction-hook.md). The
decisions in [0002](./0002-file-content-api.md),
[0004](./0004-provider-owned-model-catalogs.md), and
[0005](./0005-openai-codex-provider.md) carried into the runtime in the forms
the specification describes.

## Consequences

- v0.5.0 is a breaking release: the v0.4.0 facade is removed rather than kept
  beside the runtime that replaced it.
- The runtime is versioned independently of Kit, which pins a release.
- A change spanning droids and Kit takes two steps: release droids, then
  update Kit.
- `cmd/chat` uses the new API.

## Related

- [0001: Record architecture decisions](./0001-record-architecture-decisions.md)
- [`../spec.md`](../spec.md)
- [Kit ADR 0004: Model a droid as an autonomous agent runtime](https://github.com/akonwi/kit/blob/main/docs/adrs/0004-droids-agent-runtime-boundary.md)
- [Kit ADR 0104: Consume droids as an external module](https://github.com/akonwi/kit/blob/main/docs/adrs/0104-consume-droids-as-an-external-module.md)
