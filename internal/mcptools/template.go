package mcptools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

var (
	templateVars = []string{"{nama}", "{kategori}", "{alamat}", "{nomor}"}
	templateVar  = regexp.MustCompile(`\{[^{}\n]*\}`)
)

// registerSaveTemplate: menyimpan template pesan. Hanya untuk ChatGPT (login
// OAuth) dan server admin, tidak untuk token harian.
func registerSaveTemplate(s *server.MCPServer, a *app.App) {
	s.AddTool(mcp.NewTool("save_template",
		mcp.WithDescription("Simpan template pesan WhatsApp; langsung tersedia di dashboard. Hanya menyimpan, tidak mengirim pesan dan tidak memasang pesan ke leads. "+
			"Isian yang didukung: {nama}, {kategori}, {alamat}, {nomor}, diisi dari data leads. Nama baru = template baru. "+
			"Kalau namanya sudah ada (huruf besar/kecil dianggap sama), panggilan pertama hanya menampilkan isi lama; "+
			"tunjukkan ke pemilik, lalu panggil lagi dengan confirm=true setelah pemilik setuju menggantinya."+onlyOnRequest),
		mcp.WithString("name", mcp.Required(), mcp.Description("Nama template.")),
		mcp.WithString("body", mcp.Required(), mcp.Description("Isi pesan WhatsApp, maksimal 4000 karakter.")),
		mcp.WithBoolean("confirm", mcp.Description("true untuk mengganti template yang sudah ada, setelah pemilik setuju.")),
		mcp.WithDestructiveHintAnnotation(true),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		t := store.Template{Name: strings.TrimSpace(req.GetString("name", "")), Body: strings.TrimSpace(req.GetString("body", ""))}
		if t.Name == "" || t.Body == "" {
			return errResult(errors.New("name dan body wajib diisi"))
		}
		// Isian yang salah ketik akan terkirim apa adanya ke pelanggan.
		for _, v := range templateVar.FindAllString(t.Body, -1) {
			if !slices.Contains(templateVars, v) {
				return errResult(fmt.Errorf("isian %s tidak dikenal; yang didukung: %s", v, strings.Join(templateVars, ", ")))
			}
		}
		list, err := a.Store.ListTemplates(ctx)
		if err != nil {
			return errResult(err)
		}
		status := "dibuat"
		for _, old := range list {
			if !strings.EqualFold(old.Name, t.Name) {
				continue
			}
			if old.Body == t.Body {
				return templateResult(old, true, "tidak_berubah", nil)
			}
			if !req.GetBool("confirm", false) {
				return templateResult(old, false, "perlu_konfirmasi", map[string]any{"body_baru": t.Body,
					"catatan": "BELUM disimpan. Template ini sudah ada; body adalah isi lamanya. Tunjukkan isi lama dan baru ke pemilik, lalu panggil lagi dengan confirm=true kalau pemilik setuju."})
			}
			t.ID, t.Name, status = old.ID, old.Name, "diperbarui"
			break
		}
		saved, err := a.Store.SaveTemplate(ctx, t)
		if err != nil {
			return errResult(err)
		}
		return templateResult(*saved, true, status, nil)
	})
}

func templateResult(t store.Template, saved bool, status string, more map[string]any) (*mcp.CallToolResult, error) {
	out := map[string]any{"id": t.ID, "name": t.Name, "body": t.Body, "tersimpan": saved, "status": status}
	for k, v := range more {
		out[k] = v
	}
	return jsonResult(out)
}
