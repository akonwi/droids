# droids

A reusable Go runtime for autonomous model agents. An application gives a
droid a model, instructions, tools, and a Store; the droid takes it from
there, running its own model and tool loop until the work completes, fails,
pauses, or needs the person, and recording every step durably.

Its lineage: the first versions distilled [pi](https://github.com/earendil-works/pi)'s
`pi-ai` (multiprovider streaming) and `pi-agent-core` (the agent loop) into
idiomatic Go. The runtime then grew up inside [Kit](https://github.com/akonwi/kit),
a coding agent whose daemon runs many long-lived, concurrent, restartable
sessions, and returned here once its boundary had settled
([ADR 0006](docs/adrs/0006-adopt-the-runtime-developed-in-kit.md)).

## Three layers, visible and independently usable

```
┌─────────────────────────────────────────────────────────────┐
│ Store             durable conversation and event boundary    │
│                   (MemoryStore, sqlitestore, or your own)    │
├─────────────────────────────────────────────────────────────┤
│ Droid             autonomous model/tool loop and lifecycle:  │
│                   admission, queue, steering, retry,         │
│                   compaction, interactions, settlement       │
├─────────────────────────────────────────────────────────────┤
│ Providers         model discovery, routing, and wire         │
│                   translation for each provider              │
└─────────────────────────────────────────────────────────────┘
```

`Providers` is usable on its own for raw streaming, and the `Store` interface
is open to external adapters without changes to the droid state machine.

## Shape of the API

```go
providers, _ := droids.NewProviders(droids.Anthropic{APIKey: key})
model, _ := providers.Resolve("anthropic/claude-sonnet-4-5")

store, _ := sqlitestore.Open(ctx, sqlitestore.Options{Path: "conversation.sqlite"})
agent, _ := droids.Spawn(ctx, "conversation-42", droids.Config{
    Store:        store, // reopening the same ID and Store restores it
    Model:        model,
    SystemPrompt: "...",
    Tools:        tools,
})

execution, _ := agent.Prompt(ctx, input, droids.PromptOptions{})
subscription, _ := agent.Subscribe(ctx, droids.SubscribeOptions{IncludeTransient: true})
// render subscription.Events() while the droid works
outcome, _ := execution.Wait(ctx)
```

## Settled design decisions

- **Autonomous after admission.** Once `Prompt` acknowledges input, the droid
  owns execution to a terminal or paused state. Callers supervise and observe;
  they do not run model cycles, tool batches, retries, or compaction.
- **Durable before acknowledged.** Admission, tool-call dispatch, queued
  prompts, pending questions, and settlement are committed before they are
  reported, so a process restart recovers the conversation rather than
  guessing at it. Interrupted work comes back as recoverable, for the
  application to resume deliberately.
- **Context is managed for you.** Compaction and target-model adaptation are
  built in; applications may override only the compaction prompt and model.
  Compaction replaces active context, never history, and a droid can search
  and read its own history as memory.
- **Events are observation, not control.** Snapshots and subscriptions with
  ordered sequences let any number of clients follow a droid and catch up after
  reconnecting. Persistence never depends on anyone listening.
- **Tools are typed and supervised.** `Tool[Args]` derives its schema from Go
  types; hooks enforce policy, and tools or the model can ask the person
  durable questions.
- **Providers translate at the edge.** Messages, content, usage, and errors are
  provider-neutral. Each provider owns its catalog, image policy, caching, and
  wire format.
- **Application-neutral.** Credential persistence, transport, presentation, and
  process supervision stay with the application, behind small interfaces.

[`docs/spec.md`](docs/spec.md) specifies the API and behavior in full.
