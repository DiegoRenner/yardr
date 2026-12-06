package main

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/contrib/github-standin"
	"yardr.dev/yardr/contrib/linear-standin"
	"yardr.dev/yardr/internal/standin"
)

func TestGitHubTokenFlagNames(t *testing.T) {
	for _, name := range []string{"github", "github-token"} {
		t.Run(name, func(t *testing.T) {
			fs := flag.NewFlagSet("sources", flag.ContinueOnError)
			token := githubTokenFlag(fs)
			if err := fs.Parse([]string{"-" + name, "gh-test"}); err != nil {
				t.Fatal(err)
			}
			if *token != "gh-test" {
				t.Fatalf("token = %q", *token)
			}
		})
	}
}

// The trial keeps one address for both APIs and its issue controls, while
// each service owns its issues and persists them independently.
func TestIssueSources(t *testing.T) {
	state := filepath.Join(t.TempDir(), "issues.json")
	gh := &githubstandin.Server{Token: "gh-test", File: state}
	lin := &linearstandin.Server{Key: "lin-test", File: state + ".linear"}
	h := handler(gh, lin, &standin.Server{})
	request := func(method, path, body, token string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://standin.example"+path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if path == "/status" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	request("POST", "/issues", `{"source":"linear","id":"uuid-1","key":"YRD-1","title":"Web view","status":"Todo"}`, "")
	request("POST", "/issues", `{"source":"github","key":"acme/webapp#7","title":"Retries","status":"open"}`, "")
	if len(lin.Issues()) != 1 || len(gh.Issues()) != 1 {
		t.Fatalf("issues: linear %v, github %v", lin.Issues(), gh.Issues())
	}
	query := `{"query":"query($id: String!) { issue(id: $id) { id title } }","variables":{"id":"YRD-1"}}`
	if got := request("POST", "/graphql", query, "lin-test").Body.String(); !strings.Contains(got, `"id":"uuid-1"`) || strings.Contains(got, `"errors"`) {
		t.Fatalf("issue query: %s", got)
	}
	if got := request("GET", "/repos/acme/webapp/issues/7", "", "gh-test").Body.String(); !strings.Contains(got, `"title":"Retries"`) {
		t.Fatalf("github issue: %s", got)
	}
	// A file's signed address stays on this same handler too.
	request("POST", "/graphql", `{"query":"mutation { fileUpload }","variables":{"contentType":"image/png","filename":"shot.png","size":4}}`, "lin-test")
	uploads := lin.LinearUploads()
	if len(uploads) != 1 {
		t.Fatalf("uploads: %v", uploads)
	}
	u := uploads[0]
	r := httptest.NewRequest("PUT", u.URL, strings.NewReader("png!"))
	r.Header.Set("Content-Type", u.ContentType)
	r.Header.Set("Cache-Control", "public, max-age=31536000")
	for _, header := range u.Headers {
		r.Header.Set(header.Key, header.Value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !lin.LinearUploads()[0].Sent {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	request("POST", "/status", "source=linear&key=YRD-1&status=Done", "")
	request("POST", "/status", "source=github&key=acme%2Fwebapp%237&status=closed", "")
	var listed struct {
		Issues []json.RawMessage `json:"issues"`
		Calls  []string          `json:"calls"`
	}
	if err := json.Unmarshal(request("GET", "/issues", "", "").Body.Bytes(), &listed); err != nil || len(listed.Issues) != 2 || len(listed.Calls) != 4 {
		t.Fatalf("listing: %+v, %v", listed, err)
	}
	gh = &githubstandin.Server{File: state}
	lin = &linearstandin.Server{File: state + ".linear"}
	if err := gh.Load(); err != nil {
		t.Fatal(err)
	}
	if err := lin.Load(); err != nil {
		t.Fatal(err)
	}
	if gh.Status("github", "acme/webapp#7") != "closed" || lin.Status("linear", "YRD-1") != "Done" || len(gh.Issues()) != 1 || len(lin.Issues()) != 1 {
		t.Fatalf("reloaded: github %v, linear %v", gh.Issues(), lin.Issues())
	}
}
