package management

import (
	"net/http"
	"net/http/httptest"

	"github.com/oh-my-cpa/oh-my-cpa/internal/cpa/cpatest"
)

// newViewServer serves a fake that answers each setting at its own path, and
// builds the configuration view this client reads from those answers.
func newViewServer(handler http.Handler, paths ...string) *httptest.Server {
	return newV8Server(cpatest.ComposeConfigView(handler, paths...))
}
