package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/sodikinnaa/waha-leads/internal/store"
)

// Mengatur dan mencoba auto follow up lewat MCP. Dari dashboard: SetFollowUp.

// FollowUpChange: perubahan yang diminta. Yang nil tidak diubah.
type FollowUpChange struct {
	Enabled, Auto, IncludeInbound  *bool
	PersonaID                      *int64
	Scope                          *string
	Days                           []int
	StartHour, EndHour, DailyLimit *int
}

// ConfigureFollowUp menerapkan perubahan. Selama hasilnya menyala dan bisa
// mengirim tanpa ditinjau, perubahan apa pun dipratinjau dulu dan butuh kode,
// kecuali mematikan. dry = pratinjau saja.
func (a *App) ConfigureFollowUp(ctx context.Context, ch FollowUpChange, code string, dry bool) (*ReplyPreview, error) {
	a.replyMu.Lock()
	defer a.replyMu.Unlock()
	before, err := a.FollowUp(ctx)
	if err != nil {
		return nil, err
	}
	after := before
	setIf(&after.Enabled, ch.Enabled)
	setIf(&after.Auto, ch.Auto)
	setIf(&after.IncludeInbound, ch.IncludeInbound)
	setIf(&after.PersonaID, ch.PersonaID)
	setIf(&after.Scope, ch.Scope)
	setIf(&after.StartHour, ch.StartHour)
	setIf(&after.EndHour, ch.EndHour)
	setIf(&after.DailyLimit, ch.DailyLimit)
	if ch.Days != nil {
		after.Days = ch.Days
	}
	if err := a.checkFollowUp(ctx, after); err != nil {
		return nil, err
	}
	q, err := a.Store.FollowUpQueue(ctx, store.Account{}, a.now())
	if err != nil {
		return nil, err
	}
	// Draft yang sudah disetujui ikut terkirim begitu fiturnya dinyalakan.
	releases := !before.Enabled && q.Pending > 0
	needs := after.Enabled && !reflect.DeepEqual(before, after) && (after.Auto || releases)
	if p, err := a.confirmChange("auto_follow_up", before, after, code, dry, needs, a.followEffects(ctx, after, q.Pending)); err != nil || p != nil {
		return p, err
	}
	if _, err := a.SetFollowUp(ctx, after); err != nil {
		return nil, err
	}
	return &ReplyPreview{Applied: true}, nil
}

func (a *App) followEffects(ctx context.Context, c FollowUpConfig, pending int) []string {
	if !c.Enabled {
		return []string{"Auto follow up mati: tidak ada draft baru dan tidak ada yang dikirim."}
	}
	name := "(tidak ada)"
	if p, err := a.Store.GetPersona(ctx, c.PersonaID); err == nil {
		name = p.Name
	}
	days := strings.Trim(strings.ReplaceAll(fmt.Sprint(c.Days), " ", ", "), "[]")
	who := map[string]string{"semua": "leads berstatus sudah_dichat, membalas, atau minat", "belum_balas": "leads berstatus sudah_dichat atau membalas", "minat": "leads berstatus minat"}[c.Scope]
	if c.IncludeInbound {
		who += ", TERMASUK kontak yang chat duluan (bisa jadi chat pribadi)"
	}
	how := "Draft ditinjau dulu di dashboard sebelum dikirim."
	if c.Auto {
		how = "Pesan dikirim otomatis TANPA ditinjau, kecuali yang isinya meragukan."
	}
	out := []string{how, fmt.Sprintf("AI menulis follow up untuk %s yang belum membalas pesan terakhir kita, di hari ke-%s, jam %02d-%02d WIB, paling banyak %d draft per hari, memakai persona %q.",
		who, days, c.StartHour, c.EndHour, c.DailyLimit, name), "Kontak yang minta berhenti (STOP) tidak pernah dihubungi."}
	if pending > 0 {
		out = append(out, fmt.Sprintf("%d draft yang sudah disetujui akan dikirim.", pending))
	}
	if p, err := a.Store.MainAIProvider(ctx); err == nil {
		out = append(out, "Isi chat leads itu dikirim ke penyedia AI \""+p.Name+"\".")
	}
	return out
}

type FollowUpTest struct {
	// Message: contoh pesan; kosong kalau kontaknya tidak boleh diproses AI.
	Message string `json:"message"`
	// NeedsReview: alasan draft ini tetap ditinjau walau modenya otomatis.
	NeedsReview string           `json:"needs_review,omitempty"`
	Persona     string           `json:"persona"`
	Lead        *LeadFollowState `json:"lead,omitempty"`
	Sent        bool             `json:"sent"` // selalu false
}

// TestFollowUp menulis contoh follow up tanpa menyimpan atau mengirim. persona
// 0 = persona yang dipilih; lead 0 = obrolan contoh.
func (a *App) TestFollowUp(ctx context.Context, persona, lead int64) (*FollowUpTest, error) {
	if persona == 0 {
		cfg, err := a.FollowUp(ctx)
		if err != nil {
			return nil, err
		}
		if persona = cfg.PersonaID; persona == 0 {
			return nil, errors.New("pilih persona; lihat list_personas")
		}
	}
	p, err := a.Store.GetPersona(ctx, persona)
	if err != nil {
		return nil, errors.New("persona tidak ditemukan; lihat list_personas")
	}
	out := &FollowUpTest{Persona: p.Name}
	if lead > 0 {
		l, err := a.Store.GetLead(ctx, lead)
		if err != nil {
			return nil, err
		}
		if out.Lead, err = a.leadFollowState(ctx, l); err != nil {
			return nil, err
		}
		if out.Lead.blocked {
			return out, nil // chat pribadi dan yang minta berhenti tidak dikirim ke AI
		}
	}
	out.Message, out.NeedsReview, err = a.TryPersona(ctx, *p, lead)
	return out, err
}
