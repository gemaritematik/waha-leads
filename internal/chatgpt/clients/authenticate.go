package clients

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const paramClientSecret = "client_secret"

// credentials adalah identitas klien beserta cara mengirimkannya.
type credentials struct{ id, secret, method string }

// AuthenticateClient memenuhi core.ClientAuthenticator. Semua penolakan
// berwujud sama supaya tidak membocorkan sebabnya.
func (s *Service) AuthenticateClient(r *http.Request) (core.Client, error) {
	cred, ok := readCredentials(r)
	if !ok || cred.id == "" || len(cred.id) > core.MaxClientIDLen || len(cred.secret) > core.MaxSecretLen {
		return core.Client{}, core.ErrInvalidClient()
	}
	c, err := s.d.Store.GetClient(r.Context(), cred.id)
	if errors.Is(err, core.ErrNotFound) {
		return core.Client{}, core.ErrInvalidClient()
	}
	if err != nil {
		return core.Client{}, fmt.Errorf("membaca klien: %w", err)
	}
	if cred.method != c.AuthMethod {
		return core.Client{}, core.ErrInvalidClient()
	}
	if c.AuthMethod != core.AuthMethodNone && !s.d.Secrets.Matches(cred.secret, c.SecretHash) {
		return core.Client{}, core.ErrInvalidClient()
	}
	return c, nil
}

// readCredentials menentukan metode dari bentuk permintaan. ok = false bila
// kredensialnya rusak, dobel, atau memakai lebih dari satu metode (RFC 6749 §2.3).
func readCredentials(r *http.Request) (cred credentials, ok bool) {
	ids, secrets := r.PostForm[core.ParamClientID], r.PostForm[paramClientSecret]
	headers := r.Header.Values("Authorization")
	if len(ids) > 1 || len(secrets) > 1 || len(headers) > 1 {
		return credentials{}, false
	}
	bodyID, bodySecret := r.PostForm.Get(core.ParamClientID), r.PostForm.Get(paramClientSecret)

	scheme, encoded, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if strings.EqualFold(scheme, "Basic") {
		id, secret, ok := parseBasic(encoded)
		if !ok || bodySecret != "" || bodyID != "" && bodyID != id {
			return credentials{}, false
		}
		return credentials{id, secret, core.AuthMethodBasic}, true
	}
	if bodySecret != "" {
		return credentials{bodyID, bodySecret, core.AuthMethodPost}, true
	}
	return credentials{id: bodyID, method: core.AuthMethodNone}, true
}

// parseBasic tidak memakai r.BasicAuth karena id dan secret masih di-encode
// form-urlencoded (RFC 6749 §2.3.1).
func parseBasic(encoded string) (id, secret string, ok bool) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", "", false
	}
	id, secret, ok = strings.Cut(string(raw), ":")
	if !ok {
		return "", "", false
	}
	id, errID := url.QueryUnescape(id)
	secret, errSecret := url.QueryUnescape(secret)
	return id, secret, errID == nil && errSecret == nil
}
