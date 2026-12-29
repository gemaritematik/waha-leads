package waha

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type Group struct {
	ID   string
	Name string
}

// Groups: grup WhatsApp yang diikuti satu sesi.
// GET /api/{session}/groups. Bentuk responsnya tergantung engine WAHA: NOWEB
// objek {id: grup}, WEBJS dan GOWS array; nama field-nya juga berbeda.
func (c *Client) Groups(ctx context.Context, session string) ([]Group, error) {
	var raw json.RawMessage
	err := c.do(ctx, http.MethodGet, "/api/"+url.PathEscape(session)+"/groups",
		url.Values{"exclude": {"participants"}}, nil, &raw)
	if err != nil {
		return nil, err
	}
	return parseGroups(raw)
}

// GroupsOverview: seperti ChatsOverview, hanya untuk grup di ids. Memakai POST
// karena daftar ID bisa terlalu panjang untuk URL.
// POST /api/{session}/chats/overview
func (c *Client) GroupsOverview(ctx context.Context, session string, ids []string, limit int) ([]ChatOverview, error) {
	var out []ChatOverview
	err := c.do(ctx, http.MethodPost, "/api/"+url.PathEscape(session)+"/chats/overview", nil, map[string]any{
		"pagination": map[string]any{"limit": limit},
		"filter":     map[string]any{"ids": ids},
	}, &out)
	return out, err
}

// GroupMessage: pesan di grup beserta pengirimnya. NOWEB mengisi participant
// dengan "...@c.us" atau "...@lid"; nama dan nomor pengirim (kalau WhatsApp
// menyertakannya) hanya ada di _data. _data dibiarkan mentah karena isinya
// berbeda di tiap engine.
type GroupMessage struct {
	Message
	Participant string          `json:"participant"`
	Data        json.RawMessage `json:"_data"`
}

// Sender: ID pengirim, nomornya dalam bentuk chatId (kosong kalau hanya @lid
// yang diketahui), dan nama profil WhatsApp-nya (boleh kosong).
func (m GroupMessage) Sender() (id, pn, name string) {
	var d struct {
		PushName string `json:"pushName"`
		Key      struct {
			ParticipantAlt string `json:"participantAlt"`
		} `json:"key"`
	}
	_ = json.Unmarshal(m.Data, &d)
	id = dropDevice(m.Participant)
	for _, v := range []string{id, dropDevice(d.Key.ParticipantAlt)} {
		if strings.HasSuffix(v, "@c.us") || strings.HasSuffix(v, "@s.whatsapp.net") {
			pn = v
			break
		}
	}
	return id, pn, strings.TrimSpace(d.PushName)
}

// dropDevice membuang nomor perangkat: "628xx:12@c.us" -> "628xx@c.us".
func dropDevice(jid string) string {
	user, host, ok := strings.Cut(jid, "@")
	if !ok {
		return jid
	}
	user, _, _ = strings.Cut(user, ":")
	return user + "@" + host
}

type rawGroup struct {
	ID            json.RawMessage `json:"id"`
	JID           string          `json:"JID"`
	Subject       string          `json:"subject"`
	Name          string          `json:"name"` // juga cocok dengan "Name" (GOWS)
	GroupMetadata struct {
		Subject string `json:"subject"`
	} `json:"groupMetadata"`
}

func parseGroups(raw json.RawMessage) ([]Group, error) {
	var list []rawGroup
	if err := json.Unmarshal(raw, &list); err != nil {
		var byID map[string]rawGroup
		if err := json.Unmarshal(raw, &byID); err != nil {
			return nil, fmt.Errorf("daftar grup dari WAHA tidak terbaca: %w", err)
		}
		for key, g := range byID {
			if len(g.ID) == 0 {
				g.ID, _ = json.Marshal(key)
			}
			list = append(list, g)
		}
	}
	out := []Group{}
	for _, g := range list {
		id := g.JID
		var s string
		var obj struct {
			Serialized string `json:"_serialized"`
		}
		if json.Unmarshal(g.ID, &s) == nil && s != "" {
			id = s
		} else if json.Unmarshal(g.ID, &obj) == nil && obj.Serialized != "" {
			id = obj.Serialized
		}
		if !strings.HasSuffix(id, "@g.us") {
			continue
		}
		name := g.Subject
		for _, n := range []string{g.GroupMetadata.Subject, g.Name} {
			if name == "" {
				name = n
			}
		}
		out = append(out, Group{ID: id, Name: name})
	}
	return out, nil
}
