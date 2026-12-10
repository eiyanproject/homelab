package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/eiyanproject/homelab/services/panel/internal/auth"
	"github.com/eiyanproject/homelab/services/panel/internal/settings"
	"github.com/eiyanproject/homelab/services/panel/internal/share"
)

// ShareManager is the part of share.Manager the pages use.
type ShareManager interface {
	State() share.State
	Test(ctx context.Context, c share.Config) (string, error)
}

// SharePublic is the share as shown: never the password.
type SharePublic struct {
	Address     string `json:"address"`
	Username    string `json:"username"`
	Domain      string `json:"domain"`
	Options     string `json:"options"`
	AutoMount   bool   `json:"auto_mount"`
	HasPassword bool   `json:"has_password"`
	share.State
	// Label is one of: not set up, not connected yet, connected, offline.
	Label string `json:"state"`
}

func (s *Server) sharePublic() (SharePublic, error) {
	c, err := s.d.Store.Share()
	if err != nil {
		return SharePublic{}, err
	}
	p := SharePublic{Address: c.Address, Username: c.Username, Domain: c.Domain, Options: c.Options,
		AutoMount: c.AutoMount, HasPassword: c.Password != ""}
	if s.d.Share != nil {
		p.State = s.d.Share.State()
	}
	switch {
	case !c.Configured():
		p.Label = "not set up"
	case p.Mounted:
		p.Label = "connected"
	case !p.EverChecked:
		p.Label = "not connected yet"
	default:
		p.Label = "offline"
	}
	return p, nil
}

// shareInput is what the form and PUT /api/v1/share send.
type shareInput struct {
	Address       string `json:"address"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	Domain        string `json:"domain"`
	Options       string `json:"options"`
	AutoMount     bool   `json:"auto_mount"`
	ClearPassword bool   `json:"clear_password"`
}

func (in shareInput) config() share.Config {
	return share.Config{Address: in.Address, Username: in.Username, Password: in.Password,
		Domain: in.Domain, Options: in.Options, AutoMount: in.AutoMount}
}

func formShare(r *http.Request) shareInput {
	return shareInput{
		Address: r.PostFormValue("address"), Username: r.PostFormValue("username"),
		Password: r.PostFormValue("password"), Domain: r.PostFormValue("domain"),
		Options: r.PostFormValue("options"), AutoMount: r.PostFormValue("auto_mount") == "on",
		ClearPassword: r.PostFormValue("clear_password") == "on",
	}
}

// saveShare validates and stores the share and audits it (never the password).
func (s *Server) saveShare(in shareInput, actor, ip string) error {
	c, err := in.config().Validate()
	if err != nil {
		return err
	}
	if err := s.d.Store.PutShare(c, in.ClearPassword); err != nil {
		return err
	}
	pw := "kept"
	switch {
	case in.ClearPassword && in.Password == "":
		pw = "cleared"
	case in.Password != "":
		pw = "changed"
	}
	auto := "off"
	if c.AutoMount {
		auto = "on"
	}
	_ = s.d.Store.Audit(actor, "share settings",
		fmt.Sprintf("address %s, user %s, auto-mount %s, password %s", c.Address, c.Username, auto, pw), ip)
	return nil
}

// testShare tries a draft without saving it. A blank password means the
// stored one, as everywhere else.
func (s *Server) testShare(ctx context.Context, in shareInput) (string, error) {
	c, err := in.config().Validate()
	if err != nil {
		return "", err
	}
	if c.Password == "" && !in.ClearPassword {
		cur, err := s.d.Store.Share()
		if err != nil {
			return "", err
		}
		c.Password = cur.Password
	}
	if s.d.Share == nil {
		return "", errors.New("no share manager")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return s.d.Share.Test(ctx, c)
}

func shareMessage(err error) string {
	var fe *share.FieldError
	if errors.As(err, &fe) {
		return "Not saved: " + fe.Error()
	}
	return err.Error()
}

// ---- pages ----

func (s *Server) saveShareForm(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	if err := s.saveShare(formShare(r), c.Name(), clientIP(r)); err != nil {
		var fe *share.FieldError
		if !errors.As(err, &fe) {
			logErr(r, err)
		}
		// nosemgrep: go.lang.security.injection.open-redirect.open-redirect -- a same-site path; the message is query-escaped
		http.Redirect(w, r, "/settings?share="+url.QueryEscape(shareMessage(err)), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?done=share_saved", http.StatusSeeOther)
}

func (s *Server) testShareForm(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	msg, err := s.testShare(r.Context(), formShare(r))
	if err != nil {
		msg = "Test failed: " + shareMessage(err)
	} else {
		msg = "Test: " + msg + ". Not saved yet."
	}
	// nosemgrep: go.lang.security.injection.open-redirect.open-redirect -- a same-site path; the message is query-escaped
	http.Redirect(w, r, "/settings?share="+url.QueryEscape(msg), http.StatusSeeOther)
}

// ---- API ----

func (s *Server) apiShare(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	p, err := s.sharePublic()
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, 200, p)
}

func decodeShare(w http.ResponseWriter, r *http.Request) (shareInput, bool) {
	var in shareInput
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		jsonError(w, http.StatusBadRequest, "bad_request", strings.TrimPrefix(err.Error(), "json: "))
		return in, false
	}
	return in, true
}

func (s *Server) apiPutShare(w http.ResponseWriter, r *http.Request, c auth.Caller) {
	in, ok := decodeShare(w, r)
	if !ok {
		return
	}
	if err := s.saveShare(in, c.Name(), clientIP(r)); err != nil {
		var fe *share.FieldError
		if errors.As(err, &fe) {
			jsonError(w, http.StatusBadRequest, "invalid", fe.Error())
			return
		}
		internal(w, r, err)
		return
	}
	s.apiShare(w, r, c)
}

func (s *Server) apiTestShare(w http.ResponseWriter, r *http.Request, _ auth.Caller) {
	in, ok := decodeShare(w, r)
	if !ok {
		return
	}
	msg, err := s.testShare(r.Context(), in)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "message": shareMessage(err)})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

// shareDirs reads the backup and uploads folders as folders on the share
// (settings.ShareDir), so the owner can type them the way the NAS shows them.
func (s *Server) shareDirs(n *settings.Settings) {
	sp := ""
	if c, err := s.d.Store.Share(); err == nil {
		if a := strings.TrimPrefix(c.Address, "//"); strings.Contains(a, "/") {
			sp = a[strings.Index(a, "/")+1:]
		}
	}
	n.BackupDir = settings.ShareDir(n.BackupDir, sp)
	n.UploadsDir = settings.ShareDir(n.UploadsDir, sp)
}
