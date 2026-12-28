package core

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBindingBerubahUntukSetiapParameter(t *testing.T) {
	base := AuthorizationRequest{
		Client: Client{ID: "c"}, RedirectURI: "https://chatgpt.com/cb", State: "s",
		CodeChallenge: "x", Scope: "leads", Resource: "https://a.example/mcp/chatgpt",
	}
	seen := map[string]string{base.Binding(): "dasar"}
	for name, change := range map[string]func(*AuthorizationRequest){
		"client":    func(a *AuthorizationRequest) { a.Client.ID = "d" },
		"redirect":  func(a *AuthorizationRequest) { a.RedirectURI += "2" },
		"state":     func(a *AuthorizationRequest) { a.State = "" },
		"challenge": func(a *AuthorizationRequest) { a.CodeChallenge = "y" },
		"scope":     func(a *AuthorizationRequest) { a.Scope = "z" },
		"resource":  func(a *AuthorizationRequest) { a.Resource = "r" },
	} {
		a := base
		change(&a)
		if other, dup := seen[a.Binding()]; dup {
			t.Errorf("binding %s sama dengan %s", name, other)
		}
		seen[a.Binding()] = name
	}
	if base.Binding() != base.Binding() {
		t.Error("binding harus tetap untuk permintaan yang sama")
	}
}

func TestWriteOAuthError(t *testing.T) {
	w := httptest.NewRecorder()
	WriteOAuthError(w, errors.New("rahasia internal"))
	if w.Code != 500 || strings.Contains(w.Body.String(), "rahasia") {
		t.Errorf("error internal: %d %s", w.Code, w.Body)
	}

	w = httptest.NewRecorder()
	WriteOAuthError(w, ErrInvalidClient())
	if w.Code != 401 || w.Header().Get("WWW-Authenticate") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("invalid_client: %d %v", w.Code, w.Header())
	}

	w = httptest.NewRecorder()
	WriteOAuthError(w, ErrTooManyRequests(1500*time.Millisecond))
	if w.Code != 429 || w.Header().Get("Retry-After") != "2" {
		t.Errorf("429: %d %v", w.Code, w.Header())
	}
}

// Pola harus bisa dipasang bersama endpoint MCP yang sudah ada (ServeMux panik
// bila bentrok).
func TestPathsTidakBentrokDenganHost(t *testing.T) {
	mux := http.NewServeMux()
	hit := ""
	mark := func(name string) http.Handler {
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = name })
	}
	for _, p := range []string{"GET /{$}", "GET /dashboard/", "/mcp", "/mcp/admin", "/mcp/k/{token}", "/mcp/admin/k/{token}"} {
		mux.Handle(p, mark("host"))
	}
	for _, p := range Paths() {
		mux.Handle(p, mark(p))
	}
	for _, p := range Paths() {
		hit = ""
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", p, nil))
		if hit != p {
			t.Errorf("%s ditangani %q", p, hit)
		}
	}
}
