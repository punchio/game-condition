---
description: Project architecture invariants, API boundaries, and verification rules for game-condition.
---

# game-condition Agent Guidelines

`game-condition` is a lightweight, zero-dependency Go 1.22+ library for evaluating declarative game conditions and progress. Follow the invariants and workflow rules below for every change in this repository.

## 1. Core Architectural Invariants

- **Zero external dependencies**: Keep `go.mod` restricted to the Go standard library (`go 1.22` compatible).
- **Minimal exported surface**: Do not export new types, functions, methods, or struct fields unless explicitly required by a public contract change. Keep AST nodes, compiled `program` internals, and dependency buckets unexported.
- **Generic `InstanceKey` boundary**: `Manager[InstanceKey comparable]` and `Counter[InstanceKey comparable]` share the caller-selected key type. `Plans`, `Expr`, `ChangeSet`, `StateSource`, `Result`, and `Handler` must remain non-generic.
- **State vs. event separation**:
  - State leaves read current business state via `StateSource.Eval(Query)` and share per-`Manager` cached `sourceState` slots by query fingerprint.
  - Event leaves aggregate records from the current `ChangeSet` inside the library and fold one delta per matching event into `Counter.Update`; never route event records through `StateSource` or substitute current player state for event deltas.
- **Index vs. evaluation separation**: Dependency indexes (`deps`) and `Query` exact-index accessors (`ExactValue`, `ForEachIndex`, `IndexValues`) may over-approximate candidates, never drop a valid candidate. Final truth is always decided by real-time `Filter.Match` and expression evaluation.
- **Filter semantics**:
  - Evaluate every record independently; never combine attributes across records.
  - Preserve three-valued logic (`triUnknown` on missing attribute, `!unknown == unknown`, only `triTrue` matches).
- **Numeric boundaries**:
  - `math.MinInt64` and `math.MaxInt64` are reserved sentinels for unbounded closed-range endpoints in `parseCmp`/`boundCmp`; keep rejecting them as direct comparison operands.
  - Single-event `AccSum` and `AccAvg` must detect `int64` overflow and fall back to exact `math/big` arithmetic (saturating `sum`, truncating `avg` toward zero).
- **Lifecycle, reentrancy, and memory safety**:
  - `Handler` reentrant `Register` and `Trigger` calls must queue while `m.busy` is true; queued `Trigger` calls must deep-copy `ChangeSet` (including `records`).
  - Unregistration during dispatch must use tombstone marking (`regCanceled`) and defer slice compaction to `sweepDirty()` outside traversal.
  - Whenever shrinking reusable slices containing pointers (`m.queue`, `m.affected`, `m.pending`, `m.dirtyPlans`, `p.active`, `depRef` slices), call `clear(...)` on truncated tails so GC can reclaim references.
  - If a `Handler` panics and is recovered by the caller, `Manager.run` must leave `m.busy == false`, roll back `regPending` registrations, and clear residual queues.
  - `Result.Progress` must be independently allocated per callback invocation; evaluations without a `Handler` must reuse `m.scratch` with `0 allocs/op`.

## 2. Repository Map

- `contract.go` — Public types (`Attr`, `Source`, `Acc`, `Result`, `Handler`, `Counter`, `Query`, `StateSource`, `Expr`) and sentinel errors.
- `parser.go` — Lexer, recursive-descent parser, and `ParseConfig` validation.
- `expr.go` — Unexported AST nodes and canonical `exprSignature`.
- `cmp.go` — Comparison normalization (`=`, `!=`, closed `range`) and predicate evaluation.
- `filter.go` — Three-valued record filter, canonical filter text, dependency key derivation, and `mayMatchEvent` prefilter.
- `reader.go` — State/event `dataReader`, event record aggregation with `big.Int` overflow fallback, and `own` evaluation.
- `program.go` — Immutable compiled `program` and non-short-circuiting outer `evalNode`.
- `plans.go` — Read-only shared `Plans` table keyed by canonical expression signature.
- `changeset.go` — `ChangeKey` constructors and `ChangeSet` builder/cloning.
- `manager.go` — Per-owner `Manager`, dependency index, shared `sourceState`, command queue, `Compact`, and tombstones.
- `docs/design.md` — Authoritative Chinese grammar and runtime specification.

## 3. Verification Requirements

Before concluding any code change:

1. Run `gofmt -l .` and ensure no Go files are unformatted (CI enforces this).
2. Run `go vet ./...`.
3. Run `go test -count=1 ./...` (include `-race` when CGO/gcc is available).
4. If touching `manager.go`, `program.go`, `filter.go`, `reader.go`, or `changeset.go`, also run benchmarks (`go test -run "^$" -bench "." -benchmem -benchtime 200ms .`) and confirm non-notify hot paths stay at `0 allocs/op`.
5. Keep `docs/design.md` and `README.md` in sync whenever public API or expression grammar changes.
