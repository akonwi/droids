# AGENTS.md — droids

Guidance for agents (and humans) working on this repository. Read this fully
before making changes. [`docs/spec.md`](docs/spec.md) is the normative API and
behavioral specification, `VISION.md` explains the design, and `docs/adrs/`
records consequential decisions.

## What this is

`droids` is an application-neutral Go SDK for autonomous model agents. A droid
owns its conversation state, model/tool loop, steering, queued prompts,
retries, compaction, persistence coordination, and settlement. Applications
configure, prompt, supervise, and observe droids; they do not drive individual
model or tool cycles.

[Kit](https://github.com/akonwi/kit) is the first consumer and depends on a
tagged version of this module. A change Kit needs is made here, released with a
tag, and then adopted by Kit.

## Layout

| Area | Files and packages |
|------|--------------------|
| Domain vocabulary | `doc.go`, `message.go`, `sdk_types.go`, `prompt_command_input.go`, `ids.go`, `errors.go`, `event.go`, `usage.go` |
| Runtime state machine | `droid.go`, `sdk_runtime.go`, `repeated_failures.go`, `sdk_loop.go`, `runtime_state.go`, `queue.go`, `interaction.go`, `fork.go`, `reconfigure.go` |
| Context management | `compaction*.go`, `sdk_compaction.go`, `context_adaptation.go`, `reasoning_history.go`, `prompt_cache.go` |
| Memory recall | `memory*.go` |
| Store contract | `store.go`, `memory_store.go`, `canonical_codec.go`; `sqlitestore/` |
| Tools | `tool.go`, `ask_tools.go`, `memory_tools.go` |
| Providers | `provider.go`, `stream.go`, `pipe_stream.go`, `provider_*.go`, `model*.go`, `model_catalog*.json` |
| Images and attachments | `image_*.go`, `display_attachment.go`, `internal/imageprep/` |
| Optional packages | `alarm/`, `mcp/`, `anthropicoauth/`, `openaicodex/` |
| Test support | `droidstest/` (scripted fake and Store conformance) |
| Example | `cmd/chat` (terminal chat for manual testing) |
| Tooling | `internal/cmd/modelcatalog` (`go generate ./...` refreshes the embedded catalogs) |

## Architecture invariants — do not break these

1. **Application-neutral.** No package imports Kit or any other application.
   `public_boundary_test.go` enforces this for Kit; keep host concerns
   (credential persistence, UI, transport protocols) behind interfaces the
   application implements.
2. **One state machine.** The droid owns admission, execution, retries,
   compaction, and settlement. Do not add APIs that let callers run individual
   model cycles or tool batches.
3. **Durable acknowledgement.** An operation that acknowledges admission has
   committed it to the Store. Compound transitions commit atomically through
   revision-checked Store commits; tool calls are admitted durably before they
   run.
4. **Equivalent stores.** `MemoryStore` and `sqlitestore` implement the same
   contract and pass the same conformance suite in `droidstest`. The root
   package never imports `sqlitestore`; one SQLite Store holds exactly one
   conversation.
5. **Providers translate only at the edge.** The runtime, Store, and events see
   only neutral types. Wire and SDK types stay inside `provider_*.go`. A
   provider encodes failures in its stream, not as returned Go errors.
6. **Sealed unions.** `Message`, `Content`, `StreamEvent`, `Event`, and similar
   interfaces are sealed by unexported marker methods. Consumers type-switch on
   concrete types.
7. **Bounded concurrency.** Thread `context.Context` through blocking work, make
   goroutine ownership and channel closure explicit, and keep steering,
   boundary, and subscriber buffers finite.

## Adding a provider

1. Add `provider_<name>.go` with a config type implementing `ProviderConfig`,
   or adapt an existing implementation with `AdaptProvider`.
2. Translate `Request` to the wire format and the wire stream to
   `StreamEvent`s, using `pipeStream` for the `Stream` implementation.
3. Encode every failure as a stream error, marking cancellation as aborted.
4. Declare the provider's image policy, caching, and model catalog behavior,
   and update `docs/spec.md`.

## Validation (run before every commit)

```sh
gofmt -l .        # must print nothing
go build ./...
go vet ./...
go test ./...
go test -race ./...
```

The live tests are opt-in, build-tagged `live`, and call real endpoints with
keys from the environment (see each `*_live_test.go`):

```sh
OPENAI_API_KEY=sk-... go test -tags live -run TestLive -v ./...
```

## Releases

The module is pre-1.0 and released with semantic version tags (`vX.Y.Z`) on
`main`. Breaking API changes bump the minor version and are called out in the
commit (`feat!:` or a `BREAKING CHANGE:` footer). Consumers, including Kit,
pin a tagged version; never ask them to depend on an untagged commit.

## Conventions

- Standard Go style; keep exported identifiers documented.
- Keep the module CGO-free.
- Keep SQLite transactions short and preserve foreign-key enforcement.
- Record consequential decisions as ADRs in `docs/adrs/` (see
  `docs/README.md`), and keep `docs/spec.md` current with API changes.
- Commit with Conventional Commits — see `.agents/skills/commit/SKILL.md`.
- Prefer surgical edits. Keep the neutral core provider-agnostic.

## Deferred work

Tracked as a checklist in `BACKLOG.md`.
