package upload

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

var ctx = context.Background()

func TestNew(t *testing.T) {
	for address, ok := range map[string]bool{
		"https://lab.exemplo": true, "http://localhost:8080": true, "http://127.0.0.1:8080": true, "http://[::1]:8080": true,
		"http://lab.exemplo": false, "http://localhost.exemplo": false, "lab.exemplo": false, "ftp://lab.exemplo": false, "": false,
	} {
		if _, err := New(address, "t"); (err == nil) != ok {
			t.Errorf("%q: %v", address, err)
		}
	}
	t.Setenv(EnvURL, "")
	if c, err := FromEnv(); c != nil || err != nil {
		t.Errorf("sem servidor não há cliente nem erro: %v %v", c, err)
	}
	t.Setenv(EnvURL, "https://lab.exemplo")
	t.Setenv(EnvToken, "")
	if _, err := FromEnv(); err == nil {
		t.Error("aceitou um servidor sem token")
	}
}

// folder grava um relatório com um log de evidência.
func folder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	rep := &report.Report{SchemaVersion: report.SchemaVersion, Project: "loja", StartedAt: time.Now(), Versions: map[string]report.Version{"A": {}},
		Scenarios: []report.Scenario{{ID: "s", Critical: true, Cells: []report.Cell{{Transition: "A-B", Runs: []report.Run{{
			Status: verdict.Pass, Evidence: []report.Evidence{{Path: "evidence/a b.log", Kind: "log"}},
		}}}}}}}
	rep.Conclude()
	if err := report.Write(dir, rep); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "evidence"), 0o755)
	os.WriteFile(filepath.Join(dir, "evidence/a b.log"), []byte("log"), 0o644)
	return dir
}

// server responde a tudo com status e guarda o que chegou.
func server(t *testing.T, status *int, missing ...string) (*Client, *[]string) {
	t.Helper()
	var got []string
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer segredo" {
			t.Errorf("sem token: %s", r.URL)
		}
		if r.Method == http.MethodPut {
			got = append(got, r.URL.EscapedPath()+"="+string(body))
		} else {
			rep, err := report.Decode(body)
			if err != nil {
				t.Error(err)
				return
			}
			got = append(got, rep.Project)
			if len(missing) == 0 {
				for _, f := range rep.Files() {
					missing = append(missing, f.Path)
				}
				defer func() { missing = nil }()
			}
		}
		if *status >= 300 {
			w.Header().Set("Location", "/outro")
			w.WriteHeader(*status)
			io.WriteString(w, `{"error":"motivo"}`)
			return
		}
		json.NewEncoder(w).Encode(api.Received{Release: api.Release{ID: "id"}, MissingEvidence: missing})
	}))
	t.Cleanup(web.Close)
	c, err := New(web.URL+"/", "segredo")
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

func TestSendEvidenceIsOptional(t *testing.T) {
	status := 200
	c, got := server(t, &status)
	if _, err := c.Send(ctx, folder(t), false); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 {
		t.Errorf("enviou arquivos sem autorização: %v", *got)
	}
	if _, err := c.Send(ctx, folder(t), true); err != nil {
		t.Fatal(err)
	}
	if want := "/v1/releases/id/evidence/a%20b.log=log"; (*got)[len(*got)-1] != want {
		t.Errorf("evidência: %v", *got)
	}
}

func TestServerCannotAskForOtherFiles(t *testing.T) {
	status := 200
	c, got := server(t, &status, "../../.ssh/id_rsa")
	if _, err := c.Send(ctx, folder(t), true); err == nil || len(*got) != 1 {
		t.Errorf("err=%v, enviado=%v", err, *got)
	}
	// Um link simbólico na pasta do relatório também não leva para fora dela.
	dir := folder(t)
	secret := filepath.Join(t.TempDir(), "segredo")
	os.WriteFile(secret, []byte("x"), 0o600)
	os.Remove(filepath.Join(dir, "evidence/a b.log"))
	os.Symlink(secret, filepath.Join(dir, "evidence/a b.log"))
	c, got = server(t, &status)
	if _, err := c.Send(ctx, dir, true); err == nil || len(*got) != 1 {
		t.Errorf("err=%v, enviado=%v", err, *got)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	status := 307
	c, got := server(t, &status)
	if _, err := c.Send(ctx, folder(t), false); err == nil || !strings.Contains(err.Error(), "HTTP 307: motivo") || len(*got) != 1 {
		t.Errorf("err=%v, pedidos=%v", err, *got)
	}
}

func TestQueue(t *testing.T) {
	status := 503
	c, got := server(t, &status)
	q := Queue{Dir: filepath.Join(t.TempDir(), "pending")}
	dir := folder(t)
	for range maxPending + 3 {
		if _, err := q.Add(dir, false); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := q.Add(dir, true); n != maxPending || err != nil {
		t.Fatalf("a fila precisa ter limite: %d %v", n, err)
	}
	if sent, left, err := q.Flush(ctx, c); sent != 0 || left != maxPending || err == nil || len(*got) != 1 {
		t.Errorf("fora do ar: %d %d %v, %d pedidos", sent, left, err, len(*got))
	}
	// Um token vencido não pode apagar o que ainda não foi enviado; um relatório recusado não pode travar a fila.
	status = 401
	if _, left, _ := q.Flush(ctx, c); left != maxPending {
		t.Errorf("sem autorização: %d na fila", left)
	}
	status = 200
	if sent, left, err := q.Flush(ctx, c); sent != maxPending || left != 0 || err != nil {
		t.Errorf("de volta: %d %d %v", sent, left, err)
	}
	q.Add(dir, false)
	status = 422
	if sent, left, err := q.Flush(ctx, c); sent != 0 || left != 0 || err == nil {
		t.Errorf("recusado: %d %d %v", sent, left, err)
	}
}
