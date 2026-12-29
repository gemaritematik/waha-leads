package httpapi

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
)

const (
	widgetURI  = "ui://gemarileads/qr-login.html"
	widgetMIME = "text/html;profile=mcp-app"
	fakeQR     = "iVBORw0KGgo=" // QR dari WAHA tiruan
)

type uiMeta struct {
	UI struct {
		ResourceURI   string
		Visibility    []string
		CSP           map[string][]string
		PrefersBorder bool
	}
	QR struct{ MimeType, Data string }
}

func TestWidgetQR(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&logs)
	t.Cleanup(func() { slog.SetDefault(old); log.SetOutput(os.Stderr) })

	e, _ := setupChatGPT(t)
	access := connectChatGPT(t, e)
	get := func(method, params string, out any) {
		t.Helper()
		code, res := e.rpc(t, access, method, params)
		if code != 200 || json.Unmarshal(res, out) != nil {
			t.Fatalf("%s: %d %s", method, code, res)
		}
	}

	// Descriptor: hanya get_session_qr yang punya widget, dan status hanya untuk widget.
	var tools struct {
		Tools []struct {
			Name string
			Meta uiMeta `json:"_meta"`
		}
	}
	get("tools/list", `{}`, &tools)
	for _, tool := range tools.Tools {
		uri, visible := tool.Meta.UI.ResourceURI, tool.Meta.UI.Visibility
		if (tool.Name == "get_session_qr") != (uri == widgetURI) {
			t.Errorf("%s: resourceUri %q", tool.Name, uri)
		}
		if appOnly := len(visible) == 1 && visible[0] == "app"; appOnly != (tool.Name == "get_session_status") {
			t.Errorf("%s: visibility %v", tool.Name, visible)
		}
	}

	var list struct {
		Resources []struct{ URI, MimeType string }
	}
	get("resources/list", `{}`, &list)
	if len(list.Resources) != 1 || list.Resources[0].URI != widgetURI || list.Resources[0].MimeType != widgetMIME {
		t.Errorf("resources/list: %+v", list)
	}
	var read struct {
		Contents []struct {
			URI, MimeType, Text string
			Meta                uiMeta `json:"_meta"`
		}
	}
	get("resources/read", `{"uri":"`+widgetURI+`"}`, &read)
	if len(read.Contents) != 1 {
		t.Fatalf("resources/read: %+v", read)
	}
	c := read.Contents[0]
	if c.URI != widgetURI || c.MimeType != widgetMIME || !strings.HasPrefix(c.Text, "<!doctype html>") || !c.Meta.UI.PrefersBorder {
		t.Errorf("resource: %s %s %+v", c.URI, c.MimeType, c.Meta)
	}
	if d := c.Meta.UI.CSP["connectDomains"]; d == nil || len(d) != 0 {
		t.Errorf("csp: %+v", c.Meta.UI.CSP)
	}
	// Widget tidak memuat atau menghubungi apa pun di luar host.
	for _, bad := range []string{"http://", "https://", "fetch(", "XMLHttpRequest", "console."} {
		if strings.Contains(c.Text, bad) {
			t.Errorf("widget memuat %q", bad)
		}
	}

	type result struct {
		IsError           bool
		Content           []struct{ Type, Text, Data string }
		StructuredContent map[string]any
		Meta              uiMeta `json:"_meta"`
	}
	call := func(name, args string) (r result) {
		t.Helper()
		get("tools/call", `{"name":"`+name+`","arguments":`+args+`}`, &r)
		return r
	}
	set := func(status string) {
		e.waha.mu.Lock()
		e.waha.statuses = map[string]string{"nomor2": status}
		e.waha.mu.Unlock()
	}

	set("SCAN_QR_CODE")
	r := call("get_session_qr", `{"session":"nomor2"}`)
	if r.Meta.QR.Data != fakeQR || r.Meta.QR.MimeType != "image/png" || len(r.Content) != 2 || r.Content[1].Data != fakeQR {
		t.Errorf("QR harus persis dari WAHA: %+v", r)
	}
	// Status dibaca model juga, jadi tidak boleh memuat QR.
	state, _ := json.Marshal(r.StructuredContent)
	if strings.Contains(string(state), fakeQR) || r.StructuredContent["status"] != "SCAN_QR_CODE" || r.StructuredContent["server"] != "vps1" ||
		r.StructuredContent["generated_at"] == nil {
		t.Errorf("structuredContent: %s", state)
	}
	for _, status := range []string{"STARTING", "SCAN_QR_CODE", "WORKING", "FAILED", "STOPPED"} {
		set(status)
		r := call("get_session_status", `{"session":"nomor2"}`)
		if r.IsError || r.StructuredContent["status"] != status || r.Meta.QR.Data != "" {
			t.Errorf("status %s: %+v", status, r)
		}
		if status == "SCAN_QR_CODE" {
			continue
		}
		if r := call("get_session_qr", `{"session":"nomor2"}`); r.StructuredContent["status"] != status || r.Meta.QR.Data != "" {
			t.Errorf("get_session_qr %s: %+v", status, r)
		}
	}
	set("MISSING")
	for _, name := range []string{"get_session_status", "get_session_qr"} {
		if r := call(name, `{"session":"nomor2"}`); !r.IsError {
			t.Errorf("%s untuk sesi yang tidak ada: %+v", name, r)
		}
	}

	// Tanpa token, widget dan QR tidak bisa diambil; endpoint lain tidak berubah.
	for _, body := range []string{`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"` + widgetURI + `"}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_session_qr","arguments":{"session":"nomor2"}}}`} {
		resp, err := http.Post(e.srv.URL+"/mcp/chatgpt", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("tanpa token: %d", resp.StatusCode)
		}
	}
	set("SCAN_QR_CODE")
	_, res := e.callTool(t, "/mcp/admin", "token-admin", "get_qr", map[string]any{"session": "nomor2"})
	if b, _ := json.Marshal(res); strings.Contains(string(b), "structuredContent") {
		t.Errorf("get_qr admin berubah: %s", b)
	}
	if strings.Contains(logs.String(), fakeQR) {
		t.Error("QR masuk log")
	}
}
