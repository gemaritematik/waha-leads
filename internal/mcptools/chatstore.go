package mcptools

import (
	"context"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/sodikinnaa/waha-leads/internal/app"
)

var chatStoreLabel = map[string]string{
	app.ChatStoreOn:         "store aktif, full sync aktif",
	app.ChatStoreNoFullSync: "store aktif, full sync mati",
	app.ChatStoreOff:        "store mati, full sync mati",
}

// registerChatStore: nyalakan atau matikan penyimpanan chat dan full sync.
func registerChatStore(s *server.MCPServer, a *app.App) {
	s.AddTool(mcp.NewTool("set_chat_store",
		mcp.WithDescription("Nyalakan atau matikan penyimpanan chat (NOWEB store) dan full sync di satu nomor WhatsApp. "+
			"store: WAHA menyimpan chat, supaya bisa dibaca di halaman Chat dan lewat list_chats/read_chat; kalau mati, chat nomor itu tidak bisa dibaca. "+
			"full_sync: saat QR di-scan, WAHA menarik riwayat sekitar 1 tahun, bukan sekitar 3 bulan; lebih banyak memakai disk. "+
			"Keadaan sekarang ada di list_accounts (chat_store). Nomor baru dari create_session biasanya sudah aktif keduanya. "+
			"Webhook dan pengaturan lain tidak berubah. Sesi yang sedang jalan di-restart sebentar. Riwayat lama baru ditarik setelah nomor di-logout "+
			"dan QR di-scan ulang. WAJIB minta persetujuan pemilik dulu, lalu panggil dengan confirm=true."+onlyOnRequest),
		optServer, optSession("Nama sesi."),
		mcp.WithBoolean("store", mcp.Required(), mcp.Description("true = penyimpanan chat aktif, false = mati (full sync ikut mati).")),
		mcp.WithBoolean("full_sync", mcp.Description("true = full sync aktif, false = mati. Kosong = sama dengan store. Hanya bisa aktif kalau store=true.")),
		mcp.WithBoolean("confirm", mcp.Required(), mcp.Description("Harus true, setelah pemilik setuju. false = lihat dulu apa yang akan berubah.")),
		mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		srv, session, _, err := target(a, req)
		if err != nil {
			return errResult(err)
		}
		// mcp-go tidak memaksa Required; tanpa ini store yang lupa diisi berarti mematikan.
		store, err := req.RequireBool("store")
		if err != nil {
			return errResult(fmt.Errorf("store wajib diisi true atau false"))
		}
		full := req.GetBool("full_sync", store)
		if full && !store {
			return errResult(fmt.Errorf("full_sync hanya bisa aktif kalau store=true"))
		}
		want := app.ChatStoreOff
		if store {
			want = app.ChatStoreNoFullSync
			if full {
				want = app.ChatStoreOn
			}
		}
		if !req.GetBool("confirm", false) {
			now, err := a.ChatStoreState(ctx, srv, session)
			if err != nil {
				return errResult(err)
			}
			if now == want {
				return mcp.NewToolResultText(fmt.Sprintf("Sesi %s/%s sudah seperti itu: %s. Tidak ada yang perlu diubah.", srv, session, chatStoreLabel[now])), nil
			}
			text := fmt.Sprintf("Belum dijalankan. Sesi %s/%s sekarang: %s. Akan menjadi: %s. Sesi yang sedang jalan di-restart sebentar.",
				srv, session, chatStoreLabel[now], chatStoreLabel[want])
			if !store {
				text += " Setelah mati, chat nomor ini tidak bisa dibaca di halaman Chat maupun lewat list_chats/read_chat."
			}
			return mcp.NewToolResultText(text + " Minta persetujuan pemilik, lalu panggil lagi dengan confirm=true."), nil
		}
		changed, err := a.SetChatStore(ctx, srv, session, store, full)
		if err != nil {
			return errResult(err)
		}
		if !changed {
			return mcp.NewToolResultText(fmt.Sprintf("Sesi %s/%s sudah seperti itu: %s. Tidak ada yang diubah.", srv, session, chatStoreLabel[want])), nil
		}
		text := fmt.Sprintf("Sesi %s/%s sekarang: %s. Sesi sedang di-restart; cek statusnya dengan list_accounts beberapa detik lagi.", srv, session, chatStoreLabel[want])
		if full {
			text += " Riwayat lama baru ditarik setelah pemilik logout nomor ini di dashboard (halaman Nomor WhatsApp) dan scan QR ulang."
			if l := a.AccountsLink(); l != "" {
				text += " Link: " + l
			}
		}
		return mcp.NewToolResultText(text), nil
	})
}
