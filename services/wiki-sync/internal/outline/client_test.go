package outline_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline"
	"github.com/eiyanproject/homelab/services/wiki-sync/internal/outline/fake"
)

func TestClientAgainstTheFake(t *testing.T) {
	o := fake.New("k")
	defer o.Close()
	ctx := context.Background()
	c := &outline.Client{Base: o.URL, Key: "k"}
	if err := c.Check(ctx); err != nil {
		t.Fatal(err)
	}
	col, err := c.CreateCollection(ctx, "V", "d")
	if err != nil || col.ID == "" {
		t.Fatal(col, err)
	}
	cols, err := c.Collections(ctx)
	if err != nil || len(cols) != 1 || cols[0].Name != "V" {
		t.Fatal(cols, err)
	}
	parent, err := c.CreateDoc(ctx, col.ID, "", "P", "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := c.CreateDoc(ctx, col.ID, parent.ID, "C", "text")
	if err != nil || o.Docs[child.ID].Parent != parent.ID {
		t.Fatal(err)
	}
	if _, err := c.UpdateDoc(ctx, child.ID, "C2", "t2"); err != nil || o.Docs[child.ID].Title != "C2" {
		t.Fatal(err)
	}
	if err := c.MoveDoc(ctx, child.ID, col.ID, ""); err != nil || o.Docs[child.ID].Parent != "" {
		t.Fatal(err)
	}
	u, err := c.Upload(ctx, child.ID, "p.png", "image/png", []byte("PNG"))
	if err != nil || u == "" || len(o.Files) != 1 {
		t.Fatal(u, err)
	}
	if err := c.DeleteDoc(ctx, child.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteDoc(ctx, child.ID); !outline.NotFound(err) {
		t.Fatalf("second delete: %v", err)
	}
	if err := c.DeleteCollection(ctx, col.ID); err != nil {
		t.Fatal(err)
	}
	bad := &outline.Client{Base: o.URL, Key: "wrong"}
	err = bad.Check(ctx)
	if err == nil || outline.NotFound(err) || err.Error() != "outline auth.info: 401 authentication required" {
		t.Fatalf("bad key: %v", err)
	}
}

func TestClientPlainTextError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer ts.Close()
	err := (&outline.Client{Base: ts.URL}).Check(context.Background())
	if err == nil || err.Error() != "outline auth.info: 502 bad gateway" {
		t.Fatalf("%v", err)
	}
	if _, err := (&outline.Client{Base: "http://127.0.0.1:1"}).Collections(context.Background()); err == nil {
		t.Fatal("no error from a closed port")
	}
}

func TestClientRetriesTooManyRequests(t *testing.T) {
	o := fake.New("k")
	defer o.Close()
	c := &outline.Client{Base: o.URL, Key: "k"}
	o.Busy = 2
	if _, err := c.CreateCollection(context.Background(), "V", "d"); err != nil {
		t.Fatalf("after two 429s: %v", err)
	}
	o.Busy = 3
	c.Retries = -1
	if err := c.Check(context.Background()); err == nil {
		t.Fatal("no retries wanted, but it succeeded")
	}
}
