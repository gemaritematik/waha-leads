package mcptools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

const maxModels = 200

// registerAI: melihat dan mengetes penyedia AI, persona, dan auto follow up.
// Tidak ada yang mengubah pengaturan.
func registerAI(s *server.MCPServer, a *app.App) {
	s.AddTool(mcp.NewTool("list_ai_providers",
		mcp.WithDescription("Daftar penyedia AI yang menulis draft auto follow up: nama, model, mana yang utama (main=true, yang dipakai), dan "+
			"hasil pemakaian atau tes terakhir (status ok/error/unknown). Untuk keadaan saat ini juga, pakai check_ai_health. "+
			"Penyedia baru dan API key hanya ditambahkan pemilik di dashboard; jangan pernah meminta API key di percakapan."),
		mcp.WithReadOnlyHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := a.AIProviders(ctx)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(map[string]any{"providers": list})
	})

	s.AddTool(mcp.NewTool("check_ai_health",
		mcp.WithDescription("Cek kesehatan penyedia AI sekarang juga: tiap penyedia diberi satu permintaan sangat pendek dengan modelnya. "+
			"Hasil: status ok atau error, latency_ms, dan alasannya (mis. API key ditolak, kuota habis, model tidak ada). "+
			"Pakai hasilnya untuk menyarankan penyedia mana yang sebaiknya dipakai. Memakai sedikit kuota penyedia."),
		mcp.WithString("name", mcp.Description("Nama penyedia dari list_ai_providers. Kosong = semua.")),
		mcp.WithReadOnlyHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := a.AIProviders(ctx)
		if err != nil {
			return errResult(err)
		}
		if name := req.GetString("name", ""); strings.TrimSpace(name) != "" || len(list) == 0 {
			p, err := a.FindAI(ctx, name)
			if err != nil {
				return errResult(err)
			}
			list = []app.AIProviderInfo{{ID: p.ID}}
		}
		// Bersamaan, supaya satu penyedia yang lambat tidak menahan yang lain.
		errs := make([]error, len(list))
		var wg sync.WaitGroup
		for i := range list {
			wg.Add(1)
			go func() {
				defer wg.Done()
				info, err := a.CheckAI(ctx, list[i].ID)
				if errs[i] = err; err == nil {
					list[i] = *info
				}
			}()
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return errResult(err)
		}
		healthy := []string{}
		for _, p := range list {
			if p.Status == "ok" {
				healthy = append(healthy, p.Name)
			}
		}
		return jsonResult(map[string]any{"providers": list, "sehat": healthy})
	})

	s.AddTool(mcp.NewTool("list_ai_models",
		mcp.WithDescription("Daftar model yang tersedia di satu penyedia AI, langsung dari penyedianya. Paling banyak 200 per panggilan; persempit dengan q."),
		mcp.WithString("name", mcp.Description("Nama penyedia dari list_ai_providers. Kosong = yang utama.")),
		mcp.WithString("q", mcp.Description("Saring nama model yang mengandung teks ini.")),
		mcp.WithReadOnlyHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		p, err := a.FindAI(ctx, req.GetString("name", ""))
		if err != nil {
			return errResult(err)
		}
		all, err := a.AIModelsOf(ctx, p)
		if err != nil {
			return errResult(err)
		}
		q, list := strings.ToLower(strings.TrimSpace(req.GetString("q", ""))), []string{}
		for _, m := range all {
			if strings.Contains(strings.ToLower(m), q) {
				list = append(list, m)
			}
		}
		total := len(list)
		if total > maxModels {
			list = list[:maxModels]
		}
		return jsonResult(map[string]any{"name": p.Name, "model_sekarang": p.Model, "total": total, "models": list})
	})

	s.AddTool(mcp.NewTool("list_personas",
		mcp.WithDescription("Persona untuk auto follow up: nama, instruksi gaya bicara, dan fakta yang boleh disebut."),
		mcp.WithReadOnlyHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		list, err := a.Store.ListPersonas(ctx)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(map[string]any{"personas": list})
	})

	s.AddTool(mcp.NewTool("followup_status",
		mcp.WithDescription("Status auto follow up (hanya baca): menyala atau tidak, aturan, draft yang menunggu ditinjau atau dikirim, hasil terakhir, "+
			"dan masalah yang menahan penulisan draft. Menyetujui dan membuang draft dilakukan pemilik di dashboard."),
		mcp.WithReadOnlyHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		st, err := a.FollowUpStatus(ctx)
		if err != nil {
			return errResult(err)
		}
		return jsonResult(st)
	})
}

// registerAISettings: memilih AI dan menyimpan persona. Hanya untuk ChatGPT
// (login OAuth) dan server admin, tidak untuk token harian.
func registerAISettings(s *server.MCPServer, a *app.App) {
	s.AddTool(mcp.NewTool("select_ai",
		mcp.WithDescription("Tentukan penyedia AI dan model yang dipakai menulis auto follow up. Penyedia itu dites dulu dengan modelnya; kalau gagal, "+
			"tidak ada yang berubah. Lihat pilihan lewat check_ai_health dan list_ai_models."+onlyOnRequest),
		mcp.WithString("name", mcp.Required(), mcp.Description("Nama penyedia dari list_ai_providers.")),
		mcp.WithString("model", mcp.Description("Nama model dari list_ai_models. Kosong = model penyedia itu tidak diganti.")),
		mcp.WithDestructiveHintAnnotation(false),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		name := strings.TrimSpace(req.GetString("name", ""))
		if name == "" {
			return errResult(errors.New("name wajib diisi; lihat list_ai_providers"))
		}
		p, err := a.FindAI(ctx, name)
		if err != nil {
			return errResult(err)
		}
		info, err := a.SelectAI(ctx, p.ID, req.GetString("model", ""))
		if err != nil {
			return errResult(fmt.Errorf("tidak ada yang diubah: %w", err))
		}
		return mcp.NewToolResultText(fmt.Sprintf("Auto follow up sekarang memakai %s dengan model %s (tes berhasil, %d ms).", info.Name, info.Model, info.LatencyMS)), nil
	})

	s.AddTool(mcp.NewTool("save_persona",
		mcp.WithDescription("Simpan persona untuk auto follow up, misalnya dari instruksi yang sedang dipakai di percakapan ini. Nama baru = persona baru. "+
			"Kalau namanya sudah ada, panggilan pertama hanya menampilkan isi lama; panggil lagi dengan confirm=true setelah pemilik setuju menggantinya. "+
			"Kalau persona itu sedang dipakai mode kirim otomatis, yang dibutuhkan bukan confirm tapi confirm_code dari panggilan pertama, dengan isian lain persis sama. "+
			"facts berisi hal yang boleh disebut AI (program, harga, jadwal); tulis hanya yang dinyatakan pemilik, jangan mengarang."+onlyOnRequest),
		mcp.WithString("name", mcp.Required(), mcp.Description("Nama persona.")),
		mcp.WithString("instructions", mcp.Required(), mcp.Description("Gaya bicara, tujuan, dan batasan. Maks 8000 karakter.")),
		mcp.WithString("facts", mcp.Description("Fakta yang boleh disebut. Kosong saat mengganti = fakta lama dipertahankan.")),
		mcp.WithBoolean("confirm", mcp.Description("true untuk mengganti persona yang sudah ada, setelah pemilik setuju.")),
		mcp.WithString("confirm_code", mcp.Description("Kode dari panggilan pertama, hanya setelah pemilik setuju. Untuk persona yang dipakai mode otomatis.")),
		mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		p := store.Persona{Name: req.GetString("name", ""), Instructions: req.GetString("instructions", ""), Facts: req.GetString("facts", "")}
		if err := p.Clean(); err != nil {
			return errResult(err)
		}
		old, err := a.Store.PersonaByName(ctx, p.Name)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return errResult(err)
		}
		if err == nil {
			live, err := a.PersonaSends(ctx, old.ID)
			if err != nil {
				return errResult(err)
			}
			if !live && !req.GetBool("confirm", false) {
				return jsonResult(map[string]any{"tersimpan": false, "persona_lama": old,
					"catatan": "Persona dengan nama ini sudah ada. Tunjukkan perbedaannya ke pemilik, lalu panggil lagi dengan confirm=true kalau pemilik setuju menggantinya."})
			}
			p.ID = old.ID
			if p.Facts == "" {
				p.Facts = old.Facts
			}
			prev, saved, err := a.SavePersonaWithCode(ctx, p, strings.TrimSpace(req.GetString("confirm_code", "")))
			if err != nil {
				return errResult(err)
			}
			if prev != nil {
				return jsonResult(map[string]any{"tersimpan": false, "persona_lama": old, "yang_akan_terjadi": prev.Effects, "confirm_code": prev.ConfirmCode, "catatan": prev.Note})
			}
			return mcp.NewToolResultText(fmt.Sprintf("Persona %q diperbarui.", saved.Name)), nil
		}
		saved, err := a.Store.SavePersona(ctx, p)
		if err != nil {
			return errResult(err)
		}
		return mcp.NewToolResultText(fmt.Sprintf("Persona %q tersimpan. Pilih dan coba di dashboard, menu Persona dan Auto follow up.", saved.Name)), nil
	})
}
