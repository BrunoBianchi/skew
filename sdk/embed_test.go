package sdk

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallNodeKeepsWhatTheProjectInstalled(t *testing.T) {
	dir := t.TempDir()
	pkg := filepath.Join(dir, "node_modules", "releaselab")
	if _, err := InstallNode(dir); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(pkg, "playwright.js")
	embedded, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	write(t, fixture, "antigo")
	if InstallNode(dir); read(t, fixture) != string(embedded) {
		t.Error("a cópia embutida deveria acompanhar a versão do comando")
	}

	write(t, filepath.Join(pkg, "package.json"), `{"name":"releaselab","version":"1.2.0"}`)
	write(t, fixture, "do npm")
	if _, err := InstallNode(dir); err != nil || read(t, fixture) != "do npm" {
		t.Errorf("o pacote instalado pelo npm foi alterado: %v", err)
	}

	os.Remove(fixture)
	if _, err := InstallNode(dir); err == nil {
		t.Error("um pacote de outra pessoa com o mesmo nome foi aceito")
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
