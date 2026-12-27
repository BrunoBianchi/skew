package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Hook é um hook local do git.
type Hook struct {
	Name    string
	Command string
	Purpose string
	Created bool // false: já existia um hook com esse nome, que não foi alterado
}

// Hooks devolve os hooks que o ReleaseLab oferece. Eles antecipam o erro; quem protege a entrega é o CI.
func Hooks(config string) []Hook {
	file := "'" + strings.ReplaceAll(filepath.ToSlash(config), "'", `'\''`) + "'"
	return []Hook{
		{Name: "pre-commit", Command: "releaselab validate -c " + file, Purpose: "confere a configuração"},
		{Name: "pre-push", Command: "releaselab run --profile quick -c " + file, Purpose: "roda o teste rápido"},
	}
}

const hookScript = `#!/bin/sh
# Criado por "releaselab hooks install": %s. Para desligar, apague este arquivo.
# Para pular uma vez, use --no-verify. O teste que protege a entrega é o do CI.
if ! command -v releaselab >/dev/null; then
  echo "releaselab não encontrado; %s não foi executado" >&2
  exit 0
fi
exec %s
`

// InstallHooks cria os hooks que ainda não existem. managed é a pasta de hooks configurada por outra
// ferramenta, como o husky: nesse caso nada é escrito.
func InstallHooks(ctx context.Context, dir, config string) (hooks []Hook, managed string, err error) {
	hooks = Hooks(config)
	if out, err := git(ctx, dir, "config", "--get", "core.hooksPath"); err == nil {
		return hooks, strings.TrimSpace(out), nil
	}
	out, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if err != nil {
		return nil, "", err
	}
	folder := strings.TrimSpace(out)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, "", err
	}
	for i, h := range hooks {
		f, err := os.OpenFile(filepath.Join(folder, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		_, err = fmt.Fprintf(f, hookScript, h.Purpose, h.Name, h.Command)
		if err := errors.Join(err, f.Close()); err != nil {
			return nil, "", err
		}
		hooks[i].Created = true
	}
	return hooks, "", nil
}
