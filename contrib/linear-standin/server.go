// Package linearstandin serves Linear's issue API for tests and isolated trials.
// It is written from the service documentation, not recorded traffic.
package linearstandin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Issue is a Linear issue named by ID or Key (YRD-12).
type Issue struct {
	Source         string          `json:"source"`
	ID             string          `json:"id,omitempty"`
	Key            string          `json:"key"`
	Title          string          `json:"title"`
	Status         string          `json:"status"`
	Body           string          `json:"body,omitempty"`
	Assignee       string          `json:"assignee,omitempty"`
	LinearComments []LinearComment `json:"linear_comments,omitempty"`
}

// Server serves Linear's issue GraphQL API and signed file uploads.
type Server struct {
	Key string
	// File keeps issues across a restart when set.
	File string
	// Now dates comments and issues; nil uses time.Now.
	Now func() time.Time

	mu     sync.Mutex
	issues []*Issue
	calls  []string
	files  linearFiles
}

// Handler serves the API and uploads, with /issues and /status for trials.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", s.linear)
	mux.HandleFunc("/uploads/", s.linearPut)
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

// Issues returns copies of the issues for a trial's listing.
func (s *Server) Issues() []Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Issue, 0, len(s.issues))
	for _, i := range s.issues {
		copy := *i
		copy.LinearComments = slices.Clone(i.LinearComments)
		out = append(out, copy)
	}
	return out
}

// Issue is a copy of the issue with key, nil when there is none.
func (s *Server) Issue(source, key string) *Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.find(source, key); i != nil {
		out := *i
		out.LinearComments = slices.Clone(i.LinearComments)
		return &out
	}
	return nil
}

// LinearComments are the comments of the Linear issue with key, oldest
// first.
func (s *Server) LinearComments(key string) []LinearComment {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.find("linear", key); i != nil {
		return slices.Clone(i.LinearComments)
	}
	return nil
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Calls lists API requests in order, without credentials.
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

func (s *Server) linear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	defer s.mu.Unlock()
	gqlError := func(msg string) {
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": msg}}})
	}
	// A personal key is sent bare, an OAuth token as a bearer token.
	if got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); got != s.Key {
		s.calls = append(s.calls, "linear refused")
		gqlError("Authentication required, not authenticated")
		return
	}
	state := func(by func(LinearState) bool) *LinearState {
		for _, st := range LinearStates {
			if by(st) {
				return &st
			}
		}
		return nil
	}
	issueURL := func(i *Issue) string {
		return "https://linear.app/acme/issue/" + i.Key + "/" + strings.ReplaceAll(strings.ToLower(i.Title), " ", "-")
	}
	commentNode := func(i *Issue, c LinearComment) map[string]any {
		node := map[string]any{"id": c.ID, "body": c.Body, "createdAt": c.At.UTC().Format(time.RFC3339),
			"url": issueURL(i) + "#comment-" + c.ID}
		if c.Parent != "" {
			node["parent"] = map[string]any{"id": c.Parent}
		}
		switch who := map[string]any{"id": c.ByID, "name": c.By}; {
		case c.Bot:
			node["botActor"] = who
		case c.ByID != "" || c.By != "":
			node["user"] = who
		}
		return node
	}
	issueNode := func(i *Issue) map[string]any {
		// A status the team does not have is one of a type of its own.
		cur := state(func(st LinearState) bool { return st.Name == i.Status })
		if cur == nil {
			cur = &LinearState{ID: "s-other", Name: i.Status, Type: "custom", Position: 9}
		}
		nodes := []any{}
		for _, c := range i.LinearComments {
			nodes = append(nodes, commentNode(i, c))
		}
		return map[string]any{"id": i.ID, "title": i.Title, "url": issueURL(i),
			"state": cur,
			"team":  map[string]any{"states": map[string]any{"nodes": LinearStates}},
			"comments": map[string]any{"nodes": nodes,
				"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}}}
	}
	findIssue := func() *Issue {
		id, _ := req.Variables["id"].(string)
		return s.find("linear", id)
	}
	var data any
	switch {
	case strings.Contains(req.Query, "issueUpdate"):
		i := findIssue()
		if i == nil {
			gqlError("Entity not found: Issue")
			return
		}
		in, _ := req.Variables["input"].(map[string]any)
		to := state(func(st LinearState) bool { return st.ID == in["stateId"] })
		if to == nil {
			gqlError("stateId: no such workflow state")
			return
		}
		i.Status = to.Name
		s.calls = append(s.calls, "linear set "+i.Key+" "+to.Name)
		s.save()
		data = map[string]any{"issueUpdate": map[string]any{"success": true,
			"issue": map[string]any{"state": map[string]any{"name": to.Name}}}}
	case strings.Contains(req.Query, "commentCreate"):
		in, _ := req.Variables["input"].(map[string]any)
		issueID, _ := in["issueId"].(string)
		i := s.find("linear", issueID)
		if i == nil {
			gqlError("Entity not found: Issue")
			return
		}
		parent, _ := in["parentId"].(string)
		if parent != "" {
			on := false
			for _, c := range i.LinearComments {
				on = on || c.ID == parent
			}
			if !on {
				gqlError("Entity not found: Comment")
				return
			}
		}
		id, _ := in["id"].(string)
		if id == "" {
			id = fmt.Sprintf("c-%d", len(i.LinearComments)+1)
		}
		body, _ := in["body"].(string)
		c := LinearComment{ID: id, Body: body, Parent: parent, At: s.now(), By: "Standin", ByID: "u-standin"}
		takenIssue, takenComment := s.linearTake(i, c)
		data = map[string]any{"commentCreate": map[string]any{"success": true,
			"comment": map[string]any{"id": takenComment.ID, "url": issueURL(takenIssue) + "#comment-" + takenComment.ID}}}
	case strings.Contains(req.Query, "issueCreate"):
		in, _ := req.Variables["input"].(map[string]any)
		teamID, _ := in["teamId"].(string)
		if teamID != LinearTeam.ID {
			gqlError("Entity not found: Team")
			return
		}
		id, _ := in["id"].(string)
		if id == "" {
			id = fmt.Sprintf("issue-%d", len(s.issues)+1)
		}
		n := 0
		for _, x := range s.issues {
			if x.Source == "linear" {
				n++
			}
		}
		title, _ := in["title"].(string)
		desc, _ := in["description"].(string)
		assignee, _ := in["assigneeId"].(string)
		i := &Issue{Source: "linear", ID: id, Key: LinearTeam.Key + "-" + strconv.Itoa(n+1),
			Title: title, Status: "Backlog", Body: desc, Assignee: assignee}
		s.issues = append(s.issues, i)
		s.calls = append(s.calls, "linear open "+i.Key)
		s.save()
		data = map[string]any{"issueCreate": map[string]any{"success": true,
			"issue": map[string]any{"id": i.ID, "title": i.Title, "url": issueURL(i)}}}
	case strings.Contains(req.Query, "comment(id"):
		id, _ := req.Variables["id"].(string)
		i, c := s.findComment(id)
		if c == nil {
			gqlError("Entity not found: Comment")
			return
		}
		s.calls = append(s.calls, "linear comment "+i.Key+" "+c.ID)
		node := commentNode(i, *c)
		node["issue"] = map[string]any{"id": i.ID, "identifier": i.Key}
		data = map[string]any{"comment": node}
	case strings.Contains(req.Query, "teams("):
		// The teams listed, or the one a filter by key or name names.
		t, _ := req.Variables["t"].(string)
		nodes := []any{}
		if t == "" {
			s.calls = append(s.calls, "linear teams")
			nodes = append(nodes, LinearTeam)
		} else {
			s.calls = append(s.calls, "linear teams "+t)
			if strings.EqualFold(LinearTeam.Key, t) || strings.EqualFold(LinearTeam.Name, t) {
				nodes = append(nodes, LinearTeam)
			}
		}
		data = map[string]any{"teams": map[string]any{"nodes": nodes,
			"pageInfo": map[string]any{"hasNextPage": false}}}
	case strings.Contains(req.Query, "comments("):
		i := findIssue()
		if i == nil {
			gqlError("Entity not found: Issue")
			return
		}
		s.calls = append(s.calls, "linear comments "+i.Key)
		data = map[string]any{"issue": issueNode(i)}
	case strings.Contains(req.Query, "issue(id"):
		i := findIssue()
		if i == nil {
			gqlError("Entity not found: Issue")
			return
		}
		s.calls = append(s.calls, "linear read "+i.Key)
		data = map[string]any{"issue": issueNode(i)}
	case strings.Contains(req.Query, "fileUpload"):
		slot, msg := s.linearSlot(r, req.Variables)
		if msg != "" {
			gqlError(msg)
			return
		}
		data = slot
	default:
		gqlError("the stand-in knows issue(id:), issueUpdate, issueCreate, comment(id:), commentCreate, comments, teams and fileUpload only")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// findComment is the Linear issue and comment with id, or nils when there
// is none.
func (s *Server) findComment(id string) (*Issue, *LinearComment) {
	for _, i := range s.issues {
		if i.Source != "linear" {
			continue
		}
		for j := range i.LinearComments {
			if i.LinearComments[j].ID == id {
				return i, &i.LinearComments[j]
			}
		}
	}
	return nil, nil
}
