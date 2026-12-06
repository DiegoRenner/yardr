package web

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"sync"

	"yardr.dev/yardr/internal/store"
)

// The edge serves a yard's view under /y/<name>/ and strips that prefix
// before the request arrives, so the mux sees the paths it always has.
// What the view writes back (a link, an asset, a form's action, a
// redirect) must carry the prefix again, or the browser asks the edge for
// a page of no yard. The edge names it per request in X-Forwarded-Prefix
// rather than in a setting, because the same view also answers on its own
// address, where its pages must name no prefix.

// prefixHeader is the request header the edge names the view's base path in.
const prefixHeader = "X-Forwarded-Prefix"

// prefixKey keys the request's base path in its context.
type prefixKey struct{}

// maxPrefixSets bounds the template sets kept per prefix: a yard has one
// name at the edge, so more than a handful means names that come and go,
// and a set past the bound is built for its request alone.
const maxPrefixSets = 8

// withPrefix is r with the base path the edge named in its context. Only
// JWT mode takes one, which is the mode the view runs in behind the edge,
// and only a prefix the edge could have made, /y/ and a yard's name by the
// edge's rule: anything else is ignored as if absent, so a header that
// reaches a view on its own address changes nothing.
func (s *Server) withPrefix(r *http.Request) *http.Request {
	if s.jwt == nil {
		return r
	}
	p := r.Header.Get(prefixHeader)
	name, ok := strings.CutPrefix(p, "/y/")
	if !ok || store.CheckEdgeName(name) != nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), prefixKey{}, p))
}

// prefixOf is the request's base path, "" for none.
func prefixOf(ctx context.Context) string {
	p, _ := ctx.Value(prefixKey{}).(string)
	return p
}

// at is the address path takes on the request's page: under its base
// path, or path itself where there is none.
func at(ctx context.Context, path string) string { return atPrefix(prefixOf(ctx), path) }

// atPrefix is path under prefix. Only a path of the view's own is moved:
// one with no prefix to take, an empty one, a link elsewhere (//host or a
// scheme) or a fragment are left as they are.
func atPrefix(prefix, path string) string {
	if prefix == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return path
	}
	return prefix + path
}

// redirect answers r with a 303 to path, the view's own, under the
// request's base path.
func redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, at(r.Context(), path), http.StatusSeeOther)
}

// pageSet is one set of the view's templates: every page, and the
// partials the stream renders alone, with at writing one base path.
type pageSet struct {
	pages    map[string]*template.Template
	partials *template.Template
}

// clone is a copy of the set whose at writes under prefix. html/template
// refuses to clone a template that has run, so only a set that never runs
// (the server's master) is cloned.
func (ps pageSet) clone(prefix string) (*pageSet, error) {
	funcs := template.FuncMap{"at": func(path string) string { return atPrefix(prefix, path) }}
	out := &pageSet{pages: make(map[string]*template.Template, len(ps.pages))}
	var err error
	if out.partials, err = ps.partials.Clone(); err != nil {
		return nil, err
	}
	out.partials.Funcs(funcs)
	for name, t := range ps.pages {
		c, err := t.Clone()
		if err != nil {
			return nil, err
		}
		out.pages[name] = c.Funcs(funcs)
	}
	return out, nil
}

// prefixSets are the sets built for a base path, one per prefix, each
// cloned from the master the first time a request names its prefix.
type prefixSets struct {
	mu   sync.Mutex
	sets map[string]*pageSet
}

// set is the template set for the request's base path: the server's own
// where it names none.
func (s *Server) set(ctx context.Context) (*pageSet, error) {
	prefix := prefixOf(ctx)
	if prefix == "" {
		return &pageSet{pages: s.pages, partials: s.partials}, nil
	}
	s.prefixed.mu.Lock()
	defer s.prefixed.mu.Unlock()
	if ps := s.prefixed.sets[prefix]; ps != nil {
		return ps, nil
	}
	ps, err := s.master.clone(prefix)
	if err != nil {
		return nil, err
	}
	if s.prefixed.sets == nil {
		s.prefixed.sets = map[string]*pageSet{}
	}
	if len(s.prefixed.sets) < maxPrefixSets {
		s.prefixed.sets[prefix] = ps
	}
	return ps, nil
}
