package resource

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

const (
	goodToken = "wl_at_rahasia"

	metadataParam    = `resource_metadata="https://leads.example.com/.well-known/oauth-protected-resource/mcp/chatgpt"`
	challengeAsk     = "Bearer " + metadataParam
	challengeInvalid = challengeAsk + `, error="invalid_token", error_description="Token tidak valid atau kedaluwarsa."`
	challengeScope   = `Bearer error="insufficient_scope", ` + metadataParam
)

// fakeVerifier hanya menerima goodToken, kecuali err diisi.
type fakeVerifier struct {
	principal core.Principal
	err       error
	tokens    []string
}

func (f *fakeVerifier) VerifyAccess(_ context.Context, token string) (core.Principal, error) {
	f.tokens = append(f.tokens, token)
	if f.err != nil {
		return core.Principal{}, f.err
	}
	if token != goodToken {
		return core.Principal{}, core.ErrInvalidToken
	}
	return f.principal, nil
}

type fakeLimiter struct {
	retry time.Duration // > 0 = batas terlampaui
	calls []string
}

func (f *fakeLimiter) Allow(b core.Bucket, key string) (bool, time.Duration) {
	f.calls = append(f.calls, string(b)+":"+key)
	return f.retry == 0, f.retry
}

func (f *fakeLimiter) Reset(core.Bucket, string) {}

type fixture struct {
	verifier *fakeVerifier
	limiter  *fakeLimiter
	log      bytes.Buffer
	next     []*http.Request
	handler  http.Handler
}

func newFixture() *fixture {
	f := &fixture{
		verifier: &fakeVerifier{principal: core.Principal{GrantID: "g1", ClientID: "c1", UserID: "admin", Scope: "leads"}},
		limiter:  &fakeLimiter{},
	}
	f.handler = NewGuard(GuardDeps{
		Config: testConfig(), Verifier: f.verifier, Limiter: f.limiter,
		Log: slog.New(slog.NewTextHandler(&f.log, nil)),
		Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.next = append(f.next, r)
			w.WriteHeader(http.StatusAccepted)
		}),
	})
	return f
}

// request membuat request; header berisi pasangan nama, nilai.
func request(method string, header ...string) *http.Request {
	r := httptest.NewRequest(method, core.PathMCP, strings.NewReader("{}"))
	for i := 0; i < len(header); i += 2 {
		r.Header.Add(header[i], header[i+1])
	}
	return r
}

func (f *fixture) do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func TestGuardMenolak(t *testing.T) {
	const auth, bearer = "Authorization", "Bearer " + goodToken
	noScope := func(f *fixture) { f.verifier.principal.Scope = "lain" }
	limited := func(f *fixture) { f.limiter.retry = 1500 * time.Millisecond }
	broken := func(f *fixture) { f.verifier.err = errors.New("database terkunci") }

	for _, c := range []struct {
		name      string
		req       *http.Request
		setup     func(*fixture)
		status    int
		code      string
		challenge string
		header    [2]string
	}{
		{name: "origin asing", req: request("POST", auth, bearer, "Origin", "https://evil.com"), status: 403, code: "forbidden_origin"},
		{name: "origin asing didahulukan dari token", req: request("POST", "Origin", "https://evil.com"), status: 403, code: "forbidden_origin"},
		{name: "POST tanpa token", req: request("POST"), status: 401, code: "invalid_token", challenge: challengeAsk},
		{name: "GET tanpa token", req: request("GET"), status: 401, code: "invalid_token", challenge: challengeAsk},
		{name: "DELETE tanpa token", req: request("DELETE"), status: 401, code: "invalid_token", challenge: challengeAsk},
		{name: "Bearer kosong", req: request("POST", auth, "Bearer  "), status: 401, code: "invalid_token", challenge: challengeAsk},
		{name: "skema lain", req: request("POST", auth, "Basic "+goodToken), status: 401, code: "invalid_token", challenge: challengeAsk},
		{name: "tanpa skema", req: request("POST", auth, goodToken), status: 401, code: "invalid_token", challenge: challengeAsk},
		{name: "token salah", req: request("POST", auth, "Bearer salah"), status: 401, code: "invalid_token", challenge: challengeInvalid},
		{name: "GET token salah", req: request("GET", auth, "Bearer salah"), status: 401, code: "invalid_token", challenge: challengeInvalid},
		{name: "ErrInvalidToken terbungkus", req: request("POST", auth, bearer), setup: func(f *fixture) {
			f.verifier.err = fmt.Errorf("akun: %w", core.ErrInvalidToken)
		}, status: 401, code: "invalid_token", challenge: challengeInvalid},
		{name: "Authorization dobel", req: request("POST", auth, bearer, auth, bearer), status: 401, code: "invalid_token", challenge: challengeInvalid},
		{name: "gangguan", req: request("POST", auth, bearer), setup: broken, status: 503, code: "temporarily_unavailable"},
		{name: "scope lain", req: request("POST", auth, bearer), setup: noScope, status: 403, code: "insufficient_scope", challenge: challengeScope},
		{name: "scope didahulukan dari batas laju", req: request("POST", auth, bearer), setup: func(f *fixture) {
			noScope(f)
			limited(f)
		}, status: 403, code: "insufficient_scope", challenge: challengeScope},
		{name: "batas laju", req: request("POST", auth, bearer), setup: limited, status: 429, code: "temporarily_unavailable", header: [2]string{"Retry-After", "2"}},
		{name: "batas laju didahulukan dari method", req: request("GET", auth, bearer), setup: limited, status: 429, code: "temporarily_unavailable", header: [2]string{"Retry-After", "2"}},
		{name: "GET token sah", req: request("GET", auth, bearer), status: 405, code: "invalid_request", header: [2]string{"Allow", "POST"}},
		{name: "DELETE token sah", req: request("DELETE", auth, bearer), status: 405, code: "invalid_request", header: [2]string{"Allow", "POST"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture()
			if c.setup != nil {
				c.setup(f)
			}
			w := f.do(c.req)
			if w.Code != c.status || !strings.Contains(w.Body.String(), `"error":"`+c.code+`"`) {
				t.Errorf("jawaban %d %s", w.Code, w.Body)
			}
			if got := w.Header().Get("WWW-Authenticate"); got != c.challenge {
				t.Errorf("WWW-Authenticate = %q, harusnya %q", got, c.challenge)
			}
			if got := w.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q", got)
			}
			if name := c.header[0]; name != "" && w.Header().Get(name) != c.header[1] {
				t.Errorf("%s = %q, harusnya %q", name, w.Header().Get(name), c.header[1])
			}
			if len(f.next) != 0 {
				t.Error("Next tidak boleh terpanggil")
			}
			if strings.Contains(f.log.String(), goodToken) || strings.Contains(w.Body.String(), goodToken) {
				t.Error("token bocor ke log atau jawaban")
			}
			if strings.Contains(w.Body.String(), "database") {
				t.Error("rincian internal bocor ke jawaban")
			}
			if c.status == 503 && !strings.Contains(f.log.String(), "database terkunci") {
				t.Error("gangguan harus dicatat di log")
			}
		})
	}
}

func TestGuardForbiddenOriginPersis(t *testing.T) {
	w := newFixture().do(request("POST", "Origin", "https://evil.com"))
	if got := strings.TrimSpace(w.Body.String()); got != `{"error":"forbidden_origin"}` {
		t.Errorf("isi = %s", got)
	}
}

func TestGuardOrigin(t *testing.T) {
	for origin, allowed := range map[string]bool{
		"https://leads.example.com":     true,
		"https://LEADS.example.com:443": true,
		"https://chatgpt.com":           true,
		"https://chat.openai.com":       true,
		"https://evil.com":              false,
		"https://chatgpt.com.evil.com":  false,
		"https://chatgpt.com@evil.com":  false,
		"https://sub.chatgpt.com":       false,
		"https://evil.com/chatgpt.com":  false,
		"chatgpt.com":                   false,
		"file://chatgpt.com":            false,
		"null":                          false,
		"":                              false,
		"https://":                      false,
		"https://%zz":                   false,
	} {
		f := newFixture()
		w := f.do(request("POST", "Authorization", "Bearer "+goodToken, "Origin", origin))
		if (w.Code == 202) != allowed || (len(f.next) == 1) != allowed {
			t.Errorf("Origin %q: %d, diizinkan harusnya %v", origin, w.Code, allowed)
		}
	}

	// Nilai kedua yang asing tidak boleh lolos di belakang nilai yang benar.
	w := newFixture().do(request("POST", "Authorization", "Bearer "+goodToken, "Origin", "https://chatgpt.com", "Origin", "https://evil.com"))
	if w.Code != 403 {
		t.Errorf("Origin dobel: %d", w.Code)
	}
}

func TestGuardTokenHanyaDariHeader(t *testing.T) {
	f := newFixture()
	r := httptest.NewRequest("POST", core.PathMCP+"?access_token="+goodToken, strings.NewReader("access_token="+goodToken))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if w := f.do(r); w.Code != 401 || w.Header().Get("WWW-Authenticate") != challengeAsk {
		t.Errorf("token dari query/badan: %d %v", w.Code, w.Header())
	}
	if len(f.verifier.tokens) != 0 || len(f.next) != 0 {
		t.Error("token dari query/badan tidak boleh diperiksa")
	}
}

func TestGuardSkemaTanpaBedaHuruf(t *testing.T) {
	for _, v := range []string{"Bearer " + goodToken, "bearer " + goodToken, "BEARER   " + goodToken + " "} {
		f := newFixture()
		if w := f.do(request("POST", "Authorization", v)); w.Code != 202 {
			t.Errorf("%q: %d", v, w.Code)
		}
	}
}

func TestGuardMeneruskan(t *testing.T) {
	f := newFixture()
	r := request("POST", "Authorization", "Bearer "+goodToken, "Mcp-Protocol-Version", "2025-06-18")
	if w := f.do(r); w.Code != 202 {
		t.Fatalf("status %d", w.Code)
	}
	if len(f.next) != 1 {
		t.Fatalf("Next terpanggil %d kali", len(f.next))
	}
	got := f.next[0]
	if v, ada := got.Header["Authorization"]; ada {
		t.Errorf("Authorization bocor ke Next: %q", v)
	}
	if got.Header.Get("Mcp-Protocol-Version") != "2025-06-18" {
		t.Error("header lain harus tetap diteruskan")
	}
	if p, ok := core.PrincipalFrom(got.Context()); !ok || p != f.verifier.principal {
		t.Errorf("principal = %+v, %v", p, ok)
	}
	if body, _ := io.ReadAll(got.Body); string(body) != "{}" {
		t.Errorf("badan = %q", body)
	}
	if r.Header.Get("Authorization") == "" {
		t.Error("request asli tidak boleh diubah")
	}
	if len(f.limiter.calls) != 1 || f.limiter.calls[0] != "mcp:g1" {
		t.Errorf("batas laju = %v", f.limiter.calls)
	}
}

// Potongan pertama harus sampai ke klien selagi handler host masih berjalan.
func TestGuardStreaming(t *testing.T) {
	f := newFixture()
	lanjut := make(chan struct{})
	guard := NewGuard(GuardDeps{
		Config: testConfig(), Verifier: f.verifier, Limiter: f.limiter, Log: slog.New(slog.DiscardHandler),
		Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintln(w, "satu")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Errorf("Flush: %v", err)
			}
			select {
			case <-lanjut:
			case <-r.Context().Done():
			}
			fmt.Fprintln(w, "dua")
		}),
	})
	srv := httptest.NewServer(guard)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+core.PathMCP, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+goodToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	if line, err := br.ReadString('\n'); err != nil || line != "satu\n" {
		t.Fatalf("potongan pertama %q, %v", line, err)
	}
	close(lanjut)
	if rest, err := io.ReadAll(br); err != nil || string(rest) != "dua\n" {
		t.Errorf("sisa %q, %v", rest, err)
	}
}
