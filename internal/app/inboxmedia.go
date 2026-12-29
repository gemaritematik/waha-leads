package app

import (
	"context"
	"errors"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/waha"
)

// maxMediaSize: batas media yang bisa dibuka di halaman Chat.
const maxMediaSize = 100 << 20

// InboxMedia membuka gambar, video, suara, atau dokumen dari satu pesan. WAHA
// mengunduhnya dari WhatsApp saat diminta; di sini tidak disimpan. Pemanggil
// menutup Body-nya.
func (a *App) InboxMedia(ctx context.Context, server, session, chat, id string) (*waha.Media, error) {
	acc, err := a.inboxAccount(ctx, server, session)
	if err != nil {
		return nil, err
	}
	chatID, err := a.ContactChatID(ctx, strings.TrimSpace(chat))
	if err != nil {
		return nil, err
	}
	if !privateChat(chatID) && !IsGroup(chatID) {
		return nil, errors.New("hanya media dari chat pribadi dan grup yang bisa dibuka di sini")
	}
	_, c, err := a.Client(acc.Server)
	if err != nil {
		return nil, err
	}
	m, err := c.OpenMedia(ctx, acc.Session, chatID, id, a.Fetcher)
	if err != nil {
		return nil, err
	}
	if m.Size > maxMediaSize {
		m.Body.Close()
		return nil, errors.New("media terlalu besar untuk dibuka di sini (maksimal 100 MB); buka di HP")
	}
	return m, nil
}
