package clients

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// ---- Tiruan ----

type fakeStore struct {
	core.ClientStore
	clients map[string]core.Client
	max     int
	evict   time.Time
	err     error
}

func (f *fakeStore) CreateClient(_ context.Context, c core.Client, maxClients int, evictBefore time.Time) error {
	f.max, f.evict = maxClients, evictBefore
	if f.err != nil {
		return f.err
	}
	f.clients[c.ID] = c
	return nil
}

func (f *fakeStore) GetClient(_ context.Context, id string) (core.Client, error) {
	if f.err != nil {
		return core.Client{}, f.err
	}
	c, ok := f.clients[id]
	if !ok {
		return core.Client{}, core.ErrNotFound
	}
	return c, nil
}

type fakeSecrets struct {
	core.Secrets
	n   int
	err error
}

func (f *fakeSecrets) Generate(prefix string) (string, error) {
	f.n++
	return fmt.Sprintf("%s%064x", prefix, f.n), f.err
}

func (f *fakeSecrets) Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (f *fakeSecrets) Matches(s, hash string) bool { return hash != "" && f.Hash(s) == hash }

type fakePolicy struct{ core.Policy }

func (fakePolicy) AllowsRedirect(uri string) bool {
	return strings.HasPrefix(uri, "https://chatgpt.com/")
}

type fakeLimiter struct {
	deny  bool
	calls []string
}

func (f *fakeLimiter) Allow(b core.Bucket, key string) (bool, time.Duration) {
	f.calls = append(f.calls, string(b)+" "+key)
	return !f.deny, 1500 * time.Millisecond
}
func (f *fakeLimiter) Reset(core.Bucket, string) {}

type fakeIP struct{}

func (fakeIP) ClientIP(*http.Request) string { return "203.0.113.7" }

type fixture struct {
	*Service
	store   *fakeStore
	secrets *fakeSecrets
	limiter *fakeLimiter
	log     *bytes.Buffer
}

var testNow = time.Unix(1_700_000_000, 0)

func newFixture() *fixture {
	f := &fixture{
		store:   &fakeStore{clients: map[string]core.Client{}},
		secrets: &fakeSecrets{}, limiter: &fakeLimiter{}, log: &bytes.Buffer{},
	}
	f.Service = New(Deps{
		Config: core.Config{MaxClients: 7, ClientEvictAge: time.Minute}, Store: f.store, Secrets: f.secrets, Policy: fakePolicy{},
		Limiter: f.limiter, ClientIP: fakeIP{}, Log: slog.New(slog.NewTextHandler(f.log, nil)),
		Now: func() time.Time { return testNow },
	})
	return f
}

func (f *fixture) post(contentType, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, core.PathRegister, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	f.RegisterHandler().ServeHTTP(w, r)
	return w
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("jawaban bukan JSON: %v: %s", err, w.Body)
	}
	return m
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if got := decode(t, w); w.Code != status || got["error"] != code {
		t.Fatalf("dapat %d %v, mau %d %s", w.Code, got, status, code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("jawaban error harus no-store")
	}
}

const callback = "https://chatgpt.com/connector_platform_oauth_redirect"

// ---- Tes ----

func TestRegisterKlienPublikChatGPT(t *testing.T) {
	f := newFixture()
	w := f.post("application/json; charset=utf-8", `{
		"client_name":"ChatGPT","redirect_uris":["`+callback+`","`+callback+`","https://chatgpt.com/b?x=1&y=2"],
		"grant_types":["authorization_code","refresh_token"],"response_types":["code"],
		"token_endpoint_auth_method":"none","client_uri":"https://chatgpt.com","contacts":[1],"scope":"apa saja"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("jawaban harus no-store")
	}
	id := core.PrefixClient + fmt.Sprintf("%064x", 1)
	want := map[string]any{
		"client_id": id, "client_id_issued_at": float64(testNow.Unix()), "client_name": "ChatGPT",
		"redirect_uris":              []any{callback, "https://chatgpt.com/b?x=1&y=2"},
		"grant_types":                []any{"authorization_code", "refresh_token"},
		"response_types":             []any{"code"},
		"token_endpoint_auth_method": "none",
	}
	if got := decode(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("jawaban\n%v\nmau\n%v", got, want)
	}
	wantClient := core.Client{
		ID: id, Name: "ChatGPT", RedirectURIs: []string{callback, "https://chatgpt.com/b?x=1&y=2"},
		AuthMethod: "none", RegisteredIP: "203.0.113.7", CreatedAt: testNow,
	}
	if got := f.store.clients[id]; !reflect.DeepEqual(got, wantClient) {
		t.Errorf("tersimpan %+v", got)
	}
	if f.store.max != 7 || !f.store.evict.Equal(testNow.Add(-time.Minute)) {
		t.Errorf("maxClients = %d, evictBefore = %v", f.store.max, f.store.evict)
	}
	if !reflect.DeepEqual(f.limiter.calls, []string{"register 203.0.113.7"}) {
		t.Errorf("limiter %v", f.limiter.calls)
	}
	if len(id) > core.MaxClientIDLen {
		t.Error("client_id melebihi MaxClientIDLen")
	}
}

func TestRegisterMinimal(t *testing.T) {
	for _, extra := range []string{"", `,"client_name":null,"grant_types":null,"token_endpoint_auth_method":null`, `,"client_name":"<b></b>","grant_types":[],"token_endpoint_auth_method":""`} {
		w := newFixture().post("application/json", `{"redirect_uris":["`+callback+`"]`+extra+`}`)
		got := decode(t, w)
		if w.Code != http.StatusCreated || got["token_endpoint_auth_method"] != "none" {
			t.Fatalf("%q: %d %v", extra, w.Code, got)
		}
		for _, k := range []string{"client_name", "client_secret", "client_secret_expires_at"} {
			if _, ada := got[k]; ada {
				t.Errorf("%q: %s tidak boleh ada", extra, k)
			}
		}
	}
}

func TestRegisterKlienRahasia(t *testing.T) {
	for _, method := range []string{core.AuthMethodPost, core.AuthMethodBasic} {
		t.Run(method, func(t *testing.T) {
			f := newFixture()
			w := f.post("application/json", `{"redirect_uris":["`+callback+`"],"token_endpoint_auth_method":"`+method+`"}`)
			got := decode(t, w)
			secret, _ := got["client_secret"].(string)
			if w.Code != http.StatusCreated || !strings.HasPrefix(secret, core.PrefixClientSecret) {
				t.Fatalf("%d %v", w.Code, got)
			}
			if v, ada := got["client_secret_expires_at"]; !ada || v != float64(0) {
				t.Errorf("client_secret_expires_at = %v", v)
			}
			c := f.store.clients[got["client_id"].(string)]
			if c.SecretHash != f.secrets.Hash(secret) || c.AuthMethod != method {
				t.Errorf("tersimpan %+v", c)
			}
			if strings.Contains(fmt.Sprintf("%+v", c), secret) {
				t.Error("secret tersimpan polos")
			}
			if strings.Contains(f.log.String(), secret) || strings.Contains(f.log.String(), c.SecretHash) {
				t.Error("secret masuk log")
			}
			if !strings.Contains(f.log.String(), c.ID) {
				t.Error("registrasi harus tercatat dengan client_id")
			}
		})
	}
}

func TestRegisterDitolak(t *testing.T) {
	const meta, redirect = "invalid_client_metadata", "invalid_redirect_uri"
	ok := `"redirect_uris":["` + callback + `"]`
	enam := `{"redirect_uris":["` + strings.Repeat(callback+`","`, 5) + callback + `"]}`
	cases := []struct{ name, contentType, body, code string }{
		{"tanpa content-type", "", `{` + ok + `}`, meta},
		{"form", "application/x-www-form-urlencoded", `{` + ok + `}`, meta},
		{"kosong", "application/json", ``, meta},
		{"null", "application/json", `null`, meta},
		{"larik", "application/json", `[]`, meta},
		{"rusak", "application/json", `{`, meta},
		{"sampah di belakang", "application/json", `{` + ok + `} {}`, meta},
		{"terlalu besar", "application/json", `{` + ok + `,"x":"` + strings.Repeat("a", maxRegisterBody) + `"}`, meta},
		{"tanpa redirect_uris", "application/json", `{}`, meta},
		{"beda huruf besar", "application/json", `{"Redirect_URIs":["` + callback + `"]}`, meta},
		{"redirect_uris kosong", "application/json", `{"redirect_uris":[]}`, meta},
		{"redirect_uris string", "application/json", `{"redirect_uris":"` + callback + `"}`, meta},
		{"redirect_uris angka", "application/json", `{"redirect_uris":[1]}`, meta},
		{"lebih dari lima", "application/json", enam, meta},
		{"redirect null", "application/json", `{"redirect_uris":[null]}`, redirect},
		{"redirect asing", "application/json", `{"redirect_uris":["https://evil.example/rahasia"]}`, redirect},
		{"salah satu asing", "application/json", `{"redirect_uris":["` + callback + `","https://evil.example/rahasia"]}`, redirect},
		{"metode asing", "application/json", `{` + ok + `,"token_endpoint_auth_method":"private_key_jwt"}`, meta},
		{"metode salah tipe", "application/json", `{` + ok + `,"token_endpoint_auth_method":1}`, meta},
		{"grant asing", "application/json", `{` + ok + `,"grant_types":["authorization_code","password"]}`, meta},
		{"grant salah tipe", "application/json", `{` + ok + `,"grant_types":"authorization_code"}`, meta},
		{"response asing", "application/json", `{` + ok + `,"response_types":["token"]}`, meta},
		{"response salah tipe", "application/json", `{` + ok + `,"response_types":{}}`, meta},
		{"nama salah tipe", "application/json", `{` + ok + `,"client_name":["x"]}`, meta},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture()
			w := f.post(c.contentType, c.body)
			wantError(t, w, http.StatusBadRequest, c.code)
			if len(f.store.clients) != 0 {
				t.Error("klien tidak boleh tersimpan")
			}
			if strings.Contains(w.Body.String()+f.log.String(), "evil.example") {
				t.Error("kiriman klien tidak boleh diulang di jawaban atau log")
			}
			desc := decode(t, w)["error_description"].(string)
			if strings.ContainsAny(desc, "\"\\") || strings.ContainsFunc(desc, func(r rune) bool { return r < ' ' || r > '~' }) {
				t.Errorf("deskripsi harus ASCII tanpa kutip: %q", desc)
			}
		})
	}
}

func TestRegisterMethodLain(t *testing.T) {
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		f := newFixture()
		w := httptest.NewRecorder()
		f.RegisterHandler().ServeHTTP(w, httptest.NewRequest(m, core.PathRegister, nil))
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "POST" {
			t.Errorf("%s: %d Allow=%q", m, w.Code, w.Header().Get("Allow"))
		}
		if len(f.limiter.calls) != 0 {
			t.Errorf("%s: method diperiksa sebelum batas laju", m)
		}
	}
}

func TestRegisterBatasLaju(t *testing.T) {
	f := newFixture()
	f.limiter.deny = true
	// Content-Type salah: batas laju harus diperiksa lebih dulu.
	w := f.post("text/plain", `x`)
	wantError(t, w, http.StatusTooManyRequests, "temporarily_unavailable")
	if w.Header().Get("Retry-After") != "2" {
		t.Errorf("Retry-After = %q", w.Header().Get("Retry-After"))
	}
}

func TestRegisterGangguan(t *testing.T) {
	valid := `{"redirect_uris":["` + callback + `"],"token_endpoint_auth_method":"client_secret_post"}`

	f := newFixture()
	f.store.err = fmt.Errorf("bungkus: %w", core.ErrClientLimit)
	wantError(t, f.post("application/json", valid), http.StatusServiceUnavailable, "temporarily_unavailable")

	f = newFixture()
	f.store.err = errors.New("disk penuh")
	w := f.post("application/json", valid)
	wantError(t, w, http.StatusInternalServerError, "server_error")
	if strings.Contains(w.Body.String(), "disk") || strings.Contains(w.Body.String(), core.PrefixClientSecret) {
		t.Errorf("rincian bocor: %s", w.Body)
	}
	if !strings.Contains(f.log.String(), "disk penuh") || strings.Contains(f.log.String(), core.PrefixClientSecret) {
		t.Errorf("log: %s", f.log)
	}

	f = newFixture()
	f.secrets.err = errors.New("acak gagal")
	wantError(t, f.post("application/json", valid), http.StatusInternalServerError, "server_error")
	if len(f.store.clients) != 0 {
		t.Error("klien tidak boleh tersimpan")
	}
}

func TestCleanName(t *testing.T) {
	cases := map[string]string{
		"ChatGPT":                              "ChatGPT",
		"  Chat\t\nGPT  ":                      "Chat GPT",
		"<b>Chat</b>GPT":                       "ChatGPT",
		"<script>alert(1)</script>":            "alert(1)",
		"<\x00script>X":                        "X",
		"X<img src=x":                          "X",
		"A < B & C":                            "A < B & C",
		"a\u202Eb\u2066c\u200Fd\u200Be\uFEFFf": "abcdef",
		"a\x00\x1b\x7f\u0085b":                 "a b",
		"a\u2028b\u00a0c":                      "a b c",
		"\u202E <i></i> ":                      "",
		"Aplikasi Émilie 日本":                   "Aplikasi Émilie 日本",
		strings.Repeat("a", 119) + " bcd":      strings.Repeat("a", 119),
	}
	for in, want := range cases {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, mau %q", in, got, want)
		}
	}
	if got := cleanName(strings.Repeat("é", 200)); utf8.RuneCountInString(got) != maxClientNameLen || !utf8.ValidString(got) {
		t.Errorf("pemotongan salah: %q", got)
	}
}
