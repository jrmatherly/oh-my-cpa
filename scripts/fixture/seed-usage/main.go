// Command seed-usage writes deterministic request records into a local Oh My CPA
// database so the browser acceptance suite can exercise the request list.
//
// It exists because acceptance starts the app with ingestion disabled, which
// leaves the request list empty and makes every list behaviour untestable in the
// browser. It goes through the repository rather than raw SQL on purpose: the
// real insert path owns the request-time price lock, the display-mask rules and
// the schema, so this fixture cannot drift away from them.
//
// Usage (the argument is the app's own database file):
//
//	seed-usage -db <path>
//	seed-usage -db <path> -rows <n> -days <n> -people <n>   # history for scripts/verify/load-test.mjs
//	seed-usage -db <path> -session-role <role> -management-key <key> -base-path <path>
//
// The last form stores a person with a role instead of requests and prints a cookie of their
// session, because the console has no sign-in for people yet. Run it before the app starts,
// which reads everybody once.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/access"
	"github.com/oh-my-cpa/oh-my-cpa/internal/auth"
	"github.com/oh-my-cpa/oh-my-cpa/internal/crypto"
	"github.com/oh-my-cpa/oh-my-cpa/internal/domain"
	"github.com/oh-my-cpa/oh-my-cpa/internal/pricing"
	"github.com/oh-my-cpa/oh-my-cpa/internal/repository"
	"github.com/oh-my-cpa/oh-my-cpa/internal/security"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
)

const (
	fixtureInstanceID = "default"
	// The failure share is chosen against the success-rate bands: 1/50 is 2%,
	// which must stay neutral, and the sample is large enough to clear the
	// minimum the verdict needs before it may escalate at all.
	totalRecords   = 50
	failingRecords = 1
	shortLatencyMS = 900
	// An agent request that thinks for minutes. The list has to render it in the
	// same colour as a fast one. It is written LAST and carries an older start
	// time than the fast records, which is the real agent case: it started early,
	// ran for minutes, and only now became a record. Under the list's request-time
	// order it therefore sorts into the middle, not to the top - which is what
	// makes it the fixture that catches a regression back to recording order.
	longLatencyMS = 9 * 60 * 1000
	// Minutes ago the slow agent request started, and the band the fast records
	// occupy. It starts before every fast record, so request-time order puts it
	// last while recording order would have put it first.
	slowRequestStartedMinutesAgo = 58
	fastRequestNewestMinutesAgo  = 3
	fastRequestOldestMinutesAgo  = 51
	// The window slot whose record is answered through a plugin-registered OAuth
	// provider. It is the second newest, so the plugin's own logo is inside the
	// list's first virtual window, while slot 0 keeps carrying the failure share.
	pluginProviderRecord = 1
	// The window slot answered by an API-key provider, bound to one of the two
	// credentials the fake CPA configures for `api-keys.codex`. The record stores the
	// credential's runtime auth index and the provider label CPA writes, which is
	// what lets the console resolve which key answered; a second record below points
	// at an index no credential claims, so the acceptance run can require the row to
	// print nothing rather than a guess.
	providerKeyRecord = 2
	meteredRecord     = 4
	meteredModel      = "fixture-metered-model"
)

// The credential auth indexes the fake CPA publishes for its codex list, and the
// provider label CPA puts on a request such a credential served.
const (
	fixtureProviderIndex  = "codex-e2e"
	fixtureUnclaimedIndex = "codex-e2e-absent"
	fixtureProviderLabel  = "codex"
)

// fixtureClientKey is the gateway client key the acceptance run also configures in
// CPA. The alias scenario attributes a request to it so the request list can be
// asserted to show the operator-assigned name rather than the mask.
const fixtureClientKey = "omc-e2e-client-secret"

func main() {
	databasePath := flag.String("db", "", "path to the Oh My CPA SQLite database")
	// The cipher has to match the one the app runs with, because a caller-key
	// identity is a keyed fingerprint: seeding under a different key would store an
	// identity the running application can never produce.
	masterKey := flag.String("master-key", "", "master key the application will run with")
	rows := flag.Int("rows", 0, "write this many records of load-test history instead of the acceptance list")
	days := flag.Int("days", 90, "days the load-test history covers")
	people := flag.Int("people", 200, "distinct caller keys in the load-test history")
	sessionRole := flag.String("session-role", "", "store a person with this role and print a session cookie of theirs, instead of writing requests")
	managementKey := flag.String("management-key", "", "management key the application will run with, which signs the session")
	basePath := flag.String("base-path", "", "base path the application will run under")
	flag.Parse()
	if *databasePath == "" {
		fail(errors.New("-db is required"))
	}

	// The app creates its own data directory; a standalone seed run has to.
	if err := os.MkdirAll(filepath.Dir(*databasePath), 0o700); err != nil {
		fail(fmt.Errorf("create data directory: %w", err))
	}

	ctx := context.Background()
	openOptions := []repository.OpenOption{}
	if *masterKey != "" {
		cipher, cipherErr := crypto.New(*masterKey)
		if cipherErr != nil {
			fail(fmt.Errorf("create fixture cipher: %w", cipherErr))
		}
		openOptions = append(openOptions, repository.WithCipher(cipher))
	}
	db, err := repository.Open(ctx, *databasePath, openOptions...)
	if err != nil {
		fail(fmt.Errorf("open fixture database: %w", err))
	}
	defer db.Close()
	repo := repository.New(db)

	if *sessionRole != "" {
		cookie, err := seedSession(ctx, repo, access.Role(*sessionRole), *managementKey, *basePath)
		if err != nil {
			fail(err)
		}
		fmt.Println("SEED_SESSION_COOKIE", cookie)
		return
	}

	if err := ensureInstance(ctx, repo); err != nil {
		fail(err)
	}

	if *rows > 0 {
		if *days <= 0 || *people <= 0 {
			fail(errors.New("-days and -people must be positive"))
		}
		if err := seedHistory(ctx, repo, *rows, *days, *people); err != nil {
			fail(err)
		}
	} else if err := seedList(ctx, repo); err != nil {
		fail(err)
	}
	fmt.Println("SEED_USAGE_OK")
}

// seedSession stores a person and returns the value of a session cookie the app accepts for them.
func seedSession(ctx context.Context, repo *repository.Repository, role access.Role, managementKey, basePath string) (string, error) {
	if role != access.RoleAdmin && role != access.RoleOperator && role != access.RoleAuditor {
		return "", fmt.Errorf("-session-role %q is not a role of the console", role)
	}
	people, err := access.NewPeople(ctx, repo)
	if err != nil {
		return "", fmt.Errorf("read fixture people: %w", err)
	}
	person, err := people.SignIn(ctx, access.Person{
		Issuer:  "https://sign-in.acceptance.test",
		Subject: string(role),
		Name:    "Acceptance " + string(role),
		Role:    role,
	})
	if err != nil {
		return "", fmt.Errorf("store fixture person: %w", err)
	}
	sessions, err := auth.New(managementKey, basePath, "")
	if err != nil {
		return "", fmt.Errorf("create fixture sessions: %w", err)
	}
	reply := httptest.NewRecorder()
	if err := sessions.IssuePerson(reply, person.ID); err != nil {
		return "", fmt.Errorf("issue fixture session: %w", err)
	}
	return reply.Result().Cookies()[0].Value, nil
}

// ensureInstance creates the CPA instance row the records reference. The app
// upserts the same row at startup, so this only has to exist for the foreign key.
func ensureInstance(ctx context.Context, repo *repository.Repository) error {
	if _, err := repo.GetInstance(ctx, fixtureInstanceID); err == nil {
		return nil
	}
	now := time.Now().UTC()
	return repo.UpsertInstance(ctx, domain.CPAInstance{
		ID:      fixtureInstanceID,
		Name:    "Default CPA",
		BaseURL: "http://127.0.0.1:8317",
		Status:  "ok",
		// Placeholder ciphertext: the columns are NOT NULL, and the app replaces
		// this row at startup with the key it encrypted from the environment.
		ManagementKeyCiphertext: []byte{0},
		ManagementKeyNonce:      []byte{0},
		CreatedAt:               now,
		UpdatedAt:               now,
	})
}

// seedList writes one window of records: failures inside a large sample
// (routine noise, never amber) followed by one slow agent request.
//
// Every record lands inside the default one-hour window. The slow request is
// written LAST and carries the oldest start time of them all, which is the real
// agent case: it started early, ran for minutes, and only now became a record. It
// therefore belongs at the END of a request-time-ordered list even though it was
// recorded last - and an assertion that it is not the first row is exactly what
// catches a regression back to recording order.
func seedList(ctx context.Context, repo *repository.Repository) error {
	now := time.Now().UTC()
	prices := []pricing.ModelPrice{{Model: meteredModel, PromptPricePer1M: 2000, PriceMultiplier: 1, Source: pricing.SourceManual}}
	if err := repo.UpsertModelPrices(ctx, prices); err != nil {
		return fmt.Errorf("seed meter fixture's model price: %w", err)
	}
	if err := repo.SeedModelPriceHistoryBackfill(ctx, prices, now.Add(-time.Hour).UnixMilli()); err != nil {
		return fmt.Errorf("seed meter fixture's request-time price: %w", err)
	}
	fastRecords := totalRecords - 2
	span := fastRequestOldestMinutesAgo - fastRequestNewestMinutesAgo
	events := make([]usage.Event, 0, totalRecords)
	for index := 0; index < fastRecords; index++ {
		minutesAgo := fastRequestNewestMinutesAgo
		if fastRecords > 1 {
			minutesAgo += (index * span) / (fastRecords - 1)
		}
		// One record in the window is an answer from a plugin-registered OAuth
		// provider: the acceptance run's `iflow` fixture plugin and its
		// `iflow-fixture.json` credential. It is what makes the plugin's own logo -
		// rather than a mark guessed from the provider key - observable in the
		// request list. It takes a slot inside the window rather than extending it,
		// because the window's size and its 1-in-50 failure share are what the
		// list, the success-rate bands and the audit are calibrated against.
		isPluginProvider := index == pluginProviderRecord
		eventKey := fmt.Sprintf("fixture-list-%02d", index)
		if isPluginProvider {
			eventKey = "fixture-plugin-provider"
		}
		// A record answered by an API-key credential, and one whose auth index nothing
		// claims. The record carries what CPA stores - the provider label and the
		// credential's runtime auth index - and nothing else, so the acceptance run can
		// require a resolved mask on one row and no line at all on the other.
		isProviderKey := index == providerKeyRecord
		isUnclaimedKey := index == providerKeyRecord+1
		if isProviderKey {
			eventKey = "fixture-provider-key"
		}
		if isUnclaimedKey {
			eventKey = "fixture-provider-key-absent"
		}
		if index == meteredRecord {
			eventKey = "fixture-workbuddy-credits"
		}
		event := fixtureEvent(
			eventKey,
			now.Add(-time.Duration(minutesAgo)*time.Minute),
			int64(shortLatencyMS+index*7),
			index < failingRecords,
		)
		if isPluginProvider {
			event.Provider = "iflow"
			event.AuthIndex = "auth-index-e2e-7"
		}
		if isProviderKey || isUnclaimedKey {
			event.Provider = fixtureProviderLabel
			event.AuthType = "apikey"
			event.AuthIndex = fixtureProviderIndex
			if isUnclaimedKey {
				event.AuthIndex = fixtureUnclaimedIndex
			}
		}
		if index == meteredRecord {
			event.Provider = "workbuddy"
			event.ExecutorType = "plugin:omc-workbuddy-oauth"
			event.AuthIndex = "fixture-workbuddy"
			event.Model = meteredModel
			event.InputTokens = 1000
			event.OutputTokens = event.TotalTokens - event.InputTokens
			credits := 0.01
			event.PluginMeasurements = []usage.PluginMeasurement{
				{Name: "omc-workbuddy-oauth:credits", Unit: "credits", Value: &credits},
			}
		}
		events = append(events, event)
	}
	events = append(events, fixtureEvent(
		"fixture-agent-slow",
		now.Add(-slowRequestStartedMinutesAgo*time.Minute),
		longLatencyMS,
		false,
	))
	// One request attributed to the fixture gateway key, so the alias checks have a
	// record to label. It is seeded unnamed on purpose: the browser test performs
	// the rename through the UI, which makes the later assertion evidence that the
	// write path works rather than that a fixture was pre-named. Keeping it inside
	// this scenario rather than adding a second seed keeps the record count the rest
	// of the audit asserts on unchanged.
	callerKey := fixtureEvent("fixture-key-caller", now.Add(-4*time.Minute), shortLatencyMS+25, false)
	fingerprint, err := repo.UsageClientKeyFingerprint(fixtureClientKey)
	if err != nil {
		return fmt.Errorf("derive caller key identity: %w", err)
	}
	callerKey.APIGroupKey = fingerprint
	callerKey.APIGroupLabel = "api_key"
	callerKey.APIKeyMask = security.MaskSecret(fixtureClientKey)
	callerKey.Source = "fixture-caller"
	events = append(events, callerKey)

	if _, err := repo.InsertUsageEvents(ctx, events); err != nil {
		return fmt.Errorf("seed list scenario: %w", err)
	}
	return nil
}

// seedHistory spreads rows evenly over the past days, oldest first as a live console records them.
// Twenty people are active in any quarter hour, each on their own model, client and credential,
// so the usage totals group the way real work does instead of holding one row per request.
func seedHistory(ctx context.Context, repo *repository.Repository, rows, days, people int) error {
	const batchSize = 20000
	// A crash only costs a throwaway database, so the seed does not wait for the disk.
	if _, err := repo.SQL().ExecContext(ctx, `PRAGMA synchronous = OFF`); err != nil {
		return fmt.Errorf("relax load fixture durability: %w", err)
	}
	models := []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-haiku-5-5", "gpt-5-codex"}
	agents := []string{"claude-code", "opencode", "vscode"}
	const activePeople = 20
	span := time.Duration(days) * 24 * time.Hour
	start := time.Now().UTC().Add(-span)
	step := span / time.Duration(rows)
	events := make([]usage.Event, 0, batchSize)
	for index := range rows {
		startedAt := start.Add(time.Duration(index) * step)
		event := fixtureEvent(fmt.Sprintf("load-%09d", index), startedAt, int64(800+index%9000), index%50 == 0)
		quarterHour := int(startedAt.Unix() / 900)
		person := (quarterHour*activePeople + index%activePeople) % people
		event.APIGroupKey = fmt.Sprintf("load-person-%04d", person)
		event.APIGroupLabel = "api_key"
		event.APIKeyMask = fmt.Sprintf("sk-...%04d", person)
		event.Model = models[person%len(models)]
		event.ClientAgent = agents[person%len(agents)]
		event.AuthIndex = fmt.Sprintf("load-auth-%d", person%8)
		event.InputTokens, event.OutputTokens = int64(500+index%4000), int64(100+index%900)
		event.TotalTokens = event.InputTokens + event.OutputTokens
		events = append(events, event)
		if len(events) == batchSize || index == rows-1 {
			if _, err := repo.InsertUsageEvents(ctx, events); err != nil {
				return fmt.Errorf("seed load history: %w", err)
			}
			events = events[:0]
		}
	}
	return nil
}

func fixtureEvent(eventKey string, startedAt time.Time, latencyMS int64, failed bool) usage.Event {
	ttftMS := latencyMS / 10
	return usage.Event{
		InstanceID:  fixtureInstanceID,
		EventKey:    eventKey,
		RequestID:   eventKey,
		APIGroupKey: "fixture-agent",
		Provider:    "codex",
		Endpoint:    "/v1/responses",
		AuthType:    "oauth",
		AuthIndex:   "fixture-auth-index",
		Model:       "gpt-5-codex",
		TimestampMS: startedAt.UnixMilli(),
		Failed:      failed,
		Generate:    true,
		LatencyMS:   latencyMS,
		TTFTMS:      &ttftMS,
		TotalTokens: 1234,
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "seed-usage:", err)
	os.Exit(1)
}
