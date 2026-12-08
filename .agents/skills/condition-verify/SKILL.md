---
name: condition-verify
description: >-
  Run the full verification, coverage, invariant audit, and allocation benchmark
  workflow for changes in the game-condition Go library. Use this skill whenever
  verifying a bug fix, refactoring parser/filter/manager/reader logic, auditing
  performance regressions, or preparing a release.
---

# game-condition Verification Workflow

Follow these steps in order to verify changes in `game-condition` against CI gates,
semantic invariants, and zero-allocation hot-path targets.

## 1. Format and Static Analysis

Run formatting and `go vet` from the repository root:

```bash
gofmt -l .
go vet ./...
```

- `gofmt -l .` must produce empty output (mirrors `.github/workflows/ci.yml`).
- `go vet ./...` must exit `0` with no warnings.

## 2. Unit Tests and Coverage

Run the test suite without caching:

```bash
go test -count=1 -cover ./...
```

- If CGO/gcc is available in the environment, also run:
  ```bash
  go test -race -count=1 ./...
  ```
- Inspect function-level coverage when modifying core logic:
  ```bash
  go test -coverprofile cover.out .
  go tool cover -func cover.out
  ```
  Remove `cover.out` after reviewing it. Pay special attention to branches in
  `parser.go`, `filter.go`, `reader.go`, and `manager.go` that you modified.

## 3. Hot-Path Benchmark and Allocation Check

Whenever `manager.go`, `program.go`, `filter.go`, `reader.go`, or `changeset.go`
is changed, run the benchmark suite with allocation reporting:

```bash
go test -run "^$" -bench "." -benchmem -benchtime 200ms .
```

Verify these baseline expectations:

- **Non-notify benchmarks** (`BenchmarkSameExpr_1000Regs_50Trigger_1Hit`,
  `BenchmarkDistinctExpr_1000Regs_50Trigger_1Hit`, `BenchmarkEventSingleTrigger`,
  `BenchmarkEventSameExpr_1000Regs_SingleTrigger`,
  `BenchmarkEventDistinctExpr_1000Regs_SingleTrigger_1Hit`): must report
  `0 B/op` and `0 allocs/op`.
- **Notify benchmark** (`BenchmarkSameExpr_1000Regs_Notify`): expected to allocate
  one independent `Result.Progress` slice per notified instance (`1000 allocs/op`
  for 1000 instances).

## 4. Domain Invariant Audit

Before finishing a non-trivial change, check the affected areas against the
project invariant checklist in [invariants-checklist.md](./references/invariants-checklist.md).

## 5. Summary Output

Report back concisely:
- Pass/fail status of `gofmt`, `go vet`, `go test` (and `-race` if run), and coverage %.
- Key benchmark numbers (`ns/op`, `B/op`, `allocs/op`) when benchmarks were executed.
- Any invariant or test gaps discovered.
