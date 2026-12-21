// Package cpatest holds stand-ins for the CPA gateway shared by tests.
package cpatest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
)

const configPath = "/v8/management/config"

// ComposedReadHeader marks a read ComposeConfigView makes itself, for a fake that
// counts what the console asked for.
const ComposedReadHeader = "X-Composed-Read"

// viewSections are the settings the console reads from the configuration view.
// Tests that come from upstream serve each one at its own path instead.
var viewSections = []struct {
	name     string
	settings []string
}{
	{"api-keys", []string{"codex", "claude", "gemini", "meta", "xai", "vertex", "interactions", "openai-compatibility"}},
	{"oauth", []string{"model-alias", "excluded-models", "request-scoped-errors"}},
}

// ComposeConfigView answers a read of the v8 configuration view with what next
// serves at each setting's own path, as CPA answers both from one document. A
// section next already puts in its view is left alone. A path that fails
// any way but CPA's "not_found" becomes a value of the wrong shape, so that
// setting alone cannot be read. A fake that answers 404 for the view and serves
// some path has a view of those paths alone; one that serves none keeps its 404. Named paths ("api-keys/claude") are the only ones asked for, and
// the view itself is not, for a fake that refuses any other request.
func ComposeConfigView(next http.Handler, paths ...string) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != configPath {
			next.ServeHTTP(writer, request)
			return
		}
		read := func(path string) *httptest.ResponseRecorder {
			recorder := httptest.NewRecorder()
			clone := request.Clone(request.Context())
			clone.URL.Path = path
			if path != configPath {
				clone.Header.Set(ComposedReadHeader, "1")
			}
			next.ServeHTTP(recorder, clone)
			return recorder
		}
		base := httptest.NewRecorder()
		if len(paths) == 0 {
			base = read(configPath)
		}
		refusal := base
		isPathOnly := base.Code == http.StatusNotFound
		if len(paths) > 0 || isPathOnly {
			base = httptest.NewRecorder()
			base.Body.WriteString("{}")
		}
		body := base.Body.Bytes()
		var view map[string]any
		if base.Code == http.StatusOK && json.Unmarshal(body, &view) == nil && view != nil {
			hasPath := false
			etag := base.Header().Get("ETag")
			for _, part := range viewSections {
				section := part.name
				if _, isServed := view[section]; isServed {
					continue
				}
				values := map[string]any{}
				for _, name := range part.settings {
					if len(paths) > 0 && !slices.Contains(paths, section+"/"+name) {
						continue
					}
					answer := read(configPath + "/" + section + "/" + name)
					if answer.Code != http.StatusOK && !bytes.Contains(answer.Body.Bytes(), []byte("not_found")) {
						values[name] = "unreadable"
						continue
					}
					if answer.Code != http.StatusOK {
						continue
					}
					hasPath = true
					if etag == "" {
						etag = answer.Header().Get("ETag")
					}
					var value any
					if json.Unmarshal(answer.Body.Bytes(), &value) != nil {
						value = "unreadable"
					}
					// `{}` is a fake's catch-all answer, not a stored setting.
					if object, ok := value.(map[string]any); ok && len(object) == 0 {
						continue
					}
					values[name] = value
				}
				if len(values) > 0 {
					view[section] = values
				}
			}
			if isPathOnly && !hasPath {
				base, body = refusal, refusal.Body.Bytes()
			} else {
				body, _ = json.Marshal(view)
				if etag != "" {
					base.Header().Set("ETag", etag)
				}
			}
		}
		for name, values := range base.Header() {
			writer.Header()[name] = values
		}
		writer.WriteHeader(base.Code)
		_, _ = writer.Write(body)
	})
}
