package chatgpt

import (
	"context"
	"errors"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

// URL adalah alamat yang dimasukkan pemilik di ChatGPT; "" bila belum siap.
func (m *Module) URL() string {
	if m.status != StatusReady {
		return ""
	}
	return m.config.ResourceURL()
}

// Connections mengembalikan sambungan yang masih bisa dipakai, terbaru dulu.
// Sambungan yang mati karena akun berubah tidak ikut walaupun belum dicabut.
func (m *Module) Connections(ctx context.Context) ([]core.Connection, error) {
	if m.status != StatusReady {
		return nil, nil
	}
	all, err := m.store.ListConnections(ctx, m.now())
	if err != nil {
		return nil, err
	}
	var active []core.Connection
	for _, c := range all {
		switch err := m.users.CheckUser(ctx, c.UserID, c.UserVersion); {
		case errors.Is(err, core.ErrUserInvalid):
		case err != nil:
			return nil, err
		default:
			active = append(active, c)
		}
	}
	return active, nil
}

// Disconnect memutus satu sambungan. ID tidak dikenal = tidak apa-apa.
func (m *Module) Disconnect(ctx context.Context, id string) error {
	if m.status != StatusReady {
		return nil
	}
	if err := m.store.RevokeGrant(ctx, id, core.RevokedByOwner, m.now()); err != nil {
		return err
	}
	m.log.Info("chatgpt: sambungan diputus dari dashboard")
	return nil
}
