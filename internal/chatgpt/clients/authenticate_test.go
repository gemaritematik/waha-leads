package clients

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

func basic(id, secret string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(id+":"+secret))
}

func tokenRequest(t *testing.T, form url.Values, auth ...string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, core.PathToken, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, a := range auth {
		r.Header.Add("Authorization", a)
	}
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAuthenticateClient(t *testing.T) {
	const secret = "rahasia +:%/é"
	f := newFixture()
	hash := f.secrets.Hash(secret)
	panjang := strings.Repeat("x", core.MaxClientIDLen+1)
	rahasiaPanjang := strings.Repeat("s", core.MaxSecretLen+1)
	for _, c := range []core.Client{
		{ID: "publik", AuthMethod: core.AuthMethodNone},
		{ID: "post", AuthMethod: core.AuthMethodPost, SecretHash: hash},
		{ID: "basic", AuthMethod: core.AuthMethodBasic, SecretHash: hash},
		{ID: "basic a:b", AuthMethod: core.AuthMethodBasic, SecretHash: hash},
		{ID: "tanpahash", AuthMethod: core.AuthMethodPost},
		{ID: "rahasiapanjang", AuthMethod: core.AuthMethodPost, SecretHash: f.secrets.Hash(rahasiaPanjang)},
		{ID: panjang, AuthMethod: core.AuthMethodNone},
	} {
		f.store.clients[c.ID] = c
	}
	esc := url.QueryEscape(secret)
	form := func(kv ...string) url.Values {
		v := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			v.Add(kv[i], kv[i+1])
		}
		return v
	}

	cases := []struct {
		name string
		form url.Values
		auth []string
		want string // "" = invalid_client
	}{
		{"publik", form("client_id", "publik"), nil, "publik"},
		{"publik, secret kosong", form("client_id", "publik", "client_secret", ""), nil, "publik"},
		{"post", form("client_id", "post", "client_secret", secret), nil, "post"},
		{"basic", nil, []string{basic("basic", esc)}, "basic"},
		{"basic huruf kecil", nil, []string{strings.Replace(basic("basic", esc), "Basic", "basic", 1)}, "basic"},
		{"basic, client_id sama di badan", form("client_id", "basic"), []string{basic("basic", esc)}, "basic"},
		{"basic, id di-escape", nil, []string{basic("basic+a%3Ab", esc)}, "basic a:b"},

		{"tanpa kredensial", nil, nil, ""},
		{"tidak dikenal", form("client_id", "asing"), nil, ""},
		{"client_id terlalu panjang", form("client_id", panjang), nil, ""},
		{"client_id dobel", form("client_id", "publik", "client_id", "publik"), nil, ""},
		{"secret dobel", form("client_id", "post", "client_secret", secret, "client_secret", secret), nil, ""},
		{"post, secret salah", form("client_id", "post", "client_secret", "salah"), nil, ""},
		{"post, secret hilang", form("client_id", "post"), nil, ""},
		{"post, secret terlalu panjang", form("client_id", "rahasiapanjang", "client_secret", rahasiaPanjang), nil, ""},
		{"post, tanpa hash", form("client_id", "tanpahash", "client_secret", secret), nil, ""},
		{"post lewat basic", nil, []string{basic("post", esc)}, ""},
		{"basic lewat post", form("client_id", "basic", "client_secret", secret), nil, ""},
		{"basic tanpa secret", form("client_id", "basic"), nil, ""},
		{"basic, secret salah", nil, []string{basic("basic", "salah")}, ""},
		{"basic, secret kosong", nil, []string{basic("basic", "")}, ""},
		{"basic, client_id lain di badan", form("client_id", "publik"), []string{basic("basic", esc)}, ""},
		{"basic dan post bersamaan", form("client_id", "basic", "client_secret", secret), []string{basic("basic", esc)}, ""},
		{"publik lewat basic", nil, []string{basic("publik", "")}, ""},
		{"publik dengan secret", form("client_id", "publik", "client_secret", secret), nil, ""},
		{"header dobel", nil, []string{basic("basic", esc), basic("basic", esc)}, ""},
		{"base64 rusak", form("client_id", "publik"), []string{"Basic !!!"}, ""},
		{"basic kosong", form("client_id", "publik"), []string{"Basic"}, ""},
		{"tanpa titik dua", nil, []string{"Basic " + base64.StdEncoding.EncodeToString([]byte("basic"))}, ""},
		{"escape rusak", nil, []string{basic("basic", "%zz")}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := f.AuthenticateClient(tokenRequest(t, c.form, c.auth...))
			if c.want != "" {
				if err != nil || got.ID != c.want {
					t.Fatalf("dapat %q, %v", got.ID, err)
				}
				return
			}
			var oe *core.OAuthError
			if !errors.As(err, &oe) || *oe != *core.ErrInvalidClient() {
				t.Fatalf("mau invalid_client seragam, dapat %v", err)
			}
			if got.ID != "" {
				t.Error("klien tidak boleh dikembalikan saat ditolak")
			}
		})
	}
}

// client_id di query string tidak boleh dibaca.
func TestAuthenticateClientAbaikanQuery(t *testing.T) {
	f := newFixture()
	f.store.clients["publik"] = core.Client{ID: "publik", AuthMethod: core.AuthMethodNone}
	r := httptest.NewRequest(http.MethodPost, core.PathToken+"?client_id=publik", nil)
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AuthenticateClient(r); err == nil {
		t.Fatal("harus ditolak")
	}
}

func TestAuthenticateClientGangguan(t *testing.T) {
	f := newFixture()
	f.store.err = errors.New("database terkunci")
	_, err := f.AuthenticateClient(tokenRequest(t, url.Values{"client_id": {"publik"}}))
	var oe *core.OAuthError
	if !errors.Is(err, f.store.err) || errors.As(err, &oe) {
		t.Fatalf("gangguan store harus diteruskan sebagai error biasa, dapat %v", err)
	}
}

// Secret hasil registrasi langsung bisa dipakai, dengan metode yang didaftarkan saja.
func TestRegisterLaluAuthenticate(t *testing.T) {
	f := newFixture()
	res := decode(t, f.post("application/json", `{"redirect_uris":["`+callback+`"],"token_endpoint_auth_method":"client_secret_basic"}`))
	id, secret := res["client_id"].(string), res["client_secret"].(string)
	if c, err := f.AuthenticateClient(tokenRequest(t, nil, basic(id, secret))); err != nil || c.ID != id {
		t.Fatalf("dapat %+v, %v", c, err)
	}
	if _, err := f.AuthenticateClient(tokenRequest(t, url.Values{"client_id": {id}, "client_secret": {secret}})); err == nil {
		t.Fatal("metode lain harus ditolak")
	}
}
