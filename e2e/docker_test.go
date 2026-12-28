package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// A receita da skill release-gate: publicar a imagem uma vez, pegar o digest e testar exatamente ela. As cópias locais são
// apagadas depois do push, então o motor precisa baixar o que foi publicado.
func TestCompareByDigest(t *testing.T) {
	t.Parallel()
	registry := os.Getenv("RELEASELAB_TEST_REGISTRY")
	if registry == "" {
		t.Skip("defina RELEASELAB_TEST_REGISTRY, como localhost:5000, para testar imagens publicadas")
	}
	docker := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("docker", args...)
		cmd.Stderr = t.Output()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("docker %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	publish := func(version string) string {
		t.Helper()
		image := registry + "/estoque-web:" + version
		docker("build", "--quiet", "--build-arg", "VERSAO="+version, "--tag", image, "../examples/estoque")
		docker("push", "--quiet", image)
		ref := docker("inspect", "--format", "{{index .RepoDigests 0}}", image)
		docker("image", "rm", "--force", image)
		return ref
	}
	images := map[string]string{"A": publish("v1"), "B": publish("v2")}

	out := filepath.Join(t.TempDir(), "report")
	cmd := command("../examples", "compare", "-c", "estoque/releaselab.docker.yml", "--out", out,
		"--baseline", images["A"], "--candidate", images["B"])
	log, _ := cmd.CombinedOutput()
	t.Logf("%s", log)
	raw, err := os.ReadFile(filepath.Join(out, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r report.Report
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if code := cmd.ProcessState.ExitCode(); r.Verdict != verdict.TransitionRegression || code != 1 {
		t.Errorf("veredito %s, código %d", r.Verdict, code)
	}
	// O gate procura por este digest, que é o que o deploy recebe.
	for name, ref := range images {
		if _, digest, _ := strings.Cut(ref, "@"); digest == "" || r.Versions[name].ID != digest {
			t.Errorf("%s foi publicada como %s e testada como %s", name, ref, r.Versions[name].ID)
		}
	}
}
