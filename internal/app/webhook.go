package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/waha"
)

// Status webhook sistem ini di satu sesi WAHA.
const (
	WebhookOn       = "on"       // terpasang dengan URL dan rahasia yang benar
	WebhookOff      = "off"      // belum terpasang
	WebhookOutdated = "outdated" // terpasang tapi URL/rahasia/event lama
	WebhookUnknown  = "unknown"  // tidak bisa dibaca dari WAHA
)

// webhookPrefix: semua URL webhook milik sistem ini diawali ini, apa pun
// nama server dan rahasianya. Dipakai untuk mengenali webhook kita di antara
// webhook aplikasi lain di sesi yang sama.
func (a *App) webhookPrefix() string {
	if a.Cfg.WebhookBaseURL == "" {
		return ""
	}
	return a.Cfg.WebhookBaseURL + "/webhook/waha/"
}

// parseConfig membaca config mentah sesi. ok=false kalau WAHA tidak
// menyertakan config sama sekali (perlu dibaca per sesi).
func parseConfig(raw json.RawMessage) (cfg map[string]any, ok bool, err error) {
	if raw == nil {
		return nil, false, nil
	}
	cfg = map[string]any{}
	if string(raw) == "null" {
		return cfg, true, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, false, fmt.Errorf("config sesi tidak terbaca: %w", err)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	return cfg, true, nil
}

func hooksOf(cfg map[string]any) []any {
	list, _ := cfg["webhooks"].([]any)
	return list
}

func hookURL(h any) string {
	m, _ := h.(map[string]any)
	u, _ := m["url"].(string)
	return u
}

func hasEvents(h any, want []string) bool {
	m, _ := h.(map[string]any)
	got, _ := m["events"].([]any)
	have := map[string]bool{}
	for _, e := range got {
		if s, ok := e.(string); ok {
			have[s] = true
		}
	}
	for _, w := range want {
		if !have[w] && !have["*"] {
			return false
		}
	}
	return true
}

// webhookState menilai config satu sesi.
func (a *App) webhookState(server string, cfg map[string]any) string {
	prefix, want := a.webhookPrefix(), a.WebhookURL(server)
	if prefix == "" {
		return WebhookUnknown
	}
	state := WebhookOff
	for _, h := range hooksOf(cfg) {
		u := hookURL(h)
		if !strings.HasPrefix(u, prefix) {
			continue
		}
		if u == want && hasEvents(h, waha.WebhookEvents) {
			return WebhookOn
		}
		state = WebhookOutdated
	}
	return state
}

// sessionConfig mengambil config sesi, dari daftar kalau ada, kalau tidak per sesi.
func sessionConfig(ctx context.Context, c *waha.Client, s waha.Session) (map[string]any, error) {
	cfg, ok, err := parseConfig(s.Config)
	if err != nil || ok {
		return cfg, err
	}
	d, err := c.GetSession(ctx, s.Name)
	if err != nil {
		return nil, err
	}
	cfg, ok, err = parseConfig(d.Config)
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]any{}, nil
	}
	return cfg, nil
}

// SetWebhook memasang (on=true) atau melepas webhook sistem ini di satu sesi.
// Webhook lain di sesi itu dibiarkan. WAHA me-restart sesi yang sedang jalan.
func (a *App) SetWebhook(ctx context.Context, server, session string, on bool) (string, error) {
	defer a.resetInbox() // daftar nomor di halaman Chat ikut berubah
	if a.webhookPrefix() == "" {
		return "", errors.New("PUBLIC_URL belum diisi di server, jadi alamat webhook tidak diketahui")
	}
	server, c, err := a.Client(server)
	if err != nil {
		return "", err
	}
	s, err := c.GetSession(ctx, session)
	if err != nil {
		return "", fmt.Errorf("baca sesi %s: %w", session, err)
	}
	cfg, _, err := parseConfig(s.Config)
	if err != nil {
		return "", err
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	if st := a.webhookState(server, cfg); (on && st == WebhookOn) || (!on && st == WebhookOff) {
		return st, nil // sudah sesuai, tidak perlu restart sesi
	}

	keep := []any{}
	for _, h := range hooksOf(cfg) {
		if !strings.HasPrefix(hookURL(h), a.webhookPrefix()) {
			keep = append(keep, h)
		}
	}
	if on {
		keep = append(keep, map[string]any{"url": a.WebhookURL(server), "events": waha.WebhookEvents})
	}
	cfg["webhooks"] = keep
	if err := c.UpdateSessionConfig(ctx, session, cfg); err != nil {
		return "", fmt.Errorf("perbarui config sesi %s: %w", session, err)
	}
	if on {
		return WebhookOn, nil
	}
	return WebhookOff, nil
}

// Keadaan penyimpanan chat (store NOWEB) satu sesi.
const (
	ChatStoreOn         = "on"
	ChatStoreNoFullSync = "no_full_sync" // aktif, tapi riwayat lama tidak ditarik penuh
	ChatStoreOff        = "off"
)

func chatStoreState(cfg map[string]any) string {
	noweb, _ := cfg["noweb"].(map[string]any)
	st, _ := noweb["store"].(map[string]any)
	on, _ := st["enabled"].(bool)
	full, _ := st["fullSync"].(bool)
	switch {
	case !on:
		return ChatStoreOff
	case !full:
		return ChatStoreNoFullSync
	}
	return ChatStoreOn
}

// EnableChatStore menyalakan penyimpanan chat (store NOWEB) dan full sync di
// sesi yang sudah ada. Config lain dibiarkan. WAHA me-restart sesi yang sedang
// jalan. Tombolnya eksplisit, jadi tidak ikut WAHA_NOWEB_FULL_SYNC.
func (a *App) EnableChatStore(ctx context.Context, server, session string) error {
	_, err := a.SetChatStore(ctx, server, session, true, true)
	return err
}

// ChatStoreState: keadaan penyimpanan chat satu sesi sekarang (ChatStoreOn, ...).
func (a *App) ChatStoreState(ctx context.Context, server, session string) (string, error) {
	_, c, err := a.Client(server)
	if err != nil {
		return "", err
	}
	s, err := c.GetSession(ctx, session)
	if err != nil {
		return "", fmt.Errorf("baca sesi %s: %w", session, err)
	}
	cfg, _, err := parseConfig(s.Config)
	if err != nil {
		return "", err
	}
	return chatStoreState(cfg), nil
}

// SetChatStore mengatur store NOWEB dan full sync satu sesi. changed = false
// berarti sudah sesuai, jadi sesi tidak di-restart.
func (a *App) SetChatStore(ctx context.Context, server, session string, enabled, fullSync bool) (changed bool, err error) {
	want := ChatStoreOff
	switch {
	case enabled && fullSync:
		want = ChatStoreOn
	case enabled:
		want = ChatStoreNoFullSync
	case fullSync:
		return false, errors.New("full sync butuh penyimpanan chat yang aktif")
	}
	defer a.resetInbox()
	_, c, err := a.Client(server)
	if err != nil {
		return false, err
	}
	s, err := c.GetSession(ctx, session)
	if err != nil {
		return false, fmt.Errorf("baca sesi %s: %w", session, err)
	}
	cfg, _, err := parseConfig(s.Config)
	if err != nil {
		return false, err
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	noweb, _ := cfg["noweb"].(map[string]any)
	if noweb == nil {
		noweb = map[string]any{}
	}
	if chatStoreState(cfg) == want {
		return false, nil
	}
	st, _ := noweb["store"].(map[string]any)
	if st == nil {
		st = map[string]any{}
	}
	st["enabled"], st["fullSync"] = enabled, fullSync
	noweb["store"] = st
	cfg["noweb"] = noweb
	if err := c.UpdateSessionConfig(ctx, session, cfg); err != nil {
		return false, fmt.Errorf("perbarui config sesi %s: %w", session, err)
	}
	return true, nil
}

// DeleteSession menghapus sesi dari WAHA. Leads dan chat tercatat tetap ada.
func (a *App) DeleteSession(ctx context.Context, server, session string) error {
	defer a.resetInbox()
	server, c, err := a.Client(server)
	if err != nil {
		return err
	}
	if err := c.DeleteSession(ctx, session); err != nil {
		return err
	}
	return a.forgetReplyNumber(ctx, server, session)
}
