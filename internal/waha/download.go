package waha

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MediaInfo: keterangan media di pesan. URL kosong = belum diunduh WAHA.
type MediaInfo struct {
	URL      string `json:"url"`
	Mimetype string `json:"mimetype"`
	Filename string `json:"filename"`
}

// Media: isi media yang sedang dibaca. Size -1 = tidak diketahui.
type Media struct {
	Mimetype, Filename string
	Size               int64
	Body               io.ReadCloser
}

// ErrMediaGone: medianya tidak bisa diambil lagi dari WhatsApp.
var ErrMediaGone = errors.New("media tidak bisa diambil dari WhatsApp, mungkin sudah kedaluwarsa; coba buka di HP")

const filesPath = "/api/files/"

// OpenMedia meminta WAHA mengunduh media satu pesan, lalu membuka isinya.
// GET /api/{session}/chats/{chatId}/messages/{messageId}?downloadMedia=true
//
// Alamat file dari WAHA memakai host menurut pengaturannya sendiri (sering
// "localhost:3000"), jadi yang dipakai hanya path-nya di server WAHA kita.
// Kalau WAHA menyimpan media di tempat lain (S3), alamatnya diambil dengan ext
// tanpa API key.
func (c *Client) OpenMedia(ctx context.Context, session, chatID, messageID string, ext *http.Client) (*Media, error) {
	if messageID == "" || strings.ContainsAny(messageID, "/?#\\") || strings.Contains(messageID, "..") {
		return nil, errors.New("ID pesan tidak valid")
	}
	// WAHA bisa mencoba beberapa kali ke WhatsApp sebelum menjawab.
	slow := *c
	hc := *c.HTTP
	hc.Timeout = 2 * time.Minute
	// API key hanya untuk server WAHA itu sendiri.
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	slow.HTTP = &hc
	var msg struct {
		Media *MediaInfo `json:"media"`
	}
	err := slow.do(ctx, http.MethodGet, "/api/"+url.PathEscape(session)+"/chats/"+url.PathEscape(chatID)+"/messages/"+url.PathEscape(messageID),
		url.Values{"downloadMedia": {"true"}}, nil, &msg)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return nil, ErrMediaGone
	}
	if err != nil {
		return nil, err
	}
	if msg.Media == nil || msg.Media.URL == "" {
		return nil, ErrMediaGone
	}
	u, err := url.Parse(msg.Media.URL)
	if err != nil {
		return nil, ErrMediaGone
	}
	target, own := msg.Media.URL, false
	if i := strings.Index(u.Path, filesPath); i >= 0 && !strings.Contains(u.Path, "..") {
		target, own = c.BaseURL+(&url.URL{Path: u.Path[i:]}).EscapedPath(), true
	} else if u.Scheme != "https" {
		return nil, ErrMediaGone
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, ErrMediaGone
	}
	client := ext
	if own {
		client = &hc
		if c.APIKey != "" {
			req.Header.Set("X-Api-Key", c.APIKey)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("media tidak bisa diunduh dari WAHA: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, ErrMediaGone
	}
	mt := msg.Media.Mimetype
	if mt == "" {
		mt = resp.Header.Get("Content-Type")
	}
	return &Media{Mimetype: mt, Filename: msg.Media.Filename, Size: resp.ContentLength, Body: resp.Body}, nil
}
