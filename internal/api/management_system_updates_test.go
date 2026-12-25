package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/oh-my-cpa/oh-my-cpa/internal/config"
	"github.com/oh-my-cpa/oh-my-cpa/internal/release"
	"github.com/oh-my-cpa/oh-my-cpa/internal/statecoord"
)

// storedRelease answers only the stored status; a check is a nil dereference, which is
// the assertion that this route never spends a feed request.
type storedRelease struct {
	ReleaseManager
	runningVersions map[string]string
}

func (s *storedRelease) Status(_ context.Context, product, runningVersion string) (release.ProductStatus, error) {
	s.runningVersions[product] = runningVersion
	return release.ProductStatus{
		Product:       product,
		LatestVersion: "v9.9.9",
		Comparison:    release.Comparison{State: release.UpdateAvailable, LatestVersion: "v9.9.9"},
	}, nil
}

func readSystemUpdates(t *testing.T, handler *Handler) SystemUpdatesDTO {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.getSystemUpdates(recorder, httptest.NewRequest(http.MethodGet, "/omc/api/v1/management/system/updates", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var dto SystemUpdatesDTO
	if err := json.Unmarshal(recorder.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	return dto
}

// The shell reads this route on every page, so a deployment without release checking
// answers "not checked yet" rather than an error the console would report.
func TestSystemUpdatesAnswersNotCheckedWithoutAReleaseService(t *testing.T) {
	t.Parallel()
	dto := readSystemUpdates(t, &Handler{})
	for _, version := range []SystemProductVersionDTO{dto.OMCVersion, dto.CPAVersion} {
		if version.State != release.UpdateIndeterminate || version.Reason != release.ReasonNoData {
			t.Errorf("%s = %q/%q, want indeterminate/not checked", version.Product, version.State, version.Reason)
		}
	}
}

func TestSystemUpdatesReportsTheStoredAnswerForBothProducts(t *testing.T) {
	t.Parallel()
	manager := &storedRelease{runningVersions: map[string]string{}}
	handler := &Handler{cfg: config.Config{Version: "v1.2.3"}, release: manager}
	dto := readSystemUpdates(t, handler)
	for _, version := range []SystemProductVersionDTO{dto.OMCVersion, dto.CPAVersion} {
		if version.State != release.UpdateAvailable || version.LatestVersion != "v9.9.9" {
			t.Errorf("%s = %q latest %q, want an available v9.9.9", version.Product, version.State, version.LatestVersion)
		}
	}
	if dto.OMCVersion.Product != release.ProductOMC || dto.CPAVersion.Product != release.ProductCPA {
		t.Errorf("products = %q, %q", dto.OMCVersion.Product, dto.CPAVersion.Product)
	}
	if manager.runningVersions[release.ProductOMC] != "v1.2.3" {
		t.Errorf("OMC compared against %q, want the build version", manager.runningVersions[release.ProductOMC])
	}
}

// checkedRelease answers whatever version the last check stored.
type checkedRelease struct {
	ReleaseManager
	latestVersion string
}

func (s *checkedRelease) Status(_ context.Context, product, _ string) (release.ProductStatus, error) {
	return release.ProductStatus{Product: product, LatestVersion: s.latestVersion}, nil
}

// The page re-reads this route as soon as its own check or maintenance job finishes, which can be
// inside the short cache over the gateway reads.
func TestSystemInfoReadsLocalFactsOutsideTheReadCache(t *testing.T) {
	t.Parallel()
	var handler *Handler
	startDashboardTestServer(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("X-CPA-Version", "8.1.0")
		_, _ = writer.Write([]byte(`{}`))
	}, func(h *Handler) { handler = h })
	// A coordinator is what turns the short read caches on.
	handler.stateCoord = statecoord.New(statecoord.Options[projectedConfigState]{
		Load:  func(context.Context) (projectedConfigState, error) { return projectedConfigState{}, nil },
		Clone: cloneProjectedConfigState,
	})
	t.Cleanup(func() { _ = handler.stateCoord.Close(context.Background()) })
	// Loaded first, because the load changes the cache key.
	if _, err := handler.stateCoord.Read(t.Context()); err != nil {
		t.Fatal(err)
	}
	manager := &checkedRelease{latestVersion: "v1.0.0"}
	handler.release = manager

	read := func() SystemInfoDTO {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.getSystemInfo(recorder, httptest.NewRequest(http.MethodGet, "/omc/api/v1/management/system", nil))
		var dto SystemInfoDTO
		if err := json.Unmarshal(recorder.Body.Bytes(), &dto); err != nil {
			t.Fatal(err)
		}
		return dto
	}
	before := read()
	if before.CPAVersion.LatestVersion != "v1.0.0" {
		t.Fatalf("latest before the check = %q, want v1.0.0", before.CPAVersion.LatestVersion)
	}
	manager.latestVersion = "v1.1.0"
	if _, err := handler.repo.SQL().ExecContext(t.Context(), `CREATE TABLE growth AS SELECT zeroblob(1048576) AS filler`); err != nil {
		t.Fatal(err)
	}
	after := read()
	if after.OMCVersion.LatestVersion != "v1.1.0" || after.CPAVersion.LatestVersion != "v1.1.0" {
		t.Errorf("latest after the check = %q and %q, want v1.1.0", after.OMCVersion.LatestVersion, after.CPAVersion.LatestVersion)
	}
	if grown := after.Database.UsedBytes - before.Database.UsedBytes; grown < 1<<20 {
		t.Errorf("database grew by %d bytes, want at least the 1 MiB written", grown)
	}
	if after.CPAVersion.RunningVersion != "8.1.0" {
		t.Errorf("running CPA version = %q, want the one CPA reported", after.CPAVersion.RunningVersion)
	}
}
