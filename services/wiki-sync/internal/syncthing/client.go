// Package syncthing switches the wiki box's own Syncthing folders between
// receiving a vault and sending changes to it too.
package syncthing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// The two folder types used.
const (
	Receive = "receiveonly"
	Both    = "sendreceive"
)

// Client talks to one Syncthing.
type Client struct {
	Base string
	Key  string
	HTTP *http.Client
}

// Folder is a shared folder.
type Folder struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Type   string `json:"type"`
	Paused bool   `json:"paused"`
}

var apiKey = regexp.MustCompile(`<apikey>([^<]+)</apikey>`)

// KeyFrom reads the API key from Syncthing's config.xml.
func KeyFrom(file string) (string, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	m := apiKey.FindSubmatch(raw)
	if m == nil {
		return "", errors.New("no API key in Syncthing's config")
	}
	return string(m[1]), nil
}

func (c *Client) call(ctx context.Context, method, p string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+p, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.Key)
	h := c.HTTP
	if h == nil {
		h = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := h.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("syncthing %s: %s", strings.SplitN(p, "?", 2)[0], resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Folders lists the shared folders by the last part of their path, which is
// the vault's name.
func (c *Client) Folders(ctx context.Context) (map[string]Folder, error) {
	var all []Folder
	if err := c.call(ctx, http.MethodGet, "/rest/config/folders", nil, &all); err != nil {
		return nil, err
	}
	out := map[string]Folder{}
	for _, f := range all {
		out[path.Base(strings.TrimRight(f.Path, "/"))] = f
	}
	return out, nil
}

// SetType changes a folder's type. A folder starts sending only when it has
// everything and holds nothing of its own: whatever differed here would go
// out to every device.
func (c *Client) SetType(ctx context.Context, f Folder, typ string) error {
	if f.Type == typ {
		return nil
	}
	if typ == Both {
		var st struct {
			State   string `json:"state"`
			Need    int    `json:"needTotalItems"`
			Changed int    `json:"receiveOnlyTotalItems"`
			Global  int    `json:"globalFiles"`
		}
		if err := c.call(ctx, http.MethodGet, "/rest/db/status?folder="+url.QueryEscape(f.ID), nil, &st); err != nil {
			return err
		}
		switch {
		case f.Paused:
			return errors.New("the folder is paused in Syncthing")
		case st.Changed > 0:
			return fmt.Errorf("%d file(s) here differ from the hub: press Revert Local Changes on the folder in Syncthing first", st.Changed)
		case st.State != "idle" || st.Need > 0 || st.Global == 0:
			return errors.New("the folder is still syncing; it is tried again on the next pass")
		}
	}
	return c.call(ctx, http.MethodPatch, "/rest/config/folders/"+url.PathEscape(f.ID), map[string]string{"type": typ}, nil)
}

// Scan makes Syncthing look at one file now instead of when it notices.
func (c *Client) Scan(ctx context.Context, folder, rel string) error {
	return c.call(ctx, http.MethodPost, "/rest/db/scan?folder="+url.QueryEscape(folder)+"&sub="+url.QueryEscape(rel), nil, nil)
}
