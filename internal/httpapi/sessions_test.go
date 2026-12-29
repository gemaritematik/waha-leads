package httpapi

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var codeRe = regexp.MustCompile(`confirm_code=(\S+)`)

// Kelola nomor lewat ChatGPT, dengan WAHA tiruan yang meniru status sesi asli.
func TestKelolaNomorChatGPT(t *testing.T) {
	e, _ := setupChatGPT(t)
	e.app.Cfg.WebhookBaseURL = "https://leads.example.com"
	access := connectChatGPT(t, e)
	call := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"name": name, "arguments": args})
		code, res := e.rpc(t, access, "tools/call", string(b))
		var out struct {
			IsError bool
			Content []struct{ Type, Text string }
		}
		if err := json.Unmarshal(res, &out); code != 200 || err != nil || len(out.Content) == 0 {
			t.Fatalf("%s: %d %s", name, code, res)
		}
		text := out.Content[0].Text
		if len(out.Content) > 1 {
			text += " [" + out.Content[1].Type + "]"
		}
		return text, out.IsError
	}
	set := func(status string) {
		e.waha.mu.Lock()
		defer e.waha.mu.Unlock()
		e.waha.statuses = map[string]string{"nomor2": status, "nomor3": "WORKING", "baru": "SCAN_QR_CODE"}
		e.waha.actions = nil
	}
	actions := func(want ...string) {
		t.Helper()
		e.waha.mu.Lock()
		defer e.waha.mu.Unlock()
		if !slices.Equal(e.waha.actions, want) {
			t.Errorf("aksi ke WAHA = %v, mau %v", e.waha.actions, want)
		}
	}
	nomor2 := map[string]any{"session": "nomor2"}

	for _, tc := range []struct {
		status, want string
		link, isErr  bool
	}{
		{"SCAN_QR_CODE", "[image]", true, false},
		{"STARTING", "beberapa detik lagi", true, false},
		{"WORKING", "sudah tersambung", false, false},
		{"STOPPED", "start_session", false, false},
		{"FAILED", "restart_session", false, false},
		{"MISSING", "tidak bisa dibaca", false, true},
		{"ANEH", "ANEH", false, true},
	} {
		set(tc.status)
		text, isErr := call("get_session_qr", nomor2)
		if !strings.Contains(text, tc.want) || isErr != tc.isErr || strings.Contains(text, "/dashboard/#nomor") != tc.link {
			t.Errorf("QR %s: %q isError=%v", tc.status, text, isErr)
		}
	}

	for _, tc := range []struct {
		status, want string
		actions      []string
		isErr        bool
	}{
		{"STOPPED", "dinyalakan", []string{"nomor2/start"}, false},
		{"FAILED", "di-restart", []string{"nomor2/restart"}, false},
		{"WORKING", "sudah menyala", nil, false},
		{"MISSING", "tidak bisa dibaca", nil, true},
	} {
		set(tc.status)
		text, isErr := call("start_session", nomor2)
		if !strings.Contains(text, tc.want) || isErr != tc.isErr {
			t.Errorf("start %s: %q isError=%v", tc.status, text, isErr)
		}
		actions(tc.actions...)
	}
	set("FAILED")
	call("restart_session", nomor2)
	actions("nomor2/restart")

	set("WORKING")
	for _, tool := range []string{"get_session_qr", "start_session", "restart_session", "delete_session"} {
		if text, isErr := call(tool, map[string]any{"session": " "}); !isErr {
			t.Errorf("%s tanpa session diterima: %s", tool, text)
		}
	}
	actions()

	// Buat nomor baru.
	if text, isErr := call("create_session", map[string]any{"session": "Nomor Baru/../x"}); !isErr {
		t.Errorf("nama sesi salah diterima: %s", text)
	}
	text, isErr := call("create_session", map[string]any{"session": "baru"})
	if isErr || !strings.Contains(text, "vps1/baru dibuat") || !strings.Contains(text, "[image]") {
		t.Errorf("create_session: %q isError=%v", text, isErr)
	}
	e.waha.mu.Lock()
	created, _ := json.Marshal(e.waha.created)
	e.waha.mu.Unlock()
	if s := string(created); !strings.Contains(s, `"name":"baru"`) || !strings.Contains(s, `"fullSync":true`) || !strings.Contains(s, "/webhook/waha/vps1") {
		t.Errorf("sesi yang dibuat: %s", s)
	}

	// Hapus: pratinjau dulu, kode terikat ke sesi dan sekali pakai.
	preview := func(session string) (string, string) {
		t.Helper()
		// confirm=true dari versi lama tidak boleh langsung menghapus.
		text, isErr := call("delete_session", map[string]any{"session": session, "confirm": true})
		m := codeRe.FindStringSubmatch(text)
		if isErr || m == nil || !strings.Contains(text, "BELUM dihapus") {
			t.Fatalf("pratinjau: %q isError=%v", text, isErr)
		}
		return text, m[1]
	}
	set("STOPPED")
	text, code := preview("nomor2")
	if !strings.Contains(text, "webhook sistem ini: off") || !strings.Contains(text, "aplikasi lain") || !strings.Contains(text, "Perangkat tertaut") {
		t.Errorf("peringatan pratinjau: %s", text)
	}
	for _, args := range []map[string]any{
		{"session": "nomor2", "confirm_code": "salah"},
		{"session": "nomor3", "confirm_code": code},
	} {
		if text, isErr := call("delete_session", args); !isErr {
			t.Errorf("kode salah diterima %v: %s", args, text)
		}
	}
	actions()
	if text, isErr := call("delete_session", map[string]any{"session": "nomor2", "confirm_code": code}); isErr {
		t.Errorf("hapus: %s", text)
	}
	if text, isErr := call("delete_session", map[string]any{"session": "nomor2", "confirm_code": code}); !isErr {
		t.Errorf("kode dipakai dua kali: %s", text)
	}
	actions("nomor2/delete")

	if _, err := e.app.SetWebhook(t.Context(), "vps1", "nomor3", true); err != nil {
		t.Fatal(err)
	}
	if text, _ := preview("nomor3"); !strings.Contains(text, "webhook sistem ini: on") || strings.Contains(text, "PERINGATAN") || strings.Contains(text, "Perangkat tertaut") {
		t.Errorf("pratinjau webhook on: %s", text)
	}
	set("MISSING")
	if text, isErr := call("delete_session", nomor2); !isErr {
		t.Errorf("hapus sesi yang tidak ada: %s", text)
	}

	// MCP admin memakai nama lama get_qr.
	set("FAILED")
	_, out := e.callTool(t, "/mcp/admin", "token-admin", "get_qr", nomor2)
	if text, isErr := resultText(t, out); isErr || !strings.Contains(text, "restart_session, lalu get_qr") {
		t.Errorf("get_qr admin: %q", text)
	}
}
