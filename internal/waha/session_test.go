package waha

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateSessionAktifkanStoreNoweb(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Write([]byte(`{"name":"a"}`))
	}))
	defer srv.Close()

	for _, tc := range []struct{ env, webhook, want string }{
		{"", "", `"noweb":{"store":{"enabled":true,"fullSync":true}}`},
		{"true", "", `"noweb":{"store":{"enabled":true,"fullSync":true}}`},
		{"false", "http://x/webhook", `"noweb":{"store":{"enabled":true,"fullSync":false}}`},
	} {
		t.Setenv("WAHA_NOWEB_FULL_SYNC", tc.env)
		if _, err := New(srv.URL, "").CreateSession(context.Background(), "a", tc.webhook); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body, tc.want) {
			t.Fatalf("body %s tidak memuat %s", body, tc.want)
		}
		if got := strings.Contains(body, `"webhooks"`); got != (tc.webhook != "") {
			t.Fatalf("webhooks=%v untuk URL %q: %s", got, tc.webhook, body)
		}
	}
}
