// Package ai adalah klien kecil untuk penyedia AI berformat OpenAI
// (/models dan /chat/completions). Tidak bergantung pada paket lain di repo.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// Custom: jenis penyedia dengan Base URL isian sendiri.
const Custom = "custom"

// Preset: penyedia yang alamatnya sudah diketahui.
type Preset struct {
	Kind    string `json:"kind"`
	Label   string `json:"label"`
	BaseURL string `json:"base_url"`
}

var Presets = []Preset{
	{"gemini", "Google Gemini", "https://generativelanguage.googleapis.com/v1beta/openai"},
	{"openai", "OpenAI", "https://api.openai.com/v1"},
	{"anthropic", "Anthropic Claude", "https://api.anthropic.com/v1"},
	{"openrouter", "OpenRouter", "https://openrouter.ai/api/v1"},
	{"deepseek", "DeepSeek", "https://api.deepseek.com"},
	{Custom, "Custom", ""},
}

// Find mengembalikan preset; ok=false kalau jenisnya tidak dikenal.
func Find(kind string) (Preset, bool) {
	for _, p := range Presets {
		if p.Kind == kind {
			return p, true
		}
	}
	return Preset{}, false
}

// CleanBaseURL memeriksa Base URL penyedia custom.
func CleanBaseURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	raw = strings.TrimSuffix(raw, "/chat/completions")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("base URL harus diawali https://, misalnya https://api.contoh.com/v1")
	}
	return raw, nil
}

// Error: penyedia menjawab dengan status gagal, atau tidak menjawab (Status 0).
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

type Client struct {
	Kind, BaseURL, Key string
	HTTP               *http.Client
}

const maxBody = 8 << 20 // daftar model OpenRouter bisa beberapa MB

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return &Error{Msg: "base URL tidak valid"}
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			return &Error{Msg: "penyedia AI tidak menjawab tepat waktu"}
		}
		return &Error{Msg: "penyedia AI tidak bisa dihubungi; cek alamatnya (harus alamat publik https)"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return &Error{Msg: "jawaban penyedia AI terputus"}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &Error{Status: resp.StatusCode, Msg: c.explain(resp.StatusCode, raw)}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &Error{Status: resp.StatusCode, Msg: "jawaban penyedia AI bukan format OpenAI; cek base URL-nya"}
	}
	return nil
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

// explain: alasan gagal yang bisa ditindaklanjuti. API key tidak pernah ikut.
func (c *Client) explain(status int, raw []byte) string {
	msg := ""
	switch {
	case status == 401 || status == 403:
		msg = "API key ditolak"
	case status == 402:
		msg = "saldo atau kuota penyedia habis"
	case status == 404:
		msg = "model atau alamat tidak ditemukan"
	case status == 429:
		msg = "batas pemakaian atau kuota tercapai"
	case status >= 500:
		msg = "penyedia sedang bermasalah"
	case status >= 300 && status < 400:
		return "alamat penyedia dialihkan; isi alamat tujuan akhirnya"
	default:
		msg = "permintaan ditolak"
	}
	if d := c.detail(raw); d != "" {
		return fmt.Sprintf("%s (%d): %s", msg, status, d)
	}
	return fmt.Sprintf("%s (%d)", msg, status)
}

func (c *Client) detail(raw []byte) string {
	// Gemini membungkus error dalam array.
	raw = bytes.TrimSpace(raw)
	if bytes.HasPrefix(raw, []byte("[")) {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			raw = list[0]
		}
	}
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	var obj struct {
		Message string `json:"message"`
	}
	d := ""
	if json.Unmarshal(e.Error, &obj) == nil {
		d = obj.Message
	} else {
		_ = json.Unmarshal(e.Error, &d)
	}
	if c.Key != "" {
		d = strings.ReplaceAll(d, c.Key, "***")
	}
	return cut(strings.Join(strings.Fields(d), " "), 200)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Models: daftar model penyedia, terurut. Sekaligus memeriksa API key.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	if c.Kind == "openrouter" {
		// Daftar model OpenRouter terbuka tanpa key, jadi key-nya dicek terpisah.
		var ignore any
		if err := c.do(ctx, http.MethodGet, "/key", nil, &ignore); err != nil {
			return nil, err
		}
	}
	path := "/models"
	if c.Kind == "anthropic" {
		path += "?limit=1000"
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	ids := []string{}
	for _, m := range out.Data {
		if id := strings.TrimPrefix(m.ID, "models/"); id != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Reply: jawaban teks beserta pemakaian tokennya (0 kalau tidak dilaporkan).
type Reply struct {
	Text                string
	TokensIn, TokensOut int
}

// jsonMode: penyedia yang menerima response_format. Yang lain cukup diminta
// lewat prompt, dan jawabannya tetap diperiksa pemanggil.
var jsonMode = map[string]bool{"openai": true, "gemini": true, "deepseek": true}

// Chat meminta satu jawaban teks. Batas token dan temperature tidak dikirim
// karena tidak semua model menerima nama atau nilainya. Pemakaian token tetap
// dikembalikan walau jawabannya kosong.
func (c *Client) Chat(ctx context.Context, model string, msgs []Message, asJSON bool) (Reply, error) {
	var out struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			In  int `json:"prompt_tokens"`
			Out int `json:"completion_tokens"`
		} `json:"usage"`
	}
	in := map[string]any{"model": model, "messages": msgs}
	if asJSON && jsonMode[c.Kind] {
		in["response_format"] = map[string]string{"type": "json_object"}
	}
	if err := c.do(ctx, http.MethodPost, "/chat/completions", in, &out); err != nil {
		return Reply{}, err
	}
	r := Reply{TokensIn: out.Usage.In, TokensOut: out.Usage.Out}
	if len(out.Choices) > 0 {
		text, _ := out.Choices[0].Message.Content.(string)
		r.Text = strings.TrimSpace(text)
	}
	if r.Text == "" {
		return r, &Error{Status: 200, Msg: "penyedia AI menjawab tanpa isi"}
	}
	return r, nil
}
