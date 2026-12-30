package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/store"
)

// answerMaxAge: pesan pelanggan yang lebih lama dari ini tidak dijawab lewat
// "Balas dengan AI". Lebih longgar dari auto balas karena orang menyetujuinya.
const answerMaxAge = 7 * 24 * time.Hour

var answerStops = map[string]string{
	"kosong":   "tidak ada pesan pelanggan yang belum dijawab",
	"proses":   "AI sedang menyiapkan atau mengirim balasan untuk chat ini; tunggu sebentar",
	"tinjau":   "sudah ada draft yang menunggu ditinjau; kirim atau buang di halaman Auto balas",
	"terkirim": "balasan untuk pesan ini sudah terkirim",
	"pasti":    "hasil kirim terakhir tidak pasti dan pesannya mungkin sudah sampai; cek chatnya, lalu balas sendiri kalau belum",
}

// checkAnswer: pesan yang belum dijawab, atau alasan AI tidak boleh menjawabnya.
func (a *App) checkAnswer(ctx context.Context, ref HandlerRef) (*store.Lead, *store.ReplyNumber, *store.Unanswered, error) {
	fail := func(e error) (*store.Lead, *store.ReplyNumber, *store.Unanswered, error) { return nil, nil, nil, e }
	l, err := a.Store.GetLead(ctx, ref.LeadID)
	if err != nil {
		return fail(err)
	}
	if strings.TrimSpace(ref.Session) == "" {
		ref.Server, ref.Session = l.WAServer, l.WASession
	}
	acc, err := a.LeadAccount(ref.Server, ref.Session)
	if err != nil {
		return fail(err)
	}
	if acc[1] == "" {
		return fail(errors.New("leads ini belum dipegang nomor WhatsApp mana pun"))
	}
	// Pesan atau balasan CS yang webhook-nya terlewat harus terbaca dulu.
	a.syncReplyChat(ctx, &store.Reply{Server: acc[0], Session: acc[1]}, l)
	why, err := a.Store.ReplyBlocked(ctx, acc[0], acc[1], l.Phone, l.ID, a.now())
	if err != nil {
		return fail(err)
	}
	u, err := a.Store.Unanswered(ctx, acc[0], acc[1], l)
	if err != nil {
		return fail(err)
	}
	switch {
	case why == "cs" || why == "dijeda":
		return fail(errors.New("chat ini sedang dipegang CS. Pilih AI dulu, lalu coba lagi"))
	case why != "":
		return fail(errors.New(store.ReplyBlocks[why]))
	case u.Stop != "":
		return fail(errors.New(answerStops[u.Stop]))
	case a.now().Sub(time.Unix(u.Messages[len(u.Messages)-1].TS, 0)) > answerMaxAge:
		return fail(errors.New("pesan pelanggannya sudah lebih dari 7 hari; balas sendiri"))
	}
	n, err := a.replyNumber(ctx, acc[0], acc[1])
	if err != nil {
		return fail(errors.New(store.ReplyBlocks["nomor_mati"]))
	}
	if why, _ := a.numberUnable(ctx, n, l.Phone); why != "" {
		return fail(errors.New(why))
	}
	cfg, err := a.ReplyConfig(ctx)
	if err != nil {
		return fail(err)
	}
	return l, n, u, a.contactLimit(ctx, cfg, acc[0], acc[1], l.Phone)
}

// AnswerLead: AI menjawab semua pesan leads yang belum dijawab. Tanpa kode
// hasilnya hanya ditunjukkan dan tidak ada yang disimpan; dengan kode teks itu
// persis dikirim, sekali.
func (a *App) AnswerLead(ctx context.Context, ref HandlerRef, code string) (*RetryPreview, error) {
	if code != "" {
		a.replyMu.Lock()
		p, ok := a.retries[code]
		delete(a.retries, code)
		a.replyMu.Unlock()
		if !ok || a.now().After(p.Expires) || p.Want == nil || p.Reply.LeadID != ref.LeadID {
			return nil, errRetryCode
		}
		ref.Server, ref.Session = p.Reply.Server, p.Reply.Session
		l, _, _, err := a.checkAnswer(ctx, ref)
		if err != nil {
			return nil, err
		}
		id, ok, err := a.Store.AnswerNow(ctx, l, p.Want, &p.Reply, a.now())
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("ada pesan baru atau keadaannya berubah sejak pratinjau; buat balasan baru")
		}
		for _, u := range p.Usage {
			_ = a.Store.AddReplyUsage(context.WithoutCancel(ctx), id, u)
		}
		return &RetryPreview{ReplyID: id, Queued: true, Incoming: p.Reply.Incoming, Reply: p.Reply.Body, Result: "disetujui", To: p.Reply.Contact, Session: p.Reply.Session, Note: retryQueued}, nil
	}
	l, n, u, err := a.checkAnswer(ctx, ref)
	if err != nil {
		return nil, err
	}
	last, bodies := u.Messages[len(u.Messages)-1], []string{}
	for _, m := range u.Messages {
		bodies = append(bodies, m.Body)
	}
	j := &store.Reply{ID: u.ID, Rev: u.Rev, Server: last.Server, Session: last.Session, ChatID: last.ChatID, Contact: l.Phone, LeadID: l.ID, FirstTS: u.Messages[0].TS, LastTS: last.TS, Incoming: strings.Join(bodies, "\n")}
	return a.previewReply(ctx, j, l, n, "Diminta orang", u)
}
