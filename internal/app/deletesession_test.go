package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/config"
	"github.com/sodikinnaa/waha-leads/internal/store"
	"github.com/sodikinnaa/waha-leads/internal/waha"
)

func TestKodeHapusSesiKedaluwarsa(t *testing.T) {
	deleted := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted++
			return
		}
		w.Write([]byte(`{"name":"nomor1","status":"WORKING"}`))
	}))
	defer srv.Close()
	now := time.Now()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := &App{Store: st, Cfg: &config.Config{}, now: func() time.Time { return now }, names: []string{"vps1"},
		clients: map[string]*waha.Client{"vps1": waha.New(srv.URL, "")}}

	for _, tc := range []struct {
		after time.Duration
		ok    bool
	}{{11 * time.Minute, false}, {9 * time.Minute, true}} {
		p, err := a.PrepareDelete(t.Context(), "", "nomor1")
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(tc.after)
		if err := a.ConfirmDelete(t.Context(), "", "nomor1", p.Code); (err == nil) != tc.ok {
			t.Errorf("setelah %v: %v", tc.after, err)
		}
	}
	if deleted != 1 {
		t.Errorf("dihapus %d kali", deleted)
	}
}
