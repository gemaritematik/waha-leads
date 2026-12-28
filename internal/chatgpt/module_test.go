package chatgpt

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
	"github.com/sodikinnaa/waha-leads/internal/chatgpt/sqlitestore"
)

type fakeUsers struct{}

func (fakeUsers) Authenticate(context.Context, string, string) (core.User, error) {
	return core.User{}, core.ErrInvalidCredentials
}
func (fakeUsers) CheckUser(context.Context, string, string) error { return core.ErrUserInvalid }

// fakeStore hanya mengisi Cleanup; method lain tidak boleh terpanggil di sini.
type fakeStore struct {
	core.Store
	cleanup func(now, unusedBefore time.Time) error
}

func (s fakeStore) Cleanup(_ context.Context, now, unusedBefore time.Time) (core.CleanupResult, error) {
	return core.CleanupResult{Codes: 1}, s.cleanup(now, unusedBefore)
}

func openFake(s core.Store) openStore {
	return func(context.Context, *sql.DB) (core.Store, error) { return s, nil }
}

func testOptions(t *testing.T, env map[string]string) (Options, *bytes.Buffer) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "tes.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	logs := &bytes.Buffer{}
	o := envOptions("https://leads.example.com", env)
	o.DB, o.Users, o.MCP = db, fakeUsers{}, http.NotFoundHandler()
	o.Log = slog.New(slog.NewTextHandler(logs, nil))
	return o, logs
}

// hostMux meniru pola yang sudah dipasang host.
func hostMux() *http.ServeMux {
	mux := http.NewServeMux()
	for _, p := range []string{"GET /{$}", "GET /dashboard/", "/mcp", "/mcp/admin", "/mcp/k/{token}", "/mcp/admin/k/{token}"} {
		mux.HandleFunc(p, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	}
	return mux
}

func serve(mux http.Handler, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func checkHostRoutes(t *testing.T, mux http.Handler) {
	t.Helper()
	for _, p := range []string{"/", "/mcp", "/mcp/admin", "/mcp/k/abc", "/mcp/admin/k/abc"} {
		if w := serve(mux, "GET", p); w.Code != http.StatusTeapot {
			t.Errorf("route host %s: %d", p, w.Code)
		}
	}
}

func checkUnavailable(t *testing.T, m *Module) {
	t.Helper()
	if m.Status() != StatusUnavailable {
		t.Fatalf("status = %s", m.Status())
	}
	mux := hostMux()
	m.Mount(mux)
	checkHostRoutes(t, mux)
	for _, p := range core.Paths() {
		for _, method := range []string{"GET", "POST"} {
			w := serve(mux, method, p)
			var body struct{ Error string }
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 503 || body.Error != "temporarily_unavailable" {
				t.Errorf("%s %s: %d %s", method, p, w.Code, w.Body)
			}
		}
	}
	m.Run(context.Background()) // harus langsung kembali
}

func TestModulMati(t *testing.T) {
	for _, c := range []struct {
		value  string
		logged bool
	}{{"false", false}, {"0", false}, {"ngawur", true}} {
		o, logs := testOptions(t, map[string]string{envEnabled: c.value})
		m := setup(context.Background(), o, func(context.Context, *sql.DB) (core.Store, error) {
			t.Error("tabel tidak boleh dibuat saat mati")
			return nil, nil
		})
		if m.Status() != StatusDisabled {
			t.Errorf("%q: status = %s", c.value, m.Status())
		}
		if got := strings.Contains(logs.String(), "level=ERROR") && strings.Contains(logs.String(), envEnabled); got != c.logged {
			t.Errorf("%q: log = %q", c.value, logs)
		}
		mux := hostMux()
		m.Mount(mux)
		checkHostRoutes(t, mux)
		for _, p := range core.Paths() {
			if w := serve(mux, "POST", p); w.Code != http.StatusNotFound {
				t.Errorf("%s: %d", p, w.Code)
			}
		}
		m.Run(context.Background())
	}
}

func TestModulTidakTersedia(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Options)
		log    string
	}{
		{"PUBLIC_URL kosong", func(o *Options) { o.PublicURL = "" }, "PUBLIC_URL"},
		{"PUBLIC_URL http", func(o *Options) { o.PublicURL = "http://leads.example.com" }, "PUBLIC_URL"},
		{"tanpa Getenv", func(o *Options) { o.Getenv = nil }, "Getenv"},
		{"tanpa DB", func(o *Options) { o.DB = nil }, "DB"},
		{"tanpa Users", func(o *Options) { o.Users = nil }, "Users"},
		{"tanpa MCP", func(o *Options) { o.MCP = nil }, "MCP"},
		{"tanpa Title", func(o *Options) { o.Title = " " }, "Title"},
		{"tanpa Permissions", func(o *Options) { o.Permissions = nil }, "Permissions"},
		{"tabel gagal dibuat", func(o *Options) { o.DB.Close() }, "tabel"},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, logs := testOptions(t, nil)
			c.change(&o)
			checkUnavailable(t, Setup(context.Background(), o))
			if !strings.Contains(logs.String(), "level=ERROR") || !strings.Contains(logs.String(), c.log) {
				t.Errorf("log tidak menyebut %q: %s", c.log, logs)
			}
		})
	}
	t.Run("panik", func(t *testing.T) {
		o, _ := testOptions(t, nil)
		checkUnavailable(t, setup(context.Background(), o, func(context.Context, *sql.DB) (core.Store, error) { panic("tes") }))
	})
}

func TestModulSiap(t *testing.T) {
	o, logs := testOptions(t, nil) // tanpa CHATGPT_ENABLED = menyala
	o.Now = nil
	m := setup(context.Background(), o, openFake(fakeStore{}))
	if m.Status() != StatusReady {
		t.Fatalf("status = %s, log: %s", m.Status(), logs)
	}
	for _, p := range core.Paths() {
		if m.handlers[p] == nil {
			t.Errorf("%s tidak punya handler", p)
		}
	}
	if len(m.handlers) != len(core.Paths()) {
		t.Errorf("jumlah handler = %d, mau %d", len(m.handlers), len(core.Paths()))
	}
	mux := hostMux()
	m.Mount(mux)
	checkHostRoutes(t, mux)
	for _, p := range core.Paths() {
		if _, pattern := mux.Handler(httptest.NewRequest("POST", p, nil)); pattern != p {
			t.Errorf("%s ditangani pola %q", p, pattern)
		}
	}
	if w := serve(mux, "POST", core.PathMCP+"/lain"); w.Code != http.StatusNotFound {
		t.Errorf("subtree ikut terpasang: %d", w.Code)
	}
}

// Setup sebenarnya mengikuti hasil sqlitestore: siap bila tabelnya bisa dibuat.
func TestSetupDenganSQLite(t *testing.T) {
	o, logs := testOptions(t, nil)
	want := StatusReady
	if _, err := sqlitestore.New(context.Background(), o.DB); err != nil {
		want = StatusUnavailable
	}
	if m := Setup(context.Background(), o); m.Status() != want {
		t.Errorf("status = %s, mau %s; log: %s", m.Status(), want, logs)
	}
}

func TestRunMembersihkanBerkala(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	type call struct{ now, unusedBefore time.Time }
	calls := make(chan call)
	o, logs := testOptions(t, nil)
	o.Now = func() time.Time { return now }
	m := setup(context.Background(), o, openFake(fakeStore{cleanup: func(n, u time.Time) error {
		calls <- call{n, u}
		return errors.New("gangguan database")
	}}))
	if m.interval != time.Hour {
		t.Errorf("interval = %v", m.interval)
	}
	m.interval = time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	// Error tidak menghentikan pembersihan berikutnya.
	for i := range 3 {
		select {
		case c := <-calls:
			if !c.now.Equal(now) || !c.unusedBefore.Equal(now.Add(-core.DefaultUnusedClientTTL)) {
				t.Errorf("panggilan %d: %+v", i, c)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Cleanup tidak dipanggil")
		}
	}
	cancel()
	for stopped := false; !stopped; {
		select {
		case <-calls: // panggilan yang sudah terlanjur berjalan
		case <-done:
			stopped = true
		case <-time.After(5 * time.Second):
			t.Fatal("Run tidak berhenti")
		}
	}
	if !strings.Contains(logs.String(), "gangguan database") {
		t.Errorf("error tidak dicatat: %s", logs)
	}

	// Context yang sudah selesai: tidak membersihkan sama sekali.
	m.Run(ctx)
}
