package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

var testRoutes = []Route{
	{"GET", "/healthz", LevelPublic, ""},
	{"GET", "/static/*", LevelPublic, ""},
	{"GET", "/api/v1/status", LevelRead, ""},
	{"GET", "/api/v1/runner/repos", LevelRead, "runner_repos"},
	{"POST", "/api/v1/actions/backup_now", LevelOperate, "backup_now"},
	{"POST", "/api/v1/actions/restart/{part}", LevelOperate, "restart"},
	{"PUT", "/api/v1/settings", LevelChange, ""},
	{"POST", "/api/v1/keys", LevelKeys, ""},
}

var ccKey = &Caller{Key: "command-center", Actions: []string{"read", "backup_now", "cleanup_now"}}

func serve(t *testing.T, c *Caller, err error, method, path string) int {
	t.Helper()
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path != "/healthz" && path != "/static/app.css" {
			if _, has := CallerFrom(r.Context()); !has {
				t.Error("caller missing from context")
			}
		}
		w.WriteHeader(200)
	})
	deny := func(w http.ResponseWriter, _ *http.Request, code int) { w.WriteHeader(code) }
	h := Middleware(testRoutes, func(*http.Request) (*Caller, error) { return c, err }, deny, ok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec.Code
}

func TestPublicPathsPass(t *testing.T) {
	if got := serve(t, nil, nil, "GET", "/healthz"); got != 200 {
		t.Fatalf("healthz: %d", got)
	}
	if got := serve(t, nil, nil, "GET", "/static/app.css"); got != 200 {
		t.Fatalf("static: %d", got)
	}
}

func TestUnknownRouteUnauthenticated401(t *testing.T) {
	for _, p := range []string{"/nope", "/api/v1/settings", "/api/v1/secret-thing"} {
		if got := serve(t, nil, nil, "GET", p); got != 401 {
			t.Fatalf("%s: want 401, got %d", p, got)
		}
	}
}

func TestUnknownRouteAuthenticated404(t *testing.T) {
	if got := serve(t, &Caller{Owner: true}, nil, "GET", "/nope"); got != 404 {
		t.Fatalf("want 404, got %d", got)
	}
}

func TestResolveErrorDenies(t *testing.T) {
	if got := serve(t, &Caller{Owner: true}, errors.New("db down"), "GET", "/api/v1/status"); got != 401 {
		t.Fatalf("want 401, got %d", got)
	}
}

func TestCommandCenterKey(t *testing.T) {
	cases := []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/v1/status", 200},
		{"POST", "/api/v1/actions/backup_now", 200},
		{"POST", "/api/v1/actions/restart/glitchtip", 403}, // not listed for the key
		{"PUT", "/api/v1/settings", 403},
		{"POST", "/api/v1/keys", 403},
	}
	for _, c := range cases {
		if got := serve(t, ccKey, nil, c.method, c.path); got != c.want {
			t.Errorf("%s %s: want %d, got %d", c.method, c.path, c.want, got)
		}
	}
}

func TestReadOnlyKeyCannotOperate(t *testing.T) {
	k := &Caller{Key: "host-timer", Actions: []string{"read"}}
	if got := serve(t, k, nil, "POST", "/api/v1/actions/backup_now"); got != 403 {
		t.Fatalf("want 403, got %d", got)
	}
}

// The host timer's key reads the repo list and nothing else.
func TestNarrowReadKey(t *testing.T) {
	k := &Caller{Key: "host-timer", Actions: []string{"runner_repos"}}
	if got := serve(t, k, nil, "GET", "/api/v1/runner/repos"); got != 200 {
		t.Fatalf("repos: want 200, got %d", got)
	}
	if got := serve(t, k, nil, "GET", "/api/v1/status"); got != 403 {
		t.Fatalf("status: want 403, got %d", got)
	}
}

func TestChangeNeedsStepUp(t *testing.T) {
	if got := serve(t, &Caller{Owner: true}, nil, "PUT", "/api/v1/settings"); got != 403 {
		t.Fatalf("owner without step-up: want 403, got %d", got)
	}
	if got := serve(t, &Caller{Owner: true, SteppedUp: true}, nil, "PUT", "/api/v1/settings"); got != 200 {
		t.Fatalf("owner with step-up: want 200, got %d", got)
	}
}

func TestKeysNeverForAKey(t *testing.T) {
	k := &Caller{Key: "x", Actions: []string{"read", "keys"}, SteppedUp: true}
	if got := serve(t, k, nil, "POST", "/api/v1/keys"); got != 403 {
		t.Fatalf("want 403, got %d", got)
	}
}

func TestMatchSegments(t *testing.T) {
	if match("/a/{x}", "/a/") || match("/a/{x}", "/a/b/c") || !match("/a/{x}", "/a/b") {
		t.Fatal("segment matching wrong")
	}
}
