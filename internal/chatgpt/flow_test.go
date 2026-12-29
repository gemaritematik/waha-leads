package chatgpt

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const (
	flowIssuer   = "https://leads.example.com"
	flowCallback = "https://chatgpt.com/connector/oauth/abc"
	flowVerifier = "verifier-tes-yang-panjangnya-lebih-dari-43-karakter"
	flowPassword = "sandi-pemilik-123"
)

// flowUsers adalah akun host tiruan; version berubah saat password diganti.
type flowUsers struct{ version string }

func (u *flowUsers) Authenticate(_ context.Context, name, password string) (core.User, error) {
	if name != "pemilik" || password != flowPassword {
		return core.User{}, core.ErrInvalidCredentials
	}
	return core.User{ID: "admin", Name: name, Version: u.version}, nil
}

func (u *flowUsers) CheckUser(_ context.Context, id, version string) error {
	if id != "admin" || version != u.version {
		return core.ErrUserInvalid
	}
	return nil
}

// flow memainkan peran ChatGPT dan browser pemilik lewat HTTP.
type flow struct {
	t      *testing.T
	mux    *http.ServeMux
	client string
	// secrets adalah semua nilai yang tidak boleh muncul di log.
	secrets []string
}

type tokenReply struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Error   string `json:"error"`
}

func (f *flow) do(r *http.Request, wantStatus int) *httptest.ResponseRecorder {
	f.t.Helper()
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != wantStatus {
		f.t.Fatalf("%s %s: %d, mau %d: %s", r.Method, r.URL.Path, w.Code, wantStatus, w.Body)
	}
	return w
}

func (f *flow) json(w *httptest.ResponseRecorder, v any) {
	f.t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		f.t.Fatalf("bukan JSON: %s", w.Body)
	}
}

func form(path string, v url.Values) *http.Request {
	r := httptest.NewRequest("POST", path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func (f *flow) mcp(access string, wantStatus int) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest("POST", core.PathMCP, strings.NewReader("{}"))
	if access != "" {
		r.Header.Set("Authorization", "Bearer "+access)
	}
	return f.do(r, wantStatus)
}

func (f *flow) register() {
	f.t.Helper()
	r := httptest.NewRequest("POST", core.PathRegister,
		strings.NewReader(`{"client_name":"ChatGPT","redirect_uris":["`+flowCallback+`"],"token_endpoint_auth_method":"none"}`))
	r.Header.Set("Content-Type", "application/json")
	var out struct {
		ClientID string `json:"client_id"`
	}
	f.json(f.do(r, http.StatusCreated), &out)
	f.client = out.ClientID
}

var hiddenInput = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

// authorize membuka halaman, mengisi form-nya apa adanya, dan mengembalikan kode.
func (f *flow) authorize() string {
	f.t.Helper()
	sum := sha256.Sum256([]byte(flowVerifier))
	state := "status rahasia+/&"
	page := f.do(httptest.NewRequest("GET", core.PathAuthorize+"?"+url.Values{
		"response_type": {"code"}, "client_id": {f.client}, "redirect_uri": {flowCallback}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"resource": {flowIssuer + core.PathMCP},
	}.Encode(), nil), http.StatusOK)

	v := url.Values{"username": {"pemilik"}, "password": {"salah"}, "decision": {"approve"}}
	for _, m := range hiddenInput.FindAllStringSubmatch(page.Body.String(), -1) {
		v.Set(m[1], html.UnescapeString(m[2]))
	}
	submit := func(status int) *httptest.ResponseRecorder {
		r := form(core.PathAuthorize, v)
		for _, c := range page.Result().Cookies() {
			r.AddCookie(c)
		}
		r.Header.Set("Origin", "null")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		return f.do(r, status)
	}
	submit(http.StatusUnprocessableEntity)
	v.Set("password", flowPassword)
	loc, err := url.Parse(submit(http.StatusSeeOther).Header().Get("Location"))
	if err != nil {
		f.t.Fatal(err)
	}
	q := loc.Query()
	if !strings.HasPrefix(loc.String(), flowCallback+"?") || q.Get("state") != state || q.Get("iss") != flowIssuer || q.Get("code") == "" {
		f.t.Fatalf("redirect: %s", loc)
	}
	f.secrets = append(f.secrets, q.Get("code"), v.Get("csrf_token"), state)
	return q.Get("code")
}

func (f *flow) token(wantStatus int, v url.Values) tokenReply {
	f.t.Helper()
	v.Set("client_id", f.client)
	var out tokenReply
	f.json(f.do(form(core.PathToken, v), wantStatus), &out)
	if wantStatus == http.StatusOK {
		if out.Access == "" || out.Refresh == "" {
			f.t.Fatal("token kosong")
		}
		f.secrets = append(f.secrets, out.Access, out.Refresh)
	} else if out.Error != "invalid_grant" {
		f.t.Fatalf("error = %q", out.Error)
	}
	return out
}

func (f *flow) exchange(wantStatus int, code string) tokenReply {
	f.t.Helper()
	return f.token(wantStatus, url.Values{"grant_type": {"authorization_code"}, "code": {code},
		"redirect_uri": {flowCallback}, "code_verifier": {flowVerifier}})
}

func (f *flow) refresh(wantStatus int, token string) tokenReply {
	f.t.Helper()
	return f.token(wantStatus, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}})
}

// Alur penuh lewat HTTP dengan semua paket asli dan SQLite satu koneksi.
func TestAlurPenuh(t *testing.T) {
	o, logs := testOptions(t, nil)
	users := &flowUsers{version: "v1"}
	o.Users = users
	var later time.Duration // memajukan jam modul
	o.Now = func() time.Time { return time.Now().Add(later) }
	var principal core.Principal
	o.MCP = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("access token bocor ke server MCP host")
		}
		principal, _ = core.PrincipalFrom(r.Context())
		core.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	m := Setup(context.Background(), o)
	if m.Status() != StatusReady {
		t.Fatalf("status = %s: %s", m.Status(), logs)
	}
	f := &flow{t: t, mux: hostMux(), secrets: []string{flowPassword, "pemilik", flowVerifier}}
	m.Mount(f.mux)

	// 401 menunjuk ke metadata resource, yang menunjuk ke server otorisasi.
	challenge := f.mcp("", http.StatusUnauthorized).Header().Get("WWW-Authenticate")
	metaURL := strings.TrimSuffix(strings.TrimPrefix(challenge, `Bearer resource_metadata="`+flowIssuer), `"`)
	var res struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	f.json(f.do(httptest.NewRequest("GET", metaURL, nil), http.StatusOK), &res)
	if res.Resource != flowIssuer+core.PathMCP || len(res.Servers) != 1 || res.Servers[0] != flowIssuer {
		t.Fatalf("metadata resource: %+v", res)
	}
	var as map[string]any
	f.json(f.do(httptest.NewRequest("GET", core.PathServerMetadata, nil), http.StatusOK), &as)
	for key, path := range map[string]string{"registration_endpoint": core.PathRegister, "authorization_endpoint": core.PathAuthorize,
		"token_endpoint": core.PathToken, "revocation_endpoint": core.PathRevoke} {
		if as[key] != flowIssuer+path {
			t.Errorf("%s = %v", key, as[key])
		}
	}

	f.register()
	first := f.exchange(http.StatusOK, f.authorize())
	f.mcp(first.Access, http.StatusOK)
	if principal.ClientID != f.client || principal.UserID != "admin" || principal.Scope != core.DefaultScope {
		t.Errorf("principal = %+v", principal)
	}

	// Refresh mematikan pasangan lama; memakainya lagi memutus semuanya.
	second := f.refresh(http.StatusOK, first.Refresh)
	f.mcp(first.Access, http.StatusUnauthorized)
	f.mcp(second.Access, http.StatusOK)
	f.refresh(http.StatusBadRequest, first.Refresh) // refresh ganda: ditolak saja
	f.mcp(second.Access, http.StatusOK)
	later = core.RefreshReuseGrace
	f.refresh(http.StatusBadRequest, first.Refresh)
	f.mcp(second.Access, http.StatusUnauthorized)
	f.refresh(http.StatusBadRequest, second.Refresh)

	// Kode dipakai ulang memutus token yang sudah terbit.
	code := f.authorize()
	third := f.exchange(http.StatusOK, code)
	f.mcp(third.Access, http.StatusOK)
	f.exchange(http.StatusBadRequest, code)
	f.mcp(third.Access, http.StatusUnauthorized)

	// Ganti password memutus sambungan; mengembalikannya tidak menghidupkan lagi.
	fourth := f.exchange(http.StatusOK, f.authorize())
	f.mcp(fourth.Access, http.StatusOK)
	users.version = "v2"
	if h := f.mcp(fourth.Access, http.StatusUnauthorized).Header().Get("WWW-Authenticate"); !strings.Contains(h, `error="invalid_token"`) {
		t.Errorf("WWW-Authenticate = %q", h)
	}
	users.version = "v1"
	f.mcp(fourth.Access, http.StatusUnauthorized)
	f.refresh(http.StatusBadRequest, fourth.Refresh)

	// Revoke oleh klien.
	fifth := f.exchange(http.StatusOK, f.authorize())
	f.do(form(core.PathRevoke, url.Values{"client_id": {f.client}, "token": {fifth.Refresh}}), http.StatusOK)
	f.mcp(fifth.Access, http.StatusUnauthorized)

	checkHostRoutes(t, f.mux)

	// Gangguan database: 5xx, dan log-nya pun tidak memuat rahasia.
	o.DB.Close()
	f.mcp(fifth.Access, http.StatusServiceUnavailable)
	f.do(form(core.PathToken, url.Values{"client_id": {f.client}, "grant_type": {"refresh_token"}, "refresh_token": {fifth.Refresh}}),
		http.StatusInternalServerError)
	if !strings.Contains(logs.String(), "gagal memeriksa access token") {
		t.Error("gangguan tidak tercatat")
	}
	for _, s := range f.secrets {
		if strings.Contains(logs.String(), s) {
			t.Errorf("log memuat rahasia %q", s)
		}
	}
}
