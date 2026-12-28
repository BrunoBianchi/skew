package server

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/githubapp"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// fakeGitHub guarda os checks e confere quem pede: a App com um JWT válido, e só com as permissões necessárias.
type fakeGitHub struct {
	*testing.T
	mu     sync.Mutex
	key    *rsa.PublicKey
	checks map[int64]map[string]any
	writes int
	broken func(r *http.Request) bool // responde 502 depois de executar o pedido
}

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var in map[string]any
	json.NewDecoder(r.Body).Decode(&in)
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	answer := func(status int, v any) {
		if g.broken != nil && g.broken(r) {
			status, v = 502, map[string]string{"message": "fora do ar"}
		}
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	switch path := r.Method + " " + r.URL.Path; {
	case path == "GET /repos/acme/loja/installation" && g.isApp(bearer):
		answer(200, map[string]int{"id": 99})
	case strings.HasSuffix(path, "/installation"):
		answer(404, map[string]string{"message": "Not Found"})
	case path == "POST /app/installations/99/access_tokens" && g.isApp(bearer):
		scope, _ := json.Marshal(in)
		if !slices.Contains([]string{
			`{"permissions":{"metadata":"read"},"repositories":["loja"]}`,
			`{"permissions":{"checks":"write"},"repository_ids":[42]}`,
		}, string(scope)) {
			g.Errorf("token pedido com escopo demais: %s", scope)
		}
		answer(201, map[string]any{"token": "ghs_" + string(scope), "expires_at": time.Now().Add(time.Hour)})
	case path == "GET /repos/acme/loja" && strings.Contains(bearer, "metadata"):
		answer(200, map[string]any{"id": 42, "full_name": "acme/loja"})
	case !strings.Contains(bearer, `"checks"`):
		g.Errorf("pedido sem o token certo: %s", path)
		answer(401, nil)
	case path == "POST /repos/acme/loja/check-runs":
		id := int64(len(g.checks) + 1)
		in["id"] = id
		g.checks[id] = in
		g.writes++
		answer(201, in)
	case strings.HasPrefix(path, "PATCH /repos/acme/loja/check-runs/"):
		id, _ := strconv.ParseInt(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], 10, 64)
		if g.checks[id]["status"] == "completed" && in["status"] != "completed" {
			g.Errorf("reabriu o check %d, que já tinha terminado", id)
		}
		for k, v := range in {
			g.checks[id][k] = v
		}
		g.writes++
		answer(200, g.checks[id])
	case strings.HasPrefix(path, "GET /repos/acme/loja/commits/"):
		found := []map[string]any{}
		for _, c := range g.checks {
			if strings.Contains(path, c["head_sha"].(string)) && r.URL.Query().Get("check_name") == c["name"] && r.URL.Query().Get("filter") == "all" {
				found = append(found, c)
			}
		}
		answer(200, map[string]any{"check_runs": found})
	default:
		g.Errorf("pedido inesperado: %s", path)
		answer(404, nil)
	}
}

func (g *fakeGitHub) isApp(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	var claims struct {
		Iss      string
		Iat, Exp int64
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(raw, &claims)
	now := time.Now().Unix()
	return rsa.VerifyPKCS1v15(g.key, crypto.SHA256, sum[:], signature) == nil && claims.Iss == "123" &&
		claims.Iat < now && claims.Exp > now && claims.Exp-claims.Iat <= 600
}

// check devolve o check mais novo do commit, que é o que aparece no pull request.
func (g *fakeGitHub) check(sha string) (id int64, status, conclusion, title, summary string) {
	g.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, c := range g.checks {
		if c["head_sha"] == sha {
			id = max(id, k)
		}
	}
	for k, c := range g.checks {
		if c["head_sha"] == sha && k != id && c["status"] != "completed" {
			g.Errorf("o check %d foi substituído sem terminar", k)
		}
	}
	if id == 0 {
		return
	}
	c := g.checks[id]
	out := c["output"].(map[string]any)
	conclusion, _ = c["conclusion"].(string)
	return id, c["status"].(string), conclusion, out["title"].(string), out["summary"].(string)
}

const hookSecret = "segredo do webhook"

func newGitHubLab(t *testing.T, cfg Config) (*lab, *fakeGitHub) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGitHub{T: t, key: &key.PublicKey, checks: map[int64]map[string]any{}}
	web := httptest.NewServer(g)
	t.Cleanup(web.Close)
	t.Setenv("GITHUB_API_URL", web.URL)
	cfg.GitHub, err = githubapp.New("123", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	if err != nil {
		t.Fatal(err)
	}
	cfg.WebhookSecret, cfg.PublicURL = []byte(hookSecret), "https://lab.exemplo/"
	l := newLab(t, cfg)
	if err := l.store.LinkRepository(ctx, l.GitHub, "acme", "loja", "acme/loja"); err != nil {
		t.Fatal(err)
	}
	return l, g
}

func (l *lab) sync() {
	l.Helper()
	for {
		more, err := l.syncCheck(ctx)
		if err != nil {
			l.Fatal(err)
		}
		if !more {
			return
		}
	}
}

var deliveries int

// hook entrega um evento assinado, como o GitHub faria.
func (l *lab) hook(event string, body string) {
	l.Helper()
	deliveries++
	if got := l.deliver(event, strconv.Itoa(deliveries), body, hookSecret); got != http.StatusAccepted {
		l.Fatalf("webhook %s: HTTP %d", event, got)
	}
}

func (l *lab) deliver(event, id, body, secret string) int {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	req, _ := http.NewRequest("POST", l.url+"/v1/integrations/github/webhook", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", id)
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		l.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}

func pull(action, sha string, headRepo int) string {
	return fmt.Sprintf(`{"action":%q,"number":7,"repository":{"id":42,"full_name":"acme/loja"},"installation":{"id":99},
		"pull_request":{"head":{"sha":%q,"repo":{"id":%d}}}}`, action, sha, headRepo)
}

func rerequest(sha string, id int64) string {
	return fmt.Sprintf(`{"action":"rerequested","repository":{"id":42,"full_name":"acme/loja"},
		"check_run":{"id":%d,"head_sha":%q,"pull_requests":[{"number":7}]}}`, id, sha)
}

func TestCheckFollowsTheTest(t *testing.T) {
	l, g := newGitHubLab(t, Config{})
	commit := sha("b")
	l.hook("pull_request", pull("opened", commit, 42))
	l.sync()
	id, status, _, _, _ := g.check(commit)
	if id == 0 || status != "queued" {
		t.Fatalf("pull request aberto: %d %s", id, status)
	}

	rep := sample(1, commit, map[string]verdict.Status{"compra": verdict.Fail})
	start := api.Started{Context: rep.Context, StartedAt: rep.StartedAt.Add(-time.Second)}
	l.call("acme write", "POST", "/v1/projects/loja/started", start, 202, nil)
	l.sync()
	if _, status, _, _, _ := g.check(commit); status != "in_progress" {
		t.Errorf("teste iniciado: %s", status)
	}

	release := l.send(rep)
	// Um evento atrasado e um aviso de início repetido não apagam o resultado.
	l.hook("pull_request", pull("reopened", commit, 42))
	l.call("acme write", "POST", "/v1/projects/loja/started", start, 202, nil)
	l.sync()
	_, status, conclusion, title, summary := g.check(commit)
	if status != "completed" || conclusion != "failure" || title != "compra: POST /pedidos → HTTP 400" ||
		!strings.Contains(summary, "https://lab.exemplo/v1/releases/"+release.ID+"/report.html") {
		t.Errorf("resultado: %s %s %q\n%s", status, conclusion, title, summary)
	}

	// Outro commit tem outro check: o resultado antigo não vale para ele.
	l.hook("pull_request", pull("synchronize", sha("c"), 42))
	l.sync()
	if _, status, _, _, _ := g.check(sha("c")); status != "queued" {
		t.Errorf("commit novo: %s", status)
	}
	if _, _, conclusion, _, _ := g.check(commit); conclusion != "failure" {
		t.Errorf("o commit antigo mudou: %s", conclusion)
	}
	l.send(sample(2, sha("c"), map[string]verdict.Status{"compra": verdict.Pass}))
	l.sync()
	if _, _, conclusion, _, _ := g.check(sha("c")); conclusion != "success" {
		t.Errorf("aprovado: %s", conclusion)
	}
}

func TestCheckConclusions(t *testing.T) {
	s := &Server{}
	for name, x := range map[string]struct {
		result verdict.Status
		change func(*report.Report)
		want   string
	}{
		"passou":               {verdict.Pass, nil, "success"},
		"quebrou":              {verdict.Fail, nil, "failure"},
		"inconclusivo":         {verdict.Inconclusive, nil, "failure"},
		"quebra tolerada":      {verdict.Fail, func(r *report.Report) { r.Allow = []string{"TRANSITION_REGRESSION"} }, "neutral"},
		"passou, mas parcial":  {verdict.Pass, func(r *report.Report) { r.Partial = true }, "neutral"},
		"quebrou, com parcial": {verdict.Fail, func(r *report.Report) { r.Partial = true }, "failure"},
	} {
		rep := sample(0, sha("b"), map[string]verdict.Status{"compra": x.result})
		if x.change != nil {
			x.change(rep)
			rep.Conclude()
		}
		if c := s.checkFor("id", rep); c.Conclusion != x.want || c.Status != "completed" || c.Title == "" {
			t.Errorf("%s: %+v", name, c)
		}
	}
	long := sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Inconclusive})
	long.Scenarios[0].Cells[2].Runs[0].Error = strings.Repeat("é", 100000)
	if c := s.checkFor("id", long); len([]rune(c.Summary)) > 65535 {
		t.Errorf("resumo com %d caracteres", len([]rune(c.Summary)))
	}
}

func TestWebhookIsAuthenticated(t *testing.T) {
	l, g := newGitHubLab(t, Config{})
	body := pull("opened", sha("b"), 42)
	if got := l.deliver("pull_request", "x", body, "outro segredo"); got != http.StatusUnauthorized {
		t.Errorf("assinatura errada: HTTP %d", got)
	}
	l.call("acme admin", "POST", "/v1/integrations/github/webhook", []byte(body), 401, nil)
	l.sync()
	if len(g.checks) != 0 {
		t.Fatal("um evento falso criou um check")
	}
	// A mesma entrega duas vezes vale uma.
	for range 2 {
		if got := l.deliver("pull_request", "x", body, hookSecret); got != http.StatusAccepted {
			t.Fatalf("HTTP %d", got)
		}
	}
	l.sync()
	if g.writes != 1 {
		t.Errorf("%d escritas", g.writes)
	}
	l.hook("ping", `{"zen":"x"}`)
}

func TestForkDoesNotPass(t *testing.T) {
	l, g := newGitHubLab(t, Config{})
	l.hook("pull_request", pull("opened", sha("f"), 1000))
	l.sync()
	id, status, conclusion, _, _ := g.check(sha("f"))
	if status != "completed" || conclusion != "action_required" {
		t.Errorf("fork: %s %s", status, conclusion)
	}
	l.hook("check_run", rerequest(sha("f"), id))
	l.sync()
	if _, _, conclusion, _, _ := g.check(sha("f")); conclusion != "action_required" {
		t.Errorf("reexecutar mudou o check do fork: %s", conclusion)
	}
}

func TestReportOnlyTouchesItsOwnRepository(t *testing.T) {
	l, g := newGitHubLab(t, Config{})
	for _, change := range []func(*report.Report){
		func(r *report.Report) { r.Project = "outro" },
		func(r *report.Report) { r.Context.Repository = "acme/outro" },
		func(r *report.Report) { r.Context.Commit = "main" },
	} {
		rep := sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Pass})
		change(rep)
		l.send(rep)
	}
	l.call("outra admin", "POST", "/v1/releases", sample(1, sha("b"), map[string]verdict.Status{"compra": verdict.Pass}), 201, nil)
	l.sync()
	if len(g.checks) != 0 {
		t.Errorf("checks indevidos: %v", g.checks)
	}
	if err := l.store.LinkRepository(ctx, l.GitHub, "outra", "loja", "acme/loja"); err == nil {
		t.Error("outra organização tomou o repositório")
	}
	if err := l.store.LinkRepository(ctx, l.GitHub, "acme", "loja", "acme/privado"); err == nil || !strings.Contains(err.Error(), "não está instalada") {
		t.Errorf("repositório sem a App: %v", err)
	}
	if err := l.store.LinkRepository(ctx, l.GitHub, "acem", "loja", "acme/loja"); err == nil {
		t.Error("criou uma organização por erro de digitação")
	}
}

func TestLostAnswerDoesNotDuplicateTheCheck(t *testing.T) {
	l, g := newGitHubLab(t, Config{})
	lose := func() {
		t.Helper()
		g.broken = func(r *http.Request) bool { return r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/check-runs") }
		if _, err := l.syncCheck(ctx); err == nil || !strings.Contains(err.Error(), "502") {
			t.Fatalf("esperava a falha do GitHub: %v", err)
		}
		g.broken = nil
	}
	l.hook("pull_request", pull("opened", sha("b"), 42))
	lose()
	if more, err := l.syncCheck(ctx); more || err != nil {
		t.Errorf("tentou de novo sem esperar: %v", err)
	}
	if _, err := l.store.db.Exec(ctx, `update github_checks set next_attempt_at = now()`); err != nil {
		t.Fatal(err)
	}
	l.sync()
	if id, status, _, _, _ := g.check(sha("b")); id != 1 || status != "queued" || len(g.checks) != 1 {
		t.Errorf("depois da falha: %d %s, %d checks", id, status, len(g.checks))
	}

	// O mesmo ao repetir. Aqui o estado muda antes da nova tentativa.
	l.send(sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Fail}))
	l.sync()
	l.hook("check_run", rerequest(sha("b"), 1))
	lose()
	l.send(sample(1, sha("b"), map[string]verdict.Status{"compra": verdict.Pass}))
	l.sync()
	if id, _, conclusion, _, _ := g.check(sha("b")); id != 2 || conclusion != "success" || len(g.checks) != 2 {
		t.Errorf("depois da repetição: %d %s, %d checks", id, conclusion, len(g.checks))
	}
}

func TestRerunAndUninstall(t *testing.T) {
	l, g := newGitHubLab(t, Config{})
	l.send(sample(0, sha("b"), map[string]verdict.Status{"compra": verdict.Fail}))
	l.sync()
	id, _, _, _, _ := g.check(sha("b"))
	l.hook("check_run", rerequest(sha("b"), 555)) // o check de outra App
	l.sync()
	if _, status, _, _, _ := g.check(sha("b")); status != "completed" {
		t.Error("reagiu ao check de outra App")
	}
	l.hook("check_run", rerequest(sha("b"), id))
	l.sync()
	again, status, _, _, summary := g.check(sha("b"))
	if again == id || status != "queued" || !strings.Contains(summary, "Re-run jobs") {
		t.Errorf("reexecução: %s %q", status, summary)
	}
	if g.checks[id]["conclusion"] != "failure" {
		t.Error("o resultado anterior saiu do histórico")
	}
	// O botão do check antigo não vale mais: quem responde pelo commit é o novo.
	writes := g.writes
	l.hook("check_run", rerequest(sha("b"), id))
	l.sync()
	if g.writes != writes {
		t.Error("repetiu a partir de um check que já foi substituído")
	}

	l.hook("installation", `{"action":"deleted","installation":{"id":99}}`)
	before := g.writes
	l.send(sample(1, sha("b"), map[string]verdict.Status{"compra": verdict.Pass}))
	l.sync()
	if g.writes != before {
		t.Error("escreveu depois de a App ser removida")
	}
	if err := l.store.LinkRepository(context.Background(), l.GitHub, "acme", "loja", "acme/loja"); err != nil {
		t.Error(err)
	}
}

func TestRegistrationURL(t *testing.T) {
	got := githubapp.RegistrationURL("acme", "https://lab.exemplo/")
	for _, want := range []string{"https://github.com/organizations/acme/settings/apps/new?", "checks=write", "pull_requests=read", "public=false",
		"webhook_url=https%3A%2F%2Flab.exemplo%2Fv1%2Fintegrations%2Fgithub%2Fwebhook"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q em %s", want, got)
		}
	}
	if strings.Contains(got, "contents") || strings.Contains(got, "administration") {
		t.Errorf("permissão demais: %s", got)
	}
}
