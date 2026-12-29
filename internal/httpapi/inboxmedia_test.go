package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/sodikinnaa/waha-leads/internal/app"
)

// Media di halaman Chat: diunduh lewat WAHA kita sendiri dengan API key-nya,
// walau WAHA menulis alamat file dengan host lain.
func TestInboxMedia(t *testing.T) {
	e := setup(t)
	const chat, id = "6282222222222@c.us", "false_6282222222222@c.us_FOTO"
	media := map[string]any{"url": "http://localhost:3000/api/files/nomor1/" + id + ".jpg", "mimetype": "image/jpeg"}
	status, gotKey := 200, ""
	mux := http.NewServeMux()
	config := json.RawMessage(`{}`)
	session := func() map[string]any {
		return map[string]any{"name": "nomor1", "status": "WORKING", "config": config}
	}
	mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode([]any{session()}) })
	mux.HandleFunc("GET /api/sessions/nomor1", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(session()) })
	mux.HandleFunc("PUT /api/sessions/nomor1", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Config json.RawMessage }
		json.NewDecoder(r.Body).Decode(&in)
		config = in.Config
		json.NewEncoder(w).Encode(session())
	})
	mux.HandleFunc("GET /api/nomor1/chats/{chat}/messages", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]any{map[string]any{"id": id, "timestamp": 1, "from": chat, "hasMedia": true, "media": map[string]any{"url": nil, "mimetype": "image/jpeg", "filename": nil}}})
	})
	mux.HandleFunc("GET /api/nomor1/chats/{chat}/messages/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("chat") != chat || r.PathValue("id") != id || r.URL.Query().Get("downloadMedia") != "true" {
			http.Error(w, "{}", 404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": id, "hasMedia": true, "media": media})
	})
	mux.HandleFunc("GET /api/files/nomor1/{file}", func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Api-Key")
		w.WriteHeader(status)
		fmt.Fprint(w, "isi-gambar "+r.PathValue("file"))
	})
	waha := httptest.NewServer(mux)
	defer waha.Close()
	key := "kunci-waha"
	if _, _, err := e.app.UpdateServer(context.Background(), "vps1", app.ServerInput{URL: waha.URL, APIKey: &key}); err != nil {
		t.Fatal(err)
	}
	call := adminLogin(t, e)
	path := func(id string) string {
		return "/api/inbox/media?" + url.Values{"server": {"vps1"}, "session": {"nomor1"}, "chat": {chat}, "id": {id}}.Encode()
	}
	if code := call("GET", path(id), nil, nil); code != 403 {
		t.Fatalf("nomor tanpa webhook harus 403, dapat %d", code)
	}
	e.app.Cfg.PublicURL, e.app.Cfg.WebhookBaseURL = "https://leads.example.com", "https://leads.example.com"
	if _, err := e.app.SetWebhook(context.Background(), "vps1", "nomor1", true); err != nil {
		t.Fatal(err)
	}

	var room struct{ Messages []app.InboxMessage }
	if code := call("GET", "/api/inbox/messages?server=vps1&session=nomor1&chat="+chat, nil, &room); code != 200 || len(room.Messages) != 1 || room.Messages[0].MediaType != "image/jpeg" {
		t.Fatalf("jenis media harus ikut: %d %+v", code, room)
	}

	tok, _, err := e.app.Store.CreateAdminSession(context.Background(), 1e12)
	if err != nil {
		t.Fatal(err)
	}
	get := func(id, tok string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", e.srv.URL+path(id), nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	resp, body := get(id, tok)
	if resp.StatusCode != 200 || body != "isi-gambar "+id+".jpg" || gotKey != key {
		t.Fatalf("media: %d %q key=%q", resp.StatusCode, body, gotKey)
	}
	if h := resp.Header; h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Disposition") != "attachment" {
		t.Fatalf("header: %v", h)
	}
	if resp, _ := get(id, "salah"); resp.StatusCode != 401 {
		t.Fatalf("tanpa login: %d", resp.StatusCode)
	}
	for _, bad := range []string{"../../../sessions", "a/b", "x?y"} {
		if resp, _ := get(bad, tok); resp.StatusCode != 400 {
			t.Errorf("%q harus ditolak: %d", bad, resp.StatusCode)
		}
	}
	// Alamat luar yang bukan https, jalur naik, file hilang, dan media kedaluwarsa.
	for _, u := range []any{"http://127.0.0.1/rahasia", "http://x/api/files/../sessions", nil} {
		media["url"] = u
		if resp, body := get(id, tok); resp.StatusCode != 400 || !strings.Contains(body, "tidak bisa diambil") {
			t.Errorf("%v: %d %s", u, resp.StatusCode, body)
		}
	}
	media["url"], status = "http://localhost:3000/api/files/nomor1/x.jpg", 404
	if resp, _ := get(id, tok); resp.StatusCode != 400 {
		t.Errorf("file hilang: %d", resp.StatusCode)
	}
}
