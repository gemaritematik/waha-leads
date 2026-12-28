package resource

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

func testConfig() core.Config {
	return core.Config{
		Issuer: "https://leads.example.com", Title: "Leads & Chat", Scope: "leads",
		RedirectHosts: []string{"chatgpt.com", "chat.openai.com"},
	}
}

const wantResourceMetadata = `{"resource":"https://leads.example.com/mcp/chatgpt",` +
	`"authorization_servers":["https://leads.example.com"],"scopes_supported":["leads"],` +
	`"bearer_methods_supported":["header"],"resource_name":"Leads & Chat"}` + "\n"

const wantServerMetadata = `{"issuer":"https://leads.example.com",` +
	`"authorization_endpoint":"https://leads.example.com/mcp/oauth/authorize",` +
	`"token_endpoint":"https://leads.example.com/mcp/oauth/token",` +
	`"registration_endpoint":"https://leads.example.com/mcp/oauth/register",` +
	`"revocation_endpoint":"https://leads.example.com/mcp/oauth/revoke",` +
	`"scopes_supported":["leads"],"response_types_supported":["code"],"response_modes_supported":["query"],` +
	`"grant_types_supported":["authorization_code","refresh_token"],"code_challenge_methods_supported":["S256"],` +
	`"token_endpoint_auth_methods_supported":["none","client_secret_post","client_secret_basic"],` +
	`"revocation_endpoint_auth_methods_supported":["none","client_secret_post","client_secret_basic"],` +
	`"authorization_response_iss_parameter_supported":true}` + "\n"

var metadataCases = []struct {
	name    string
	handler http.Handler
	paths   []string
	want    string
}{
	{"resource", NewResourceMetadata(testConfig()), []string{core.PathResourceMetadata, core.PathResourceMetadataMCP}, wantResourceMetadata},
	{"server", NewServerMetadata(testConfig()), []string{core.PathServerMetadata, core.PathServerMetadataMCP}, wantServerMetadata},
}

func TestMetadataIsiPersis(t *testing.T) {
	for _, c := range metadataCases {
		for _, path := range c.paths {
			t.Run(c.name+path, func(t *testing.T) {
				r := httptest.NewRequest("GET", path, nil)
				// Host dan header proxy palsu tidak boleh memengaruhi isi.
				r.Host = "evil.example"
				r.Header.Set("X-Forwarded-Host", "evil.example")
				r.Header.Set("X-Forwarded-Proto", "http")
				w := httptest.NewRecorder()
				c.handler.ServeHTTP(w, r)
				if w.Code != 200 || w.Body.String() != c.want {
					t.Errorf("status %d, isi:\n%s\nharusnya:\n%s", w.Code, w.Body, c.want)
				}
				if got := w.Header().Get("Cache-Control"); got != "public, max-age=300" {
					t.Errorf("Cache-Control = %q", got)
				}
				if got := w.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q", got)
				}
			})
		}
	}
}

func TestMetadataHead(t *testing.T) {
	for _, c := range metadataCases {
		srv := httptest.NewServer(c.handler)
		resp, err := http.Head(srv.URL + c.paths[0])
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		srv.Close()
		if resp.StatusCode != 200 || len(body) != 0 || resp.Header.Get("Cache-Control") != "public, max-age=300" {
			t.Errorf("%s: HEAD = %d, isi %q, header %v", c.name, resp.StatusCode, body, resp.Header)
		}
	}
}

func TestMetadataMethodLain(t *testing.T) {
	for _, c := range metadataCases {
		for _, m := range []string{"POST", "PUT", "DELETE", "OPTIONS"} {
			w := httptest.NewRecorder()
			c.handler.ServeHTTP(w, httptest.NewRequest(m, c.paths[0], nil))
			if w.Code != 405 || w.Header().Get("Allow") != "GET, HEAD" || w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s %s: %d %v", c.name, m, w.Code, w.Header())
			}
		}
	}
}
