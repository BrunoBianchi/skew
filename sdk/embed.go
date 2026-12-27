// Package sdk embute a fixture Playwright no binário e a instala no projeto de testes.
package sdk

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed package.json index.js index.d.ts
var files embed.FS

const embeddedVersion = "0.0.0-embedded"

// Install grava o SDK em <dir>/node_modules/@releaselab/playwright e devolve o caminho.
// Um pacote de mesmo nome que não veio do runner não é sobrescrito.
func Install(dir string) (string, error) {
	target := filepath.Join(dir, "node_modules", "@releaselab", "playwright")
	raw, err := os.ReadFile(filepath.Join(target, "package.json"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	default:
		var pkg struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &pkg) != nil || pkg.Version != embeddedVersion {
			return "", fmt.Errorf("%s já existe e não foi criado pelo ReleaseLab; remova-o para continuar", target)
		}
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	for _, name := range []string{"package.json", "index.js", "index.d.ts"} {
		b, err := files.ReadFile(name)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(target, name), b, 0o644); err != nil {
			return "", err
		}
	}
	return target, nil
}
