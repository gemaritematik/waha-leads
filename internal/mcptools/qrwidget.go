package mcptools

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/sodikinnaa/waha-leads/internal/app"
	"github.com/sodikinnaa/waha-leads/internal/waha"
)

// Widget QR login (MCP Apps) untuk ChatGPT. Host mengambil HTML-nya lewat
// resources/read dan menampilkannya di iframe terisolasi. Widget hanya bicara
// dengan host lewat postMessage; QR dan status diambil dengan tools/call, jadi
// tetap lewat autentikasi connector dan tidak pernah punya URL sendiri.
const (
	qrWidgetURI  = "ui://gemarileads/qr-login.html"
	qrWidgetMIME = "text/html;profile=mcp-app"
)

//go:embed ui/qr-login.html
var qrWidgetHTML string

// qrWidgetMeta: tanpa domain apa pun, karena widget tidak memuat atau
// menghubungi apa pun di luar host.
func qrWidgetMeta() map[string]any {
	return map[string]any{"ui": map[string]any{
		"csp":           map[string]any{"connectDomains": []string{}, "resourceDomains": []string{}},
		"prefersBorder": true,
	}}
}

func registerQRWidget(s *server.MCPServer, a *app.App) {
	res := mcp.NewResource(qrWidgetURI, "qr-login",
		mcp.WithResourceDescription("Widget QR login WhatsApp."), mcp.WithMIMEType(qrWidgetMIME))
	res.Meta = mcp.NewMetaFromMap(qrWidgetMeta())
	s.AddResource(res, func(context.Context, mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{mcp.TextResourceContents{
			URI: qrWidgetURI, MIMEType: qrWidgetMIME, Text: qrWidgetHTML, Meta: qrWidgetMeta(),
		}}, nil
	})

	// Hanya untuk widget: status saja, tanpa meminta QR ke WAHA.
	tool := mcp.NewTool("get_session_status",
		mcp.WithDescription("Khusus widget QR login: status satu sesi (STARTING, SCAN_QR_CODE, WORKING, FAILED, STOPPED). Di percakapan, pakai list_accounts."),
		optServer, optSession("Nama sesi."),
		mcp.WithReadOnlyHintAnnotation(true),
	)
	tool.Meta = mcp.NewMetaFromMap(map[string]any{"ui": map[string]any{"visibility": []string{"app"}}})
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		srv, session, c, err := target(a, req)
		if err != nil {
			return errResult(err)
		}
		info, err := c.GetSession(ctx, session)
		if err != nil {
			return errResult(fmt.Errorf("sesi %s/%s tidak bisa dibaca: %w", srv, session, err))
		}
		res := mcp.NewToolResultText(fmt.Sprintf("Sesi %s/%s: %s", srv, session, info.Status))
		res.StructuredContent = qrState{Server: srv, Session: session, Status: info.Status}
		return res, nil
	})
}

// qrState dibaca widget dan model, jadi tidak boleh memuat QR.
type qrState struct {
	Server      string `json:"server"`
	Session     string `json:"session"`
	Status      string `json:"status"`
	GeneratedAt int64  `json:"generated_at,omitempty"` // waktu QR diambil
}

// forWidget melengkapi hasil tool QR untuk widget. QR ditaruh di _meta, yang
// diteruskan host ke widget saja.
func forWidget(res *mcp.CallToolResult, srv, session, status string, qr *waha.QR) *mcp.CallToolResult {
	st := qrState{Server: srv, Session: session, Status: status}
	if qr != nil {
		st.GeneratedAt = time.Now().Unix()
		res.Meta = mcp.NewMetaFromMap(map[string]any{"qr": map[string]any{"mimeType": qr.Mimetype, "data": qr.Data}})
	}
	res.StructuredContent = st
	return res
}
