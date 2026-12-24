// Package fake is an in-memory Outline for tests: the API methods the sync
// uses, with Outline's answers for a missing page or collection (404).
package fake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"time"
)

// Doc is a page in the fake.
type Doc struct {
	ID, Title, Text, Collection, Parent string
	Updated                             time.Time
}

func (d *Doc) json() map[string]any {
	return map[string]any{"id": d.ID, "url": "/doc/x-" + d.ID, "text": d.Text, "updatedAt": d.Updated}
}

// Outline is the fake server.
type Outline struct {
	*httptest.Server
	Key string

	mu          sync.Mutex
	next        int
	last        time.Time
	Collections map[string]*Coll
	Docs        map[string]*Doc
	Files       map[string][]byte
	Calls       []string
	FailOn      string // a method name that answers 500
	Busy        int    // answer this many calls with 429 first
}

// Coll is a collection in the fake.
type Coll struct {
	ID, Name, Description string
}

// New starts a fake Outline that accepts key.
func New(key string) *Outline {
	o := &Outline{Key: key, Collections: map[string]*Coll{}, Docs: map[string]*Doc{}, Files: map[string][]byte{}}
	o.Server = httptest.NewServer(http.HandlerFunc(o.serve))
	return o
}

func (o *Outline) id(prefix string) string {
	o.next++
	return fmt.Sprintf("%s%09d", prefix, o.next)
}

// Count is how many calls of method were made.
func (o *Outline) Count(method string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, c := range o.Calls {
		if c == method {
			n++
		}
	}
	return n
}

// DocByTitle finds a page by title ("" if none).
func (o *Outline) DocByTitle(title string) *Doc {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, d := range o.Docs {
		if d.Title == title {
			return d
		}
	}
	return nil
}

// Edit changes a page's text as a person in the browser would.
func (o *Outline) Edit(title, text string) {
	d := o.DocByTitle(title)
	o.mu.Lock()
	defer o.mu.Unlock()
	d.Text, d.Updated = text, o.now()
}

// now is always later than the last answer.
func (o *Outline) now() time.Time {
	t := time.Now()
	if !t.After(o.last) {
		t = o.last.Add(time.Microsecond)
	}
	o.last = t
	return t
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if code/100 == 2 {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": v})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "message": v})
}

func (o *Outline) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+o.Key {
		reply(w, 401, "authentication required")
		return
	}
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	o.mu.Lock()
	defer o.mu.Unlock()
	o.Calls = append(o.Calls, method)
	if o.Busy > 0 {
		o.Busy--
		w.Header().Set("Retry-After", "0")
		reply(w, 429, "Rate limit exceeded for this operation")
		return
	}
	if method == o.FailOn {
		reply(w, 500, "boom")
		return
	}
	if method == "files.create" {
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			reply(w, 400, err.Error())
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			reply(w, 400, err.Error())
			return
		}
		data, _ := io.ReadAll(f)
		o.Files[r.FormValue("key")] = data
		reply(w, 200, map[string]any{})
		return
	}
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	s := func(k string) string { v, _ := in[k].(string); return v }
	switch method {
	case "auth.info":
		reply(w, 200, map[string]any{"user": map[string]any{"name": "owner"}})
	case "collections.list":
		var out []map[string]any
		for _, c := range o.Collections {
			out = append(out, map[string]any{"id": c.ID, "name": c.Name, "description": c.Description})
		}
		off, _ := in["offset"].(float64)
		if int(off) >= len(out) {
			out = nil
		}
		reply(w, 200, out)
	case "collections.create":
		c := &Coll{ID: o.id("c"), Name: s("name"), Description: s("description")}
		o.Collections[c.ID] = c
		reply(w, 200, map[string]any{"id": c.ID, "name": c.Name, "description": c.Description})
	case "collections.delete":
		if o.Collections[s("id")] == nil {
			reply(w, 404, "not found")
			return
		}
		delete(o.Collections, s("id"))
		for id, d := range o.Docs {
			if d.Collection == s("id") {
				delete(o.Docs, id)
			}
		}
		reply(w, 200, true)
	case "documents.create":
		if o.Collections[s("collectionId")] == nil {
			reply(w, 404, "collection not found")
			return
		}
		if p := s("parentDocumentId"); p != "" && o.Docs[p] == nil {
			reply(w, 404, "parent not found")
			return
		}
		d := &Doc{ID: o.id("d"), Title: s("title"), Text: s("text"), Collection: s("collectionId"), Parent: s("parentDocumentId"), Updated: o.now()}
		o.Docs[d.ID] = d
		reply(w, 200, d.json())
	case "documents.update":
		d := o.Docs[s("id")]
		if d == nil {
			reply(w, 404, "not found")
			return
		}
		// Outline gives the text back without the final line end.
		d.Title, d.Text, d.Updated = s("title"), strings.TrimRight(s("text"), "\n"), o.now()
		reply(w, 200, d.json())
	case "documents.info":
		d := o.Docs[s("id")]
		if d == nil {
			reply(w, 404, "not found")
			return
		}
		reply(w, 200, d.json())
	case "documents.list":
		docs := make([]*Doc, 0, len(o.Docs))
		for _, d := range o.Docs {
			docs = append(docs, d)
		}
		sort.Slice(docs, func(i, j int) bool { return docs[i].Updated.After(docs[j].Updated) })
		off, _ := in["offset"].(float64)
		lim, _ := in["limit"].(float64)
		out := []map[string]any{}
		for i := int(off); i < len(docs) && i < int(off+lim); i++ {
			out = append(out, docs[i].json())
		}
		reply(w, 200, out)
	case "collections.update":
		c := o.Collections[s("id")]
		if c == nil {
			reply(w, 404, "not found")
			return
		}
		c.Description = s("description")
		reply(w, 200, map[string]any{"id": c.ID})
	case "documents.move":
		d := o.Docs[s("id")]
		if d == nil {
			reply(w, 404, "not found")
			return
		}
		d.Collection, d.Parent = s("collectionId"), s("parentDocumentId")
		reply(w, 200, map[string]any{})
	case "documents.delete":
		if o.Docs[s("id")] == nil {
			reply(w, 404, "not found")
			return
		}
		o.deleteTree(s("id"))
		reply(w, 200, true)
	case "attachments.create":
		key := o.id("u")
		reply(w, 200, map[string]any{
			"uploadUrl":  "/api/files.create",
			"form":       map[string]string{"key": key},
			"attachment": map[string]any{"url": "/api/attachments.redirect?id=" + key},
		})
	default:
		reply(w, 404, "no such method "+method)
	}
}

func (o *Outline) deleteTree(id string) {
	delete(o.Docs, id)
	for cid, d := range o.Docs {
		if d.Parent == id {
			o.deleteTree(cid)
		}
	}
}
