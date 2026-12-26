package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

// The independent grouped queries are the equivalence oracle for the combined read.
func readFacetsIndividually(r *Repository, ctx context.Context, instanceID string, fromMS, toMS int64) (UsageFacets, error) {
	facets := UsageFacets{
		Models:               []UsageFacetValue{},
		Providers:            []UsageFacetValue{},
		APIGroupKey:          []UsageFacetValue{},
		AuthIndexes:          []UsageFacetValue{},
		AccountIDs:           []UsageFacetValue{},
		Sources:              []UsageFacetValue{},
		Executors:            []UsageFacetValue{},
		ModelAliases:         []UsageFacetValue{},
		AuthTypes:            []UsageFacetValue{},
		ReasoningEfforts:     []UsageFacetValue{},
		ServiceTiers:         []UsageFacetValue{},
		ResolvedServiceTiers: []UsageFacetValue{},
	}
	if r == nil || r.SQL() == nil {
		return facets, errors.New("repository is not initialized")
	}
	columns := []struct {
		column     string
		maskColumn string
		target     *[]UsageFacetValue
	}{
		{column: "model", target: &facets.Models},
		{column: "provider", target: &facets.Providers},
		// The api_group_keys facet is the caller-key list, so it carries the
		// display mask. The mask is deterministic per key, so any non-empty mask
		// in the group labels the whole group.
		{column: "api_group_key", maskColumn: "api_key_mask", target: &facets.APIGroupKey},
		{column: "auth_index", target: &facets.AuthIndexes},
		{column: "account_id", target: &facets.AccountIDs},
		{column: "source", target: &facets.Sources},
		{column: "executor_type", target: &facets.Executors},
		{column: "model_alias", target: &facets.ModelAliases},
		{column: "auth_type", target: &facets.AuthTypes},
		{column: "reasoning_effort", target: &facets.ReasoningEfforts},
		{column: "service_tier", target: &facets.ServiceTiers},
		{column: RESOLVED_SERVICE_TIER_SQL, target: &facets.ResolvedServiceTiers},
	}
	for _, entry := range columns {
		if strings.TrimSpace(entry.column) == "" {
			continue
		}
		maskExpression := "''"
		if entry.maskColumn != "" {
			maskExpression = `COALESCE(MAX(NULLIF(` + entry.maskColumn + `, '')), '')`
		}
		rows, err := r.SQL().QueryContext(ctx, `
			SELECT `+entry.column+`, COUNT(1), `+maskExpression+`
			FROM usage_events e
			WHERE instance_id = ? AND timestamp_ms BETWEEN ? AND ? AND `+entry.column+` <> ''
			GROUP BY `+entry.column+`
			ORDER BY COUNT(1) DESC, `+entry.column+` ASC
			LIMIT 200`, instanceID, fromMS, toMS)
		if err != nil {
			return facets, fmt.Errorf("read usage facets %s: %w", entry.column, err)
		}
		values := []UsageFacetValue{}
		for rows.Next() {
			var value UsageFacetValue
			if errScan := rows.Scan(&value.Value, &value.Requests, &value.Mask); errScan != nil {
				rows.Close()
				return facets, fmt.Errorf("scan usage facet %s: %w", entry.column, errScan)
			}
			// Facet masks are stored values too, so legacy rows are converted here
			// as well; the list and detail views do the same in the API projection.
			value.Mask = security.NormalizeMask(value.Mask)
			values = append(values, value)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return facets, err
		}
		rows.Close()
		*entry.target = values
	}
	return facets, nil
}

func seedFacetDimensions(tb testing.TB, repo *Repository, cardinality int) {
	tb.Helper()
	_, err := repo.SQL().Exec(`UPDATE usage_events SET
 model = 'model-' || (id % ?), provider = 'provider-' || (id % 7),
 api_group_key = 'key-' || (id % ?), api_key_mask = CASE WHEN id % 3 = 0 THEN '' ELSE 'sk-****' || (id % 11) END,
 auth_index = 'auth-' || (id % ?),
 account_id = CASE WHEN id % 4 = 0 THEN '' ELSE 'acct-' || (id % 13) END,
 source = 'source-' || (id % ?),
 executor_type = CASE WHEN id % 2 = 0 THEN '' ELSE 'executor' END,
 model_alias = 'alias-' || (id % ?), auth_type = 'type-' || (id % 3),
 reasoning_effort = CASE WHEN id % 3 = 0 THEN '' ELSE 'high' END,
 service_tier = CASE WHEN id % 2 = 0 THEN 'default' ELSE 'priority' END`,
		cardinality, cardinality, cardinality, cardinality, cardinality)
	if err != nil {
		tb.Fatal(err)
	}
}

func TestUsageFacetsEquivalent(t *testing.T) {
	t.Parallel()
	repo := performanceRepository(t, 1234)
	seedFacetDimensions(t, repo, 257)
	// Binary ordering, whitespace, empty values, and legacy mask fillers must retain their meanings.
	_, err := repo.SQL().Exec(`UPDATE usage_events SET model = CASE id % 7
 WHEN 0 THEN '' WHEN 1 THEN ' ' WHEN 2 THEN 'Alpha' WHEN 3 THEN 'alpha' WHEN 4 THEN 'Ωmega' ELSE model END,
 model_alias = CASE WHEN id % 5 = 0 THEN NULL ELSE model_alias END,
 provider = CASE WHEN id % 3 = 0 THEN 'codex' ELSE provider END,
 effective_service_tier = CASE WHEN id % 3 = 0 THEN 'auto' ELSE '' END,
 response_service_tier = CASE WHEN id % 2 = 0 THEN 'default' ELSE ' Priority ' END`)
	if err != nil {
		t.Fatal(err)
	}
	for _, window := range []struct {
		name, instance string
		from, to       int64
	}{
		{"all", "default", 1700000000000, 1700100000000},
		{"inclusive", "default", 1700000000001, 1700000000001},
		{"partial", "default", 1700000000042, 1700000000823},
		{"empty", "default", 0, 1},
		{"other instance", "missing", 1700000000000, 1700100000000},
		{"reversed", "default", 1700100000000, 1700000000000},
	} {
		t.Run(window.name, func(t *testing.T) {
			want, err := readFacetsIndividually(repo, context.Background(), window.instance, window.from, window.to)
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.GetUsageFacets(context.Background(), window.instance, window.from, window.to)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("facets differ\ngot: %+v\nwant: %+v", got, want)
			}
			if len(got.AuthIndexes) > 200 {
				t.Fatal("facet cap exceeded")
			}
		})
	}

	const dayMS = int64(24 * 60 * 60 * 1000)
	if _, err := repo.SQL().Exec(`UPDATE usage_events SET timestamp_ms = 1700000000000 + ((id - 1) % 90) * ?`, dayMS); err != nil {
		t.Fatal(err)
	}
	for _, days := range []int64{30, 90} {
		t.Run(fmt.Sprintf("%d days", days), func(t *testing.T) {
			const from = int64(1700000000000)
			to := from + days*dayMS - 1
			want, err := readFacetsIndividually(repo, context.Background(), "default", from, to)
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.GetUsageFacets(context.Background(), "default", from, to)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("long-window facets differ: %v\ngot: %+v\nwant: %+v", err, got, want)
			}
		})
	}
}

func TestUsageFacetsBoundaryAndMask(t *testing.T) {
	t.Parallel()
	repo := performanceRepository(t, 3)
	_, err := repo.SQL().Exec(`UPDATE usage_events SET model = CASE id WHEN 1 THEN 'z' ELSE 'a' END,
 api_key_mask = CASE id WHEN 1 THEN 'sk-****1' WHEN 2 THEN '' ELSE 'sk-****9' END`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetUsageFacets(context.Background(), "default", 1700000000001, 1700000000003)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Models, []UsageFacetValue{{Value: "a", Requests: 2}, {Value: "z", Requests: 1}}) {
		t.Fatalf("count ordering: %+v", got.Models)
	}
	if !reflect.DeepEqual(got.APIGroupKey, []UsageFacetValue{{Value: "group", Requests: 3, Mask: security.NormalizeMask("sk-****9")}}) {
		t.Fatalf("mask max/normalization: %+v", got.APIGroupKey)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := repo.GetUsageFacets(ctx, "default", 0, 1700100000000); err == nil {
		t.Fatal("canceled read succeeded")
	}
	var missing *Repository
	if _, err := missing.GetUsageFacets(context.Background(), "default", 0, 1); err == nil {
		t.Fatal("uninitialized read succeeded")
	}
}

func TestUsageFacetsCacheCoherence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := performanceRepository(t, 360)
	seedFacetDimensions(t, repo, 19)
	const dayMS = int64(24 * 60 * 60 * 1000)
	base := int64(1700006400000) // UTC midnight
	if _, err := repo.SQL().Exec(`UPDATE usage_events SET timestamp_ms = ? + ((id - 1) % 30) * ? + (id % 1000)`, base, dayMS); err != nil {
		t.Fatal(err)
	}

	assertMatch := func(label string, fromMS, toMS int64) {
		t.Helper()
		want, err := readFacetsIndividually(repo, ctx, "default", fromMS, toMS)
		if err != nil {
			t.Fatalf("%s oracle: %v", label, err)
		}
		got, err := repo.GetUsageFacets(ctx, "default", fromMS, toMS)
		if err != nil {
			t.Fatalf("%s got: %v", label, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s mismatch\ngot:  %+v\nwant: %+v", label, got, want)
		}
	}

	// 1. Cold 30d populates day buckets; 7d sub-window and mid-day slices assemble from cache.
	assertMatch("cold-30d", base, base+30*dayMS-1)
	assertMatch("exact-hit-30d", base, base+30*dayMS-1)
	assertMatch("subwindow-7d", base+10*dayMS, base+17*dayMS-1)
	assertMatch("midday-slivers", base+3*dayMS+12345, base+20*dayMS-54321)

	// 2. Sliding window with empty edges reuses cache, while crossing an event boundary updates.
	assertMatch("slide-empty-right", base, base+30*dayMS+60_000)
	assertMatch("slide-drops-left-event", base+500, base+30*dayMS+60_000)

	// 3. Pure append via InsertUsageEvents incrementally catches up the cached day buckets.
	if _, err := repo.InsertUsageEvents(ctx, []usage.Event{
		{
			InstanceID:  "default",
			EventKey:    "append-facet-1",
			APIGroupKey: "key-brand-new",
			APIKeyMask:  "sk-****new",
			Provider:    "provider-new",
			Model:       "model-brand-new",
			TimestampMS: base + 12*dayMS + 500,
			Generate:    true,
		},
	}); err != nil {
		t.Fatal(err)
	}
	assertMatch("after-append-30d", base, base+30*dayMS-1)
	assertMatch("after-append-7d", base+10*dayMS, base+17*dayMS-1)

	// 4. Raw SQL UPDATE and DELETE invalidate all facet caches immediately.
	if _, err := repo.SQL().Exec(`UPDATE usage_events SET model = 'model-mutated' WHERE event_key = 'append-facet-1'`); err != nil {
		t.Fatal(err)
	}
	assertMatch("after-raw-update", base+10*dayMS, base+17*dayMS-1)
	if _, err := repo.SQL().Exec(`DELETE FROM usage_events WHERE event_key = 'append-facet-1'`); err != nil {
		t.Fatal(err)
	}
	assertMatch("after-raw-delete", base+10*dayMS, base+17*dayMS-1)

	// 5. Rolled-back transaction must not leak uncommitted writes or block subsequent caching.
	tx, err := repo.SQL().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE usage_events SET model = 'rolled-back' WHERE id = 1`); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	assertMatch("after-rollback", base, base+30*dayMS-1)
}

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
			read, err := repo.beginFacetRead(ctx, "default")
			if err != nil || !read.isSettled {
				t.Fatalf("begin: settled=%v err=%v", read.isSettled, err)
			}
			if err := test.write(ctx, repo); err != nil {
				t.Fatal(err)
			}
			totals := newFacetDimCounts()
			isCovered, err := repo.ensureFacetDays(ctx, read, "default", firstDay, lastDay, &totals)
			_ = read.tx.Rollback()
			if err != nil || !isCovered {
				t.Fatalf("scan: covered=%v err=%v", isCovered, err)
			}
			if got := finalizeFacetCounts(&totals).Models; len(got) != 1 || got[0].Requests != 50 {
				t.Fatalf("the scan saw a later write: %+v", got)
			}
			scannedDay := repo.cache.facetDays["default"].days[firstDay]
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
			if isKept := repo.cache.facetDays["default"].days[firstDay] == scannedDay; isKept != test.isKept {
				t.Fatalf("the next read kept the scanned days = %v, want %v", isKept, test.isKept)
			}
		})
	}
}

func TestUsageFacetsWaiterTakesOverACanceledScan(t *testing.T) {
	t.Parallel()
	const day = int64(86400000)
	const from, to = int64(1700000000000 - day), int64(1700000000000 + 4*day)
	repo := performanceRepository(t, 5)
	// If a scan never takes the token, nobody cancels it, and this ends the wait.
	limit, cancelLimit := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelLimit()

	repo.cache.facetBuild <- struct{}{}
	canceled, cancel := context.WithCancel(limit)
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := repo.GetUsageFacets(canceled, "default", from, to); !errors.Is(err, context.Canceled) {
		t.Fatalf("a waiter that went away returned %v, want context.Canceled", err)
	}
	<-repo.cache.facetBuild

	// The reader that holds the scan goes away while it waits for a connection.
	var busy []*sql.Conn
	for range repo.ReadSQL().Stats().MaxOpenConnections {
		conn, err := repo.ReadSQL().Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		busy = append(busy, conn)
	}
	holder, cancelHolder := context.WithCancel(limit)
	go func() {
		for len(repo.cache.facetBuild) == 0 && limit.Err() == nil {
			time.Sleep(time.Millisecond)
		}
		cancelHolder()
	}()
	if _, err := repo.GetUsageFacets(holder, "default", from, to); !errors.Is(err, context.Canceled) {
		t.Fatalf("a scan whose reader went away returned %v, want context.Canceled", err)
	}
	for _, conn := range busy {
		_ = conn.Close()
	}

	ctx, cancelNext := context.WithTimeout(context.Background(), time.Second)
	defer cancelNext()
	if _, err := repo.GetUsageFacets(ctx, "default", from, to); err != nil {
		t.Fatalf("the next waiter: %v", err)
	}
}

func TestFacetReadIsNotSettledWhileAWriteIsOpen(t *testing.T) {
	t.Parallel()
	repo := performanceRepository(t, 5)
	for _, isWriting := range []bool{true, false} {
		if isWriting {
			repo.db.writeGate.beginMutation()
		}
		read, err := repo.beginFacetRead(context.Background(), "default")
		if err != nil {
			t.Fatal(err)
		}
		_ = read.tx.Rollback()
		if isWriting {
			repo.db.writeGate.abortMutation()
		}
		if read.isSettled == isWriting {
			t.Errorf("settled = %v while a write is open = %v", read.isSettled, isWriting)
		}
	}
}

func TestUsageFacetIndexCoversAWindowOlderThanAFullIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := performanceRepository(t, 5)
	const lastDay = int64(19700)
	for _, window := range []struct{ firstDay, lastDay int64 }{
		{lastDay - facetMaxCachedDaysPerInstance + 1, lastDay},
		{lastDay - 300, lastDay - 290},
	} {
		read, err := repo.beginFacetRead(ctx, "default")
		if err != nil {
			t.Fatal(err)
		}
		totals := newFacetDimCounts()
		isCovered, err := repo.ensureFacetDays(ctx, read, "default", window.firstDay, window.lastDay, &totals)
		_ = read.tx.Rollback()
		if err != nil || !isCovered {
			t.Fatalf("days %d to %d: covered=%v err=%v, so the caller scans them again", window.firstDay, window.lastDay, isCovered, err)
		}
	}
	if days := len(repo.cache.facetDays["default"].days); days > facetMaxCachedDaysPerInstance {
		t.Fatalf("the index holds %d days, over its limit", days)
	}
}

func TestUsageFacetsCountADayWithTooManyValuesToIndex(t *testing.T) {
	t.Parallel()
	const day = int64(86400000)
	const rows = facetMaxDistinctPerDayDim + 1
	repo := performanceRepository(t, rows)
	if _, err := repo.SQL().Exec(`UPDATE usage_events SET model = 'gpt-5', api_group_key = 'key-' || id`); err != nil {
		t.Fatal(err)
	}
	facets, err := repo.GetUsageFacets(context.Background(), "default", 1700000000000-day, 1700000000000+2*day)
	if err != nil || len(facets.Models) != 1 || facets.Models[0].Requests != rows {
		t.Fatalf("models = %+v, err = %v, want %d requests", facets.Models, err, rows)
	}
}

func TestUsageFacetsAnswerWithoutAReadPool(t *testing.T) {
	t.Parallel()
	const day = int64(86400000)
	db, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.SQL.Exec(`INSERT INTO cpa_instances
		(id, name, base_url, usage_addr, management_key_ciphertext, management_key_nonce, status, created_at, updated_at)
		VALUES ('default','Default','http://localhost','localhost',x'00',x'00','ok',0,0)`); err != nil {
		t.Fatal(err)
	}
	repo := New(db)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := repo.InsertUsageEvents(ctx, []usage.Event{
		{InstanceID: "default", EventKey: "whole-day", Model: "gpt-5", TimestampMS: 1700000000000},
		{InstanceID: "default", EventKey: "edge", Model: "gpt-5", TimestampMS: 1700000000000 + 2*day},
	}); err != nil {
		t.Fatal(err)
	}
	facets, err := repo.GetUsageFacets(ctx, "default", 1700000000000-day, 1700000000000+2*day)
	if err != nil || len(facets.Models) != 1 || facets.Models[0].Requests != 2 {
		t.Fatalf("models = %+v, err = %v", facets.Models, err)
	}
	if _, err := repo.InsertUsageEvents(ctx, []usage.Event{{InstanceID: "default", EventKey: "late", Model: "gpt-5", TimestampMS: 1700000000000}}); err != nil {
		t.Fatal(err)
	}
	facets, err = repo.GetUsageFacets(ctx, "default", 1700000000000-day, 1700000000000+2*day)
	if err != nil || len(facets.Models) != 1 || facets.Models[0].Requests != 3 {
		t.Fatalf("after a new request: models = %+v, err = %v", facets.Models, err)
	}
}

func BenchmarkUsageFacetsStrategies(b *testing.B) {
	for _, cardinality := range []int{20, 10000} {
		b.Run(fmt.Sprintf("cardinality-%d", cardinality), func(b *testing.B) {
			repo := performanceRepository(b, 100000)
			seedFacetDimensions(b, repo, cardinality)
			for _, strategy := range []struct {
				name string
				read func(*Repository, context.Context, string, int64, int64) (UsageFacets, error)
			}{
				{"grouped", readFacetsIndividually}, {"single-pass", (*Repository).GetUsageFacets},
			} {
				b.Run(strategy.name, func(b *testing.B) {
					b.ReportAllocs()
					for i := 0; i < b.N; i++ {
						if _, err := strategy.read(repo, context.Background(), "default", 1700000000000, 1700100000000); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

func BenchmarkUsageFacetsNarrowWindow(b *testing.B) {
	repo := performanceRepository(b, 100000)
	seedFacetDimensions(b, repo, 10000)
	for _, strategy := range []struct {
		name string
		read func(*Repository, context.Context, string, int64, int64) (UsageFacets, error)
	}{
		{"grouped", readFacetsIndividually}, {"single-pass", (*Repository).GetUsageFacets},
	} {
		b.Run(strategy.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := strategy.read(repo, context.Background(), "default", 1700000000000, 1700000001000); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
