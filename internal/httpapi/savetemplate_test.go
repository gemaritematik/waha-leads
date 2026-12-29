package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/store"
)

func TestSaveTemplateMCP(t *testing.T) {
	e := setup(t)
	call := adminLogin(t, e)
	type result struct {
		ID                 int64
		Name, Body, Status string
		Tersimpan          bool
		BodyBaru           string `json:"body_baru"`
	}
	save := func(args map[string]any) (r result, text string, isErr bool) {
		t.Helper()
		_, out := e.callTool(t, "/mcp/admin", "token-admin", "save_template", args)
		text, isErr = resultText(t, out)
		if !isErr {
			if err := json.Unmarshal([]byte(text), &r); err != nil {
				t.Fatalf("%s: %v", text, err)
			}
		}
		return
	}
	dashboard := func() []store.Template {
		t.Helper()
		var list []store.Template
		if code := call("GET", "/api/templates", nil, &list); code != 200 {
			t.Fatalf("dashboard: %d", code)
		}
		return list
	}

	const first = "Halo {nama} ({kategori}) di {alamat}, nomor {nomor}"
	made, text, _ := save(map[string]any{"name": " Sapaan ", "body": first})
	if made.ID == 0 || made.Name != "Sapaan" || made.Body != first || !made.Tersimpan || made.Status != "dibuat" {
		t.Fatalf("buat: %s", text)
	}
	if l := dashboard(); len(l) != 1 || l[0].Body != first {
		t.Fatalf("harus langsung ada di dashboard: %+v", l)
	}

	// Nama sama, beda huruf besar: isi lama ditampilkan, belum berubah.
	r, text, _ := save(map[string]any{"name": "SAPAAN", "body": "Hai {nama}"})
	if r.ID != made.ID || r.Body != first || r.BodyBaru != "Hai {nama}" || r.Tersimpan || r.Status != "perlu_konfirmasi" || dashboard()[0].Body != first {
		t.Fatalf("pratinjau: %s", text)
	}
	r, text, _ = save(map[string]any{"name": "SAPAAN", "body": "Hai {nama}", "confirm": true})
	if l := dashboard(); r.ID != made.ID || r.Name != "Sapaan" || !r.Tersimpan || r.Status != "diperbarui" || len(l) != 1 || l[0].Body != "Hai {nama}" {
		t.Fatalf("ganti: %s %+v", text, l)
	}
	if r, text, _ = save(map[string]any{"name": "Sapaan", "body": "Hai {nama}"}); r.Status != "tidak_berubah" || !r.Tersimpan {
		t.Fatalf("isi sama: %s", text)
	}

	for _, bad := range []map[string]any{{"name": "x"}, {"body": "x"}, {"name": "x", "body": "Halo {nma}"}, {"name": "x", "body": "Halo {Nama}"}, {"name": "x", "body": strings.Repeat("a", 4001)}} {
		if _, text, isErr := save(bad); !isErr {
			t.Errorf("%.60v harus ditolak: %.80s", bad, text)
		}
	}
	if len(dashboard()) != 1 {
		t.Fatal("yang ditolak tidak boleh tersimpan")
	}
	if _, out := e.callTool(t, "/mcp", "token-harian", "save_template", map[string]any{"name": "x", "body": "y"}); out["error"] == nil {
		t.Fatal("token harian tidak boleh mengubah template")
	}
	log, err := e.app.Store.AuditLog(context.Background(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(log)
	if !strings.Contains(string(b), "save_template") || strings.Contains(string(b), "Hai {nama}") {
		t.Fatalf("audit log: %s", b)
	}
	e.waha.mu.Lock()
	defer e.waha.mu.Unlock()
	if len(e.waha.sent) != 0 {
		t.Fatalf("tidak boleh ada pesan terkirim: %v", e.waha.sent)
	}
}
