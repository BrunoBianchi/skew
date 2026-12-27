// Package playwright executa um teste de navegador existente, escrito em Node ou em Python, e lê o resultado.
package playwright

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Project é o projeto de testes de quem usa a ferramenta.
type Project struct {
	Dir    string // onde os testes rodam
	Config string // configuração do Playwright ou do pytest, opcional
	Name   string // projeto do Playwright; em Python, o navegador
	Python string // interpretador; vazio escolhe sozinho
	Root   string // pasta do releaselab.yml, onde o ambiente virtual também pode estar
	Temp   string // pasta descartável desta execução
}

// Request descreve uma execução.
type Request struct {
	Test      string // arquivo relativo a Dir; em Python pode terminar com ::nome_do_teste
	Grep      string
	OutputDir string
	Env       map[string]string
	Log       io.Writer
}

// Result é o que aconteceu com os testes selecionados.
type Result struct {
	Ran         int          `json:"ran"`
	Failed      int          `json:"failed"`
	Error       string       `json:"error"`
	Attachments []Attachment `json:"attachments"`
}

// Attachment é um arquivo gerado pelo teste.
type Attachment struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Path        string `json:"path"`
}

// IsPython diz se o teste roda com pytest. Os demais rodam com o Playwright de Node.
func IsPython(test string) bool { return strings.HasSuffix(testFile(test), ".py") }

func testFile(test string) string {
	file, _, _ := strings.Cut(test, "::")
	return file
}

// Prepare confere a instalação do Playwright nas linguagens usadas e entrega a fixture aos testes.
func (p *Project) Prepare(ctx context.Context, tests []string) error {
	var node, python bool
	for _, t := range tests {
		if _, err := os.Stat(filepath.Join(p.Dir, testFile(t))); err != nil {
			return fmt.Errorf("teste não encontrado: %w", err)
		}
		if IsPython(t) {
			python = true
		} else {
			node = true
		}
	}
	if node {
		if err := p.prepareNode(ctx); err != nil {
			return err
		}
	}
	if python {
		return p.preparePython(ctx)
	}
	return nil
}

// Run executa o teste uma única vez, sem retries: repetir é papel do runner.
func (p *Project) Run(ctx context.Context, r Request) (*Result, error) {
	if err := os.MkdirAll(r.OutputDir, 0o755); err != nil {
		return nil, err
	}
	if IsPython(r.Test) {
		return p.runPython(ctx, r)
	}
	return p.runNode(ctx, r)
}

// traces lista os traces que não foram anexados ao resultado pelo próprio teste.
func traces(dir string) (out []Attachment) {
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), "trace") && filepath.Ext(path) == ".zip" {
			out = append(out, Attachment{Name: "trace", ContentType: "application/zip", Path: path})
		}
		return nil
	})
	return out
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func cleanError(m string) string {
	m = strings.TrimSpace(ansi.ReplaceAllString(m, ""))
	if r := []rune(m); len(r) > 1500 {
		m = string(r[:1500]) + "…"
	}
	return m
}
