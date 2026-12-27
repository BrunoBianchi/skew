// Package playwright executa um teste existente e lê o resultado em JSON.
package playwright

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BrunoBianchi/skew/internal/childenv"
	"github.com/BrunoBianchi/skew/internal/launcher"
)

// Request descreve uma execução.
type Request struct {
	Dir       string // projeto de testes
	Config    string // arquivo de configuração do Playwright, opcional
	Project   string
	Test      string // caminho absoluto do arquivo
	Grep      string
	OutputDir string
	Env       map[string]string
	Log       io.Writer
}

// Result é o que aconteceu com os testes selecionados.
type Result struct {
	Ran         int
	Failed      int
	Error       string
	Attachments []Attachment
}

// Attachment é um arquivo gerado pelo teste.
type Attachment struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Path        string `json:"path"`
}

// Check confirma que o Playwright está instalado no projeto de testes.
func Check(ctx context.Context, dir string) error {
	cmd := exec.CommandContext(ctx, "npx", "--no-install", "playwright", "--version")
	cmd.Dir = dir
	cmd.Env = childenv.Build()
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("o Playwright não está instalado em %s; rode npm install e npx playwright install chromium (%s)",
			dir, firstLine(string(out)))
	}
	return nil
}

// Run executa o teste uma única vez, sem retries: repetir é papel do runner.
func Run(ctx context.Context, r Request) (*Result, error) {
	if err := os.MkdirAll(r.OutputDir, 0o755); err != nil {
		return nil, err
	}
	jsonFile := filepath.Join(r.OutputDir, "playwright.json")
	args := []string{
		"--no-install", "playwright", "test", regexp.QuoteMeta(r.Test) + "$",
		"--reporter=json", "--workers=1", "--retries=0", "--trace=on",
		"--output=" + filepath.Join(r.OutputDir, "playwright"),
	}
	if r.Config != "" {
		args = append(args, "--config="+r.Config)
	}
	if r.Project != "" {
		args = append(args, "--project="+r.Project)
	}
	if r.Grep != "" {
		args = append(args, "--grep="+r.Grep)
	}
	cmd := exec.Command("npx", args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = r.Dir, r.Log, r.Log
	cmd.Env = childenv.Build(r.Env, map[string]string{
		"PLAYWRIGHT_JSON_OUTPUT_FILE": jsonFile,
		"PLAYWRIGHT_JSON_OUTPUT_NAME": jsonFile, // versões anteriores a 1.50
	})
	runErr := launcher.RunGroup(ctx, cmd)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	raw, err := os.ReadFile(jsonFile)
	if err != nil {
		return nil, fmt.Errorf("o Playwright não gerou resultado (%v); veja playwright.log", runErr)
	}
	return Parse(raw)
}

type suite struct {
	Suites []suite `json:"suites"`
	Specs  []struct {
		Tests []struct {
			Status  string `json:"status"`
			Results []struct {
				Error       *testError   `json:"error"`
				Errors      []testError  `json:"errors"`
				Attachments []Attachment `json:"attachments"`
			} `json:"results"`
		} `json:"tests"`
	} `json:"specs"`
}

type testError struct {
	Message string `json:"message"`
}

// Parse interpreta o relatório JSON do Playwright.
func Parse(raw []byte) (*Result, error) {
	var doc struct {
		suite
		Errors []testError `json:"errors"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("relatório do Playwright ilegível: %w", err)
	}
	res := &Result{}
	setError := func(m string) {
		if res.Error == "" {
			res.Error = cleanError(m)
		}
	}
	var walk func(suite)
	walk = func(s suite) {
		for _, spec := range s.Specs {
			for _, t := range spec.Tests {
				if t.Status == "skipped" {
					continue
				}
				res.Ran++
				failed := t.Status != "expected"
				if failed {
					res.Failed++
				}
				for _, r := range t.Results {
					res.Attachments = append(res.Attachments, r.Attachments...)
					if failed && r.Error != nil {
						setError(r.Error.Message)
					}
					if failed && len(r.Errors) > 0 {
						setError(r.Errors[0].Message)
					}
				}
			}
		}
		for _, child := range s.Suites {
			walk(child)
		}
	}
	walk(doc.suite)
	// Erros fora de um teste: arquivo que não compila, import inexistente, nenhum teste encontrado.
	if len(doc.Errors) > 0 {
		setError(doc.Errors[0].Message)
	}
	return res, nil
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func cleanError(m string) string {
	m = strings.TrimSpace(ansi.ReplaceAllString(m, ""))
	if r := []rune(m); len(r) > 1500 {
		m = string(r[:1500]) + "…"
	}
	return m
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
