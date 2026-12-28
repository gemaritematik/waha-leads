package tokens

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

func revokeForm(client, token string) url.Values {
	return url.Values{"client_id": {client}, "client_secret": {secretPw}, "token": {token}}
}

func TestRevoke(t *testing.T) {
	for _, c := range []struct {
		name   string
		form   func(tok tokenResponse) url.Values
		reason string
	}{
		{"access token", func(k tokenResponse) url.Values { return revokeForm("klien-a", k.AccessToken) }, core.RevokedByClient},
		{"refresh token", func(k tokenResponse) url.Values { return revokeForm("klien-a", k.RefreshToken) }, core.RevokedByClient},
		{"hint salah diabaikan", func(k tokenResponse) url.Values {
			return with(revokeForm("klien-a", k.RefreshToken), "token_type_hint", "access_token")
		}, core.RevokedByClient},
		{"hint tidak dikenal", func(k tokenResponse) url.Values {
			return with(revokeForm("klien-a", k.AccessToken), "token_type_hint", "lain")
		}, core.RevokedByClient},
		{"klien lain", func(k tokenResponse) url.Values { return revokeForm("klien-b", k.AccessToken) }, ""},
		{"tidak dikenal", func(tokenResponse) url.Values { return revokeForm("klien-a", "wl_at_salah") }, ""},
		{"terlalu panjang", func(tokenResponse) url.Values { return revokeForm("klien-a", strings.Repeat("a", 201)) }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			tok := e.issue()
			w := post(e.svc.RevokeHandler(), c.form(tok))
			if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "{}" || w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%d %q %v", w.Code, w.Body, w.Header())
			}
			e.wantRevoked(c.reason)
		})
	}
}

// Mencabut dua kali tetap sukses dan tidak mengubah waktu pencabutan pertama.
func TestRevokeDuaKali(t *testing.T) {
	e := newEnv(t)
	tok, first := e.issue(), e.now
	for range 2 {
		if w := post(e.svc.RevokeHandler(), revokeForm("klien-a", tok.AccessToken)); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		e.now = e.now.Add(time.Minute)
	}
	if !e.store.grants["g1"].RevokedAt.Equal(first) {
		t.Error("waktu pencabutan tertimpa")
	}
}

func TestRevokeDitolak(t *testing.T) {
	e := newEnv(t)
	tok := e.issue()
	wantError(t, post(e.svc.RevokeHandler(), revokeForm("klien-a", "")), 400, "invalid_request")
	wantError(t, post(e.svc.RevokeHandler(), revokeForm("asing", tok.AccessToken)), 401, "invalid_client")
	e.wantRevoked("")

	e.breakAt("RevokeToken")
	wantError(t, post(e.svc.RevokeHandler(), revokeForm("klien-a", tok.AccessToken)), 500, "server_error")
	e.wantInternalLog()
}
