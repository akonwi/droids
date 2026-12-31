# 0013: Add a native Gemini provider to droids

## Status

Accepted. Extends [0011](./0011-prepare-model-images-through-provider-image-policies.md)
with Gemini's image policy and the model catalog with the models.dev `google`
provider. Research:
[docs/research/droids-google-provider.md](https://github.com/akonwi/kit/blob/main/docs/research/droids-google-provider.md).

Moved from [Kit ADR 0077](https://github.com/akonwi/kit/blob/f2ea6aa85281a2b3958f581cce95417329abd790/docs/adrs/0077-add-a-native-gemini-provider-to-droids.md), where it was decided while droids was developed in Kit.

## Context

droids serves OpenAI, Anthropic and the OpenCode gateways. Google's Gemini
models are available through two of those paths: a Gemini API key from Google
AI Studio, and OpenCode Zen, which sells Gemini models. droids can't use
either one. It has no Google wire protocol, so catalog models whose SDK
package is `@ai-sdk/google` are dropped, including Zen's.

Google offers two native APIs. `generateContent` is legacy but fully
supported. The Interactions API is generally available in `v1` and is where
Google launches new models and features. Interactions represents a response as
ordered steps: thoughts carrying an encrypted signature, model output,
function calls with IDs and streamed arguments, and function results. It also
reports usage per interaction. That shape matches droids' canonical messages
closely. OpenCode Zen serves the Interactions API for its Gemini models.

Gemini 3 and later fail a tool-calling request unless the model's earlier
reasoning signatures are sent back with the history. droids' canonical content
already carries opaque per-provider signatures.

Gemini CLI and Code Assist let a person use Gemini through a Google-account
sign-in. Google's terms forbid third-party software from using that access.

## Decision

### Provider

droids gains a `Google` provider config with the default ID `google`. It
authenticates with a Gemini API key, either a fixed `APIKey` or an
`APIKeySource`, and accepts `BaseURL`, `HTTPClient` and `ErrorReporter` like
the other providers. The default base URL is
`https://generativelanguage.googleapis.com/v1`. The key is sent as
`x-goog-api-key` and is never logged.

A new model API, `ModelAPIGoogleInteractions` (`"google-interactions"`),
names the wire protocol. Every request is a streamed, stateless interaction:
`stream: true` and `store: false`, carrying the system instruction, tools,
generation config and the full canonical history as steps. droids never uses
`previous_interaction_id`, background execution, long decode, built-in Google
tools, explicit context caching or safety-setting overrides.

### Canonical mapping

| Canonical | Interactions |
| --- | --- |
| `SystemPrompt` | `system_instruction` |
| `UserMessage`, `ContextMessage` | `user_input` step with `text` and `image` blocks |
| `ThinkingContent{Thinking, Signature}` | `thought` step `{signature, summary: [text]}` |
| `TextContent` | `model_output` step text block |
| `ToolCall{ProviderCallID, Name, Arguments}` | `function_call` step `{id, name, arguments}` |
| `ToolResultMessage` | `function_result` step `{call_id, name, result}` with text and image blocks |
| `ToolSchema` | `{type: "function", name, description, parameters}` (JSON Schema as given) |

The order of steps follows the order of canonical content. Empty text blocks
are omitted, because Gemini rejects them: in a user step as missing text, and
in a function result as a part whose "file data and URI are both empty". A
function result with no remaining content, such as a command that printed
nothing, sends `result` as an empty string. Streaming events map
onto droids' stream events: thought summaries become thinking deltas, a
thought signature completes its `ThinkingContent`, text deltas become text
deltas, and a `function_call` start followed by `arguments_delta` events
becomes a tool call that ends when its step stops.

### Reasoning replay

Thought steps replay exactly as received when the assistant message came from
the same provider ID as the target model, whatever its model, because Google
accepts a thought from one Gemini model in another's history. Thoughts from
other providers are dropped. Function calls and results always replay. Gemini
rejects a function call in the current turn that no signed thought precedes,
so an assistant message whose calls have no replayed thought gets a `thought`
step carrying Google's documented placeholder signature,
`skip_thought_signature_validator`, before its first call.

### Reasoning levels and sampling

- **Levels.** A model's levels are the catalog's effort values, sent verbatim
  as `thinking_level`.
- **Models without effort values.** A Gemini model that reports only a
  thinking budget, such as 2.5 Flash-Lite, offers `low`, `medium` and `high`.
  A model that reports only an on-off toggle, such as Gemma, is treated as
  fixed: it reasons, but its reasoning isn't configurable.
- **Summaries.** `thinking_summaries` is always `auto`, so thought summaries
  appear as thinking.
- **Off.** Gemini 3 and 4 can't disable thinking. For this model API, droids'
  reasoning validation rejects "off" and "none", as it does for OpenAI models
  that lack `none`. An empty level leaves the
  model default.
- **Output limit.** `max_output_tokens` is the request allowance. It covers
  thinking and output together.
- **Temperature.** It is never sent: the `v1` generation config has none, and
  Gemini 3.6 and later ignore it.

### Images

Gemini models that accept images declare this policy:

- **Placements.** User input and context messages. Tool results too for
  Gemini 3 and later, which accept images in function results.
- **Formats and sources.** JPEG, PNG and WebP, sent inline only.
- **Size.** A long edge of at most 3,072 px. Encoded image bytes per request
  stay at or under 15 MB, which leaves headroom under Google's 20 MB inline
  request limit for text.

Zen's Gemini models declare the same policy, because Zen forwards them to
Google unchanged.

### Usage and errors

- **Usage.** `Input` is `total_input_tokens` minus `total_cached_tokens`,
  plus `total_tool_use_tokens`. `CacheRead` is `total_cached_tokens`.
  `Output` is `total_output_tokens` plus `total_thought_tokens`, and
  `Reasoning` is `total_thought_tokens`. Cost follows the catalog's input,
  output and cache-read prices. Gemini caches implicitly and charges no cache
  writes.
- **Status.**
  - `completed` is a normal stop.
  - `requires_action` is a tool-use stop.
  - `incomplete` and `requires_continuation` are length stops.
  - `failed`, the stream `error` event and a `cancelled` interaction that
    droids didn't cancel are provider errors.
- **HTTP errors** are classified by status and `google.rpc` reason:
  - Authentication: 401; 403 `PERMISSION_DENIED`; 400 with `API_KEY_INVALID`.
  - Context window: 400 that reports a token-limit overrun.
  - Invalid request: any other 400.
  - Rate limit: 429, retryable after `RetryInfo.retryDelay` or `Retry-After`.
  - Entitlement: 429 that reports a zero quota for the key's tier.
  - Usage limit: 429 whose `QuotaFailure` or message names a daily quota.
  - Retryable internal error: 5xx.
- **Safety and policy blocks** become non-retryable provider errors that carry
  Google's reason as their code.

### Catalog

- The embedded catalog and refresh include the models.dev `google` provider.
- It lists the families `gemini`, `gemini-pro`, `gemini-flash`,
  `gemini-flash-lite` and `gemma` that aren't deprecated and support tool
  calls. That includes the `*-latest` aliases.
- Live, TTS, image-generation, embedding, music and Deep Research models
  aren't chat models and aren't listed.

The OpenCode Zen and OpenCode Go providers map `@ai-sdk/google` models to
`ModelAPIGoogleInteractions`. They serve them through the same adapter at
each gateway's Google route (`https://opencode.ai/inference/google/v1beta`
for Zen, `https://opencode.ai/inference/go/google/v1beta` for Go), with the
gateway's key and session header. A bare Gemini model ID that both `google`
and `opencode` list is ambiguous and has to be namespaced, for example
`google/gemini-4-hydrogen`.

### Not supported

- **Google-account sign-in.** droids offers no Gemini CLI or Gemini Code
  Assist OAuth, because Google forbids third-party use of it.
- **Vertex AI / Gemini Enterprise Agent Platform.** It serves the same
  Interactions protocol, so it would reuse this adapter. Supporting it means a
  project-and-region base URL and ADC or service-account credentials, a new
  credential shape that needs its own decision.

## Consequences

- Gemini models become selectable with an AI Studio key or a Zen key, with
  tool calling, thinking, reasoning continuity and image input.
- droids gains a fourth wire protocol to maintain. Following Google's
  recommended API keeps it on the surface where new models launch.
- Gemini thought signatures persist in session history like Anthropic's
  thinking signatures. Switching away from Gemini drops them, and switching
  back resumes without them.
- Prompts sent on Gemini's unpaid tier may be used by Google to improve its
  products. That's a property of the user's key, not something droids controls.
