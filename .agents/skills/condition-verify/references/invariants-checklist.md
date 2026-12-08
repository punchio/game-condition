# game-condition Invariant Checklist

Use this reference when reviewing or testing changes to core packages.

## Expression Parsing & Signatures (`parser.go`, `expr.go`, `cmp.go`)
- Precedence is strictly `!` > `&` > `|` in outer expressions, `own(...)`, and record filters.
- `Event` argument order is fixed: `eventMatch [, agg] [, own]`. `event_id` must be nonzero (negative IDs allowed).
- `own(...)` accepts only state expressions (`hasEventLeaf == false`) and cannot be empty.
- `MinInt64` and `MaxInt64` are rejected in comparison operands (`=`, `!=`, `<`, `<=`, `>`, `>=`, `range`).
- Equivalent forms (e.g. `Event(1001)` vs `Event(event_id=1001, count()) >= 1`, or flattened `a & (b & c)`) produce identical canonical signatures without leaf reordering.
- `ParseConfig` rejects reserved attr `0` and reserved state system names (`Event`, `own`, `true`, `false`) or `SourceEvent`.

## Filtering & Dependencies (`filter.go`, `reader.go`)
- Missing attributes yield `triUnknown`; `!triUnknown == triUnknown`; only `triTrue` matches.
- Attributes from distinct event records are never combined during `Filter.Match`.
- Pure `AND` equality predicates produce exact dependency keys and sorted deduplicated `Query` exact-index values (`ExactValue` / `ForEachIndex` / `IndexValues`); `OR`/`NOT`/non-equality fall back to `WildcardKey`.
- `own(...)` registers `dirtyOnly` dependencies only: changing `own` state dirties shared `sourceState` without waking plans, evaluating, or updating `Counter`.

## Event Aggregation & Counter (`reader.go`, `contract.go`)
- `AccCount` increments by 1 per matching event regardless of matching record count.
- `AccValue` takes the last matching record within an event; `AccFirst` takes the first matching record.
- Single-event `AccSum` and `AccAvg` switch to `big.Int` on `int64` overflow (`sum` saturates to `MinInt64`/`MaxInt64`; `avg` truncates toward zero).
- Leaf indexes start at `0` in expression order; state leaves consume an index but never call `Counter`.

## Manager Lifecycle & Reentrancy (`manager.go`, `changeset.go`)
- Initial `Register` evaluation always uses `Round == 0`, even after prior `Trigger` rounds.
- Handler returning `true` cancels registration and calls `Counter.Del(key)`.
- Reentrant `Register` and `Trigger` inside a `Handler` queue behind `m.busy`; queued `Trigger` deep-copies `ChangeSet` (`keys` and `records`) so caller `Reset()` is safe.
- Unregistering during dispatch only marks `regCanceled`; `sweepDirty()` compacts slices outside dispatch and calls `clear(...)` on truncated tails.
- `Compact()` is a no-op while `m.busy` is true; otherwise reclaims idle plans, dead `depRef` entries, and unreferenced `sourceState` slots without breaking shared slots.
- Recovering from a `Handler` panic restores `m.busy = false`, removes `regPending` entries, and clears `queue`, `affected`, and `pending`.
