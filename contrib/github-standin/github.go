package githubstandin

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CheckRun is a check run on a pull request's head: its name, status
// (queued, in_progress, completed) and, when completed, its conclusion
// (success, neutral, skipped, failure, timed_out, startup_failure,
// cancelled) with where it ran.
type CheckRun struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion,omitempty"`
	URL        string `json:"url,omitempty"`
}

// CommitStatus is a commit status on a pull request's head: its context,
// state (pending, success, failure, error) and target.
type CommitStatus struct {
	Context string `json:"context"`
	State   string `json:"state"`
	URL     string `json:"url,omitempty"`
}

// Comment is a comment on a GitHub issue. By is the login it was made
// under: Login for the personal token, <slug>[bot] for an App.
type Comment struct {
	ID   int64     `json:"id"`
	By   string    `json:"by"`
	Body string    `json:"body"`
	At   time.Time `json:"at"`
}

// App is a GitHub App the stand-in knows: who it is, the public half of
// its key, and where it is installed.
type App struct {
	// ID is what a JWT of the App names as its issuer: GitHub takes the
	// App's id or its client id.
	ID string
	// Slug names the App: what it does is done as <slug>[bot].
	Slug string
	// Key verifies the App's JWTs.
	Key *rsa.PublicKey
	// Repos are the repositories (owner/repo) the App is installed on; the
	// installation is the owner's, one per owner, as on GitHub.
	Repos []string
	// TokenLife is how long an installation token lives (default: an
	// hour, as GitHub's), and Now the clock it is dated by.
	TokenLife time.Duration
	Now       func() time.Time
}

// NewApp is an App with a key made for it, whose private half it writes to
// keyFile as GitHub hands an App's key out (PEM, PKCS #1), for its owner
// alone to read. The key is a throwaway: it signs for this stand-in only.
func NewApp(id, slug, keyFile string, repos ...string) (*App, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	raw := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(keyFile, raw, 0o600); err != nil {
		return nil, err
	}
	return &App{ID: id, Slug: slug, Key: &key.PublicKey, Repos: repos}, nil
}

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// installation is the id of the App's installation on the owner of repo, 0
// when it is not installed on the repository.
func (a *App) installation(repo string) int64 {
	owners := []string{}
	found := int64(0)
	for _, r := range a.Repos {
		owner, _, _ := strings.Cut(strings.ToLower(r), "/")
		i := slices.Index(owners, owner)
		if i < 0 {
			owners = append(owners, owner)
			i = len(owners) - 1
		}
		if strings.EqualFold(r, repo) {
			found = int64(1001 + i)
		}
	}
	return found
}

// verify checks a JWT as GitHub does an App's: RS256, signed with the
// App's key, issued by the App, not expired, and good for no more than ten
// minutes. It answers why not, "" when it is the App's.
func (a *App) verify(jwt string) string {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return "not a JWT"
	}
	dec := func(s string, v any) bool {
		raw, err := base64.RawURLEncoding.DecodeString(s)
		return err == nil && json.Unmarshal(raw, v) == nil
	}
	var hdr struct {
		Alg string `json:"alg"`
	}
	var claims struct {
		Iss string `json:"iss"`
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
	}
	if !dec(parts[0], &hdr) || !dec(parts[1], &claims) {
		return "not a JWT"
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || hdr.Alg != "RS256" {
		return "not signed with RS256"
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(a.Key, crypto.SHA256, sum[:], sig) != nil {
		return "the signature is not the App's key's"
	}
	now := a.now().Unix()
	switch {
	case claims.Iss != a.ID:
		return "issued by another App"
	case claims.Iat > now:
		return "issued in the future"
	case claims.Exp <= now:
		return "expired"
	case claims.Exp-claims.Iat > 11*60, claims.Exp-now > 10*60:
		return "good for more than ten minutes"
	}
	return ""
}

// installationToken is a token the stand-in gave an installation.
type installationToken struct {
	repos   []string // lowercase
	expires time.Time
}

// asApp checks that a call is made as the App (its JWT as the bearer
// token), answering 401 when it is not.
func (s *Server) asApp(w http.ResponseWriter, r *http.Request, fail func(int, string)) bool {
	why := "this stand-in has no App"
	if s.App != nil {
		jwt, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		why = s.App.verify(jwt)
	}
	if why != "" {
		s.calls = append(s.calls, "github app refused: "+why)
		fail(http.StatusUnauthorized, "A JSON web token could not be decoded")
		return false
	}
	return true
}

func githubFail(w http.ResponseWriter) func(int, string) {
	return func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
	}
}

// appToken is POST /app/installations/<id>/access_tokens: a token for the
// installation's repositories, or for those of them the body names.
func (s *Server) appToken(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := githubFail(w)
	if !s.asApp(w, r, fail) {
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if r.Method != http.MethodPost || len(parts) != 4 || parts[3] != "access_tokens" {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	id, _ := strconv.ParseInt(parts[2], 10, 64)
	var in struct {
		Repositories []string `json:"repositories"`
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &in)
	var repos []string
	for _, repo := range s.App.Repos {
		_, name, _ := strings.Cut(repo, "/")
		named := len(in.Repositories) == 0
		for _, n := range in.Repositories {
			named = named || strings.EqualFold(n, name)
		}
		if s.App.installation(repo) == id && named {
			repos = append(repos, strings.ToLower(repo))
		}
	}
	if len(repos) == 0 {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	life := s.App.TokenLife
	if life == 0 {
		life = time.Hour
	}
	s.minted++
	tok := fmt.Sprintf("ghs_standin%d", s.minted)
	if s.tokens == nil {
		s.tokens = map[string]installationToken{}
	}
	expires := s.App.now().Add(life).UTC().Truncate(time.Second)
	s.tokens[tok] = installationToken{repos: repos, expires: expires}
	s.calls = append(s.calls, "github app token "+strings.Join(repos, ","))
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"token": tok, "expires_at": expires.Format(time.RFC3339)})
}

// Minted is how many installation tokens the stand-in has given.
func (s *Server) Minted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.minted
}

// Tokens are the installation tokens given, for a test that checks none of
// them shows where it must not.
func (s *Server) Tokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for t := range s.tokens {
		out = append(out, t)
	}
	return out
}

// githubCaller is the login a call to repo is made as: the personal
// token's, or the App's bot for an installation token that covers the
// repository and has not expired. "" for any other credential.
func (s *Server) githubCaller(r *http.Request, repo string) string {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" {
		return ""
	}
	if s.Token != "" && tok == s.Token {
		if s.Login != "" {
			return s.Login
		}
		return "standin"
	}
	if t, ok := s.tokens[tok]; ok && s.App != nil && s.App.now().Before(t.expires) && slices.Index(t.repos, strings.ToLower(repo)) >= 0 {
		return s.App.Slug + "[bot]"
	}
	return ""
}

func (s *Server) github(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fail := githubFail(w)
	// /repos/<owner>/<repo>/installation, /repos/<owner>/<repo>/issues,
	// /repos/<owner>/<repo>/issues/<n>, .../issues/<n>/comments and
	// .../issues/<n>/labels, /repos/<owner>/<repo>/pulls/<n>,
	// /repos/<owner>/<repo>/branches/<branch>,
	// /repos/<owner>/<repo>/rules/branches/<branch> and
	// /repos/<owner>/<repo>/commits/<sha>/check-runs and .../status
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	repo := ""
	if len(parts) >= 3 {
		repo = parts[1] + "/" + parts[2]
	}
	if len(parts) == 4 && parts[3] == "installation" && r.Method == http.MethodGet {
		if !s.asApp(w, r, fail) {
			return
		}
		s.calls = append(s.calls, "github app installation "+repo)
		id := s.App.installation(repo)
		if id == 0 {
			fail(http.StatusNotFound, "Not Found")
			return
		}
		owner, _, _ := strings.Cut(repo, "/")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "app_slug": s.App.Slug, "account": map[string]string{"login": owner}})
		return
	}
	who := s.githubCaller(r, repo)
	if who == "" {
		s.calls = append(s.calls, "github refused")
		fail(http.StatusUnauthorized, "Bad credentials")
		return
	}
	if len(parts) == 4 && parts[3] == "issues" {
		s.repoIssues(w, r, repo, fail)
		return
	}
	if len(parts) == 5 && parts[3] == "pulls" {
		s.pull(w, r, repo, parts[4], fail)
		return
	}
	if len(parts) >= 5 && parts[3] == "branches" {
		// A branch may itself hold slashes, which arrive decoded.
		s.branch(w, r, repo, strings.Join(parts[4:], "/"), fail)
		return
	}
	if len(parts) >= 6 && parts[3] == "rules" && parts[4] == "branches" {
		s.branchRules(w, r, repo, strings.Join(parts[5:], "/"), fail)
		return
	}
	if len(parts) == 6 && parts[3] == "commits" {
		var h *Issue
		for _, i := range s.issues {
			if in, _, _ := strings.Cut(i.Key, "#"); i.Source == "github" && strings.EqualFold(in, repo) &&
				i.Head != "" && strings.EqualFold(i.Head, parts[4]) {
				h = i
				break
			}
		}
		if h == nil {
			fail(http.StatusNotFound, "Not Found")
			return
		}
		switch parts[5] {
		case "check-runs":
			s.checkRuns(w, r, h, fail)
			return
		case "status":
			s.commitStatus(w, r, h, fail)
			return
		}
		fail(http.StatusNotFound, "Not Found")
		return
	}
	var i *Issue
	if len(parts) >= 5 && parts[3] == "issues" {
		i = s.find("github", repo+"#"+parts[4])
	}
	if i == nil || len(parts) > 6 || (len(parts) == 6 && parts[5] != "comments" && parts[5] != "labels") {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	if len(parts) == 6 && parts[5] == "labels" {
		s.labels(w, r, i, fail)
		return
	}
	if len(parts) == 6 {
		s.comments(w, r, i, who, fail)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.calls = append(s.calls, "github read "+i.Key)
	case http.MethodPatch:
		raw, _ := io.ReadAll(r.Body)
		var in map[string]string
		_ = json.Unmarshal(raw, &in)
		switch {
		case in["state"] == "open":
			i.Status = "open"
		case in["state"] == "closed" && (in["state_reason"] == "" || in["state_reason"] == "completed"):
			i.Status = "closed"
		case in["state"] == "closed":
			i.Status = "closed (" + strings.ReplaceAll(in["state_reason"], "_", " ") + ")"
		default:
			fail(http.StatusUnprocessableEntity, "Validation Failed")
			return
		}
		s.calls = append(s.calls, "github set "+i.Key+" "+i.Status)
		s.save()
	default:
		fail(http.StatusNotFound, "Not Found")
		return
	}
	repo, n, _ := strings.Cut(i.Key, "#")
	number, _ := strconv.Atoi(n)
	out := map[string]any{"number": number, "title": i.Title, "state": "open", "state_reason": nil,
		"html_url": "https://github.com/" + repo + "/issues/" + n, "repository_url": "https://api.github.com/repos/" + repo}
	if reason, closed := strings.CutPrefix(i.Status, "closed"); closed {
		out["state"], out["state_reason"] = "closed", "completed"
		if reason != "" {
			out["state_reason"] = strings.ReplaceAll(strings.Trim(reason, " ()"), " ", "_")
		}
	}
	if i.Pull {
		out["pull_request"] = map[string]any{"url": "https://api.github.com/repos/" + repo + "/pulls/" + n}
	}
	out["labels"] = labelsOut(i)
	_ = json.NewEncoder(w).Encode(out)
}

// pull serves GET .../pulls/<n>: the pull request's head commit, base
// branch and state.
func (s *Server) pull(w http.ResponseWriter, r *http.Request, repo, n string, fail func(int, string)) {
	if r.Method != http.MethodGet {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	i := s.find("github", repo+"#"+n)
	if i == nil || !i.Pull {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	s.calls = append(s.calls, "github pull "+i.Key)
	number, _ := strconv.Atoi(n)
	state := "open"
	if strings.HasPrefix(i.Status, "closed") {
		state = "closed"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"number": number, "state": state,
		"head": map[string]string{"sha": i.Head}, "base": map[string]string{"ref": i.Base}})
}

// basedOn is the pull request of repo based on branch, or nil: the
// stand-in's branches are what its pull requests are based on.
func (s *Server) basedOn(repo, branch string) *Issue {
	for _, i := range s.issues {
		if in, _, _ := strings.Cut(i.Key, "#"); i.Source == "github" && i.Pull &&
			strings.EqualFold(in, repo) && i.Base == branch {
			return i
		}
	}
	return nil
}

// branch serves GET .../branches/<branch>: the branch's protection, with
// the checks it requires; 404 when the stand-in has no branch by that
// name, as GitHub answers a branch with no protection.
func (s *Server) branch(w http.ResponseWriter, r *http.Request, repo, branch string, fail func(int, string)) {
	if r.Method != http.MethodGet {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	s.calls = append(s.calls, "github branch "+repo+"/"+branch)
	i := s.basedOn(repo, branch)
	if i == nil {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	contexts := append([]string{}, i.Required...)
	_ = json.NewEncoder(w).Encode(map[string]any{"name": branch,
		"protection": map[string]any{"required_status_checks": map[string]any{"contexts": contexts}}})
}

// branchRules serves GET .../rules/branches/<branch>: the required status
// checks of the rulesets that apply to the branch; 404 when the stand-in
// has no branch by that name, as GitHub answers when no ruleset applies.
func (s *Server) branchRules(w http.ResponseWriter, r *http.Request, repo, branch string, fail func(int, string)) {
	if r.Method != http.MethodGet {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	s.calls = append(s.calls, "github rules "+repo+"/"+branch)
	i := s.basedOn(repo, branch)
	if i == nil {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	out := []map[string]any{}
	if len(i.Rules) > 0 {
		checks := []map[string]string{}
		for _, c := range i.Rules {
			checks = append(checks, map[string]string{"context": c})
		}
		out = append(out, map[string]any{"type": "required_status_checks",
			"parameters": map[string]any{"required_status_checks": checks}})
	}
	_ = json.NewEncoder(w).Encode(out)
}

// checkRuns serves GET .../commits/<sha>/check-runs: the latest check run
// of each name on the commit, as the pull request headed by it carries
// them. A run that has not completed carries its conclusion as null, as
// GitHub's does.
func (s *Server) checkRuns(w http.ResponseWriter, r *http.Request, h *Issue, fail func(int, string)) {
	if r.Method != http.MethodGet {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	s.calls = append(s.calls, "github check-runs "+h.Key)
	runs := []map[string]any{}
	for _, rn := range h.Runs {
		var conclusion any
		if rn.Conclusion != "" {
			conclusion = rn.Conclusion
		}
		runs = append(runs, map[string]any{"name": rn.Name, "status": rn.Status,
			"conclusion": conclusion, "html_url": rn.URL})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(runs), "check_runs": runs})
}

// commitStatus serves GET .../commits/<sha>/status: the combined status,
// with the latest status of each context on the commit.
func (s *Server) commitStatus(w http.ResponseWriter, r *http.Request, h *Issue, fail func(int, string)) {
	if r.Method != http.MethodGet {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	s.calls = append(s.calls, "github status "+h.Key)
	// The combined state, as GitHub computes it: failure wins over
	// pending, pending over success.
	state := "pending"
	if len(h.Statuses) > 0 {
		pending, bad := false, false
		for _, st := range h.Statuses {
			switch st.State {
			case "pending":
				pending = true
			case "success":
			default:
				bad = true
			}
		}
		switch {
		case bad:
			state = "failure"
		case pending:
			state = "pending"
		default:
			state = "success"
		}
	}
	statuses := []map[string]any{}
	for _, st := range h.Statuses {
		statuses = append(statuses, map[string]any{"context": st.Context,
			"state": st.State, "target_url": st.URL})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"state": state, "statuses": statuses})
}

func labelsOut(i *Issue) []map[string]string {
	out := []map[string]string{}
	for _, l := range i.Labels {
		out = append(out, map[string]string{"name": l})
	}
	return out
}

// labels adds labels to an issue or a pull request, as POST .../labels
// does: one the issue has, in any case, is not added again, and the answer
// is every label it has now.
func (s *Server) labels(w http.ResponseWriter, r *http.Request, i *Issue, fail func(int, string)) {
	if r.Method != http.MethodPost {
		fail(http.StatusNotFound, "Not Found")
		return
	}
	var in struct {
		Labels []string `json:"labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Labels) == 0 || slices.Contains(in.Labels, "") {
		fail(http.StatusUnprocessableEntity, "Validation Failed")
		return
	}
	for _, name := range in.Labels {
		s.calls = append(s.calls, "github label "+i.Key+" "+name)
		if !slices.ContainsFunc(i.Labels, func(has string) bool { return strings.EqualFold(has, name) }) {
			i.Labels = append(i.Labels, name)
		}
	}
	s.save()
	_ = json.NewEncoder(w).Encode(labelsOut(i))
}

// comments lists an issue's comments, all on the first page, or adds one
// as who.
func (s *Server) comments(w http.ResponseWriter, r *http.Request, i *Issue, who string, fail func(int, string)) {
	repo, n, _ := strings.Cut(i.Key, "#")
	out := func(c Comment) map[string]any {
		return map[string]any{"id": c.ID, "body": c.Body, "created_at": c.At.UTC().Format(time.RFC3339),
			"html_url": fmt.Sprintf("https://github.com/%s/issues/%s#issuecomment-%d", repo, n, c.ID),
			"user":     map[string]string{"login": c.By}}
	}
	switch r.Method {
	case http.MethodGet:
		s.calls = append(s.calls, "github comments "+i.Key)
		all := []map[string]any{}
		if p := r.URL.Query().Get("page"); p == "" || p == "1" {
			for _, c := range i.Comments {
				all = append(all, out(c))
			}
		}
		_ = json.NewEncoder(w).Encode(all)
	case http.MethodPost:
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			Body string `json:"body"`
		}
		if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Body) == "" {
			fail(http.StatusUnprocessableEntity, "Validation Failed")
			return
		}
		at := time.Now()
		if s.App != nil {
			at = s.App.now()
		}
		// Numbered across the issues, and on from those a restart loaded.
		id := int64(1001)
		for _, other := range s.issues {
			id += int64(len(other.Comments))
		}
		c := Comment{ID: id, By: who, Body: in.Body, At: at.UTC().Truncate(time.Second)}
		i.Comments = append(i.Comments, c)
		s.calls = append(s.calls, "github comment "+i.Key+" by "+who)
		s.save()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(out(c))
	default:
		fail(http.StatusNotFound, "Not Found")
	}
}

// repoIssues lists a repository's issues, newest first and all on the
// first page, or opens one.
func (s *Server) repoIssues(w http.ResponseWriter, r *http.Request, repo string, fail func(int, string)) {
	out := func(i *Issue) map[string]any {
		_, n, _ := strings.Cut(i.Key, "#")
		number, _ := strconv.Atoi(n)
		assignees := []map[string]string{}
		for _, login := range strings.Split(i.Assignee, ",") {
			if login != "" {
				assignees = append(assignees, map[string]string{"login": login})
			}
		}
		return map[string]any{"number": number, "title": i.Title, "body": i.Body, "assignees": assignees,
			"html_url": "https://github.com/" + repo + "/issues/" + n, "repository_url": "https://api.github.com/repos/" + repo}
	}
	var of []*Issue
	for _, i := range s.issues {
		if in, _, _ := strings.Cut(i.Key, "#"); i.Source == "github" && strings.EqualFold(in, repo) {
			of = append(of, i)
		}
	}
	switch r.Method {
	case http.MethodGet:
		s.calls = append(s.calls, "github issues "+repo)
		all := []map[string]any{}
		if p := r.URL.Query().Get("page"); p == "" || p == "1" {
			for n := len(of) - 1; n >= 0; n-- {
				all = append(all, out(of[n]))
			}
		}
		_ = json.NewEncoder(w).Encode(all)
	case http.MethodPost:
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			Title     string   `json:"title"`
			Body      string   `json:"body"`
			Assignees []string `json:"assignees"`
		}
		if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Title) == "" {
			fail(http.StatusUnprocessableEntity, "Validation Failed")
			return
		}
		number := 0
		for _, i := range of {
			_, n, _ := strings.Cut(i.Key, "#")
			if v, _ := strconv.Atoi(n); v > number {
				number = v
			}
		}
		assignee := strings.Join(in.Assignees, ",")
		if s.DropAssignees {
			assignee = ""
		}
		i := &Issue{Source: "github", Key: repo + "#" + strconv.Itoa(number+1), Title: in.Title, Body: in.Body, Status: "open",
			Assignee: assignee}
		s.issues = append(s.issues, i)
		s.calls = append(s.calls, "github open "+i.Key)
		s.save()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(out(i))
	default:
		fail(http.StatusNotFound, "Not Found")
	}
}
