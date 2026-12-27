package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed template
var templates embed.FS

func cmdInit(_ context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("init", stderr)
	dir := f.String("dir", ".", "raiz do repositório da aplicação")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	files := []struct{ from, to string }{
		{"releaselab.yml", "releaselab.yml"},
		{"releaselab.spec.ts", "tests/releaselab.spec.ts"},
		{"workflow.yml", ".github/workflows/releaselab.yml"},
	}
	for _, x := range files {
		content, err := templates.ReadFile("template/" + x.from)
		if err != nil {
			return 0, err
		}
		target := filepath.Join(*dir, filepath.FromSlash(x.to))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return 0, err
		}
		// O_EXCL: nunca sobrescreve um arquivo existente.
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, fs.ErrExist) {
			fmt.Fprintf(stdout, "mantido  %s (já existe)\n", x.to)
			continue
		}
		if err != nil {
			return 0, err
		}
		_, err = out.Write(content)
		if err := errors.Join(err, out.Close()); err != nil {
			return 0, err
		}
		fmt.Fprintf(stdout, "criado   %s\n", x.to)
	}
	fmt.Fprint(stdout, "\nAjuste app e o teste à sua aplicação e rode: releaselab run\n")
	return 0, nil
}
