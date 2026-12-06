// Package githubstandin serves GitHub's issue and App APIs for tests and
// isolated trials, without calls to the real service. A declared source's
// base points its commands here: see contrib/isolated-yard/sources. It is
// written from the service's documentation, not recorded traffic.
package githubstandin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
)

// Issue is a GitHub issue named by Key (owner/repo#number, lowercase).
// Status is open, closed, or closed with a reason as "closed (not planned)".
type Issue struct {
	Source string `json:"source"` // github
	ID     string `json:"id,omitempty"`
	Key    string `json:"key"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Body   string `json:"body,omitempty"`
	// Assignee is the GitHub login the issue was opened assigned to.
	Assignee string `json:"assignee,omitempty"`
	Pull     bool   `json:"pull,omitempty"` // a pull request
	// Labels are an issue's or pull request's, in the order added.
	Labels []string `json:"labels,omitempty"`
	// Comments are an issue's, oldest first.
	Comments []Comment `json:"comments,omitempty"`
	// Head is a pull request's head commit, Base its base branch.
	Head string `json:"head,omitempty"`
	Base string `json:"base,omitempty"`
	// Required are the checks the base branch's protection requires,
	// Rules those its rulesets require.
	Required []string `json:"required,omitempty"`
	Rules    []string `json:"rules,omitempty"`
	// Runs are the check runs on Head, Statuses its commit statuses.
	Runs     []CheckRun     `json:"runs,omitempty"`
	Statuses []CommitStatus `json:"statuses,omitempty"`
}

// Server is the stand-in. Token is the credential it takes, with the
// installation tokens it gave App; any other is refused as GitHub refuses
// one.
type Server struct {
	Token string
	// Login is whose Token is (default "standin").
	Login string
	// DropAssignees simulates GitHub accepting issue creation while
	// silently dropping assignees when the token lacks push access.
	DropAssignees bool
	// App, when set, is a GitHub App that may ask for installation tokens.
	App *App
	// File, when set, keeps the issues across a restart.
	File string

	mu     sync.Mutex
	issues []*Issue
	calls  []string
	tokens map[string]installationToken
	minted int
}

// Handler serves GitHub's REST API at /repos/ and an App's installation
// tokens at /app/installations/, and, for whoever runs a trial, GET /issues
// (the issues and the calls made), POST /issues (add or replace one) and
// POST /status (source, key, status: a person moving an issue by hand).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/", s.github)
	mux.HandleFunc("/app/installations/", s.appToken)
	mux.HandleFunc("/issues", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var i Issue
			if err := json.NewDecoder(r.Body).Decode(&i); err != nil || i.Source == "" || i.Key == "" {
				http.Error(w, "want an issue with source and key", http.StatusBadRequest)
				return
			}
			s.Add(i)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"issues": s.issues, "calls": s.calls})
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		i := s.find(r.FormValue("source"), r.FormValue("key"))
		if i == nil || r.FormValue("status") == "" {
			http.Error(w, "no such issue, or no status", http.StatusNotFound)
			return
		}
		i.Status = r.FormValue("status")
		s.save()
		fmt.Fprintf(w, "%s %s is %s\n", i.Source, i.Key, i.Status)
	})
	return mux
}

// Add adds an issue, or replaces the one with its source and key.
func (s *Server) Add(i Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.find(i.Source, i.Key); old != nil {
		*old = i
	} else {
		s.issues = append(s.issues, &i)
	}
	s.save()
}

// Status is the status of the issue with key ("" when there is none).
func (s *Server) Status(source, key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.find(source, key); i != nil {
		return i.Status
	}
	return ""
}

// Labels are the labels of the issue with key, in the order they were
// added.
func (s *Server) Labels(source, key string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.find(source, key); i != nil {
		return slices.Clone(i.Labels)
	}
	return nil
}

// Issue is a copy of the issue with key, nil when there is none.
func (s *Server) Issue(source, key string) *Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.find(source, key); i != nil {
		out := i.clone()
		return &out
	}
	return nil
}

// Issues returns copies of the issues for a trial's listing.
func (s *Server) Issues() []Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Issue, 0, len(s.issues))
	for _, i := range s.issues {
		out = append(out, i.clone())
	}
	return out
}

func (i *Issue) clone() Issue {
	out := *i
	out.Labels = slices.Clone(i.Labels)
	out.Comments = slices.Clone(i.Comments)
	out.Required = slices.Clone(i.Required)
	out.Rules = slices.Clone(i.Rules)
	out.Runs = slices.Clone(i.Runs)
	out.Statuses = slices.Clone(i.Statuses)
	return out
}

// Calls lists what was asked of the stand-in, in order: "github read acme/webapp#7",
// "github set acme/webapp#7 closed", "github label acme/webapp#7
// in-review", "github comment acme/webapp#7 by
// yardr[bot]", "github comments acme/webapp#7", "github pull acme/webapp#7"
// for a pull request read, "github branch acme/webapp/main" and "github
// rules acme/webapp/main" for what its base requires, "github check-runs
// acme/webapp#7" and "github status acme/webapp#7" for the checks on its
// head, for an App "github app installation acme/webapp", "github app token
// acme/webapp" and "github app refused: <why>", and "github refused" for
// a call with another credential. No call is listed with a credential in
// it.
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.calls...)
}

// Sets are the calls that changed an issue.
func (s *Server) Sets() []string {
	var out []string
	for _, c := range s.Calls() {
		if strings.Contains(c, " set ") || strings.Contains(c, " label ") {
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) find(source, key string) *Issue {
	for _, i := range s.issues {
		if i.Source == source && (strings.EqualFold(i.Key, key) || (i.ID != "" && i.ID == key)) {
			return i
		}
	}
	return nil
}

// Load reads the issues File holds, if it exists.
func (s *Server) Load() error {
	raw, err := os.ReadFile(s.File)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Unmarshal(raw, &s.issues)
}

func (s *Server) save() {
	if s.File == "" {
		return
	}
	raw, _ := json.MarshalIndent(s.issues, "", "  ")
	_ = os.WriteFile(s.File, raw, 0o600)
}
