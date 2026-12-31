# 0012: Classify compaction failures

## Status

Accepted.

Moved from [Kit ADR 0053](https://github.com/akonwi/kit/blob/f2ea6aa85281a2b3958f581cce95417329abd790/docs/adrs/0053-classify-compaction-failures.md), where it was decided while droids was developed in Kit.

## Context

Context compaction can fail in many ways: the summary model stops at its output
limit, returns no usable summary, or is stopped by the provider's policy; the
provider request fails; the conversation cannot be reduced to fit the model;
the operation is canceled or its runtime closes; the context or its
configuration changes underneath it; or persistence fails
([ADR 0010](./0010-unify-active-context-compaction.md)).

Applications must be able to tell the user which of these happened, live and
after a restart, so the user knows whether to retry, change models, or shorten the
conversation. The underlying error text is not safe to show or send: it can
quote provider responses, which may reflect prompt content or request data.

## Decision

### A closed vocabulary

Every compaction failure has exactly one reason:

| Reason | Meaning |
|---|---|
| `summary_truncated` | The summary stopped at the compaction model's output limit. |
| `summary_invalid` | The compaction model returned no usable summary: empty text, tool calls, or another incomplete stop. |
| `policy_stop` | The provider stopped the summary under its usage policy. |
| `provider_error` | A request to the provider failed: a summary request or a context measurement, including the provider's own timeouts. |
| `not_adaptable` | The conversation cannot be reduced to fit the target and current models, or the compaction model cannot accept the material. |
| `canceled` | The compaction was canceled or timed out, or its runtime closed, before it finished. |
| `conflict` | The compaction was refused as busy, or the context or its configuration changed while it ran. |
| `internal_error` | Any other failure, such as persistence. |

Droids classifies a failure where it occurs and returns it from
`CompactContext` as a `CompactionError`. The compaction's own context decides
cancellation: a failure after it was canceled is `canceled`, whatever a
provider reported, while a provider's timeout during a live compaction is
`provider_error`.

### Where the reason lives

Droids records the reason on the durable `compaction.failed` event and, for a
turn that compaction failed, on the turn's error (`DroidError.CompactionFailure`,
stored as `compaction_failure`). Both survive restarts. Failures recorded
before the reason existed remain unclassified.

The reason carries no provider messages or HTTP bodies, provider error codes
or request IDs, credentials, prompt or summary content, or Go error text, so
an application can show it to anyone.

## Consequences

- Applications can tell users why compaction failed without exposing provider
  text.
- Adding a reason is an API change, because applications may decode the
  vocabulary strictly.
