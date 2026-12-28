package chatgpt

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	hostModule = "github.com/sodikinnaa/waha-leads"
	selfModule = hostModule + "/internal/chatgpt"
)

// Modul harus bisa dipindah ke repo sendiri: tidak boleh bergantung pada paket
// host maupun pustaka pihak ketiga. Sub-paket hanya boleh mengimpor core, supaya
// tiap paket bisa dikerjakan dan diuji sendiri.
func TestAturanImpor(t *testing.T) {
	files := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		files++
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if msg := checkImport(filepath.ToSlash(path), imp); msg != "" {
				t.Errorf("%s mengimpor %s: %s", path, imp, msg)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("tidak ada file yang diperiksa")
	}
}

// checkImport mengembalikan alasan penolakan, atau "" bila boleh.
func checkImport(path, imp string) string {
	dir := ""
	if i := strings.Index(path, "/"); i >= 0 {
		dir = path[:i]
	}
	own := imp == selfModule || strings.HasPrefix(imp, selfModule+"/")
	switch {
	case own && (dir == "" || imp == selfModule+"/core" && dir != "core" || imp == selfModule+"/"+dir):
		return ""
	case own:
		return "sub-paket hanya boleh mengimpor core"
	case imp == hostModule || strings.HasPrefix(imp, hostModule+"/"):
		return "paket host dilarang; minta lewat interface di core"
	case imp == "modernc.org/sqlite" && strings.HasSuffix(path, "_test.go"):
		return ""
	case strings.Contains(strings.SplitN(imp, "/", 2)[0], "."):
		return "pustaka pihak ketiga dilarang"
	}
	return ""
}

func TestCheckImport(t *testing.T) {
	for _, c := range []struct {
		path, imp string
		ok        bool
	}{
		{"module.go", selfModule + "/tokens", true},
		{"tokens/service.go", selfModule + "/core", true},
		{"tokens/service_test.go", selfModule + "/tokens", true},
		{"tokens/service.go", "crypto/sha256", true},
		{"sqlitestore/store_test.go", "modernc.org/sqlite", true},
		{"sqlitestore/store.go", "modernc.org/sqlite", false},
		{"tokens/service.go", selfModule + "/clients", false},
		{"tokens/service.go", selfModule, false},
		{"core/types.go", selfModule + "/tokens", false},
		{"module.go", hostModule + "/internal/store", false},
		{"module_test.go", hostModule + "/internal/app", false},
		{"module.go", "golang.org/x/time/rate", false},
	} {
		if got := checkImport(c.path, c.imp) == ""; got != c.ok {
			t.Errorf("checkImport(%q, %q) boleh = %v, mau %v", c.path, c.imp, got, c.ok)
		}
	}
}
