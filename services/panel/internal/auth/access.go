package auth

import (
	"context"
	"net/http"
	"strings"
)

// Level is how much a route can change.
type Level int

const (
	LevelPublic  Level = iota // /healthz, /readyz, /metrics, /login, static files
	LevelRead                 // every GET behind the login
	LevelOperate              // named actions: back up now, clean up, pause...
	LevelChange               // settings: owner with a fresh TOTP (step-up)
	LevelKeys                 // create / revoke keys: owner with step-up, never a key
)

// Caller is who sent the request: the owner's session or an API key.
type Caller struct {
	Owner     bool
	SteppedUp bool
	Key       string   // key name, "" for the owner
	Actions   []string // what the key may do: "read" and/or action names
	SessionID string
	CSRF      string
}

// Name is how the caller shows in the audit log.
func (c Caller) Name() string {
	if c.Owner {
		return "owner"
	}
	return "key:" + c.Key
}

func (c Caller) has(a string) bool {
	for _, x := range c.Actions {
		if x == a {
			return true
		}
	}
	return false
}

// Route is one method + path and what it needs. A pattern segment "{x}"
// matches any one segment; a pattern ending in "/*" matches the prefix.
type Route struct {
	Method  string
	Pattern string
	Level   Level
	Action  string // for LevelOperate: the action name a key must list
}

// Allow says whether c may use r. It only ever grants; anything unexpected denies.
func Allow(c Caller, r Route) bool {
	switch r.Level {
	case LevelPublic:
		return true
	case LevelRead:
		// A read route may also name an action, so a narrow key (the host
		// timer's "runner_repos") reads that one route and nothing else.
		return c.Owner || c.has("read") || (r.Action != "" && c.has(r.Action))
	case LevelOperate:
		return c.Owner || (r.Action != "" && c.has(r.Action))
	case LevelChange, LevelKeys:
		return c.Owner && c.SteppedUp
	}
	return false
}

func match(pattern, p string) bool {
	if strings.HasSuffix(pattern, "/*") {
		return strings.HasPrefix(p, strings.TrimSuffix(pattern, "*"))
	}
	ps, xs := strings.Split(pattern, "/"), strings.Split(p, "/")
	if len(ps) != len(xs) {
		return false
	}
	for i := range ps {
		if strings.HasPrefix(ps[i], "{") && strings.HasSuffix(ps[i], "}") {
			if xs[i] == "" {
				return false
			}
			continue
		}
		if ps[i] != xs[i] {
			return false
		}
	}
	return true
}

// Find returns the route for a request, if any.
func Find(routes []Route, method, p string) (Route, bool) {
	for _, r := range routes {
		if r.Method == method && match(r.Pattern, p) {
			return r, true
		}
	}
	return Route{}, false
}

type ctxKey struct{}

// CallerFrom returns the caller the middleware put in the context.
func CallerFrom(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(ctxKey{}).(Caller)
	return c, ok
}

// WithCaller is for tests of handlers behind the middleware.
func WithCaller(ctx context.Context, c Caller) context.Context {
	return context.WithValue(ctx, ctxKey{}, c)
}

// Middleware is the one access check in front of every route.
//   - a public route passes;
//   - resolve failing, or no caller, answers 401 for every other path,
//     known or not (deny by default, and it fails closed);
//   - a caller on an unknown route gets 404; one without the level gets 403.
//
// unauthorized writes the 401/403/404 answer (JSON for the API, a redirect to
// /login for pages), so the middleware stays the same for both.
func Middleware(routes []Route, resolve func(*http.Request) (*Caller, error),
	deny func(w http.ResponseWriter, r *http.Request, code int), next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, known := Find(routes, r.Method, r.URL.Path)
		if known && route.Level == LevelPublic {
			next.ServeHTTP(w, r)
			return
		}
		c, err := resolve(r)
		if err != nil || c == nil {
			deny(w, r, http.StatusUnauthorized)
			return
		}
		if !known {
			deny(w, r, http.StatusNotFound)
			return
		}
		if !Allow(*c, route) {
			deny(w, r, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithCaller(r.Context(), *c)))
	})
}
