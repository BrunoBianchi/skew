// Package scaffold reconhece um projeto e gera os arquivos que o ligam ao ReleaseLab.
package scaffold

import (
	"cmp"
	"embed"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"
)

//go:embed template
var assets embed.FS

// Os modelos usam [[ ]] porque {{ }} já tem significado no GitHub Actions.
var templates = template.Must(template.New("").Delims("[[", "]]").
	Funcs(template.FuncMap{"yaml": scalar, "purpose": purpose}).ParseFS(assets, "template/*"))

// scalar escreve um texto em YAML, com aspas só quando precisa.
func scalar(s string) (string, error) {
	raw, err := yaml.Marshal(s)
	return strings.TrimSpace(string(raw)), err
}

// purpose explica um arquivo a quem revisa o pull request.
func purpose(file string) string {
	switch {
	case file == workflowPath:
		return "roda o teste em cada pull request e em cada release"
	case file == settingsPath:
		return "recomenda o plugin do ReleaseLab no Claude Code"
	case path.Base(file) == configName:
		return "como a aplicação sobe e quais jornadas testar"
	}
	return "a jornada: o que a pessoa faz antes e depois do deploy"
}

// Options são as escolhas de quem instala.
type Options struct {
	ToolRef  string // versão do ReleaseLab que o workflow chama
	Diagnose bool   // liga o agente de IA nas falhas
	Claude   bool   // habilita o plugin do Claude Code para o time
}

func (o Options) withDefaults() Options {
	o.ToolRef = cmp.Or(o.ToolRef, "main")
	return o
}

// File é um arquivo gerado, com caminho relativo à raiz do repositório.
type File struct {
	Path    string
	Content string
}

const (
	configName   = "releaselab.yml"
	workflowPath = ".github/workflows/releaselab.yml"
	settingsPath = ".claude/settings.json"
)

// Files gera os arquivos do projeto.
func (p *Project) Files(o Options) ([]File, error) {
	data := struct {
		*Project
		Options
	}{p, o.withDefaults()}
	test := "releaselab.spec.ts"
	if p.Python {
		test = "test_releaselab.py"
	}
	list := []struct{ from, to string }{
		{configName, path.Join(p.Dir, configName)},
		{test, path.Join(p.Dir, p.Test)},
		{"workflow.yml", workflowPath},
	}
	if o.Claude {
		list = append(list, struct{ from, to string }{"settings.json", settingsPath})
	}
	var out []File
	for _, x := range list {
		var b strings.Builder
		if err := templates.ExecuteTemplate(&b, x.from, data); err != nil {
			return nil, err
		}
		out = append(out, File{x.to, b.String()})
	}
	return out, nil
}

// PullRequest gera o título e o texto do pull request que instala a automação.
func (p *Project) PullRequest(o Options, created, kept []File) (title, body string, err error) {
	var b strings.Builder
	err = templates.ExecuteTemplate(&b, "pull-request.md", struct {
		*Project
		Options
		Created, Kept []File
	}{p, o.withDefaults(), created, kept})
	return "Testar cada release contra quem está com a página aberta", b.String(), err
}

// Missing separa os arquivos que faltam em root dos que já existem.
func Missing(root string, files []File) (missing, existing []File, err error) {
	for _, f := range files {
		_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f.Path)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			missing = append(missing, f)
		case err != nil:
			return nil, nil, err
		default:
			existing = append(existing, f)
		}
	}
	return missing, existing, nil
}

// Write cria os arquivos em root. Um arquivo existente nunca é sobrescrito.
func Write(root string, files []File) error {
	for _, f := range files {
		target := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = out.WriteString(f.Content)
		if err := errors.Join(err, out.Close()); err != nil {
			return err
		}
	}
	return nil
}
