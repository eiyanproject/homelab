package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hub is a stand-in for the box's Syncthing with one folder, V.
type hub struct {
	typ     string
	changed int
	scans   []string
}

func (h *hub) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/rest/noauth/health" {
		return
	}
	if r.Header.Get("X-API-Key") != "stkey" {
		http.Error(w, "no", http.StatusForbidden)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /rest/config/folders":
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "v-id", "path": "/srv/vaults/V", "type": h.typ}})
	case "GET /rest/db/status":
		_ = json.NewEncoder(w).Encode(map[string]any{"state": "idle", "globalFiles": 1, "receiveOnlyTotalItems": h.changed})
	case "PATCH /rest/config/folders/v-id":
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.typ = in["type"]
	case "POST /rest/db/scan":
		h.scans = append(h.scans, r.URL.Query().Get("folder")+":"+r.URL.Query().Get("sub"))
	default:
		http.NotFound(w, r)
	}
}

func wbRig(t *testing.T) (*rig, *hub) {
	t.Helper()
	r := newRig(t, false)
	h := &hub{typ: "receiveonly"}
	st := httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(st.Close)
	r.s.SyncthingURL = st.URL
	r.s.SyncthingConfig = filepath.Join(r.dir, "config.xml")
	r.s.WriteBackFile = filepath.Join(r.dir, "write-back")
	r.s.Settle = time.Nanosecond
	r.setKey(t, "config.xml", "<gui><apikey>stkey</apikey></gui>")
	r.setKey(t, "api-key", "k")
	return r, h
}

func post(t *testing.T, r *rig, path, origin string, form url.Values) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, r.ts.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func (r *rig) run(t *testing.T) []string {
	t.Helper()
	res, err := r.s.RunPass(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return res.Errors
}

func TestSwitchSaveAndDiscard(t *testing.T) {
	r, h := wbRig(t)
	note := filepath.Join(r.dir, "vaults", "V", "a.md")
	on := url.Values{"vault": {"V"}, "on": {"1"}}
	if c := post(t, r, "/api/v1/write-back", "http://evil.example", on); c != 403 {
		t.Errorf("another site: %d", c)
	}
	if c := post(t, r, "/api/v1/write-back", "", url.Values{"vault": {"X"}, "on": {"1"}}); c != 404 {
		t.Errorf("unknown vault: %d", c)
	}
	r.run(t)
	if c := post(t, r, "/api/v1/write-back", r.ts.URL, on); c != 303 {
		t.Fatalf("switch: %d", c)
	}
	if errs := r.run(t); len(errs) != 0 || h.typ != "sendreceive" {
		t.Fatalf("%v %s", errs, h.typ)
	}
	r.o.Edit("a", "a changed")
	if !r.s.editPending(context.Background()) {
		t.Error("edit not noticed")
	}
	r.run(t)
	if b, _ := os.ReadFile(note); string(b) != "a changed" || len(h.scans) != 1 || h.scans[0] != "v-id:a.md" {
		t.Errorf("note %q scans %v", b, h.scans)
	}
	r.o.Edit("a", "a ![](/api/attachments.redirect?id=zz)")
	r.run(t)
	_, page := get(t, r.ts.URL+"/")
	_, metrics := get(t, r.ts.URL+"/metrics")
	if !strings.Contains(page, "Discard the edit") || !strings.Contains(page, "Turn off") ||
		!strings.Contains(metrics, "wiki_sync_held_pages 1") || !strings.Contains(metrics, `wiki_sync_writes_total{op="saved"} 1`) {
		t.Errorf("status page or metrics:\n%s\n%s", page, metrics)
	}
	id := r.s.last.Held[0].ID
	if c := post(t, r, "/api/v1/held/discard", "", url.Values{"id": {id}}); c != 303 {
		t.Errorf("discard: %d", c)
	}
	if c := post(t, r, "/api/v1/held/discard", "", url.Values{"id": {id}}); c != 409 {
		t.Errorf("discard twice: %d", c)
	}
	r.run(t)
	if r.o.DocByTitle("a").Text != "a changed" {
		t.Error("not written again after the discard")
	}
	post(t, r, "/api/v1/write-back", "", url.Values{"vault": {"V"}, "on": {"0"}})
	r.run(t)
	if h.typ != "receiveonly" {
		t.Error("switched off, but still sending")
	}
	post(t, r, "/api/v1/write-back", "", url.Values{"vault": {"*"}, "on": {"1"}})
	r.run(t)
	if h.typ != "sendreceive" {
		t.Error("all vaults: not on")
	}
}

func TestNotReadyLeavesPagesAlone(t *testing.T) {
	r, h := wbRig(t)
	r.run(t)
	r.o.Edit("a", "edited")
	post(t, r, "/api/v1/write-back", "", url.Values{"vault": {"V"}, "on": {"1"}})
	h.changed = 2
	check := func(why, want string) {
		t.Helper()
		res, err := r.s.RunPass(context.Background(), true)
		if err != nil || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], want) {
			t.Errorf("%s: %+v %v", why, res, err)
		}
		if r.o.DocByTitle("a").Text != "edited" || h.typ != "receiveonly" {
			t.Errorf("%s: page %q, folder %s", why, r.o.DocByTitle("a").Text, h.typ)
		}
	}
	check("local changes", "differ from the hub")
	r.setKey(t, "config.xml", "<apikey>wrong</apikey>")
	check("Syncthing refuses", "Syncthing")
}
