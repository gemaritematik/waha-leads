package chatgpt

import "github.com/sodikinnaa/waha-leads/internal/chatgpt/core"

// LoadConfig membaca env CHATGPT_* dan memvalidasinya. enabled mengikuti
// CHATGPT_ENABLED walaupun err terisi. Pesan error menyebut nama variabel.
//
// KERANGKA: isi diganti paket kerja 8; tanda tangan tetap.
func LoadConfig(o Options) (cfg core.Config, enabled bool, err error) {
	return core.Config{}, false, nil
}
