package playwright

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BrunoBianchi/skew/internal/childenv"
	"github.com/BrunoBianchi/skew/internal/launcher"
	"github.com/BrunoBianchi/skew/sdk"
)

func (p *Project) prepareNode(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "npx", "--no-install", "playwright", "--version")
	cmd.Dir = p.Dir
	cmd.Env = childenv.Build()
	if out, err := cmd.CombinedOutput(); err != nil {
		reason, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		return fmt.Errorf("o Playwright não está instalado em %s; rode npm install e npx playwright install chromium (%s)",
			p.Dir, reason)
	}
	_, err := sdk.InstallNode(p.Dir)
	return err
}

func (p *Project) runNode(ctx context.Context, r Request) (*Result, error) {
	jsonFile := filepath.Join(r.OutputDir, "playwright.json")
	args := []string{
		"--no-install", "playwright", "test", regexp.QuoteMeta(filepath.Join(p.Dir, r.Test)) + "$",
		"--reporter=json", "--workers=1", "--retries=0", "--trace=on",
		"--output=" + filepath.Join(r.OutputDir, "playwright"),
	}
	if p.Config != "" {
		args = append(args, "--config="+p.Config)
	}
	if p.Name != "" {
		args = append(args, "--project="+p.Name)
	}
	if r.Grep != "" {
		args = append(args, "--grep="+r.Grep)
	}
	cmd := exec.Command("npx", args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = p.Dir, r.Log, r.Log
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
	return parseNode(raw)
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

// parseNode interpreta o relatório JSON do Playwright.
func parseNode(raw []byte) (*Result, error) {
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
