# Backlog

Deferred work. The seams exist today; these fill them in. See `VISION.md` for
the architecture.

Delete items once they are done — this file tracks only outstanding work.

## Providers
- [ ] Provider-neutral login. `anthropicoauth` and `openaicodex` are
      protocol-only OAuth helpers, and each provider has its own credential
      store interface; applications still own interaction and persistence.

## Stores
- [ ] Adapters beyond memory and SQLite, such as Postgres. The Store contract
      and the `droidstest` conformance suite are ready for them.
