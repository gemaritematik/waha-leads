package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/sodikinnaa/waha-leads/internal/app"
)

// structured: hasil sebagai structuredContent, dan JSON yang sama sebagai teks
// untuk klien yang belum membacanya.
func structured(v any) (*mcp.CallToolResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultStructured(v, string(b)), nil
}

const stateHelp = " state: disabled (dimatikan), paused (dijeda), error (menyala tapi terhalang), enabled (menyala tapi sedang tidak bekerja, mis. di luar jam aktif), " +
	"running (berjalan, belum terbukti berhasil), healthy (berjalan dan percobaan terakhirnya berhasil). Alasannya ada di problems."

// registerMonitor: keadaan sistem. Hanya membaca, tidak memakai kuota AI, dan
// tidak pernah memuat API key, URL webhook, atau rahasia lain.
func registerMonitor(s *server.MCPServer, a *app.App) {
	number := []mcp.ToolOption{
		mcp.WithString("server", mcp.Description("Hanya server WAHA ini.")),
		mcp.WithString("session", mcp.Description("Hanya nomor (sesi) ini, dari list_accounts. Kosong = semua.")),
	}
	tool := func(name, desc string, opts ...mcp.ToolOption) mcp.Tool {
		opts = append(opts, mcp.WithDescription(desc), mcp.WithReadOnlyHintAnnotation(true))
		return mcp.NewTool(name, opts...)
	}

	s.AddTool(tool("system_status", "Mulai dari sini untuk pertanyaan \"apakah semuanya jalan?\". Keadaan seluruh komponen sekarang: tiap nomor dan webhook-nya, penyedia AI dan modelnya, "+
		"auto balas, auto follow up, dan proses latar. state keseluruhan: healthy, degraded (ada yang bermasalah), atau error (tidak ada nomor yang bisa menerima pesan). "+
		"problems = daftar masalah beserta cara memperbaikinya."+stateHelp, number...),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			out, err := a.SystemStatus(ctx, accountArg(req))
			if err != nil {
				return errResult(err)
			}
			return structured(out)
		})

	s.AddTool(tool("webhook_status", "Webhook tiap nomor WhatsApp: terpasang atau tidak, kapan webhook dan pesan pelanggan terakhir diterima, jumlah hari ini, dan error terakhir. "+
		"Tanpa webhook, pesan masuk tidak diketahui dan AI tidak bisa membalas. Waktu kosong = belum ada sejak pencatatan ini dipasang."+stateHelp, number...),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			out, err := a.WebhookStatuses(ctx, accountArg(req))
			if err != nil {
				return errResult(err)
			}
			return structured(map[string]any{"sessions": out})
		})

	s.AddTool(tool("queue_status", "Isi antrean auto balas, auto follow up, dan auto kirim: pending (menunggu giliran), waiting_review (menunggu disetujui orang), processing, completed, failed, "+
		"handed_over (diserahkan ke CS), discarded. why_not_sent = alasan balasan tidak terkirim; why_skipped_contacts = alasan pesan dilewati sebelum masuk antrean, dihitung per kontak.",
		append(number, mcp.WithNumber("hours", mcp.Description("Rentang jam untuk yang sudah selesai, 1-720. Bawaan 24.")))...),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			hours, err := ranged(req, "hours", 24, 720)
			if err != nil {
				return errResult(err)
			}
			out, err := a.QueueStatus(ctx, accountArg(req), hours)
			if err != nil {
				return errResult(err)
			}
			return structured(out)
		})

	s.AddTool(tool("ai_usage_stats", "Statistik pemakaian AI: total permintaan, error, token, biaya USD, dan rata-rata latency; rincian per tujuan, penyedia, dan model; per hari; "+
		"auto balas per nomor; dan 10 error terakhir. unpriced = permintaan yang harga tokennya belum diisi di dashboard, jadi biayanya tidak ikut dihitung.",
		append(number, mcp.WithNumber("days", mcp.Description("Berapa hari terakhir termasuk hari ini, 1-365. Bawaan 7.")),
			mcp.WithString("purpose", mcp.Description("Hanya satu tujuan: auto_balas, draft (auto follow up), analisis, coba_auto_balas, coba_persona, atau tes. Server dan session hanya menyaring auto_reply_by_session.")))...),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			days, err := ranged(req, "days", 7, 365)
			if err != nil {
				return errResult(err)
			}
			out, err := a.AIUsageStats(ctx, strings.TrimSpace(req.GetString("purpose", "")), accountArg(req), days)
			if err != nil {
				return errResult(err)
			}
			return structured(out)
		})

	s.AddTool(tool("get_lead_ai_status", "Keadaan AI untuk satu leads, terutama untuk menjawab \"kenapa AI tidak membalas orang ini?\": boleh dihubungi atau sudah minta berhenti, "+
		"apakah pesan yang masuk sekarang akan dibalas dan apa penghalangnya, jeda, hasil terakhir, pesan yang dilewati, kelayakan auto follow up, dan ringkasan analisis.",
		mcp.WithNumber("lead_id", mcp.Description("ID leads.")), mcp.WithString("phone", mcp.Description("Nomor kontak, kalau lead_id tidak diketahui."))),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			id, err := optLead(req)
			if err != nil {
				return errResult(err)
			}
			phone := strings.TrimSpace(req.GetString("phone", ""))
			if id == 0 && phone == "" {
				return errResult(errors.New("isi lead_id atau phone"))
			}
			l, err := a.LeadByIDOrPhone(ctx, id, phone)
			if err != nil {
				return errResult(err)
			}
			out, err := a.LeadAIStatus(ctx, l)
			if err != nil {
				return errResult(err)
			}
			return structured(out)
		})
}

// ranged: bilangan bulat 1 sampai most.
func ranged(req mcp.CallToolRequest, name string, def, most int) (int, error) {
	n, err := optInt(req, name)
	if err != nil || n == nil {
		return def, err
	}
	if *n < 1 || *n > most {
		return 0, errors.New(name + " di luar batas")
	}
	return *n, nil
}

// optLead: lead_id yang boleh kosong (0).
func optLead(req mcp.CallToolRequest) (int64, error) {
	n, err := optInt(req, "lead_id")
	if err != nil || n == nil {
		return 0, err
	}
	if *n <= 0 {
		return 0, errors.New("lead_id tidak valid")
	}
	return int64(*n), nil
}

var optDryRun = mcp.WithBoolean("dry_run", mcp.Description("true = hanya tampilkan keadaan sebelum dan sesudahnya; tidak ada yang diubah."))

func dryRun(req mcp.CallToolRequest) (bool, error) {
	v, err := optArg[bool](req, "dry_run", "true atau false")
	return v != nil && *v, err
}

// registerFollowUpActions: mengubah dan mencoba auto follow up. Tidak untuk
// token harian.
func registerFollowUpActions(s *server.MCPServer, a *app.App) {
	code := mcp.WithString("confirm_code", mcp.Description("Kode dari panggilan pertama, hanya setelah pemilik setuju."))
	apply := func(ctx context.Context, req mcp.CallToolRequest, ch app.FollowUpChange) (*mcp.CallToolResult, error) {
		dry, err := dryRun(req)
		if err != nil {
			return errResult(err)
		}
		res, err := a.ConfigureFollowUp(ctx, ch, strings.TrimSpace(req.GetString("confirm_code", "")), dry)
		if err != nil {
			return errResult(err)
		}
		if !res.Applied {
			return structured(res)
		}
		cfg, err := a.FollowUp(ctx)
		if err != nil {
			return errResult(errors.New("perubahan tersimpan, tapi pengaturannya tidak terbaca"))
		}
		return structured(map[string]any{"diterapkan": true, "config": cfg})
	}

	s.AddTool(mcp.NewTool("configure_followup",
		mcp.WithDescription("Ubah pengaturan auto follow up (AI menindaklanjuti leads yang belum membalas pesan terakhir kita). Hanya yang diisi yang berubah. "+
			"Menyalakan atau mematikan lewat toggle_followup; keadaannya di followup_status."+replyConfirm+onlyOnRequest),
		mcp.WithString("persona", mcp.Description("Nama persona dari list_personas.")),
		mcp.WithString("mode", mcp.Enum("draft", "otomatis"), mcp.Description("draft = ditinjau dulu di dashboard (bawaan); otomatis = langsung dikirim.")),
		mcp.WithString("scope", mcp.Enum("semua", "belum_balas", "minat"), mcp.Description("Leads yang ikut: belum_balas = sudah_dichat atau membalas; minat; semua = keduanya.")),
		mcp.WithBoolean("include_inbound", mcp.Description("Ikutkan kontak yang chat duluan tanpa pernah diimpor. Bisa jadi chat pribadi keluarga dan teman; peringatkan pemilik dulu.")),
		mcp.WithArray("days", mcp.Description("Hari follow up sejak pesan terakhir kita, 1-5 angka naik antara 1 dan 28. Contoh [2,4,7]."), mcp.WithNumberItems()),
		mcp.WithNumber("start_hour", mcp.Description("Jam mulai aktif WIB, 0-23.")),
		mcp.WithNumber("end_hour", mcp.Description("Jam selesai aktif WIB, 1-24.")),
		mcp.WithNumber("daily_limit", mcp.Description("Batas draft per hari, 1-1000.")),
		optDryRun, code, mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var ch app.FollowUpChange
		var err error
		if ch.IncludeInbound, err = optArg[bool](req, "include_inbound", "true atau false"); err != nil {
			return errResult(err)
		}
		for name, dst := range map[string]**int{"start_hour": &ch.StartHour, "end_hour": &ch.EndHour, "daily_limit": &ch.DailyLimit} {
			if *dst, err = optInt(req, name); err != nil {
				return errResult(err)
			}
		}
		if v := strings.TrimSpace(req.GetString("persona", "")); v != "" {
			id, err := findPersona(ctx, a, v)
			if err != nil {
				return errResult(err)
			}
			ch.PersonaID = &id
		}
		switch v := req.GetString("mode", ""); v {
		case "":
		case "draft", "otomatis":
			auto := v == "otomatis"
			ch.Auto = &auto
		default:
			return errResult(errors.New("mode: draft atau otomatis"))
		}
		if v := req.GetString("scope", ""); v != "" {
			ch.Scope = &v
		}
		days, err := optArg[[]any](req, "days", "daftar angka, mis. [2,4,7]")
		if err != nil {
			return errResult(err)
		}
		if days != nil {
			ch.Days = []int{}
			for _, d := range *days {
				f, ok := d.(float64)
				if !ok || f != math.Trunc(f) || math.Abs(f) > 1000 {
					return errResult(errors.New("days harus berupa daftar bilangan bulat, mis. [2,4,7]"))
				}
				ch.Days = append(ch.Days, int(f))
			}
		}
		if ch.IncludeInbound == nil && ch.StartHour == nil && ch.EndHour == nil && ch.DailyLimit == nil && ch.PersonaID == nil && ch.Auto == nil && ch.Scope == nil && ch.Days == nil {
			return errResult(errors.New("tidak ada pengaturan yang diubah"))
		}
		return apply(ctx, req, ch)
	})

	s.AddTool(mcp.NewTool("toggle_followup",
		mcp.WithDescription("Nyalakan atau matikan auto follow up. Mematikan berlaku seketika; draft yang ada tetap tersimpan dan tidak dikirim."+replyConfirm+onlyOnRequest),
		mcp.WithBoolean("enabled", mcp.Required(), mcp.Description("true = nyalakan, false = matikan.")),
		optDryRun, code, mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		on, err := optArg[bool](req, "enabled", "true atau false")
		if err == nil && on == nil {
			err = errors.New("enabled wajib diisi: true atau false")
		}
		if err != nil {
			return errResult(err)
		}
		return apply(ctx, req, app.FollowUpChange{Enabled: on})
	})

	s.AddTool(mcp.NewTool("test_followup",
		mcp.WithDescription("Simulasi: contoh pesan auto follow up yang akan ditulis AI. Tidak mengirim dan tidak menyimpan draft, tapi memakai kuota penyedia AI. "+
			"Dengan lead_id memakai riwayat chat leads itu dan menunjukkan apakah leads itu memang akan di-follow up."),
		mcp.WithNumber("lead_id", mcp.Description("Kosong = obrolan contoh.")),
		mcp.WithString("persona", mcp.Description("Nama persona dari list_personas. Kosong = persona yang dipakai sekarang.")),
		mcp.WithDestructiveHintAnnotation(false),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		lead, err := optLead(req)
		if err != nil {
			return errResult(err)
		}
		persona := int64(0)
		if v := strings.TrimSpace(req.GetString("persona", "")); v != "" {
			if persona, err = findPersona(ctx, a, v); err != nil {
				return errResult(err)
			}
		}
		out, err := a.TestFollowUp(ctx, persona, lead)
		if err != nil {
			return errResult(err)
		}
		return structured(out)
	})
}
