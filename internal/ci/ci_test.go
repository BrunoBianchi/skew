package ci

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BrunoBianchi/skew/internal/report"
)

func TestContext(t *testing.T) {
	event := filepath.Join(t.TempDir(), "event.json")
	for k, v := range map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_REPOSITORY": "dono/app", "GITHUB_REF_NAME": "42/merge", "GITHUB_REF_TYPE": "branch",
		"GITHUB_SHA": "merge", "GITHUB_SERVER_URL": "https://github.com", "GITHUB_RUN_ID": "7", "GITHUB_EVENT_PATH": event,
	} {
		t.Setenv(k, v)
	}
	os.WriteFile(event, []byte(`{"pull_request":{"number":42,"head":{"sha":"cabeca","ref":"minha-branch"}}}`), 0o644)
	want := report.Context{Repository: "dono/app", Branch: "minha-branch", Commit: "cabeca", PullRequest: 42,
		RunURL: "https://github.com/dono/app/actions/runs/7"}
	if got := Context(); got != want {
		t.Errorf("pull request: %+v", got)
	}
	if Tag() != "" {
		t.Error("um pull request não publica tag")
	}

	os.WriteFile(event, []byte(`{"release":{"tag_name":"v2.0"}}`), 0o644)
	if Tag() != "v2.0" {
		t.Errorf("tag do evento de release: %q", Tag())
	}
	os.Remove(event)
	t.Setenv("GITHUB_REF_TYPE", "tag")
	t.Setenv("GITHUB_REF_NAME", "v3.0")
	if got := Context(); Tag() != "v3.0" || got.Branch != "v3.0" || got.Commit != "merge" {
		t.Errorf("push de tag: %q, %+v", Tag(), got)
	}

	t.Setenv("GITHUB_ACTIONS", "")
	if Context() != (report.Context{}) {
		t.Error("fora do CI não há contexto")
	}
}
