package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/sodikinnaa/waha-leads/internal/ai"
	"github.com/sodikinnaa/waha-leads/internal/store"
)

// aiHTTP: sama seperti safeFetcher (hanya alamat publik lewat https), tapi
// tanpa redirect supaya API key tidak terbawa ke alamat lain.
func aiHTTP() *http.Client {
	c := safeFetcher()
	c.Timeout = 90 * time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// AIProviderInfo ditampilkan di dashboard dan MCP. API key tidak pernah ikut.
type AIProviderInfo struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	KindLabel  string `json:"kind_label"`
	BaseURL    string `json:"base_url"`
	APIKeyHint string `json:"api_key_hint"`
	Model      string `json:"model"`
	Main       bool   `json:"main"`
	// Status: "ok", "error", atau "unknown" (belum pernah dites).
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
	CheckedAt int64  `json:"checked_at"`
	// USD per 1 juta token; null = belum diisi.
	PriceIn  *float64 `json:"price_in"`
	PriceOut *float64 `json:"price_out"`
}

func (a *App) aiInfo(p store.AIProvider) AIProviderInfo {
	hint := ""
	if key, err := a.Box.Decrypt(p.APIKeyEnc); err == nil && key != "" {
		if hint = "…"; len(key) >= 12 {
			hint += key[len(key)-4:]
		}
	}
	preset, _ := ai.Find(p.Kind)
	out := AIProviderInfo{ID: p.ID, Name: p.Name, Kind: p.Kind, KindLabel: preset.Label, BaseURL: p.BaseURL, APIKeyHint: hint,
		Model: p.Model, Main: p.Main, Status: "unknown", Error: p.Error, LatencyMS: p.LatencyMS, CheckedAt: p.CheckedAt, PriceIn: p.PriceIn, PriceOut: p.PriceOut}
	if p.Error != "" {
		out.Status = "error"
	} else if p.CheckedAt > 0 {
		out.Status = "ok"
	}
	return out
}

func (a *App) AIProviders(ctx context.Context) ([]AIProviderInfo, error) {
	list, err := a.Store.ListAIProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AIProviderInfo, 0, len(list))
	for _, p := range list {
		out = append(out, a.aiInfo(p))
	}
	return out, nil
}

func (a *App) aiProvider(ctx context.Context, id int64) (*AIProviderInfo, error) {
	p, err := a.Store.GetAIProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	info := a.aiInfo(*p)
	return &info, nil
}

func (a *App) aiClient(p *store.AIProvider) (*ai.Client, error) {
	key, err := a.Box.Decrypt(p.APIKeyEnc)
	if err != nil {
		return nil, err
	}
	return &ai.Client{Kind: p.Kind, BaseURL: p.BaseURL, Key: key, HTTP: a.AIHTTP}, nil
}

// AIInput dari dashboard. APIKey nil saat mengubah = key lama dipakai.
type AIInput struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Kind    string  `json:"kind"`
	BaseURL string  `json:"base_url"`
	APIKey  *string `json:"api_key"`
	Model   string  `json:"model"`
	// USD per 1 juta token, untuk menghitung biaya. null = tidak diketahui.
	PriceIn  *float64 `json:"price_in"`
	PriceOut *float64 `json:"price_out"`
	// Force: simpan walau tesnya gagal.
	Force bool `json:"force"`
}

// resolveAI menggabungkan isian dengan data tersimpan.
func (a *App) resolveAI(ctx context.Context, in AIInput) (*store.AIProvider, error) {
	preset, ok := ai.Find(in.Kind)
	if !ok {
		return nil, errors.New("pilih penyedia AI dari daftar")
	}
	p := &store.AIProvider{ID: in.ID, Name: strings.TrimSpace(in.Name), Kind: in.Kind, BaseURL: preset.BaseURL, Model: strings.TrimSpace(in.Model), PriceIn: in.PriceIn, PriceOut: in.PriceOut}
	for _, v := range []*float64{in.PriceIn, in.PriceOut} {
		if v != nil && (*v < 0 || *v > 10000) {
			return nil, errors.New("harga token tidak masuk akal; isi USD per 1 juta token")
		}
	}
	if in.Kind == ai.Custom {
		u, err := ai.CleanBaseURL(in.BaseURL)
		if err != nil {
			return nil, err
		}
		p.BaseURL = u
	}
	if in.APIKey == nil && in.ID > 0 {
		old, err := a.Store.GetAIProvider(ctx, in.ID)
		if err != nil {
			return nil, err
		}
		// Key lama hanya untuk alamat lamanya.
		if old.BaseURL != p.BaseURL {
			return nil, errors.New("alamat penyedia berubah; isi API key-nya lagi")
		}
		p.APIKeyEnc = old.APIKeyEnc
		return p, nil
	}
	key := ""
	if in.APIKey != nil {
		key = strings.TrimSpace(*in.APIKey)
	}
	if key == "" && in.Kind != ai.Custom {
		return nil, errors.New("API key wajib diisi")
	}
	if strings.ContainsAny(key, "\r\n\t ") {
		return nil, errors.New("API key tidak boleh berisi spasi atau baris baru")
	}
	var err error
	p.APIKeyEnc, err = a.Box.Encrypt(key)
	return p, err
}

// AIModels mengambil daftar model, sekaligus memeriksa API key.
func (a *App) AIModels(ctx context.Context, in AIInput) ([]string, error) {
	p, err := a.resolveAI(ctx, in)
	if err != nil {
		return nil, err
	}
	return a.models(ctx, p)
}

func (a *App) models(ctx context.Context, p *store.AIProvider) ([]string, error) {
	c, err := a.aiClient(p)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return c.Models(ctx)
}

// aiCall: untuk apa AI dipanggil, dicatat di pemakaian AI.
type aiCall struct {
	Purpose string
	LeadID  int64
	JSON    bool
	// Track menerima pemakaian tiap permintaan, juga yang gagal.
	Track func(store.AIUsage)
}

// askAI meminta jawaban, lalu mencatat pemakaian dan kesehatan penyedianya
// (kalau tersimpan).
func (a *App) askAI(ctx context.Context, p *store.AIProvider, call aiCall, msgs []ai.Message) (string, time.Duration, error) {
	c, err := a.aiClient(p)
	if err != nil {
		return "", 0, err
	}
	start := time.Now()
	r, err := c.Chat(ctx, p.Model, msgs, call.JSON)
	took := time.Since(start)
	u := store.AIUsage{Purpose: call.Purpose, LeadID: call.LeadID, Provider: p.Name, Model: p.Model, TokensIn: r.TokensIn, TokensOut: r.TokensOut, Latency: took}
	if err != nil {
		u.Error = err.Error()
	}
	if p.PriceIn != nil && p.PriceOut != nil && r.TokensIn+r.TokensOut > 0 {
		cost := (float64(r.TokensIn)**p.PriceIn + float64(r.TokensOut)**p.PriceOut) / 1e6
		u.Cost = &cost
	}
	if call.Track != nil {
		call.Track(u)
	}
	if lerr := a.Store.LogAIUsage(context.WithoutCancel(ctx), u, a.now()); lerr != nil {
		slog.Error("pemakaian AI gagal dicatat", "error", lerr)
	}
	if p.ID > 0 && ctx.Err() != context.Canceled {
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if herr := a.Store.SetAIHealth(context.WithoutCancel(ctx), p.ID, a.now(), took, msg); herr != nil {
			return "", took, herr
		}
	}
	return r.Text, took, err
}

// testAI: permintaan sekecil mungkin yang membuktikan key dan modelnya jalan.
func (a *App) testAI(ctx context.Context, p *store.AIProvider) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	_, _, err := a.askAI(ctx, p, aiCall{Purpose: usageTest}, []ai.Message{{Role: "user", Content: "Balas dengan satu kata: siap"}})
	return err
}

// ErrAITest: penyedia gagal dites saat disimpan; boleh disimpan dengan Force.
type ErrAITest struct{ Err error }

func (e *ErrAITest) Error() string { return "tes penyedia AI gagal: " + e.Err.Error() }
func (e *ErrAITest) Unwrap() error { return e.Err }

// SaveAI menambah (ID 0) atau mengubah penyedia setelah dites.
func (a *App) SaveAI(ctx context.Context, in AIInput) (*AIProviderInfo, error) {
	p, err := a.resolveAI(ctx, in)
	if err != nil {
		return nil, err
	}
	if p.Name == "" || len([]rune(p.Name)) > 60 {
		return nil, errors.New("nama wajib diisi, maksimal 60 karakter")
	}
	if p.Model == "" {
		return nil, errors.New("pilih atau ketik nama model")
	}
	// Dites tanpa ID: hasilnya baru dicatat setelah tersimpan.
	probe := *p
	probe.ID = 0
	start := time.Now()
	terr := a.testAI(ctx, &probe)
	took := time.Since(start)
	if terr != nil && !in.Force {
		return nil, &ErrAITest{terr}
	}
	id, err := a.Store.SaveAIProvider(ctx, *p)
	if err != nil {
		return nil, err
	}
	msg := ""
	if terr != nil {
		msg = terr.Error()
	}
	if err := a.Store.SetAIHealth(ctx, id, a.now(), took, msg); err != nil {
		return nil, err
	}
	a.followRetryNow()
	return a.aiProvider(ctx, id)
}

// CheckAI mengetes satu penyedia tersimpan. Gagal dites bukan error: hasilnya
// ada di Status dan Error.
func (a *App) CheckAI(ctx context.Context, id int64) (*AIProviderInfo, error) {
	p, err := a.Store.GetAIProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.testAI(ctx, p) == nil && p.Main {
		a.followRetryNow()
	}
	return a.aiProvider(ctx, id)
}

// FindAI mencari penyedia dari namanya; kosong = yang utama.
func (a *App) FindAI(ctx context.Context, name string) (*store.AIProvider, error) {
	list, err := a.Store.ListAIProviders(ctx)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	names := []string{}
	for i, p := range list {
		if (name == "" && p.Main) || (name != "" && strings.EqualFold(p.Name, name)) {
			return &list[i], nil
		}
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		return nil, errors.New("belum ada penyedia AI; tambahkan di dashboard, menu Penyedia AI")
	}
	return nil, fmt.Errorf("penyedia AI %q tidak ada; pilihan: %s", name, strings.Join(names, ", "))
}

// AIModelsOf: daftar model penyedia tersimpan.
func (a *App) AIModelsOf(ctx context.Context, p *store.AIProvider) ([]string, error) {
	return a.models(ctx, p)
}

// SelectAI menjadikan penyedia itu utama, dengan model baru kalau diisi.
// Kombinasinya dites dulu; kalau gagal, tidak ada yang berubah.
func (a *App) SelectAI(ctx context.Context, id int64, model string) (*AIProviderInfo, error) {
	p, err := a.Store.GetAIProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	if model = strings.TrimSpace(model); model != "" {
		p.Model = model
	}
	probe := *p
	probe.ID = 0
	start := time.Now()
	if err := a.testAI(ctx, &probe); err != nil {
		return nil, &ErrAITest{err}
	}
	took := time.Since(start)
	if err := errors.Join(a.Store.SetAIModel(ctx, id, p.Model), a.Store.SetMainAIProvider(ctx, id),
		a.Store.SetAIHealth(ctx, id, a.now(), took, "")); err != nil {
		return nil, err
	}
	a.followRetryNow()
	return a.aiProvider(ctx, id)
}

// DeleteAI menghapus penyedia. Yang utama tidak bisa dihapus selama masih dipakai.
func (a *App) DeleteAI(ctx context.Context, id int64) error {
	list, err := a.Store.ListAIProviders(ctx)
	if err != nil {
		return err
	}
	cfg, err := a.FollowUp(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.ID == id && p.Main {
			if len(list) > 1 {
				return errors.New("ini penyedia utama; jadikan penyedia lain utama dulu")
			}
			if cfg.Enabled {
				return errors.New("penyedia ini dipakai auto follow up; matikan auto follow up dulu")
			}
			if on, err := a.replyInUse(ctx, 0); err != nil || on {
				return errors.Join(err, errors.New("penyedia ini dipakai auto balas; matikan auto balas dulu"))
			}
		}
	}
	return a.Store.DeleteAIProvider(ctx, id)
}
