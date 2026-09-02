# 0005: Add an experimental OpenAI Codex provider

## Status

Accepted

## Context

The public OpenAI Responses API authenticates with project API keys. OpenAI's
Codex experience for ChatGPT subscriptions instead uses OAuth access tokens and
a Responses dialect served by ChatGPT:

```text
POST https://chatgpt.com/backend-api/codex/responses
```

The endpoint requires a bearer access token bound to a ChatGPT account id and
additional Codex headers. It is not the public OpenAI API, its model entitlement
is account-dependent, and its protocol may change independently from the
public Responses API.

Droids currently configures provider credentials when a registry is built. A
long-lived application such as Kit must refresh a short-lived Codex access
token while concurrent sessions continue using the same provider registry.
Droids also must not take ownership of an application's refresh token or
credential store.

## Decision

Add a distinct `OpenAICodex` provider with provider id `openai-codex` and API
identity `openai-codex-responses`. Do not add a mode to the existing `OpenAI`
provider. Applications select overlapping models explicitly, for example
`openai-codex/gpt-5.6-sol` rather than `openai/gpt-5.6-sol`.

### Credential boundary

`OpenAICodex` accepts a context-aware `OpenAICodexAccessSource`. It is invoked
for every provider request, including every model turn in a tool loop, and
returns only:

- the short-lived access token
- the account id bound to that token
- its optional expiry
- regulated-account routing metadata

The application owns refresh-token storage, refresh coalescing, rotation, and
account-change policy. A persisted session must remain bound to the same
ChatGPT account because opaque reasoning and function-call identities can be
account-scoped. The provider does not automatically retry a model request after
an authentication failure.

The separate `openaicodex` package implements protocol primitives for PKCE
browser authorization, headless device authorization, token exchange, and
refresh. It does not open a browser, render UI, run a callback server, or
persist credentials. It does not import the root `droids` package.

### Credential sink

The model endpoint is fixed to the exact ChatGPT HTTPS origin. The provider has
no public base URL, arbitrary-header, or SDK-option overrides. HTTP redirects
are disabled before a bearer token is sent. Authentication, account, and FedRAMP routing headers are controlled by the
provider. An optional HTTP client supports ordinary
transport concerns, but providing one is an explicit trust decision by the
embedding application.

OAuth endpoints and the public client identity are similarly fixed. Endpoint
overrides exist only as unexported test seams. OAuth responses are bounded and
errors are redacted; token responses are never included in diagnostics.

### Wire behavior

The initial implementation uses Responses SSE. WebSocket transport and response
compression are deferred. Droids sends the full neutral transcript with
`store: false` and retains encrypted reasoning data for stateless replay.
Codex-specific request defaults include:

- non-empty instructions
- low text verbosity
- automatic tool selection
- parallel tool calls
- `minimal` reasoning mapped to `low`
- `none` or `off` represented by explicit `none` effort

Live validation established that ChatGPT rejects the public Responses
`max_output_tokens` field with HTTP 400. Codex models therefore declare
provider-controlled output limits, omit that wire field, and reject an explicit
`Options.MaxTokens` rather than pretending to enforce it. Droids retains its
internal default as a context-reservation estimate.

The shared Responses event translator accumulates `response.output_item.done`
items. This handles terminal Codex responses that omit their `output` array and
allows the stream to finish immediately at a terminal event even if the
connection remains open.

Function calls retain their Responses item id in `ToolCall.Signature`. It is
replayed only to the same provider, while the public tool-call id remains the
id used to match `ToolResultMessage`.

### Models and accounting

Codex uses a small, manually reviewed static catalog because models.dev
represents public API availability rather than ChatGPT Codex entitlement.
`Providers.RefreshModels` does not modify this catalog. New Codex model ids
require a Droids release after verification.

Catalog entries report context and modality capabilities but zero monetary
cost. ChatGPT subscription limits are not equivalent to public API per-token
pricing. Token usage remains available without a fabricated dollar cost.

The provider registry verifies model ownership before every stream. The
immutable Codex catalog additionally opts into canonical metadata resolution,
which prevents a caller-mutated `Model` from bypassing its reviewed catalog or
changing API and limit metadata without mixing snapshots for refreshable
providers.

### Errors

`AssistantMessage.ErrorKind` provides stable recovery classes for
`authentication`, `entitlement`, `usage_limit`, `rate_limit`, `transport`, and
`protocol`. Provider text remains in `ErrorMessage` for diagnostics. Context
cancellation continues to use `StopReasonAborted`.

## Consequences

Positive:

- ChatGPT subscribers can use Codex models without an OpenAI project API key
- long-lived applications can refresh access without reconstructing registries
- refresh tokens and persistence remain outside the provider boundary
- the high-value Responses conversion and event protocol remain shared
- Codex credentials cannot be redirected through a provider base-URL option
- account-dependent subscription usage is not misreported as API spend

Tradeoffs:

- the provider depends on an internal, experimental ChatGPT endpoint
- model availability can differ from the static catalog by account
- consumers must namespace model ids when both OpenAI providers are present
- OAuth interaction and durable credential handling require application code
- SSE is the only initial transport
- verified model additions require a Droids release

## Validation requirement

Before this ADR is accepted and the change is released, an opt-in live test and
the sample chat CLI must verify authentication, text streaming, tool calling,
and reasoning replay. Live probing has already verified that the backend
rejects `max_output_tokens`; the provider-controlled limit is covered by unit
and configuration tests.

## Related

- [0004: Add provider-owned model catalogs](./0004-provider-owned-model-catalogs.md)
- [`../../provider_openai_codex.go`](../../provider_openai_codex.go)
- [`../../openaicodex`](../../openaicodex)
