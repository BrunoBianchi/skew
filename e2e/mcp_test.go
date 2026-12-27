package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// Um agente de programação encontra a falha pelo MCP, com o comando de verdade, e uma pessoa a repete.
func TestMCP(t *testing.T) {
	t.Parallel()
	spec, err := os.ReadFile("../examples/tests/pedido.spec.ts")
	if err != nil {
		t.Fatal(err)
	}
	app := repo(t, "v2", string(spec))
	ctx := context.Background()
	server := command(app, "mcp")
	server.Stderr = os.Stderr
	session, err := mcp.NewClient(&mcp.Implementation{Name: "teste"}, nil).Connect(ctx, &mcp.CommandTransport{Command: server}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(tool string, args map[string]any) (out map[string]any) {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		if err := json.Unmarshal([]byte(text), &out); err != nil || res.IsError {
			t.Fatalf("%s: %s", tool, text)
		}
		return out
	}

	got := call("run_transition_test", nil)
	for got["status"] == "running" {
		got = call("get_run_result", nil)
	}
	if got["verdict"] != string(verdict.TransitionRegression) || got["approved"] != false {
		t.Fatalf("resultado: %v", got)
	}
	evidence, _ := json.Marshal(call("get_failure_evidence", nil))
	for _, want := range []string{"[B] POST /api/orders → HTTP 400", "A-A: [A] POST /api/orders → HTTP 201", "playwright.log", "trace.zip"} {
		if !strings.Contains(string(evidence), want) {
			t.Errorf("a evidência não traz %q: %s", want, evidence)
		}
	}
	if c, _ := call("get_reproduction_command", nil)["command"].(string); !strings.HasPrefix(c, "releaselab run -c releaselab.yml --scenario s --a ") {
		t.Errorf("comando: %q", c)
	}

	// Repetir testa as mesmas versões e preserva o relatório investigado.
	before, err := report.Read(filepath.Join(app, ".releaselab", "report"))
	if err != nil {
		t.Fatal(err)
	}
	again := command(app, "reproduce")
	if out, _ := again.CombinedOutput(); again.ProcessState.ExitCode() != verdict.ExitFail {
		t.Fatalf("reproduce saiu com %d:\n%s", again.ProcessState.ExitCode(), out)
	}
	after, err := report.Read(filepath.Join(app, ".releaselab", "reproduce"))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := report.Read(filepath.Join(app, ".releaselab", "report"))
	if err != nil || !kept.StartedAt.Equal(before.StartedAt) || after.Versions["A"].ID != before.Versions["A"].ID || after.Verdict != before.Verdict {
		t.Errorf("antes %+v, repetido %+v, guardado %+v %v", before.Versions, after.Versions, kept, err)
	}
}
