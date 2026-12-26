# Console Load Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 100 consoles that open at the same moment all get an answer, while requests are being recorded.

**Architecture:** The filter lists on the request page keep their index per day. Two things discard it today, and both stop: the job that updates the usage totals every 15 seconds, and any request recorded while the index is being filled. One scan at a time fills it, inside one read transaction. The console's hot reads then move from the single write connection to the existing pool of read connections.

**Tech Stack:** Go 1.27, SQLite in WAL mode through `modernc.org/sqlite`, the repository's own write gate. No new dependency, migration, setting or API change.

**Spec:** `docs/superpowers/specs/2026-12-25-company-access-design.md`, phase 1 (L1 and L2)

**Status:** built on 2026-12-25. The spec has the measured result. The code differs from the steps below in five places. A review found more hot reads on the write connection: the pending count, the first usage record, the count of new requests, key masks, plugin usage, old list links and the quota windows. They moved too. It also found that the quota windows are read with `WITH ... SELECT`, which the write gate counted as a change to request records. A `WITH` that only selects no longer does. Last, the owner asked for the wait after a start to go too. Retention passes that delete nothing, the planner pragmas, the release of free pages, `VACUUM INTO` and the price sync no longer discard the index, and maintenance fills it after each complete retention pass, a start included. The index can catch up on 50,000 new requests instead of 5,000. The index has no `appendSeq`, because `dirtySeq` and `watermarkID` already identify what it holds. It drops its oldest days after a read has used them, so a window older than a full index is not scanned twice.

## Global Constraints

- One branch, `perf/console-load`, and one pull request with the title `perf(sqlite): keep the console fast with many people` and the label `perf`. Commit, push or open it only when the owner says so.
- The order of the tasks matters. Task 3 without Task 2 was measured, and it is slower than today. Task 2 without Task 1 loses its index every 15 seconds.
- A result is cached only if nothing was being written at the moment its read transaction started. `mutationSnapshot` in `internal/repository/writegate.go` is the source for that. Its counters move only after a commit.
- A read inside an open write transaction stays on that transaction. Move only the functions that Task 3 names. Retention and pricing also call `LifecycleHorizonMS`, but before they open a transaction, and they need only committed data.
- Extend the existing test files. Do not add a test file.
- Code comments and docs are in English and give the reason, not the history.

## Review Focus

1. A request is recorded during a long scan. The index must stay, and the next read must include that request. Task 2 tests this.
2. A record is changed or deleted, by retention or repricing, during a scan. The old result must not be served afterwards. Task 2 tests this.
3. The browser that started the scan goes away. The next waiting browser must take over and get an answer. Task 2 tests this.
4. A database in memory has no read pool, so both kinds of read share one connection. Filter lists must still answer. Task 2 tests this.
5. A raw transaction is open on the write connection. A read must return the last committed data and must not cache anything uncommitted. Task 2 changes the one assertion that expects uncommitted data.

One limit stays in these steps, and the Status line says how it was removed. The first reader after a start waits for one full scan. That took 3 to 9 seconds for 900,000 records, depending on what else the machine did, and it grows with the number of records.

## Files

| File | Change |
| --- | --- |
| `internal/repository/writegate.go` | A marker for transactions that leave request records alone |
| `internal/repository/usage_events_cache.go` | The filter index, and the reads of this file |
| `internal/repository/usage_analytics.go` | Three small reads move to the read pool |
| `internal/repository/usage_facts.go` | `AggregateUsageFacts` uses the marker. `LifecycleHorizonMS` moves to the read pool |
| `internal/repository/writegate_test.go` | A new test for the marker |
| `internal/repository/usage_facets_test.go` | New tests for the index |
| `internal/repository/usage_performance_test.go` | A new test for a busy write connection, and one changed assertion |

A prototype of Tasks 1 to 3 passed the short tests of `internal/repository`, `internal/api` and `internal/usage/ingest`, and the filter and cache tests passed with the race detector.

---

### Task 1: Stop the totals job from discarding the caches

The write gate treats a statement as a change to request records when it cannot rule that out. The job that adds new requests to the usage totals creates temporary tables and reads `usage_events` inside `WITH ... INSERT`. Both count as a change, so every pass with new requests discards the filter index, the request pages and the other caches that depend on `usageDirtySeq`. The job runs every 15 seconds by default, and it never changes a request record.

**Files:**
- Modify: `internal/repository/writegate.go` (beside `withUsageEventAppendContext`, and `classifyStatementAndMutations`), `internal/repository/usage_facts.go` (`AggregateUsageFacts`)
- Test: `internal/repository/writegate_test.go`, beside `TestReadingDatabaseFactsKeepsTheReadCaches`

**Interfaces:**
- Produces: `withUsageEventsKeptContext(ctx context.Context) context.Context`

- [ ] **Step 1: Write the failing test**

```go
func TestFoldingUsageTotalsKeepsTheReadCaches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := performanceRepository(t, 5)
	if _, err := repo.InsertUsageEvents(ctx, []usage.Event{{InstanceID: "default", EventKey: "new", Model: "m", TimestampMS: 1700000000000}}); err != nil {
		t.Fatal(err)
	}
	before, _ := repo.mutationSnap()
	folded, err := repo.AggregateUsageFacts(ctx, 1000)
	if err != nil || folded == 0 {
		t.Fatalf("folded %d: %v", folded, err)
	}
	if after, _ := repo.mutationSnap(); after != before {
		t.Errorf("folding totals moved the cache versions from %+v to %+v", before, after)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test -short -run TestFoldingUsageTotalsKeepsTheReadCaches ./internal/repository`
Expected: FAIL, because `usageDirtySeq` moved by one.

- [ ] **Step 3: Implement the marker**

1. Add `withUsageEventsKeptContext` with its own key type, the way `withUsageEventAppendContext` does it. Its comment says that the transaction reads `usage_events` and writes only temporary tables and totals.
2. In `classifyStatementAndMutations`, after the check for transaction control and before `switch keyword`, return `true, 0, txControlNone` for a marked context. The statement still passes the gate. It only stops counting as a change to cached data.
3. In `AggregateUsageFacts`, mark `ctx` just before `BeginTx`. Mark nothing else.

- [ ] **Step 4: Run the tests**

Run: `go test -short ./internal/repository ./internal/usage/ingest`
Expected: `ok` for both.

- [ ] **Step 5: Commit**

```bash
git add internal/repository/writegate.go internal/repository/writegate_test.go internal/repository/usage_facts.go
git commit -m "perf(sqlite): keep the read caches when totals are updated"
```

---

### Task 2: Keep the filter index while requests are recorded

**Files:**
- Modify: `internal/repository/usage_events_cache.go` (`usageReadCache`, `newUsageReadCache`, `scanFacetsRange`, `catchUpFacetDayIndex`, `getUsageFacetsCached`)
- Test: `internal/repository/usage_facets_test.go`

**Interfaces:**
- Consumes: `sqlQuerier` (`usage_facts.go`), `(*Repository).mutationSnap()`, `(*Repository).ReadSQL()`, `storeFacetDayBuckets`, `storeExactFacetCache`, `mergeFacetDimCounts`, `wholeUTCDaysInside`.
- Produces:
  - `(r *Repository) beginFacetRead(ctx context.Context, instanceID string) (tx *sql.Tx, snap mutationSnapshot, maxID int64, isSettled bool, err error)`
  - `(r *Repository) ensureFacetDays(ctx context.Context, tx *sql.Tx, instanceID string, firstDay, lastDay int64, snap mutationSnapshot, maxID int64, totals *facetDimCounts) (isCovered bool, err error)`
  - A field `facetBuild chan struct{}` with capacity 1 on `usageReadCache`, made in `newUsageReadCache`. It belongs to the repository and is not a package variable, so two databases never wait for each other.

- [ ] **Step 1: Write the failing tests** in `usage_facets_test.go`

```go
func TestUsageFacetIndexSurvivesWritesDuringItsScan(t *testing.T) {
	t.Parallel()
	const day = int64(86400000)
	const from, to = int64(1700000000000 - day), int64(1700000000000 + 4*day)
	for name, test := range map[string]struct {
		write     func(context.Context, *Repository) error
		isKept    bool
		wantAfter map[string]int64
	}{
		"a new request": {
			// The production insert: the write gate counts a raw INSERT as a change to old records.
			write: func(ctx context.Context, repo *Repository) error {
				_, err := repo.InsertUsageEvents(ctx, []usage.Event{{InstanceID: "default", EventKey: "late", APIGroupKey: "group", Model: "late-model", TimestampMS: 1700000000000}})
				return err
			},
			isKept:    true,
			wantAfter: map[string]int64{"gpt-5": 50, "late-model": 1},
		},
		"a deletion": {
			write: func(_ context.Context, repo *Repository) error {
				_, err := repo.SQL().Exec(`DELETE FROM usage_events WHERE id <= 10`)
				return err
			},
			isKept:    false,
			wantAfter: map[string]int64{"gpt-5": 40},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			repo := performanceRepository(t, 50)
			if _, err := repo.SQL().Exec(`UPDATE usage_events SET model = 'gpt-5', timestamp_ms = 1700000000000 + (id % 3) * 86400000`); err != nil {
				t.Fatal(err)
			}
			firstDay, lastDay, _ := wholeUTCDaysInside(from, to)
			tx, snap, maxID, isSettled, err := repo.beginFacetRead(ctx, "default")
			if err != nil || !isSettled {
				t.Fatalf("begin: settled=%v err=%v", isSettled, err)
			}
			if err := test.write(ctx, repo); err != nil {
				t.Fatal(err)
			}
			totals := newFacetDimCounts()
			isCovered, err := repo.ensureFacetDays(ctx, tx, "default", firstDay, lastDay, snap, maxID, &totals)
			_ = tx.Rollback()
			if err != nil || !isCovered {
				t.Fatalf("scan: covered=%v err=%v", isCovered, err)
			}
			if got := finalizeFacetCounts(&totals).Models; len(got) != 1 || got[0].Requests != 50 {
				t.Fatalf("the scan saw a later write: %+v", got)
			}
			now, _ := repo.mutationSnap()
			if index := repo.cache.facetDays["default"]; (index.dirtySeq == now.usageDirtySeq) != test.isKept {
				t.Fatalf("index usable = %v, want %v", !test.isKept, test.isKept)
			}
			facets, err := repo.GetUsageFacets(ctx, "default", from, to)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]int64{}
			for _, model := range facets.Models {
				got[model.Value] = model.Requests
			}
			if !maps.Equal(got, test.wantAfter) {
				t.Fatalf("next read = %v, want %v", got, test.wantAfter)
			}
		})
	}
}
```

Add two more tests with these names and assertions:

- `TestUsageFacetsWaiterTakesOverACanceledScan`: fill `repo.cache.facetBuild` with one value. Start `GetUsageFacets` with a context that you cancel, and assert `errors.Is(err, context.Canceled)`. Empty the channel. Assert that a second `GetUsageFacets` with a one-second timeout returns no error.
- `TestUsageFacetsAnswerWithoutAReadPool`: open the repository with `Open(ctx, ":memory:")`, add the instance row and two records, and assert that `GetUsageFacets` returns both within a one-second timeout.

- [ ] **Step 2: Run them and see them fail**

Run: `go test -short -run 'TestUsageFacet' ./internal/repository`
Expected: the build fails, because `beginFacetRead` and `ensureFacetDays` do not exist.

- [ ] **Step 3: Implement `beginFacetRead`**

The order of its reads is the reason that the result is safe, so follow it:

1. Begin a read-only transaction on `r.ReadSQL()`.
2. Take `before := mutationSnap()`.
3. Read `COALESCE(MAX(id), 0)` for the instance in the transaction. This first read fixes what the transaction sees.
4. Take `snap := mutationSnap()`. The read is settled if `before.activeWriters == 0` and `snap == before`.
5. If it is not settled, roll back, wait 2 ms or until the context ends, and try again, at most 20 times. After the last try, return the open transaction with `isSettled == false`.

- [ ] **Step 4: Implement `ensureFacetDays`**

1. If the index has the same `dirtySeq` as `snap` and a lower `watermarkID` than `maxID`, call `catchUpFacetDayIndex` on `tx`. That function takes a `sqlQuerier`, and loses the `oldAppendSeq` parameter and its check of the counters after the read. If the index already is at `maxID`, set its `appendSeq` to the one of `snap`.
2. Find the first and the last day in the range that the index lacks. If the index is not at `snap.usageDirtySeq` and `maxID`, every day is missing.
3. Scan that range once on `tx`, and store it with `storeFacetDayBuckets(instanceID, missingFrom, missingTo, scanned, maxID, snap)`.
4. Merge the days into `totals`. Return false if a day is missing or `overflowed`.

- [ ] **Step 5: Rebuild `getUsageFacetsCached` on these two**

1. Keep the exact cache hit and the block that reuses a window that slid forward. That block is why a quiet console answers in about 2 ms. `HasUsageEventsInRanges` and `cachedUsageEventSpan` move in Task 3.
2. If the window holds at least one and at most `facetMaxCachedDaysPerInstance` whole days, take the one place in `facetBuild`, or return `ctx.Err()`.
3. Call `beginFacetRead`. If it is settled, call `ensureFacetDays`, then give the place back before you read anything else.
4. If the days are covered, scan only the part of a day at each end of the window, on `tx`. Store the exact result with `snap`.
5. Otherwise scan the whole window on `tx`. Store the exact result only if the read was settled.
6. Every path rolls the transaction back and gives the place back once. A function that holds the transaction never waits for `facetBuild`, so the two cannot block each other.

`scanFacetsRange` takes a `sqlQuerier` after `ctx`. Delete the counter checks after the scan. The transaction replaces them.

- [ ] **Step 6: Run the tests**

Run: `go test -short ./internal/repository && go test -race -run 'Facet|CacheCoherence' ./internal/repository`
Expected: everything passes except `TestListUsageEventsCacheCoherence` at `in-tx facets unexpected`. Change that assertion now. In the block that opens a raw `BEGIN` and updates the model to `uncommitted-model`, the read must return `gpt-5`, because a separate connection sees only committed data. No production code opens a transaction this way. The checks after `ROLLBACK`, `SAVEPOINT` and `COMMIT` stay as they are. Run both commands again and expect `ok`.

- [ ] **Step 7: Check that quiet reads did not get slower**

Run: `go test -run xxx -bench 'UsageFacets/' -benchtime 200ms ./internal/repository`, on `main` and on the branch.
Expected: about the same. The prototype gave 1.2 and 1.4 microseconds against 1.3 and 1.2 on `main`.

- [ ] **Step 8: Commit**

```bash
git add internal/repository/usage_events_cache.go internal/repository/usage_facets_test.go internal/repository/usage_performance_test.go
git commit -m "perf(sqlite): keep the filter index while requests are recorded"
```

---

### Task 3: Move the hot reads off the write connection

**Files:**
- Modify: `internal/repository/usage_events_cache.go`, `internal/repository/usage_analytics.go`, `internal/repository/usage_facts.go`
- Test: `internal/repository/usage_performance_test.go`

**Interfaces:**
- Consumes: Task 2, and `(*Repository).ReadSQL()`, which returns the write connection for a database in memory.
- Produces: no new name. Signatures stay as they are.

- [ ] **Step 1: Write the failing test**

```go
func TestConsoleReadsDoNotWaitForTheWriteConnection(t *testing.T) {
	t.Parallel()
	repo := performanceRepository(t, 50)
	busy, err := repo.SQL().Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()

	const from, to = int64(1700000000000), int64(1700000000000 + 3*86400000)
	reads := map[string]func(context.Context) error{
		"filter lists": func(ctx context.Context) error {
			_, err := repo.GetUsageFacets(ctx, "default", from, to)
			return err
		},
		"request list": func(ctx context.Context) error {
			_, err := repo.ListUsageEvents(ctx, UsageEventFilter{InstanceID: "default", FromMS: from, ToMS: to, Limit: 10})
			return err
		},
		"watermark": func(ctx context.Context) error {
			_, err := repo.AnalyticsWatermark(ctx, "default")
			return err
		},
		"retention horizon": func(ctx context.Context) error {
			_, err := repo.LifecycleHorizonMS(ctx, LifecycleUsageDetail)
			return err
		},
		"range probe": func(ctx context.Context) error {
			_, err := repo.HasUsageEventsInRanges(ctx, "default", []UsageTimeRange{{FromMS: from, ToMS: to}})
			return err
		},
		"first event after an ID": func(ctx context.Context) error {
			_, _, err := repo.MinUsageEventTimestampAfterID(ctx, "default", 1)
			return err
		},
		"key names": func(ctx context.Context) error {
			_, err := repo.ClientKeyAliasesFor(ctx, "default", []string{"group"})
			return err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := read(ctx); err != nil {
				t.Fatalf("read while the write connection is busy: %v", err)
			}
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test -short -run TestConsoleReadsDoNotWaitForTheWriteConnection ./internal/repository`
Expected: FAIL after one second each for `watermark`, `retention horizon`, `range probe`, `first event after an ID` and `key names`. `filter lists` passes after Task 2, and `request list` passes today.

- [ ] **Step 3: Use `r.ReadSQL()` for the queries of these functions**

- `usage_events_cache.go`: every remaining `r.SQL().QueryContext` and `r.SQL().QueryRowContext`. All of them are reads. They include `discoveredResourceClaimsForInstance`, `clientKeyAliasesSnapshot` and `cachedUsageEventSpan`.
- `usage_analytics.go`: `AnalyticsWatermark`, `MinUsageEventTimestampAfterID` and `HasUsageEventsInRanges`.
- `usage_facts.go`: `LifecycleHorizonMS`.

Leave every other `r.SQL()` alone. Many belong to a write, and none of them appeared in the stack dump.

- [ ] **Step 4: Run the tests**

Run these at the same time: `go test -short ./internal/repository`, `go test -short ./internal/api`, `go test -race -run 'Facet|ConsoleReads|CacheCoherence' ./internal/repository`, `golangci-lint run ./internal/repository/...`
Expected: all pass.

- [ ] **Step 5: Commit**

```bash
git add internal/repository
git commit -m "perf(sqlite): stop console reads waiting behind writes"
```

---

### Task 4: Prove it on the real binary

**Files:** none. `docs/dev/architecture.md` already says that the read pool serves the hot reads.

**Interfaces:**
- Consumes: `scripts/verify/load-test.mjs` and `seed-usage -rows`, which are on `main`.

- [ ] **Step 1: Check the free disk space**

The test database takes about 850 MB. Stop if less than 3 GB is free.

- [ ] **Step 2: Build both versions and seed the data**

Run steps 2 to 4 in one shell, because they share `LOAD`. If your tool starts a new shell for each command, print the path once and write it out in every command.

```bash
LOAD=$(mktemp -d)
go build -o "$LOAD/seed" ./scripts/fixture/seed-usage
go build -trimpath -o "$LOAD/new" ./cmd/oh-my-cpa
git worktree add --detach "$LOAD/main" main && (cd "$LOAD/main" && go build -trimpath -o "$LOAD/old" ./cmd/oh-my-cpa)
"$LOAD/seed" -db "$LOAD/data/oh-my-cpa.db" -master-key load-test-master-key-for-throwaway-data -rows 900000
node scripts/verify/load-test.mjs --binary "$LOAD/new" --data "$LOAD/data" --consoles 1 --seconds 50
sqlite3 "file:$LOAD/data/oh-my-cpa.db?immutable=1" "select last_usage_event_id from usage_aggregation_checkpoints where name = 'facts'"
```

The last command must print 900000 or more. A lower number means that the console is still building its totals, and any measurement would be wrong. Run the `--consoles 1` command again until it does.

- [ ] **Step 3: Measure, one run after the other**

Run this for `old` and `new`, each twice: `node scripts/verify/load-test.mjs --binary "$LOAD/<version>" --data "$LOAD/data" --per-day 50000 --consoles 100 --seconds 15`

Expected for `new`, in both runs:

- The only failure is `live stream 503`. The console allows 64 live readers, so up to 36 of 100 are refused, and they read on a timer instead.
- The `p95` of every first read (`dashboard`, `models`, `filters`, `request list`) is under 5000.

Then run `new` once with `--open-over 40 --seconds 43`. The totals job runs at least twice in that time. Expected: the `p50` of both `filters` rows is under 500. A discarded index would make most consoles scan again, which takes seconds.

Expected for `old`: reads that fail with 500. If `old` does not fail, the machine or the data differs from the first test. Find out why before you use the result.

- [ ] **Step 4: Remove what the test made**

```bash
git worktree remove "$LOAD/main"
rm -r "$LOAD"
```

- [ ] **Step 5: Run the repository's checks**

Run: `.claude/skills/verify-change/scripts/pick-checks.sh main`, then every command that it lists.
Expected: all pass.

- [ ] **Step 6: Hand over**

Report both measurements with the number of runs. Ask the owner before you push and open the pull request.

## Left out

- **A shared dashboard cache, more read connections, and more than 64 live readers.** The spec gives the measurements.
- **The other reads on the write connection**, such as ranking, pricing, warmup and system information. They are rare or belong to a write.
- **A catch-up of more than 50,000 new requests.** `catchUpFacetDayIndex` then drops the index and scans again. Maintenance catches the index up every hour, so this needs more than 50,000 requests in one hour.
- **Phases 2 to 7 of the spec.** Each gets its own plan when it is next.
