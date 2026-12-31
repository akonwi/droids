# 0014: List each Codex account's own models

## Status

Accepted. Extends `Providers.RefreshModels`, which refreshes the models.dev
catalog, to OpenAI Codex.

Moved from [Kit ADR 0082](https://github.com/akonwi/kit/blob/f2ea6aa85281a2b3958f581cce95417329abd790/docs/adrs/0082-list-each-codex-accounts-own-models.md), where it was decided while droids was developed in Kit.

## Context

OpenAI Codex models are served through a ChatGPT subscription, not the public
OpenAI API, and models.dev doesn't describe them. Which models a subscription
may use depends on the account's plan and changes as OpenAI releases and
withdraws models. Each model also has its own reasoning efforts and context
window.

The ChatGPT Codex service describes the account's models at
`GET https://chatgpt.com/backend-api/codex/models?client_version=X`. The
request authenticates like a Codex request, with the account's bearer token
and `chatgpt-account-id`. The response is `{"models": [...]}`. Each model has
a `slug`, `display_name`, `visibility` (`list`, `hide` or `none`),
`supported_reasoning_levels`, `context_window` and `input_modalities`, plus
dozens of fields for the Codex CLI's own features. `client_version` is
required, and the service lists only the models a client of that version
supports: an old version gets an empty list.

An application's clients may reject a whole model catalog if one model in it
breaks their contract, so a model the service describes in a way droids can't
carry must not be listed. Conversations keep the model they were created with,
so a model the service stops offering must keep working for the conversations
using it, including after the application restarts offline.

## Decision

### droids fetches the account's listing

The `OpenAICodex` provider fetches the account's listing whenever
`Providers.RefreshModels` runs, alongside the models.dev catalog. It names a
pinned, reviewed Codex client version, `0.173.0`. The version is raised
deliberately, together with the reviewed catalog, after checking the models it
adds work with droids' Codex requests. The request has a 15-second timeout,
refuses redirects, and reads at most 16 MiB.

A provider without credentials fetches nothing. Any other failure, including
an expired login, leaves the provider's models as they were and goes to the
optional `RegistryOptions.ModelListingFailure`. It never fails
`RefreshModels`, so the models.dev catalog still refreshes. Failure messages
carry no credentials.

### Projection

Each model is decoded and checked on its own, and one droids can't use is left
out of the listing without affecting the others:

- The slug becomes the model ID. It must be renderer-safe text of at most 256
  bytes, without slashes or whitespace.
- The display name becomes the model's name. An unusable name falls back to
  the ID.
- The reasoning levels are the efforts droids supports (`none` through
  `max`) that the model lists, in droids' order. Efforts droids doesn't know,
  such as the Codex CLI's `ultra` mode (which that client sends as `max`), are
  dropped. A model with no known effort doesn't reason.
- The context window must be between 1 and 10,000,000 tokens.
- Inputs are text, and images when the model lists them. A model without text
  input is left out. A model that omits its modalities takes both, as the
  Codex CLI does.
- The rest is fixed for every Codex model: the Codex Responses API, an output
  limit the provider controls, and a 128,000-token output reservation, capped
  at the context window.

A listing adds at most 256 models, and the first description of a slug wins.

### Listed and served models

The provider lists exactly the models with `list` visibility. A listing with
no usable listed models changes nothing. Every model the provider served
before stays served unlisted, as models.dev models do after a refresh, so
conversations, child droids and the compaction model that use one keep
working. New
choices accept listed models only.

The reviewed catalog built into droids is the listing until a fetched or
cached one replaces it. It also always serves, unlisted, the reviewed models
the service hides or no longer offers.

### Cache

`OpenAICodex.ModelCache` optionally persists the listing for one account,
identified by the provider scope droids already binds Codex transcripts to.
The cache holds the listed models and, unlisted, the models the service hides
or a previous listing had that this one doesn't, up to 256. Reviewed models
need no retention. When the registry is built, a cache for the configured
account replaces the reviewed listing. droids reads that account from the
credentials without refreshing or saving them. A cache for another account is
ignored. Each cached model is checked as a fetched one is.

### Account changes

A listing is only ever listed for the account it was fetched for:

- A refresh applies, records and caches a listing only if its account is still
  the configured one when the refresh commits.
- A refresh that finds no credentials returns the provider to the reviewed
  listing.
- `ResetProviderModels` returns a provider to the reviewed listing at once and
  discards its refreshes already in flight. Applications call it when the
  provider's credentials change.
- A cache is restored only for its own account.

In each case the models the provider listed stay served unlisted.

## Consequences

- Each account sees the models its plan offers, and new models appear without
  a droids release once the pinned client version covers them.
- The listing is current to within a day, or immediately after a manual
  refresh or a login. A model withdrawn in between fails its request with the
  service's reason.
- A model can be listed without its own review. Its metadata comes from the
  service, and droids' Codex request shape must suit it. Pinning the client
  version keeps models that need newer Codex client behaviour out.
- After switching accounts, conversations on models only the previous account
  offered stay served until the registry is rebuilt. After that, they no
  longer resolve unless the reviewed catalog has them.
