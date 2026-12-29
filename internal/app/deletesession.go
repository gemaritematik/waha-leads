package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/waha"
)

type pendingDelete struct {
	Server, Session string
	Expires         time.Time
}

// DeletePreview: keadaan sesi yang akan dihapus dan kode untuk menghapusnya.
type DeletePreview struct {
	Server  string
	Session string
	Status  string
	Me      *waha.Me
	Webhook string // on, off, outdated, unknown
	Code    string
}

// PrepareDelete membaca sesi dan membuat kode konfirmasi. Sesi BELUM dihapus;
// panggil ConfirmDelete dengan kodenya.
func (a *App) PrepareDelete(ctx context.Context, server, session string) (*DeletePreview, error) {
	server, c, err := a.Client(server)
	if err != nil {
		return nil, err
	}
	s, err := c.GetSession(ctx, session)
	if err != nil {
		return nil, fmt.Errorf("sesi %s/%s tidak bisa dibaca: %w", server, session, err)
	}
	hook := WebhookUnknown
	if cfg, _, err := parseConfig(s.Config); err == nil {
		hook = a.webhookState(server, cfg)
	}
	code, err := randomCode()
	if err != nil {
		return nil, err
	}
	now := a.now()
	a.mu.Lock()
	for k, p := range a.deletes {
		if now.After(p.Expires) {
			delete(a.deletes, k)
		}
	}
	if a.deletes == nil {
		a.deletes = map[string]pendingDelete{}
	}
	a.deletes[code] = pendingDelete{Server: server, Session: session, Expires: now.Add(10 * time.Minute)}
	a.mu.Unlock()
	return &DeletePreview{Server: server, Session: session, Status: s.Status, Me: s.Me, Webhook: hook, Code: code}, nil
}

// ConfirmDelete menghapus sesi. Kode hanya berlaku sekali dan hanya untuk sesi
// yang dipratinjau.
func (a *App) ConfirmDelete(ctx context.Context, server, session, code string) error {
	server, _, err := a.Client(server)
	if err != nil {
		return err
	}
	a.mu.Lock()
	p, ok := a.deletes[code]
	ok = ok && p.Server == server && p.Session == session
	if ok {
		delete(a.deletes, code)
	}
	a.mu.Unlock()
	if !ok || a.now().After(p.Expires) {
		return errors.New("kode konfirmasi salah, sudah dipakai, kedaluwarsa, atau untuk sesi lain; panggil lagi tanpa confirm_code untuk pratinjau baru")
	}
	return a.DeleteSession(ctx, server, session)
}
