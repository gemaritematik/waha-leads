package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// set_chat_store lewat ChatGPT: menyalakan dan mematikan store dan full sync.
func TestAturPenyimpananChatLewatMCP(t *testing.T) {
	e, _ := setupChatGPT(t)
	access := connectChatGPT(t, e)
	hook := map[string]any{"url": "https://lain.example/hook", "events": []any{"message"}}
	e.waha.configs = map[string]map[string]any{"nomor1": {
		"webhooks": []any{hook}, "noweb": map[string]any{"markOnline": true, "store": map[string]any{"enabled": true, "fullSync": false}},
	}}

	for _, c := range []struct {
		name, args, want string
		isErr            bool
		puts             int
		enabled, full    bool
	}{
		{"pratinjau", `"store":true,"confirm":false`, "full sync mati. Akan menjadi: store aktif, full sync aktif", false, 0, true, false},
		{"tanpa confirm", `"store":true`, "Belum dijalankan", false, 0, true, false},
		{"store lupa diisi", `"confirm":true`, "store wajib", true, 0, true, false},
		{"full sync tanpa store", `"store":false,"full_sync":true,"confirm":true`, "store=true", true, 0, true, false},
		{"nyalakan", `"store":true,"confirm":true`, "scan QR ulang", false, 1, true, true},
		{"sudah aktif", `"store":true,"full_sync":true,"confirm":true`, "Tidak ada yang diubah", false, 1, true, true},
		{"matikan full sync saja", `"store":true,"full_sync":false,"confirm":true`, "full sync mati", false, 2, true, false},
		{"pratinjau matikan", `"store":false,"confirm":false`, "tidak bisa dibaca", false, 2, true, false},
		{"matikan", `"store":false,"confirm":true`, "store mati", false, 3, false, false},
	} {
		code, res := e.rpc(t, access, "tools/call", `{"name":"set_chat_store","arguments":{"session":"nomor1",`+c.args+`}}`)
		var out struct {
			IsError bool
			Content []struct{ Text string }
		}
		if err := json.Unmarshal(res, &out); code != 200 || err != nil || len(out.Content) == 0 {
			t.Fatalf("%s: %d %s", c.name, code, res)
		}
		if !strings.Contains(out.Content[0].Text, c.want) || out.IsError != c.isErr {
			t.Errorf("%s: %q isError=%v", c.name, out.Content[0].Text, out.IsError)
		}
		e.waha.mu.Lock()
		cfg, puts := e.waha.configs["nomor1"], e.waha.puts
		e.waha.mu.Unlock()
		noweb := cfg["noweb"].(map[string]any)
		store := noweb["store"].(map[string]any)
		if puts != c.puts || store["enabled"] != c.enabled || store["fullSync"] != c.full {
			t.Errorf("%s: puts %d, store %v", c.name, puts, store)
		}
		if hooks, _ := cfg["webhooks"].([]any); len(hooks) != 1 || noweb["markOnline"] != true {
			t.Errorf("%s: pengaturan lain berubah: %v", c.name, cfg)
		}
	}
}
