// Package sdk embute os pacotes de Node e de Python no binário e os entrega aos testes.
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

//go:embed node/package.json node/*.js node/*.d.ts
//go:embed python/releaselab/*.py python/releaselab/py.typed
var files embed.FS

const embeddedVersion = "0.0.0-embedded"

// InstallNode grava o pacote em <dir>/node_modules/releaselab e devolve o caminho.
// O pacote que o projeto instalou pelo npm é mantido.
func InstallNode(dir string) (string, error) {
	target := filepath.Join(dir, "node_modules", "releaselab")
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
			if _, err := os.Stat(filepath.Join(target, "playwright.js")); err != nil {
				return "", fmt.Errorf("%s já existe e não é o pacote do ReleaseLab; remova-o para continuar", target)
			}
			return target, nil
		}
	}
	return target, install("node", target)
}

// InstallPython grava o pacote em <dir>/releaselab. Para usá-lo, dir entra no PYTHONPATH.
func InstallPython(dir string) error {
	return install("python/releaselab", filepath.Join(dir, "releaselab"))
}

func install(from, target string) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	entries, err := files.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		b, err := files.ReadFile(from + "/" + e.Name())
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(target, e.Name()), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
