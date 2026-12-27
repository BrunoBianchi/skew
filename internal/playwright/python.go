package playwright

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BrunoBianchi/skew/internal/childenv"
	"github.com/BrunoBianchi/skew/internal/launcher"
	"github.com/BrunoBianchi/skew/sdk"
)

// python escolhe o interpretador: o declarado, o ambiente virtual do projeto ou o do PATH.
func (p *Project) python() []string {
	if p.Python != "" {
		if _, err := os.Stat(filepath.Join(p.Dir, p.Python)); err == nil || filepath.IsAbs(p.Python) {
			return []string{p.Python}
		}
		return strings.Fields(p.Python) // um comando, como "uv run python"
	}
	for _, dir := range []string{p.Dir, p.Root} {
		for _, venv := range []string{".venv", "venv"} {
			if bin := filepath.Join(dir, venv, "bin", "python"); isFile(bin) {
				return []string{bin}
			}
		}
	}
	if _, err := exec.LookPath("python3"); err != nil {
		return []string{"python"}
	}
	return []string{"python3"}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (p *Project) sdkDir() string { return filepath.Join(p.Temp, "python") }

func (p *Project) preparePython(ctx context.Context) error {
	py := p.python()
	cmd := exec.CommandContext(ctx, py[0], append(py[1:], "-c", "import pytest_playwright")...)
	cmd.Dir = p.Dir
	cmd.Env = childenv.Build()
	if out, err := cmd.CombinedOutput(); err != nil {
		reason := strings.TrimSpace(string(out))
		if reason == "" {
			reason = err.Error()
		}
		return fmt.Errorf("%s não encontra o pytest-playwright; rode pip install pytest-playwright e playwright install chromium (%s)",
			strings.Join(py, " "), reason[strings.LastIndex(reason, "\n")+1:])
	}
	return sdk.InstallPython(p.sdkDir())
}

func (p *Project) runPython(ctx context.Context, r Request) (*Result, error) {
	resultFile := filepath.Join(r.OutputDir, "pytest.json")
	output := filepath.Join(r.OutputDir, "playwright")
	py := p.python()
	args := append(py[1:], "-m", "pytest", filepath.Join(p.Dir, r.Test),
		"-p", "releaselab.pytest_plugin", "--tracing=on", "--output="+output,
		// O cache do pytest iria para a pasta de quem usa a ferramenta.
		"-o", "cache_dir="+filepath.Join(p.Temp, "pytest-cache"))
	if p.Config != "" {
		args = append(args, "-c", p.Config)
	}
	if p.Name != "" {
		args = append(args, "--browser="+p.Name)
	}
	if r.Grep != "" {
		args = append(args, "-k", r.Grep)
	}
	path := p.sdkDir()
	if old := os.Getenv("PYTHONPATH"); old != "" {
		path += string(os.PathListSeparator) + old
	}
	cmd := exec.Command(py[0], args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = p.Dir, r.Log, r.Log
	cmd.Env = childenv.Build(r.Env, map[string]string{"RELEASELAB_RESULT_FILE": resultFile, "PYTHONPATH": path})
	runErr := launcher.RunGroup(ctx, cmd)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	raw, err := os.ReadFile(resultFile)
	if err != nil {
		return nil, fmt.Errorf("o pytest não gerou resultado (%v); veja playwright.log", runErr)
	}
	var res Result
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("resultado do pytest ilegível: %w", err)
	}
	res.Error = cleanError(res.Error)
	res.Attachments = append(res.Attachments, traces(output)...)
	return &res, nil
}
