package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/store"
)

// Siapa yang sedang memegang percakapan: AI (auto balas) atau CS. Tidak
// disimpan sendiri; dihitung dari aturan yang dipakai auto balas, jadi yang
// tampil selalu sama dengan yang terjadi.

const (
	HandlerAI = "ai"
	HandlerCS = "cs"

	maxHandlers = 1000
)

// HandlerRef: satu leads di satu nomor. Server dan Session kosong = nomor yang
// memegang leads itu.
type HandlerRef struct {
	Server  string `json:"server"`
	Session string `json:"session"`
	LeadID  int64  `json:"lead_id"`
}

type Handler struct {
	HandlerRef
	Handler string `json:"handler"`
	// CanAssign: bisa dipindah antara AI dan CS. false = auto balas memang tidak
	// berlaku untuk kontak ini; alasannya di Reason.
	CanAssign bool   `json:"can_assign"`
	Reason    string `json:"reason,omitempty"`
	Until     int64  `json:"until"` // kapan kembali ke AI; -1 = sampai diserahkan, 0 = tidak diketahui
	Auto      bool   `json:"auto"`  // AI langsung mengirim; false = draft ditinjau dulu
	// NeedsHuman: AI meminta CS menjawab pesan terakhirnya.
	NeedsHuman bool `json:"needs_human"`
}

func (a *App) Handlers(ctx context.Context, refs []HandlerRef) ([]Handler, error) {
	if len(refs) > maxHandlers {
		return nil, errors.New("terlalu banyak leads sekaligus")
	}
	pauses, err := a.Store.ReplyPauses(ctx, a.now())
	if err != nil {
		return nil, err
	}
	numbers, err := a.Store.ReplyNumbers(ctx)
	if err != nil {
		return nil, err
	}
	help, err := a.Store.NeedsHuman(ctx)
	if err != nil {
		return nil, err
	}
	out := []Handler{}
	for _, r := range refs {
		l, err := a.Store.GetLead(ctx, r.LeadID)
		if errors.Is(err, store.ErrNotFound) {
			continue // baru saja dihapus
		}
		if err != nil {
			return nil, err
		}
		h := Handler{HandlerRef: r, Handler: HandlerCS}
		server, session := r.Server, r.Session
		if session == "" {
			server, session = l.WAServer, l.WASession
		}
		if session == "" {
			h.Reason = "Belum dipegang nomor WhatsApp mana pun."
			out = append(out, h)
			continue
		}
		why, err := a.Store.ReplyBlocked(ctx, server, session, l.Phone, l.ID, a.now())
		if err != nil {
			return nil, err
		}
		h.Reason = store.ReplyBlocks[why]
		h.CanAssign = why == "" || why == "dijeda" || why == "cs"
		if why == "" {
			h.Handler = HandlerAI
		}
		h.Auto = slices.ContainsFunc(numbers, func(n store.ReplyNumber) bool { return n.Server == server && n.Session == session && n.Auto })
		if why == "dijeda" {
			for _, p := range pauses {
				if p.Server == server && p.Session == session && p.Contact == l.Phone {
					h.Until, h.Reason = p.Until, p.Reason
				}
			}
		}
		h.NeedsHuman = slices.ContainsFunc(help, func(j store.Reply) bool {
			return j.Server == server && j.Session == session && (j.LeadID == l.ID || j.Contact == l.Phone)
		})
		out = append(out, h)
	}
	return out, nil
}

type AssignResult struct {
	Updated int `json:"updated"`
	// Skipped: auto balas tidak berlaku untuk kontaknya, jadi tetap di CS.
	Skipped int `json:"skipped"`
}

// AssignHandler menyerahkan percakapan ke AI, atau ke CS sampai diserahkan
// lagi. Tidak mengirim pesan; AI menjawab mulai pesan pelanggan berikutnya.
func (a *App) AssignHandler(ctx context.Context, refs []HandlerRef, to string) (*AssignResult, error) {
	if to != HandlerAI && to != HandlerCS {
		return nil, errors.New("pemegang: ai atau cs")
	}
	if len(refs) == 0 {
		return nil, errors.New("pilih leads dulu")
	}
	list, err := a.Handlers(ctx, refs)
	if err != nil {
		return nil, err
	}
	out := &AssignResult{Skipped: len(refs) - len(list)}
	for _, h := range list {
		if !h.CanAssign {
			out.Skipped++
			continue
		}
		if h.Handler != to || to == HandlerCS && h.Until != -1 {
			in := ReplyPauseInput{Server: h.Server, Session: strings.TrimSpace(h.Session), LeadID: h.LeadID, Resume: to == HandlerAI}
			if _, err := a.PauseReply(ctx, in); err != nil {
				return out, err
			}
		}
		out.Updated++
	}
	return out, nil
}
