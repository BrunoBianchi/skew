package playwright

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPythonInterpreter(t *testing.T) {
	root := t.TempDir()
	tests := filepath.Join(root, "testes")
	venv := func(dir string) string {
		bin := filepath.Join(dir, ".venv", "bin", "python")
		os.MkdirAll(filepath.Dir(bin), 0o755)
		os.WriteFile(bin, nil, 0o755)
		return bin
	}
	os.MkdirAll(tests, 0o755)
	pick := func(declared string) string {
		return strings.Join((&Project{Dir: tests, Root: root, Python: declared}).python(), " ")
	}
	if got := pick(""); strings.Contains(got, ".venv") {
		t.Errorf("sem ambiente virtual: %s", got)
	}
	shared := venv(root)
	if got := pick(""); got != shared {
		t.Errorf("ambiente na raiz: %s", got)
	}
	own := venv(tests)
	if got := pick(""); got != own {
		t.Errorf("o ambiente dos testes vem primeiro: %s", got)
	}
	if got := pick("uv run python"); got != "uv run python" {
		t.Errorf("comando declarado: %s", got)
	}
	if got := pick(".venv/bin/python"); got != ".venv/bin/python" {
		t.Errorf("caminho declarado: %s", got)
	}
}
