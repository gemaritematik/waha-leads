package authorize

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const (
	issuer    = "https://leads.example.com"
	callback  = "https://chatgpt.com/connector/oauth/abc"
	challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	loginName = "pemilik-rahasia"
	loginPass = "sandi-rahasia"
)

var errBoom = errors.New("disk penuh")

// ---- Tiruan ----

// fake mengimplementasikan semua ketergantungan dan mencatat pemanggilannya.
type fake struct {
	clients map[string]core.Client
	denied  map[string]bool // redirect_uri yang ditolak kebijakan
	blocked map[core.Bucket]time.Duration
	calls   []string

	clientErr, genErr, authErr, grantErr, issueErr, verifyErr error

	issued  int
	pages   []core.AuthorizePage
	errMsgs []string
	grants  []core.Grant
	codes   []core.AuthCode
}

func (f *fake) GetClient(_ context.Context, id string) (core.Client, error) {
	if f.clientErr != nil {
		return core.Client{}, f.clientErr
	}
	c, ok := f.clients[id]
	if !ok {
		return c, core.ErrNotFound
	}
	return c, nil
}
func (f *fake) CreateClient(context.Context, core.Client, int, time.Time) error {
	panic("tidak dipakai")
}
func (f *fake) TouchClient(context.Context, string, time.Time) error { panic("tidak dipakai") }

type fakeGrants struct {
	core.GrantStore // method lain sengaja panik
	f               *fake
}

func (g fakeGrants) CreateGrant(_ context.Context, gr core.Grant, c core.AuthCode) error {
	if g.f.grantErr != nil {
		return g.f.grantErr
	}
	g.f.grants = append(g.f.grants, gr)
	g.f.codes = append(g.f.codes, c)
	return nil
}

type fakeSecrets struct {
	core.Secrets
	f *fake
}

func (s fakeSecrets) Generate(prefix string) (string, error) { return prefix + "acak", s.f.genErr }
func (s fakeSecrets) Hash(v string) string                   { return "hash(" + v + ")" }
func (s fakeSecrets) ValidChallenge(c string) bool           { return len(c) == 43 }

func (f *fake) AllowsRedirect(uri string) bool { return !f.denied[uri] }
func (f *fake) RedirectOrigin(uri string) (string, string, bool) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", "", false
	}
	return u.Scheme + "://" + u.Host, u.Host, true
}
func (f *fake) ResolveScope(s string) (string, bool) { return "leads", s == "" || s == "leads" }
func (f *fake) ResolveResource(s string) (string, bool) {
	return issuer + core.PathMCP, s == "" || s == issuer+core.PathMCP
}

func (f *fake) Authenticate(_ context.Context, u, p string) (core.User, error) {
	f.calls = append(f.calls, "auth")
	if f.authErr != nil {
		return core.User{}, f.authErr
	}
	if u != loginName || p != loginPass {
		return core.User{}, core.ErrInvalidCredentials
	}
	return core.User{ID: "admin", Name: u, Version: "v7"}, nil
}
func (f *fake) CheckUser(context.Context, string, string) error { panic("tidak dipakai") }

func (f *fake) Authorize(w http.ResponseWriter, status int, p core.AuthorizePage) {
	f.pages = append(f.pages, p)
	w.WriteHeader(status)
}
func (f *fake) Error(w http.ResponseWriter, status int, msg string) {
	f.errMsgs = append(f.errMsgs, msg)
	w.WriteHeader(status)
}

func (f *fake) Issue(w http.ResponseWriter, _ *http.Request, binding string) (string, error) {
	f.issued++
	http.SetCookie(w, &http.Cookie{Name: "csrf", Value: "x"})
	return "csrf:" + binding, f.issueErr
}
func (f *fake) Verify(r *http.Request, binding string) error {
	if f.verifyErr != nil {
		return f.verifyErr
	}
	if r.PostForm.Get(core.FieldCSRF) != "csrf:"+binding {
		return core.ErrInvalidCSRF
	}
	return nil
}

func (f *fake) Allow(b core.Bucket, key string) (bool, time.Duration) {
	f.calls = append(f.calls, fmt.Sprintf("allow %s %q", b, key))
	d, blocked := f.blocked[b]
	return !blocked, d
}
func (f *fake) Reset(b core.Bucket, key string) {
	f.calls = append(f.calls, fmt.Sprintf("reset %s %q", b, key))
}
func (f *fake) ClientIP(*http.Request) string { return "203.0.113.9" }

// ---- Alat bantu ----

type env struct {
	*fake
	t   *testing.T
	h   http.Handler
	log bytes.Buffer
	now time.Time
}

func newEnv(t *testing.T) *env {
	f := &fake{
		clients: map[string]core.Client{
			"satu": {ID: "satu", Name: "ChatGPT", RedirectURIs: []string{callback}},
			"dua":  {ID: "dua", RedirectURIs: []string{callback, "https://chatgpt.com/lain?a=1%20b&c"}},
			"nol":  {ID: "nol"},
		},
		denied:  map[string]bool{},
		blocked: map[core.Bucket]time.Duration{},
	}
	e := &env{fake: f, t: t, now: time.Unix(1_800_000_000, 0)}
	e.h = New(Deps{
		Config:  core.Config{Issuer: issuer, Scope: "leads", AuthCodeTTL: 5 * time.Minute},
		Clients: f, Grants: fakeGrants{f: f}, Secrets: fakeSecrets{f: f}, Policy: f, Users: f,
		Pages: f, CSRF: f, Limiter: f, ClientIP: f,
		Log: slog.New(slog.NewTextHandler(&e.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now: func() time.Time { return e.now },
	})
	return e
}

// params adalah permintaan yang sah.
func params() url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {"satu"}, "redirect_uri": {callback},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"state": {"st-rahasia"}, "scope": {"leads"}, "resource": {issuer + core.PathMCP},
	}
}

// form adalah params ditambah isian form yang benar untuk params itu.
func form() url.Values {
	v := params()
	v.Set(core.FieldCSRF, "csrf:"+core.AuthorizationRequest{
		Client: core.Client{ID: "satu"}, RedirectURI: callback, State: v.Get("state"),
		CodeChallenge: challenge, Scope: "leads", Resource: issuer + core.PathMCP,
	}.Binding())
	v.Set(core.FieldUsername, loginName)
	v.Set(core.FieldPassword, loginPass)
	v.Set(core.FieldDecision, core.DecisionApprove)
	return v
}

func (e *env) send(method, query, body, contentType string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(method, core.PathAuthorize+"?"+query, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}
func (e *env) get(v url.Values) *httptest.ResponseRecorder { return e.send("GET", v.Encode(), "", "") }
func (e *env) post(v url.Values) *httptest.ResponseRecorder {
	return e.send("POST", "", v.Encode(), "application/x-www-form-urlencoded")
}

// wantErrorPage: halaman error, tanpa redirect, form, maupun grant.
func (e *env) wantErrorPage(w *httptest.ResponseRecorder, status int) {
	e.t.Helper()
	if w.Code != status || len(e.errMsgs) != 1 || len(e.pages) != 0 {
		e.t.Errorf("status %d, error %q, halaman %d; mau halaman error %d", w.Code, e.errMsgs, len(e.pages), status)
	}
	if loc := w.Header().Get("Location"); loc != "" {
		e.t.Errorf("tidak boleh redirect, dapat %q", loc)
	}
	if len(e.grants) != 0 {
		e.t.Error("grant tidak boleh dibuat")
	}
}

// wantForm: halaman login tampil lagi dengan token baru, tanpa grant.
func (e *env) wantForm(w *httptest.ResponseRecorder, status int, message string) core.AuthorizePage {
	e.t.Helper()
	if w.Code != status || len(e.pages) != 1 || len(e.errMsgs) != 0 || w.Header().Get("Location") != "" {
		e.t.Fatalf("status %d, halaman %d, error %q, location %q", w.Code, len(e.pages), e.errMsgs, w.Header().Get("Location"))
	}
	p := e.pages[0]
	if p.Error != message || e.issued != 1 || p.CSRFToken != "csrf:"+p.Request.Binding() {
		e.t.Errorf("pesan %q, token diterbitkan %d kali (%q)", p.Error, e.issued, p.CSRFToken)
	}
	if len(e.grants) != 0 {
		e.t.Error("grant tidak boleh dibuat")
	}
	return p
}

// wantRedirect memeriksa header dan mengembalikan query tujuan.
func (e *env) wantRedirect(w *httptest.ResponseRecorder, prefix string) url.Values {
	e.t.Helper()
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, prefix) {
		e.t.Fatalf("status %d location %q", w.Code, loc)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Body.Len() != 0 {
		e.t.Errorf("header %v badan %q", w.Header(), w.Body)
	}
	u, err := url.Parse(loc)
	if err != nil {
		e.t.Fatal(err)
	}
	q := u.Query()
	if !slices.Equal(q["iss"], []string{issuer}) {
		e.t.Errorf("iss = %q", q["iss"])
	}
	return q
}

func (e *env) wantCleanLog() {
	e.t.Helper()
	for _, s := range []string{loginName, loginPass, "salah-ketik", core.PrefixCode, "st-rahasia", challenge, "csrf:"} {
		if strings.Contains(e.log.String(), s) {
			e.t.Errorf("log memuat %q: %s", s, &e.log)
		}
	}
}

// ---- Tes ----

func TestMethodLain(t *testing.T) {
	for _, m := range []string{"PUT", "DELETE", "PATCH", "OPTIONS"} {
		e := newEnv(t)
		w := e.send(m, params().Encode(), "", "")
		if w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD, POST" {
			t.Errorf("%s: %d %v", m, w.Code, w.Header())
		}
	}
}

func TestGetValid(t *testing.T) {
	for _, m := range []string{"GET", "HEAD"} {
		e := newEnv(t)
		p := e.wantForm(e.send(m, params().Encode(), "", ""), 200, "")
		want := core.AuthorizationRequest{
			Client: e.clients["satu"], RedirectURI: callback, RedirectOrigin: "https://chatgpt.com", RedirectHost: "chatgpt.com",
			State: "st-rahasia", CodeChallenge: challenge, Scope: "leads", Resource: issuer + core.PathMCP,
		}
		if !reflect.DeepEqual(p.Request, want) || p.Username != "" {
			t.Errorf("%s: %+v", m, p)
		}
		if len(e.calls) != 0 {
			t.Errorf("%s memanggil %v", m, e.calls)
		}
	}
}

func TestBadanPostSalah(t *testing.T) {
	const formType = "application/x-www-form-urlencoded"
	valid := form().Encode()
	pad := func(n int) string { return valid + "&x=" + strings.Repeat("a", n-len(valid)-3) }
	for name, c := range map[string]struct{ body, contentType string }{
		"terlalu besar":    {pad(maxFormBytes + 1), formType},
		"json":             {`{"client_id":"satu"}`, "application/json"},
		"multipart":        {valid, "multipart/form-data; boundary=x"},
		"tanpa tipe":       {valid, ""},
		"escape rusak":     {valid + "&x=%zz", formType},
		"tipe tidak jelas": {valid, "application/x-www-form-urlencoded/x"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.wantErrorPage(e.send("POST", "", c.body, c.contentType), 400)
		})
	}
	e := newEnv(t)
	e.wantRedirect(e.send("POST", "", pad(maxFormBytes), formType+"; charset=UTF-8"), callback)
}

func TestPostMengabaikanQuery(t *testing.T) {
	e := newEnv(t)
	e.wantErrorPage(e.send("POST", params().Encode(), "decision=approve", "application/x-www-form-urlencoded"), 400)

	// Parameter ganda di query juga tidak mengganggu badan yang sah.
	e = newEnv(t)
	e.wantRedirect(e.send("POST", "client_id=lain&state=lain", form().Encode(), "application/x-www-form-urlencoded"), callback)
	if e.grants[0].ClientID != "satu" {
		t.Errorf("klien %q", e.grants[0].ClientID)
	}
}

func TestPostBerhasil(t *testing.T) {
	e := newEnv(t)
	w := e.post(form())
	q := e.wantRedirect(w, callback+"?")
	want := url.Values{"code": {"wl_code_acak"}, "state": {"st-rahasia"}, "iss": {issuer}}
	if !reflect.DeepEqual(q, want) {
		t.Errorf("query %v", q)
	}
	if want := []core.Grant{{
		ID: "wl_grant_acak", ClientID: "satu", UserID: "admin", UserVersion: "v7", Scope: "leads",
		Resource: issuer + core.PathMCP, CreatedAt: e.now,
	}}; !reflect.DeepEqual(e.grants, want) {
		t.Errorf("grant %+v", e.grants)
	}
	if want := []core.AuthCode{{
		Hash: "hash(wl_code_acak)", GrantID: "wl_grant_acak", RedirectURI: callback, CodeChallenge: challenge,
		CreatedAt: e.now, ExpiresAt: e.now.Add(5 * time.Minute),
	}}; !reflect.DeepEqual(e.codes, want) {
		t.Errorf("kode %+v", e.codes)
	}
	if want := []string{`allow login "203.0.113.9"`, `allow login_global ""`, "auth", `reset login "203.0.113.9"`}; !slices.Equal(e.calls, want) {
		t.Errorf("urutan %q", e.calls)
	}
	if !strings.Contains(e.log.String(), "disetujui") || !strings.Contains(e.log.String(), "grant_id=wl_grant_acak") {
		t.Errorf("log %s", &e.log)
	}
	e.wantCleanLog()
}

func TestPostTanpaStateDanRedirectURI(t *testing.T) {
	e := newEnv(t)
	v := params()
	v.Del("state")
	v.Del("redirect_uri")
	p := e.wantForm(e.get(v), 200, "")
	// Kirim persis form yang ditampilkan, seperti browser.
	f := url.Values{core.FieldCSRF: {p.CSRFToken}, core.FieldUsername: {loginName}, core.FieldPassword: {loginPass}, core.FieldDecision: {"approve"}}
	for _, x := range p.Request.FormParams() {
		f.Add(x.Name, x.Value)
	}
	q := e.wantRedirect(e.post(f), callback)
	if q.Has("state") || q.Get("code") == "" || e.codes[0].RedirectURI != callback {
		t.Errorf("query %v kode %+v", q, e.codes)
	}
}

func TestPostCSRFSalah(t *testing.T) {
	for name, set := range map[string]func(url.Values){
		"token hilang":        func(v url.Values) { v.Del(core.FieldCSRF) },
		"state diubah":        func(v url.Values) { v.Set("state", "lain") },
		"challenge diubah":    func(v url.Values) { v.Set("code_challenge", strings.Repeat("A", 43)) },
		"klien diubah":        func(v url.Values) { v.Set("client_id", "dua") },
		"tolak tanpa token":   func(v url.Values) { v.Del(core.FieldCSRF); v.Set(core.FieldDecision, "deny") },
		"keputusan tak jelas": func(v url.Values) { v.Del(core.FieldCSRF); v.Del(core.FieldDecision) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			v := form()
			set(v)
			p := e.wantForm(e.post(v), 403, "Formulir kedaluwarsa. Silakan ulangi.")
			if p.Username != "" || len(e.calls) != 0 {
				t.Errorf("username %q, panggilan %v", p.Username, e.calls)
			}
		})
	}
}

// Parameter tersembunyi yang diubah divalidasi ulang walaupun CSRF-nya sah.
func TestPostParameterDiubah(t *testing.T) {
	e := newEnv(t)
	v := form()
	v.Set("redirect_uri", "https://evil.example/cb")
	e.wantErrorPage(e.post(v), 400)

	e = newEnv(t)
	v = form()
	v.Set("client_id", "asing")
	e.wantErrorPage(e.post(v), 400)

	for param, c := range map[string]struct{ value, code string }{
		"scope":                 {"admin", "invalid_scope"},
		"resource":              {"https://lain.example/mcp", "invalid_target"},
		"code_challenge_method": {"plain", "invalid_request"},
		"response_type":         {"token", "unsupported_response_type"},
	} {
		e := newEnv(t)
		v := form()
		v.Set(param, c.value)
		if q := e.wantRedirect(e.post(v), callback); q.Get("error") != c.code || q.Has("code") || len(e.grants) != 0 || len(e.calls) != 0 {
			t.Errorf("%s: %v %v", param, q, e.calls)
		}
	}
}

func TestPostTolak(t *testing.T) {
	e := newEnv(t)
	v := form()
	v.Set(core.FieldDecision, core.DecisionDeny)
	v.Del(core.FieldUsername)
	v.Del(core.FieldPassword)
	q := e.wantRedirect(e.post(v), callback)
	if q.Get("error") != "access_denied" || q.Get("state") != "st-rahasia" || q.Has("code") {
		t.Errorf("query %v", q)
	}
	if len(e.grants) != 0 || len(e.calls) != 0 {
		t.Errorf("grant %v panggilan %v", e.grants, e.calls)
	}
	if !strings.Contains(e.log.String(), "ditolak") {
		t.Errorf("log %s", &e.log)
	}
	e.wantCleanLog()
}

func TestPostKeputusanLain(t *testing.T) {
	for _, d := range [][]string{nil, {""}, {"APPROVE"}, {"approve", "deny"}, {"deny", "approve"}} {
		e := newEnv(t)
		v := form()
		v[core.FieldDecision] = d
		p := e.wantForm(e.post(v), 400, msgBadDecision)
		if p.Username != loginName || len(e.calls) != 0 {
			t.Errorf("%q: username %q panggilan %v", d, p.Username, e.calls)
		}
	}
}

func TestPostBatasLogin(t *testing.T) {
	for _, c := range []struct {
		bucket core.Bucket
		wait   time.Duration
		retry  string
		calls  int
	}{
		{core.BucketLogin, 1500 * time.Millisecond, "2", 1}, // IP yang diblokir tidak menghabiskan jatah global
		{core.BucketLoginGlobal, 30 * time.Second, "30", 2},
		{core.BucketLogin, 0, "1", 1},
	} {
		e := newEnv(t)
		e.blocked[c.bucket] = c.wait
		w := e.post(form())
		p := e.wantForm(w, 429, msgTooMany)
		if got := w.Header().Get("Retry-After"); got != c.retry {
			t.Errorf("%s: Retry-After %q", c.bucket, got)
		}
		if len(e.calls) != c.calls || slices.Contains(e.calls, "auth") || p.Username != loginName {
			t.Errorf("%s: %v", c.bucket, e.calls)
		}
		e.wantCleanLog()
	}
}

func TestPostLoginSalah(t *testing.T) {
	for _, c := range [][2]string{{loginName, "salah-ketik"}, {"salah-ketik", loginPass}, {"", ""}} {
		e := newEnv(t)
		v := form()
		v.Set(core.FieldUsername, c[0])
		v.Set(core.FieldPassword, c[1])
		p := e.wantForm(e.post(v), 422, "Username atau password salah.")
		if p.Username != c[0] {
			t.Errorf("username %q", p.Username)
		}
		if want := []string{`allow login "203.0.113.9"`, `allow login_global ""`, "auth"}; !slices.Equal(e.calls, want) {
			t.Errorf("urutan %q", e.calls)
		}
		if !strings.Contains(e.log.String(), "login gagal") || !strings.Contains(e.log.String(), "203.0.113.9") {
			t.Errorf("log %s", &e.log)
		}
		e.wantCleanLog()
	}
}

func TestGangguanInternal(t *testing.T) {
	for name, set := range map[string]func(*fake){
		"klien":  func(f *fake) { f.clientErr = errBoom },
		"verify": func(f *fake) { f.verifyErr = errBoom },
		"login":  func(f *fake) { f.authErr = errBoom },
		"acak":   func(f *fake) { f.genErr = errBoom },
		"grant":  func(f *fake) { f.grantErr = errBoom },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			set(e.fake)
			e.wantErrorPage(e.post(form()), 500)
			if strings.Contains(strings.Join(e.errMsgs, ""), errBoom.Error()) {
				t.Error("rincian error bocor ke halaman")
			}
			if !strings.Contains(e.log.String(), errBoom.Error()) {
				t.Errorf("log %s", &e.log)
			}
			e.wantCleanLog()
		})
	}

	e := newEnv(t)
	e.issueErr = errBoom
	e.wantErrorPage(e.get(params()), 500)

	e = newEnv(t)
	e.issueErr = errBoom
	e.blocked[core.BucketLogin] = time.Second
	w := e.post(form())
	e.wantErrorPage(w, 500)
	if w.Header().Get("Retry-After") != "" {
		t.Error("Retry-After tertinggal di halaman 500")
	}
}
