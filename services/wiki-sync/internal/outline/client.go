// Package outline is the small part of Outline's API the sync uses
// (https://www.getoutline.com/developers): every call is POST /api/<method>
// with a JSON body and the API key as a Bearer token.
package outline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Client talks to one Outline.
type Client struct {
	Base string // e.g. http://127.0.0.1:3000
	Key  string
	HTTP *http.Client
	// Retries of a 429 answer; 0 = 5, negative = none.
	Retries int
}

// APIError is a non-2xx answer.
type APIError struct {
	Status  int
	Method  string
	Message string

	retryAfter time.Duration
}

func (e *APIError) Error() string {
	return fmt.Sprintf("outline %s: %d %s", e.Method, e.Status, e.Message)
}

// NotFound reports whether err is Outline saying the thing is gone.
func NotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && (ae.Status == http.StatusNotFound)
}

// Collection is an Outline collection.
type Collection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Document is what the sync keeps of a page.
type Document struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Text      string    `json:"text"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// Call posts in to /api/method and decodes the "data" field into out.
func (c *Client) Call(ctx context.Context, method string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.Base, "/")+"/api/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Key)
	// Outline answers 429 when its rate limiter is on: wait as it says
	// (Retry-After, at most a minute) and try again, a few times.
	for try := 0; ; try++ {
		err := c.do(req, method, out)
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests || try >= c.retries() {
			return err
		}
		wait := ae.retryAfter
		if wait <= 0 {
			wait = time.Duration(try+1) * 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(wait, time.Minute)):
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
}

// Retries is how often a 429 is retried (default 5).
func (c *Client) retries() int {
	if c.Retries != 0 {
		return c.Retries
	}
	return 5
}

func (c *Client) do(req *http.Request, method string, out any) error {
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		msg := e.Message
		if msg == "" {
			msg = e.Error
		}
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		ae := &APIError{Status: resp.StatusCode, Method: method, Message: msg}
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			ae.retryAfter = time.Duration(secs) * time.Second
		}
		return ae
	}
	if out == nil {
		return nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("outline %s: %w", method, err)
	}
	if len(env.Data) == 0 {
		return nil
	}
	return json.Unmarshal(env.Data, out)
}

// Check proves the key works (auth.info).
func (c *Client) Check(ctx context.Context) error {
	return c.Call(ctx, "auth.info", struct{}{}, nil)
}

// Collections lists every collection the key can see.
func (c *Client) Collections(ctx context.Context) ([]Collection, error) {
	var all []Collection
	for offset := 0; ; offset += 100 {
		var page []Collection
		if err := c.Call(ctx, "collections.list", map[string]int{"limit": 100, "offset": offset}, &page); err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < 100 {
			return all, nil
		}
	}
}

// CreateCollection makes a collection the team can read.
func (c *Client) CreateCollection(ctx context.Context, name, description string) (Collection, error) {
	var out Collection
	err := c.Call(ctx, "collections.create", map[string]any{
		"name": name, "description": description, "permission": "read",
	}, &out)
	return out, err
}

// UpdateCollection changes a collection's description.
func (c *Client) UpdateCollection(ctx context.Context, id, description string) error {
	return c.Call(ctx, "collections.update", map[string]string{"id": id, "description": description}, nil)
}

// DocInfo reads one page.
func (c *Client) DocInfo(ctx context.Context, id string) (Document, error) {
	var out Document
	err := c.Call(ctx, "documents.info", map[string]string{"id": id}, &out)
	return out, err
}

// RecentPage is how many pages RecentDocs answers at a time.
const RecentPage = 100

// RecentDocs lists pages, the last changed first.
func (c *Client) RecentDocs(ctx context.Context, offset int) ([]Document, error) {
	var out []Document
	err := c.Call(ctx, "documents.list", map[string]any{
		"limit": RecentPage, "offset": offset, "sort": "updatedAt", "direction": "DESC",
	}, &out)
	return out, err
}

// DeleteCollection removes a collection and its pages.
func (c *Client) DeleteCollection(ctx context.Context, id string) error {
	return c.Call(ctx, "collections.delete", map[string]string{"id": id}, nil)
}

// CreateDoc makes a published page; parentID "" puts it at the top.
func (c *Client) CreateDoc(ctx context.Context, collectionID, parentID, title, text string) (Document, error) {
	in := map[string]any{"collectionId": collectionID, "title": title, "text": text, "publish": true}
	if parentID != "" {
		in["parentDocumentId"] = parentID
	}
	var out Document
	err := c.Call(ctx, "documents.create", in, &out)
	return out, err
}

// UpdateDoc replaces a page's title and text.
func (c *Client) UpdateDoc(ctx context.Context, id, title, text string) (Document, error) {
	var out Document
	err := c.Call(ctx, "documents.update", map[string]any{"id": id, "title": title, "text": text, "publish": true}, &out)
	return out, err
}

// MoveDoc puts a page under another parent ("" = top of the collection).
func (c *Client) MoveDoc(ctx context.Context, id, collectionID, parentID string) error {
	in := map[string]any{"id": id, "collectionId": collectionID}
	if parentID != "" {
		in["parentDocumentId"] = parentID
	}
	return c.Call(ctx, "documents.move", in, nil)
}

// DeleteDoc deletes a page (and the pages under it).
func (c *Client) DeleteDoc(ctx context.Context, id string) error {
	return c.Call(ctx, "documents.delete", map[string]string{"id": id}, nil)
}

// Upload stores a file as an attachment of docID and returns its address.
func (c *Client) Upload(ctx context.Context, docID, name, contentType string, data []byte) (string, error) {
	var a struct {
		UploadURL  string            `json:"uploadUrl"`
		Form       map[string]string `json:"form"`
		Attachment struct {
			URL string `json:"url"`
		} `json:"attachment"`
	}
	if err := c.Call(ctx, "attachments.create", map[string]any{
		"name": name, "documentId": docID, "contentType": contentType,
		"size": len(data), "preset": "documentAttachment",
	}, &a); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range a.Form {
		if err := mw.WriteField(k, v); err != nil {
			return "", err
		}
	}
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	up := a.UploadURL
	if strings.HasPrefix(up, "/") {
		up = strings.TrimRight(c.Base, "/") + up
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, up, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.Key)
	if err := c.do(req, "upload", nil); err != nil {
		return "", err
	}
	return a.Attachment.URL, nil
}
