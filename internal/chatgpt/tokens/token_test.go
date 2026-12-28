package tokens

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// ---- Tiruan ----

var errStore = errors.New("disk rusak di /data/rahasia.db")

type fakeCode struct {
	core.AuthCode
	used bool
}

// fakeStore mengikuti kontrak core.GrantStore di memori.
type fakeStore struct {
	core.ClientStore // hanya TouchClient yang boleh dipanggil

	mu      sync.Mutex
	grants  map[string]core.Grant
	codes   map[string]*fakeCode
	tokens  []*core.TokenPair
	touched map[string]time.Time
	calls   []string
	fail    map[string]error  // error yang dipaksakan per method
	before  map[string]func() // dijalankan sebelum method, untuk meniru balapan
}

func (f *fakeStore) enter(name string) (func(), error) {
	f.mu.Lock()
	if hook := f.before[name]; hook != nil {
		hook()
	}
	f.calls = append(f.calls, name)
	return f.mu.Unlock, f.fail[name]
}

func (f *fakeStore) revokeLocked(id, reason string, now time.Time) {
	if g, ok := f.grants[id]; ok && g.RevokedAt.IsZero() {
		g.RevokedAt, g.RevokedReason = now, reason
		f.grants[id] = g
	}
}

func (f *fakeStore) TouchClient(_ context.Context, id string, at time.Time) error {
	done, err := f.enter("TouchClient")
	defer done()
	if err == nil {
		f.touched[id] = at
	}
	return err
}

func (f *fakeStore) CreateGrant(context.Context, core.Grant, core.AuthCode) error {
	panic("tidak dipakai paket ini")
}

func (f *fakeStore) ListConnections(context.Context, time.Time) ([]core.Connection, error) {
	panic("tidak dipakai paket ini")
}

func (f *fakeStore) ConsumeCode(ctx context.Context, hash, clientID string, now time.Time) (core.Grant, core.AuthCode, error) {
	done, err := f.enter("ConsumeCode")
	defer done()
	if err == nil {
		err = ctx.Err() // seperti transaksi SQL: context batal = tidak ada perubahan
	}
	if err != nil {
		return core.Grant{}, core.AuthCode{}, err
	}
	c := f.codes[hash]
	if c == nil || f.grants[c.GrantID].ClientID != clientID {
		return core.Grant{}, core.AuthCode{}, core.ErrNotFound
	}
	if c.used {
		f.revokeLocked(c.GrantID, core.RevokedCodeReused, now)
		return core.Grant{}, core.AuthCode{}, core.ErrReused
	}
	g := f.grants[c.GrantID]
	if !g.RevokedAt.IsZero() {
		return core.Grant{}, core.AuthCode{}, core.ErrRevoked
	}
	c.used = true
	return g, c.AuthCode, nil
}

func (f *fakeStore) CreateTokens(_ context.Context, t core.TokenPair) error {
	done, err := f.enter("CreateTokens")
	defer done()
	if err != nil {
		return err
	}
	g, ok := f.grants[t.GrantID]
	if !ok {
		return core.ErrNotFound
	}
	if !g.RevokedAt.IsZero() {
		return core.ErrRevoked
	}
	f.tokens = append(f.tokens, &t)
	return nil
}

func (f *fakeStore) findRefresh(hash string) *core.TokenPair {
	for _, t := range f.tokens {
		if t.RefreshHash == hash {
			return t
		}
	}
	return nil
}

func (f *fakeStore) FindRefresh(_ context.Context, hash string) (core.Grant, core.TokenPair, error) {
	done, err := f.enter("FindRefresh")
	defer done()
	if err != nil {
		return core.Grant{}, core.TokenPair{}, err
	}
	t := f.findRefresh(hash)
	if t == nil {
		return core.Grant{}, core.TokenPair{}, core.ErrNotFound
	}
	return f.grants[t.GrantID], *t, nil
}

func (f *fakeStore) RotateRefresh(_ context.Context, hash, clientID string, next core.TokenPair, now time.Time) error {
	done, err := f.enter("RotateRefresh")
	defer done()
	if err != nil {
		return err
	}
	t := f.findRefresh(hash)
	if t == nil || f.grants[t.GrantID].ClientID != clientID {
		return core.ErrNotFound
	}
	if !f.grants[t.GrantID].RevokedAt.IsZero() {
		return core.ErrRevoked
	}
	if t.JustRotated(now) {
		return core.ErrJustRotated
	}
	if !t.RotatedAt.IsZero() {
		f.revokeLocked(t.GrantID, core.RevokedRefreshReused, now)
		return core.ErrReused
	}
	if !now.Before(t.RefreshExpiresAt) {
		return core.ErrExpired
	}
	if next.GrantID != t.GrantID {
		return errors.New("grant berbeda")
	}
	t.RotatedAt = now
	f.tokens = append(f.tokens, &next)
	return nil
}

func (f *fakeStore) FindAccess(_ context.Context, hash string, now time.Time) (core.Grant, error) {
	done, err := f.enter("FindAccess")
	defer done()
	if err != nil {
		return core.Grant{}, err
	}
	for _, t := range f.tokens {
		g := f.grants[t.GrantID]
		if t.AccessHash == hash && t.RotatedAt.IsZero() && now.Before(t.AccessExpiresAt) && g.RevokedAt.IsZero() {
			return g, nil
		}
	}
	return core.Grant{}, core.ErrNotFound
}

func (f *fakeStore) RevokeToken(_ context.Context, hash, clientID string, now time.Time) error {
	done, err := f.enter("RevokeToken")
	defer done()
	if err != nil {
		return err
	}
	for _, t := range f.tokens {
		if (t.AccessHash == hash || t.RefreshHash == hash) && f.grants[t.GrantID].ClientID == clientID {
			f.revokeLocked(t.GrantID, core.RevokedByClient, now)
		}
	}
	return nil
}

func (f *fakeStore) RevokeGrant(ctx context.Context, id, reason string, now time.Time) error {
	done, err := f.enter("RevokeGrant")
	defer done()
	if err = errors.Join(err, ctx.Err()); err != nil {
		return err
	}
	f.revokeLocked(id, reason, now)
	return nil
}

func (f *fakeStore) TouchGrant(_ context.Context, id string, at time.Time) error {
	done, err := f.enter("TouchGrant")
	defer done()
	if err == nil {
		g := f.grants[id]
		g.LastUsedAt = at
		f.grants[id] = g
	}
	return err
}

// fakeSecrets mengingat semua nilai yang dibuat supaya log bisa diperiksa.
type fakeSecrets struct {
	mu   sync.Mutex
	made []string
	err  error
}

func (f *fakeSecrets) Generate(prefix string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	v := prefix + hex.EncodeToString(b)
	f.made = append(f.made, v)
	return v, nil
}

func (*fakeSecrets) Hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
func (f *fakeSecrets) Matches(s, hash string) bool { return hash != "" && f.Hash(s) == hash }
func (*fakeSecrets) ValidChallenge(c string) bool  { return len(c) == 43 }
func (*fakeSecrets) ValidVerifier(v string) bool   { return len(v) >= 43 && len(v) <= 128 }
func (*fakeSecrets) VerifyPKCE(v, c string) bool   { return challenge(v) == c }

func challenge(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type fakePolicy struct {
	core.Policy // redirect tidak dipakai paket ini
	cfg         core.Config
}

func (p fakePolicy) ResolveScope(s string) (string, bool) {
	return p.cfg.Scope, s == "" || s == p.cfg.Scope || s == "offline_access"
}
func (p fakePolicy) ResolveResource(s string) (string, bool) {
	return p.cfg.ResourceURL(), s == "" || s == p.cfg.ResourceURL()
}

// fakeAuth menerima klien "klien-a" dan "klien-b" dari PostForm.
type fakeAuth struct{ err error }

func (f *fakeAuth) AuthenticateClient(r *http.Request) (core.Client, error) {
	if f.err != nil {
		return core.Client{}, f.err
	}
	id := r.PostForm.Get("client_id")
	if id != "klien-a" && id != "klien-b" {
		return core.Client{}, core.ErrInvalidClient()
	}
	return core.Client{ID: id}, nil
}

type fakeUsers struct {
	core.UserAuthenticator // hanya CheckUser yang boleh dipanggil
	version                string
	err                    error
}

func (f *fakeUsers) CheckUser(_ context.Context, id, version string) error {
	if f.err != nil {
		return f.err
	}
	if id != "admin" || version != f.version {
		return core.ErrUserInvalid
	}
	return nil
}

type fakeLimiter struct {
	blocked bool
	keys    []string
}

func (f *fakeLimiter) Allow(b core.Bucket, key string) (bool, time.Duration) {
	f.keys = append(f.keys, string(b)+"|"+key)
	return !f.blocked, 1500 * time.Millisecond
}
func (*fakeLimiter) Reset(core.Bucket, string) { panic("tidak dipakai paket ini") }

type fakeIP struct{}

func (fakeIP) ClientIP(*http.Request) string { return "203.0.113.7" }

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// ---- Perangkat tes ----

const (
	redirect = "https://chatgpt.com/connector/cb"
	verifier = "verifier-0123456789-0123456789-0123456789-abc"
	secretPw = "client-secret-yang-tidak-boleh-bocor"
)

type env struct {
	t       *testing.T
	now     time.Time
	store   *fakeStore
	secrets *fakeSecrets
	auth    *fakeAuth
	users   *fakeUsers
	limiter *fakeLimiter
	log     *safeBuffer
	deps    Deps
	svc     *Service
}

// newEnv merangkai layanan. Di akhir setiap tes, log diperiksa bersih dari
// semua rahasia yang pernah dipakai.
func newEnv(t *testing.T) *env {
	cfg := core.Config{
		Issuer: "https://leads.example.com", Scope: core.DefaultScope, AuthCodeTTL: core.DefaultAuthCodeTTL,
		AccessTokenTTL: time.Hour, RefreshTokenTTL: 30 * 24 * time.Hour,
	}
	e := &env{
		t: t, now: time.Unix(1_800_000_000, 0),
		store: &fakeStore{
			grants: map[string]core.Grant{}, codes: map[string]*fakeCode{}, touched: map[string]time.Time{},
			fail: map[string]error{}, before: map[string]func(){},
		},
		secrets: &fakeSecrets{}, auth: &fakeAuth{}, users: &fakeUsers{version: "v1"}, limiter: &fakeLimiter{}, log: &safeBuffer{},
	}
	e.deps = Deps{
		Config: cfg, Clients: e.store, Grants: e.store, ClientAuth: e.auth, Secrets: e.secrets, Policy: fakePolicy{cfg: cfg},
		Users: e.users, Limiter: e.limiter, ClientIP: fakeIP{},
		Log: slog.New(slog.NewTextHandler(e.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now: func() time.Time { return e.now },
	}
	e.svc = New(e.deps)
	t.Cleanup(func() {
		out := e.log.String()
		for _, s := range append(slices.Clone(e.secrets.made), verifier, challenge(verifier), secretPw) {
			if strings.Contains(out, s) || strings.Contains(out, e.secrets.Hash(s)) {
				t.Errorf("log memuat rahasia: %s", out)
			}
		}
	})
	return e
}

// code membuat grant "g1" milik klien-a beserta kode otorisasinya.
func (e *env) code() string {
	c, _ := e.secrets.Generate(core.PrefixCode)
	e.store.grants["g1"] = core.Grant{
		ID: "g1", ClientID: "klien-a", UserID: "admin", UserVersion: "v1", Scope: "leads",
		Resource: e.deps.Config.ResourceURL(), CreatedAt: e.now,
	}
	e.store.codes[e.secrets.Hash(c)] = &fakeCode{AuthCode: core.AuthCode{
		Hash: e.secrets.Hash(c), GrantID: "g1", RedirectURI: redirect, CodeChallenge: challenge(verifier),
		CreatedAt: e.now, ExpiresAt: e.now.Add(5 * time.Minute),
	}}
	return c
}

func codeForm(code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "client_id": {"klien-a"}, "client_secret": {secretPw},
		"code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect},
	}
}

func refreshForm(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "client_id": {"klien-a"}, "client_secret": {secretPw}, "refresh_token": {token}}
}

// with menyalin form dengan satu nilai diganti; "" menghapusnya.
func with(f url.Values, key, value string) url.Values {
	out := url.Values{}
	for k, v := range f {
		out[k] = v
	}
	out.Del(key)
	if value != "" {
		out.Set(key, value)
	}
	return out
}

func post(h http.Handler, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/x", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func (e *env) token(form url.Values) *httptest.ResponseRecorder {
	return post(e.svc.TokenHandler(), form)
}

// issue menukar kode baru dan mengembalikan pasangan token pertama.
func (e *env) issue() tokenResponse {
	e.t.Helper()
	return e.okToken(codeForm(e.code()))
}

func (e *env) okToken(form url.Values) tokenResponse {
	e.t.Helper()
	w := e.token(form)
	var out tokenResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != 200 || err != nil {
		e.t.Fatalf("token: %d %s", w.Code, w.Body)
	}
	return out
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("bukan JSON: %s", w.Body)
	}
	if w.Code != status || body["error"] != code {
		t.Fatalf("dapat %d %v, mau %d %s", w.Code, body, status, code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("jawaban error harus no-store")
	}
	if strings.Contains(w.Body.String(), "rahasia") || strings.Contains(w.Body.String(), "disk") {
		t.Errorf("rincian internal bocor: %s", w.Body)
	}
	for _, c := range body["error_description"] {
		if c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			t.Errorf("error_description memuat karakter terlarang: %q", body["error_description"])
		}
	}
}

func (e *env) wantRevoked(reason string) {
	e.t.Helper()
	if got := e.store.grants["g1"].RevokedReason; got != reason {
		e.t.Errorf("alasan pencabutan = %q, mau %q", got, reason)
	}
}

// ---- Alur utama ----

func TestAlurLengkap(t *testing.T) {
	e := newEnv(t)
	w := e.token(codeForm(e.code()))
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	access, _ := body["access_token"].(string)
	refresh, _ := body["refresh_token"].(string)
	if len(body) != 5 || !strings.HasPrefix(access, core.PrefixAccess) || !strings.HasPrefix(refresh, core.PrefixRefresh) ||
		body["token_type"] != "Bearer" || body["expires_in"] != 3600.0 || body["scope"] != "leads" {
		t.Fatalf("isi jawaban salah: %v", body)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Pragma") != "no-cache" {
		t.Error("jawaban token harus no-store")
	}
	if len(e.limiter.keys) != 1 || e.limiter.keys[0] != "token|203.0.113.7" {
		t.Errorf("kunci batas laju: %v", e.limiter.keys)
	}
	if !e.store.touched["klien-a"].Equal(e.now) {
		t.Error("pemakaian klien tidak dicatat")
	}
	saved := *e.store.tokens[0]
	want := core.TokenPair{
		GrantID: "g1", AccessHash: e.secrets.Hash(access), RefreshHash: e.secrets.Hash(refresh), CreatedAt: e.now,
		AccessExpiresAt: e.now.Add(time.Hour), RefreshExpiresAt: e.now.Add(30 * 24 * time.Hour),
	}
	if saved != want {
		t.Errorf("tersimpan %+v, mau %+v", saved, want)
	}

	// Refresh: token lama mati, masa berlaku dihitung ulang.
	e.now = e.now.Add(10 * 24 * time.Hour)
	next := e.okToken(refreshForm(refresh))
	if next.AccessToken == access || next.RefreshToken == refresh || next.Scope != "leads" || next.TokenType != "Bearer" || next.ExpiresIn != 3600 {
		t.Errorf("refresh: %+v", next)
	}
	if got := e.store.tokens[1].RefreshExpiresAt; !got.Equal(e.now.Add(30 * 24 * time.Hour)) {
		t.Errorf("masa berlaku refresh = %v", got)
	}
	if !e.store.touched["klien-a"].Equal(e.now) {
		t.Error("pemakaian klien saat refresh tidak dicatat")
	}
	if _, err := e.svc.VerifyAccess(t.Context(), access); !errors.Is(err, core.ErrInvalidToken) {
		t.Errorf("access token lama: %v", err)
	}
	if p, err := e.svc.VerifyAccess(t.Context(), next.AccessToken); err != nil || p.GrantID != "g1" {
		t.Errorf("access token baru: %+v %v", p, err)
	}

	// Revoke mematikan semuanya.
	if w := post(e.svc.RevokeHandler(), url.Values{"client_id": {"klien-a"}, "token": {next.RefreshToken}}); w.Code != 200 {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if _, err := e.svc.VerifyAccess(t.Context(), next.AccessToken); !errors.Is(err, core.ErrInvalidToken) {
		t.Errorf("setelah revoke: %v", err)
	}
	wantError(t, e.token(refreshForm(next.RefreshToken)), 400, "invalid_grant")
	e.wantRevoked(core.RevokedByClient)
}

// ---- Bagian bersama kedua endpoint ----

func TestPemeriksaanAwal(t *testing.T) {
	e := newEnv(t)
	for name, h := range map[string]http.Handler{"token": e.svc.TokenHandler(), "revoke": e.svc.RevokeHandler()} {
		t.Run(name, func(t *testing.T) {
			send := func(target, contentType, body string) *httptest.ResponseRecorder {
				r := httptest.NewRequest("POST", target, strings.NewReader(body))
				if contentType != "" {
					r.Header.Set("Content-Type", contentType)
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				return w
			}
			const form = "application/x-www-form-urlencoded"

			for _, m := range []string{"GET", "HEAD", "PUT", "DELETE", "OPTIONS"} {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(m, "/x", nil))
				if w.Code != 405 || w.Header().Get("Allow") != "POST" {
					t.Errorf("%s: %d %v", m, w.Code, w.Header())
				}
			}
			for label, c := range map[string][2]string{
				"tanpa content-type":  {"", "client_id=klien-a"},
				"json":                {"application/json", "{}"},
				"multipart":           {"multipart/form-data; boundary=x", "--x--"},
				"form rusak":          {form, "client_id=%zz"},
				"parameter dobel":     {form, "client_id=klien-a&client_id=klien-a"},
				"dobel tidak dikenal": {form, "client_id=klien-a&x=1&x=2"},
				"terlalu besar":       {form, "client_id=klien-a&x=" + strings.Repeat("a", maxFormBytes)},
			} {
				t.Run(label, func(t *testing.T) { wantError(t, send("/x", c[0], c[1]), 400, "invalid_request") })
			}

			// Query tidak pernah dibaca, termasuk yang rusak.
			wantError(t, send("/x?client_id=klien-a", form, "a=b"), 401, "invalid_client")
			wantError(t, send("/x?client_id=lain&%zz", form+"; charset=utf-8", "client_id=klien-a"), 400, "invalid_request")

			w := send("/x", form, "client_id=asing")
			wantError(t, w, 401, "invalid_client")
			if !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Basic ") {
				t.Error("401 harus membawa tantangan Basic")
			}

			e.auth.err = errStore
			wantError(t, send("/x", form, "client_id=klien-a"), 500, "server_error")
			e.auth.err = nil

			// Batas laju diperiksa sebelum badan dibaca.
			e.limiter.blocked = true
			w = send("/x", "", "")
			wantError(t, w, 429, "temporarily_unavailable")
			if w.Header().Get("Retry-After") != "2" {
				t.Errorf("Retry-After = %q", w.Header().Get("Retry-After"))
			}
			e.limiter.blocked = false
		})
	}
	if len(e.store.calls) != 0 {
		t.Errorf("store tidak boleh tersentuh: %v", e.store.calls)
	}
	if !strings.Contains(e.log.String(), "disk rusak") {
		t.Error("penyebab gangguan internal harus masuk log")
	}
}

func TestGrantType(t *testing.T) {
	e := newEnv(t)
	wantError(t, e.token(with(codeForm("x"), "grant_type", "")), 400, "invalid_request")
	for _, g := range []string{"password", "client_credentials", "Authorization_Code"} {
		wantError(t, e.token(with(codeForm("x"), "grant_type", g)), 400, "unsupported_grant_type")
	}
}

// ---- Tukar kode ----

func TestTukarKodeDitolak(t *testing.T) {
	other := strings.Repeat("z", 43)
	for _, c := range []struct {
		name     string
		change   func(e *env, f url.Values) url.Values
		code     string
		consumed bool // kode hangus walaupun ditolak
	}{
		{"code kosong", func(_ *env, f url.Values) url.Values { return with(f, "code", "") }, "invalid_request", false},
		{"code terlalu panjang", func(_ *env, f url.Values) url.Values { return with(f, "code", strings.Repeat("a", 201)) }, "invalid_request", false},
		{"verifier kosong", func(_ *env, f url.Values) url.Values { return with(f, "code_verifier", "") }, "invalid_request", false},
		{"verifier pendek", func(_ *env, f url.Values) url.Values { return with(f, "code_verifier", "abc") }, "invalid_request", false},
		{"redirect kosong", func(_ *env, f url.Values) url.Values { return with(f, "redirect_uri", "") }, "invalid_request", false},
		{"kode salah", func(_ *env, f url.Values) url.Values { return with(f, "code", "wl_code_salah") }, "invalid_grant", false},
		{"klien lain", func(_ *env, f url.Values) url.Values { return with(f, "client_id", "klien-b") }, "invalid_grant", false},
		{"kedaluwarsa", func(e *env, f url.Values) url.Values { e.now = e.now.Add(5 * time.Minute); return f }, "invalid_grant", true},
		{"redirect lain", func(_ *env, f url.Values) url.Values { return with(f, "redirect_uri", redirect+"/") }, "invalid_grant", true},
		{"PKCE salah", func(_ *env, f url.Values) url.Values { return with(f, "code_verifier", other) }, "invalid_grant", true},
		{"resource lain", func(_ *env, f url.Values) url.Values { return with(f, "resource", "https://lain.example/mcp") }, "invalid_target", true},
		{"grant dicabut", func(e *env, f url.Values) url.Values {
			e.store.revokeLocked("g1", core.RevokedByClient, e.now)
			return f
		}, "invalid_grant", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			code := e.code()
			wantError(t, e.token(c.change(e, codeForm(code))), 400, c.code)
			if len(e.store.tokens) != 0 || len(e.store.touched) != 0 {
				t.Error("tidak boleh ada token atau pencatatan klien")
			}
			if got := e.store.codes[e.secrets.Hash(code)].used; got != c.consumed {
				t.Errorf("kode terpakai = %v, mau %v", got, c.consumed)
			}
		})
	}
}

func TestTukarKodeDenganResourceDanSebelumKedaluwarsa(t *testing.T) {
	e := newEnv(t)
	f := with(codeForm(e.code()), "resource", e.deps.Config.ResourceURL())
	e.now = e.now.Add(5*time.Minute - time.Second)
	e.okToken(f)
}

func TestKodeDipakaiUlangMencabutGrant(t *testing.T) {
	e := newEnv(t)
	code := e.code()
	first := e.okToken(codeForm(code))
	wantError(t, e.token(codeForm(code)), 400, "invalid_grant")
	e.wantRevoked(core.RevokedCodeReused)
	if _, err := e.svc.VerifyAccess(t.Context(), first.AccessToken); !errors.Is(err, core.ErrInvalidToken) {
		t.Errorf("token dari kode yang dipakai ulang masih berlaku: %v", err)
	}
	wantError(t, e.token(refreshForm(first.RefreshToken)), 400, "invalid_grant")
}

// Kode dipakai ulang di antara ConsumeCode dan CreateTokens permintaan pertama.
func TestTukarKodeBalapan(t *testing.T) {
	e := newEnv(t)
	code := e.code()
	e.store.before["CreateTokens"] = func() { e.store.revokeLocked("g1", core.RevokedCodeReused, e.now) }
	wantError(t, e.token(codeForm(code)), 400, "invalid_grant")

	e = newEnv(t)
	code = e.code()
	e.store.fail["CreateTokens"] = core.ErrNotFound
	wantError(t, e.token(codeForm(code)), 400, "invalid_grant")
}

func TestTukarKodeBersamaan(t *testing.T) {
	e := newEnv(t)
	e.deps.Limiter = nopLimiter{}
	e.svc = New(e.deps)
	form := codeForm(e.code())
	if n := parallel(func() int { return e.token(form).Code }); n > 1 {
		t.Errorf("%d penukaran berhasil", n)
	}
	e.wantRevoked(core.RevokedCodeReused)
}

type nopLimiter struct{ core.RateLimiter }

func (nopLimiter) Allow(core.Bucket, string) (bool, time.Duration) { return true, 0 }

// parallel menjalankan do di 20 goroutine dan menghitung jawaban 200.
func parallel(do func() int) (ok int) {
	var wg sync.WaitGroup
	codes := make([]int, 20)
	for i := range codes {
		wg.Go(func() { codes[i] = do() })
	}
	wg.Wait()
	for _, c := range codes {
		if c == 200 {
			ok++
		}
	}
	return ok
}

// ---- Refresh ----

func TestRefreshDitolak(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(e *env, f url.Values) url.Values
		code   string
	}{
		{"kosong", func(_ *env, f url.Values) url.Values { return with(f, "refresh_token", "") }, "invalid_request"},
		{"terlalu panjang", func(_ *env, f url.Values) url.Values { return with(f, "refresh_token", strings.Repeat("a", 201)) }, "invalid_request"},
		{"tidak dikenal", func(_ *env, f url.Values) url.Values { return with(f, "refresh_token", "wl_rt_salah") }, "invalid_grant"},
		{"klien lain", func(_ *env, f url.Values) url.Values { return with(f, "client_id", "klien-b") }, "invalid_grant"},
		{"kedaluwarsa", func(e *env, f url.Values) url.Values { e.now = e.now.Add(30 * 24 * time.Hour); return f }, "invalid_grant"},
		{"scope lain", func(_ *env, f url.Values) url.Values { return with(f, "scope", "leads admin") }, "invalid_scope"},
		{"resource lain", func(_ *env, f url.Values) url.Values { return with(f, "resource", "https://lain.example/mcp") }, "invalid_target"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			start := e.now
			tok := e.issue()
			wantError(t, e.token(c.change(e, refreshForm(tok.RefreshToken))), 400, c.code)
			e.wantRevoked("")
			// Penolakan tidak menghanguskan refresh token.
			e.now = start
			e.okToken(refreshForm(tok.RefreshToken))
		})
	}
}

func TestRefreshDenganScopeDanResourceYangSama(t *testing.T) {
	e := newEnv(t)
	f := with(refreshForm(e.issue().RefreshToken), "resource", e.deps.Config.ResourceURL())
	tok := e.okToken(with(f, "scope", "leads"))
	e.okToken(with(refreshForm(tok.RefreshToken), "scope", "offline_access"))
}

func TestRefreshDipakaiUlangMencabutGrant(t *testing.T) {
	for _, late := range []bool{false, true} { // juga setelah token lama kedaluwarsa
		e := newEnv(t)
		old := e.issue()
		next := e.okToken(refreshForm(old.RefreshToken))
		// Klien lain tidak bisa memicu pencabutan.
		wantError(t, e.token(with(refreshForm(old.RefreshToken), "client_id", "klien-b")), 400, "invalid_grant")
		e.wantRevoked("")
		// Refresh ganda yang hampir bersamaan ditolak, tetapi sambungan tetap hidup.
		wantError(t, e.token(refreshForm(old.RefreshToken)), 400, "invalid_grant")
		e.wantRevoked("")
		if _, err := e.svc.VerifyAccess(t.Context(), next.AccessToken); err != nil {
			t.Errorf("sambungan putus karena refresh ganda: %v", err)
		}
		e.now = e.now.Add(core.RefreshReuseGrace)
		if late {
			e.now = e.now.Add(31 * 24 * time.Hour)
		}
		wantError(t, e.token(refreshForm(old.RefreshToken)), 400, "invalid_grant")
		e.wantRevoked(core.RevokedRefreshReused)
		wantError(t, e.token(refreshForm(next.RefreshToken)), 400, "invalid_grant")
		if _, err := e.svc.VerifyAccess(t.Context(), next.AccessToken); !errors.Is(err, core.ErrInvalidToken) {
			t.Errorf("token turunan masih berlaku: %v", err)
		}
	}
}

func TestKodeDipakaiUlangKoneksiTerputus(t *testing.T) {
	e := newEnv(t)
	code := e.code()
	e.okToken(codeForm(code))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequest("POST", "/x", strings.NewReader(codeForm(code).Encode())).WithContext(ctx)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.svc.TokenHandler().ServeHTTP(httptest.NewRecorder(), r)
	e.wantRevoked(core.RevokedCodeReused)
}

// Pencabutan tetap terjadi walaupun klien sudah memutus koneksi.
func TestRefreshDipakaiUlangKoneksiTerputus(t *testing.T) {
	e := newEnv(t)
	old := e.issue()
	e.okToken(refreshForm(old.RefreshToken))
	e.now = e.now.Add(core.RefreshReuseGrace)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequest("POST", "/x", strings.NewReader(refreshForm(old.RefreshToken).Encode())).WithContext(ctx)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.svc.TokenHandler().ServeHTTP(httptest.NewRecorder(), r)
	e.wantRevoked(core.RevokedRefreshReused)
}

// Keadaan berubah di antara FindRefresh dan RotateRefresh.
func TestRefreshBalapan(t *testing.T) {
	for name, err := range map[string]error{
		"dipakai ulang": core.ErrReused, "dicabut": core.ErrRevoked, "kedaluwarsa": core.ErrExpired, "hilang": core.ErrNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			tok := e.issue()
			e.store.fail["RotateRefresh"] = err
			wantError(t, e.token(refreshForm(tok.RefreshToken)), 400, "invalid_grant")
		})
	}
}

func TestRefreshBersamaan(t *testing.T) {
	e := newEnv(t)
	tok := e.issue()
	e.deps.Limiter = nopLimiter{}
	e.svc = New(e.deps)
	if n := parallel(func() int { return e.token(refreshForm(tok.RefreshToken)).Code }); n != 1 {
		t.Errorf("%d refresh berhasil, mau 1", n)
	}
	e.wantRevoked("")
}

// ---- Akun, issuer, dan gangguan ----

func TestAkunBerubah(t *testing.T) {
	t.Run("tukar kode", func(t *testing.T) {
		e := newEnv(t)
		code := e.code()
		e.users.version = "v2"
		wantError(t, e.token(codeForm(code)), 400, "invalid_grant")
		e.wantRevoked(core.RevokedUserInvalid)
	})
	t.Run("refresh", func(t *testing.T) {
		e := newEnv(t)
		tok := e.issue()
		e.users.version = "v2"
		wantError(t, e.token(refreshForm(tok.RefreshToken)), 400, "invalid_grant")
		e.wantRevoked(core.RevokedUserInvalid)
		// Password lama dikembalikan: sambungan tetap mati.
		e.users.version = "v1"
		wantError(t, e.token(refreshForm(tok.RefreshToken)), 400, "invalid_grant")
	})
	t.Run("pencabutan gagal tetap ditolak", func(t *testing.T) {
		e := newEnv(t)
		tok := e.issue()
		e.users.version = "v2"
		e.store.fail["RevokeGrant"] = errStore
		wantError(t, e.token(refreshForm(tok.RefreshToken)), 400, "invalid_grant")
		if !strings.Contains(e.log.String(), "gagal mencabut grant") {
			t.Error("kegagalan harus dicatat")
		}
	})
}

func TestIssuerBerubah(t *testing.T) {
	e := newEnv(t)
	tok := e.issue()
	e.deps.Config.Issuer = "https://baru.example.com"
	e.deps.Policy = fakePolicy{cfg: e.deps.Config}
	e.svc = New(e.deps)
	wantError(t, e.token(refreshForm(tok.RefreshToken)), 400, "invalid_grant")
	e.wantRevoked("")

	e = newEnv(t)
	code := e.code()
	e.deps.Config.Issuer = "https://baru.example.com"
	e.deps.Policy = fakePolicy{cfg: e.deps.Config}
	e.svc = New(e.deps)
	wantError(t, e.token(codeForm(code)), 400, "invalid_grant")
	if len(e.store.tokens) != 0 {
		t.Error("token terbit untuk issuer lama")
	}
}

func TestGangguanInternal(t *testing.T) {
	for _, m := range []string{"ConsumeCode", "CreateTokens", "CheckUser", "Generate"} {
		t.Run("tukar kode "+m, func(t *testing.T) {
			e := newEnv(t)
			code := e.code()
			e.breakAt(m)
			wantError(t, e.token(codeForm(code)), 500, "server_error")
			e.wantInternalLog()
		})
	}
	for _, m := range []string{"FindRefresh", "RotateRefresh", "CheckUser", "Generate"} {
		t.Run("refresh "+m, func(t *testing.T) {
			e := newEnv(t)
			tok := e.issue()
			e.breakAt(m)
			wantError(t, e.token(refreshForm(tok.RefreshToken)), 500, "server_error")
			e.wantInternalLog()
		})
	}
	t.Run("gagal mencabut refresh yang dipakai ulang", func(t *testing.T) {
		e := newEnv(t)
		tok := e.issue()
		e.okToken(refreshForm(tok.RefreshToken))
		e.now = e.now.Add(core.RefreshReuseGrace)
		e.breakAt("RevokeGrant")
		wantError(t, e.token(refreshForm(tok.RefreshToken)), 500, "server_error")
	})
	t.Run("TouchClient tidak membatalkan token", func(t *testing.T) {
		e := newEnv(t)
		e.breakAt("TouchClient")
		e.okToken(refreshForm(e.issue().RefreshToken))
	})
}

// breakAt memaksa satu ketergantungan gagal.
func (e *env) breakAt(m string) {
	switch m {
	case "CheckUser":
		e.users.err = errStore
	case "Generate":
		e.secrets.err = errStore
	default:
		e.store.fail[m] = errStore
	}
}

// wantInternalLog: penyebab masuk log dan grant tidak ikut dicabut.
func (e *env) wantInternalLog() {
	e.t.Helper()
	if !strings.Contains(e.log.String(), "disk rusak") {
		e.t.Error("penyebab gangguan harus masuk log")
	}
	e.wantRevoked("")
}
