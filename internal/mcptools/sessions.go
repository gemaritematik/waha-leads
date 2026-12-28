package mcptools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/sodikinnaa/waha-leads/internal/app"
)

var sessionName = regexp.MustCompile(`^[a-z0-9_-]{1,40}$`)

// registerSessions: tambah, login, nyalakan, restart, dan hapus nomor WhatsApp.
// qrTool adalah nama tool QR: get_qr di server admin (nama lama), get_session_qr di ChatGPT.
func registerSessions(s *server.MCPServer, a *app.App, qrTool string) {
	qrResult := func(ctx context.Context, server, session, intro string) (*mcp.CallToolResult, error) {
		_, c, err := a.Client(server)
		if err != nil {
			return errResult(err)
		}
		link := ""
		if l := a.AccountsLink(); l != "" {
			link = " Kalau gambar QR tidak tampil di sini, berikan link ini ke pemilik: " + l + " (klik Scan QR di baris sesi " + session + ")."
		}
		qr, err := c.QR(ctx, session)
		if err != nil {
			return mcp.NewToolResultText(intro + "QR belum tersedia (" + err.Error() + "). Coba " + qrTool + " beberapa detik lagi." + link), nil
		}
		return mcp.NewToolResultImage(intro+"Scan QR ini dari WhatsApp di HP: Perangkat tertaut > Tautkan perangkat. QR cepat kedaluwarsa; panggil "+
			qrTool+" lagi untuk QR baru."+link, qr.Data, qr.Mimetype), nil
	}

	s.AddTool(mcp.NewTool("create_session",
		mcp.WithDescription("Tambah nomor WhatsApp baru: buat sesi di WAHA dengan webhook ke sistem ini, lalu tampilkan QR untuk discan. "+
			"Chat nomor itu akan tercatat sebagai leads."),
		optServer,
		mcp.WithString("session", mcp.Required(), mcp.Description("Nama sesi baru: huruf kecil, angka, - atau _, misalnya nomor2.")),
		mcp.WithDestructiveHintAnnotation(false),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		srv, c, err := a.Client(req.GetString("server", ""))
		if err != nil {
			return errResult(err)
		}
		name := req.GetString("session", "")
		if !sessionName.MatchString(name) {
			return errResult(errors.New("nama sesi hanya huruf kecil, angka, - dan _ (maksimal 40 karakter)"))
		}
		wh := a.WebhookURL(srv)
		if _, err := c.CreateSession(ctx, name, wh); err != nil {
			return errResult(err)
		}
		intro := fmt.Sprintf("Sesi %s/%s dibuat. ", srv, name)
		if wh == "" {
			intro += "PERINGATAN: PUBLIC_URL/WEBHOOK_BASE_URL kosong, jadi webhook tidak dipasang dan chat masuk tidak tercatat. "
		}
		select {
		case <-time.After(3 * time.Second):
		case <-ctx.Done():
		}
		return qrResult(ctx, srv, name, intro)
	})

	s.AddTool(mcp.NewTool(qrTool,
		mcp.WithDescription("Tampilkan QR login untuk sesi yang berstatus SCAN_QR_CODE."),
		optServer, optSession("Nama sesi."),
		mcp.WithReadOnlyHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return qrResult(ctx, req.GetString("server", ""), req.GetString("session", ""), "")
	})

	action := func(name, desc, action, done string) {
		s.AddTool(mcp.NewTool(name,
			mcp.WithDescription(desc),
			optServer, optSession("Nama sesi."),
			mcp.WithDestructiveHintAnnotation(false),
		), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			srv, c, err := a.Client(req.GetString("server", ""))
			if err != nil {
				return errResult(err)
			}
			session := req.GetString("session", "")
			if err := c.SessionAction(ctx, session, action); err != nil {
				return errResult(err)
			}
			return mcp.NewToolResultText(fmt.Sprintf("Sesi %s/%s %s. Cek statusnya dengan list_accounts.", srv, session, done)), nil
		})
	}
	action("start_session", "Nyalakan sesi yang mati (STOPPED). Login WhatsApp yang tersimpan dipakai lagi.", "start", "dinyalakan")
	action("restart_session", "Restart sesi yang error atau macet. Login WhatsApp tetap tersimpan.", "restart", "di-restart")

	s.AddTool(mcp.NewTool("delete_session",
		mcp.WithDescription("Hapus nomor dari WAHA: sesi dimatikan, di-logout, dan dihapus. Untuk memakainya lagi harus dibuat dan scan QR ulang. "+
			"Leads dan chat yang sudah tercatat tidak terhapus. WAJIB minta persetujuan pemilik dulu, lalu panggil dengan confirm=true."),
		optServer, optSession("Nama sesi."),
		mcp.WithBoolean("confirm", mcp.Required(), mcp.Description("Harus true, setelah pemilik setuju. Isi false untuk melihat apa yang akan dihapus.")),
		mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		srv, c, err := a.Client(req.GetString("server", ""))
		if err != nil {
			return errResult(err)
		}
		session := req.GetString("session", "")
		if session == "" {
			return errResult(errors.New("session wajib diisi"))
		}
		info, err := c.GetSession(ctx, session)
		if err != nil {
			return errResult(fmt.Errorf("sesi %s/%s tidak bisa dibaca: %w", srv, session, err))
		}
		if !req.GetBool("confirm", false) {
			number := "belum login"
			if info.Me != nil {
				number = info.Me.ID
			}
			return mcp.NewToolResultText(fmt.Sprintf("Belum dijalankan. Sesi %s/%s (%s, status %s) akan dihapus dan harus scan QR ulang untuk dipakai lagi. "+
				"Minta persetujuan pemilik, lalu panggil lagi dengan confirm=true.", srv, session, number, info.Status)), nil
		}
		if err := a.DeleteSession(ctx, srv, session); err != nil {
			return errResult(err)
		}
		return mcp.NewToolResultText(fmt.Sprintf("Sesi %s/%s dihapus.", srv, session)), nil
	})
}
