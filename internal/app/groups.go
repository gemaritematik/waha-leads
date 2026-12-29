package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/phone"
	"github.com/sodikinnaa/waha-leads/internal/waha"
)

// Grup di halaman Chat: hanya dibaca langsung dari WAHA. Tidak ada yang dicatat
// ke database, jadi leads, statistik, dan auto kirim tidak terpengaruh.

const (
	groupNamesTTL = 2 * time.Minute
	lidMissTTL    = 10 * time.Minute
	// sendersTimeout: batas mencari nomor semua pengirim di satu grup, supaya
	// isi grup tetap tampil walau WAHA lambat.
	sendersTimeout = 8 * time.Second
)

type groupNames struct {
	at   time.Time
	list []waha.Group
}

// IsGroup: chatId grup WhatsApp.
func IsGroup(chatID string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(chatID)), "@g.us")
}

// InboxGroups: seperti InboxChats, tapi berisi grup.
func (a *App) InboxGroups(ctx context.Context, server, session string, limit int) (chats []InboxChat, warnings []string, needStore []Account, err error) {
	return a.inboxList(ctx, server, session, limit, a.sessionGroups)
}

// sessionGroups meminta ringkasan khusus grup yang diikuti nomor ini, supaya
// grup sepi tidak tergeser chat pribadi yang ramai (dan sebaliknya).
func (a *App) sessionGroups(ctx context.Context, t Account, limit int) ([]InboxChat, error) {
	_, c, err := a.Client(t.Server)
	if err != nil {
		return nil, err
	}
	groups, err := a.joinedGroups(ctx, c, t)
	if err != nil || len(groups) == 0 {
		return nil, err
	}
	ids, names := make([]string, 0, len(groups)), map[string]string{}
	for _, g := range groups {
		ids = append(ids, g.ID)
		names[g.ID] = g.Name
	}
	chats, err := c.GroupsOverview(ctx, t.Session, ids, limit)
	if err != nil {
		return nil, err
	}
	out := make([]InboxChat, 0, len(chats))
	for _, ch := range chats {
		if !IsGroup(ch.ID) {
			continue
		}
		r := inboxChat(t, ch)
		// Nama di ringkasan WAHA sering kosong untuk grup.
		if n := names[ch.ID]; n != "" {
			r.Name = n
		}
		out = append(out, r)
	}
	return out, nil
}

// joinedGroups: grup yang diikuti satu nomor, disimpan sebentar.
func (a *App) joinedGroups(ctx context.Context, c *waha.Client, t Account) ([]waha.Group, error) {
	key := t.Server + "/" + t.Session
	a.inbox.groupMu.Lock()
	g, ok := a.inbox.groups[key]
	a.inbox.groupMu.Unlock()
	if ok && time.Since(g.at) < groupNamesTTL {
		return g.list, nil
	}
	list, err := c.Groups(ctx, t.Session)
	if err != nil || len(list) == 0 { // kosong bisa berarti WAHA belum selesai sinkron
		return nil, err
	}
	a.inbox.groupMu.Lock()
	defer a.inbox.groupMu.Unlock()
	if a.inbox.groups == nil {
		a.inbox.groups = map[string]groupNames{}
	}
	a.inbox.groups[key] = groupNames{at: time.Now(), list: list}
	return list, nil
}

// groupMessages: isi satu grup, urut dari lama ke baru, dengan pengirimnya.
func (a *App) groupMessages(ctx context.Context, acc Account, chatID string, limit int) ([]InboxMessage, error) {
	_, c, err := a.Client(acc.Server)
	if err != nil {
		return nil, err
	}
	msgs, err := c.GroupMessages(ctx, acc.Session, chatID, limit)
	if err != nil {
		return nil, err
	}
	type sender struct{ name, phone string }
	senders := map[string]*sender{}
	out, quotes := make([]InboxMessage, 0, len(msgs)), map[string]*waha.ReplyTo{}
	for i := len(msgs) - 1; i >= 0; i-- { // WAHA: terbaru dulu
		m := msgs[i]
		r := InboxMessage{ID: m.ID, FromMe: m.FromMe, Body: m.Body, TS: m.Timestamp, HasMedia: m.HasMedia, MediaType: m.MediaType(), MediaName: m.MediaName()}
		if m.ReplyTo != nil {
			quotes[m.ID] = m.ReplyTo
		}
		if !m.FromMe {
			id, pn, name := m.Sender()
			r.SenderID = id
			s := senders[id]
			if s == nil {
				s = &sender{}
				senders[id] = s
			}
			if n := phone.FromChatID(pn); n != "" {
				s.phone = n
			}
			if name != "" {
				s.name = name // nama terbaru yang dipakai
			}
		}
		out = append(out, r)
	}

	// Nomor hanya dicari untuk pengirim tanpa nama: sekali per orang, bukan per pesan.
	lctx, cancel := context.WithTimeout(ctx, sendersTimeout)
	defer cancel()
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for id, s := range senders {
		if s.name != "" || s.phone != "" {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.phone = a.senderPhone(lctx, c, acc, id)
		}()
	}
	wg.Wait()
	for _, s := range senders {
		if s.name == "" && s.phone != "" {
			if l, err := a.Store.GetLeadByPhone(ctx, s.phone); err == nil {
				s.name = l.Name
			}
		}
	}
	for i := range out {
		if s := senders[out[i].SenderID]; s != nil && !out[i].FromMe {
			out[i].SenderName, out[i].SenderPhone = s.name, s.phone
		}
	}
	addQuotes(out, quotes, acc.Phone)
	for i := range out {
		if q := out[i].Quote; q != nil && q.From == "contact" {
			q.From = "" // di grup penulisnya bisa siapa saja
		}
	}
	return out, nil
}

// senderPhone: seperti chatPhone, tapi @lid yang tidak dikenal juga diingat
// sebentar. Grup dibaca ulang tiap 10 detik dan anggotanya bisa ratusan.
func (a *App) senderPhone(ctx context.Context, c *waha.Client, acc Account, id string) string {
	key := acc.Server + "/" + acc.Session + "/" + id
	a.inbox.lidMu.Lock()
	missed, ok := a.inbox.lidMiss[key]
	a.inbox.lidMu.Unlock()
	if ok && time.Since(missed) < lidMissTTL {
		return ""
	}
	n := a.chatPhone(ctx, c, acc.Server, acc.Session, id)
	if n == "" && ctx.Err() == nil {
		a.inbox.lidMu.Lock()
		if a.inbox.lidMiss == nil {
			a.inbox.lidMiss = map[string]time.Time{}
		}
		a.inbox.lidMiss[key] = time.Now()
		a.inbox.lidMu.Unlock()
	}
	return n
}
