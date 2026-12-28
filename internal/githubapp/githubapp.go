// Package githubapp autentica como uma GitHub App e escreve checks. A App não lê código nem faz deploy.
package githubapp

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
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BrunoBianchi/skew/internal/githubapi"
)

// CheckName é o nome que aparece no pull request e nas regras de proteção de branch.
const CheckName = "ReleaseLab"

// App é uma GitHub App registrada por quem opera o servidor.
type App struct {
	ID  string
	key *rsa.PrivateKey
	api string

	mu     sync.Mutex
	tokens map[int64]token // por repositório
}

type token struct {
	value   string
	expires time.Time
}

// New lê a chave privada em PEM, no formato que o GitHub entrega ou em PKCS #8.
func New(id string, key []byte) (*App, error) {
	block, _ := pem.Decode(key)
	if id == "" || block == nil {
		return nil, errors.New("a GitHub App precisa do identificador e da chave privada em PEM")
	}
	private, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New("a chave privada da GitHub App não é válida")
		}
		var ok bool
		if private, ok = parsed.(*rsa.PrivateKey); !ok {
			return nil, errors.New("a chave privada da GitHub App precisa ser RSA")
		}
	}
	return &App{ID: id, key: private, api: githubapi.APIURL(), tokens: map[int64]token{}}, nil
}

// jwt prova ao GitHub que quem chama é a App. Vale poucos minutos.
func (a *App) jwt(now time.Time) (string, error) {
	part := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	unsigned := part(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." +
		// Um minuto no passado tolera relógios um pouco adiantados.
		part(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": a.ID})
	sum := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), err
}

func (a *App) asApp() (*githubapi.Client, error) {
	jwt, err := a.jwt(time.Now())
	return &githubapi.Client{Base: a.api, Token: jwt}, err
}

// installationToken pede um token de uma hora com só as permissões e o repositório indicados.
func (a *App) installationToken(ctx context.Context, installation int64, in map[string]any) (token, error) {
	app, err := a.asApp()
	if err != nil {
		return token{}, err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	err = app.Do(ctx, http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", installation), in, &out)
	return token{out.Token, out.ExpiresAt}, err
}

// Repository é um repositório em que a App foi instalada.
type Repository struct {
	ID           int64  `json:"id"`
	FullName     string `json:"full_name"`
	Installation int64  `json:"-"`
}

// Find localiza a instalação da App em dono/nome.
func (a *App) Find(ctx context.Context, name string) (*Repository, error) {
	app, err := a.asApp()
	if err != nil {
		return nil, err
	}
	var installation struct {
		ID int64 `json:"id"`
	}
	if err := app.Do(ctx, http.MethodGet, "/repos/"+name+"/installation", nil, &installation); err != nil {
		if errors.Is(err, githubapi.ErrNotFound) {
			return nil, fmt.Errorf("a GitHub App não está instalada em %s", name)
		}
		return nil, err
	}
	_, short, _ := strings.Cut(name, "/")
	t, err := a.installationToken(ctx, installation.ID, map[string]any{
		"repositories": []string{short}, "permissions": map[string]string{"metadata": "read"},
	})
	if err != nil {
		return nil, err
	}
	repo := Repository{Installation: installation.ID}
	err = (&githubapi.Client{Base: a.api, Token: t.value}).Do(ctx, http.MethodGet, "/repos/"+name, nil, &repo)
	return &repo, err
}

// checks devolve um cliente que só escreve checks, e só neste repositório.
func (a *App) checks(ctx context.Context, repo Repository) (*githubapi.Client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.tokens[repo.ID]
	if time.Until(t.expires) < 5*time.Minute {
		var err error
		if t, err = a.installationToken(ctx, repo.Installation, map[string]any{
			"repository_ids": []int64{repo.ID}, "permissions": map[string]string{"checks": "write"},
		}); err != nil {
			return nil, err
		}
		a.tokens[repo.ID] = t
	}
	return &githubapi.Client{Base: a.api, Token: t.value}, nil
}

// Check é o que o check de um commit deve mostrar.
type Check struct {
	SHA        string
	Status     string // queued, in_progress ou completed
	Conclusion string // só quando completed
	Title      string
	Summary    string
	DetailsURL string
}

// WriteCheck atualiza o check id. Com id zero, cria o que substitui o check previous, já concluído, ou o primeiro do commit.
// Antes de criar, procura por ele: a resposta de uma tentativa anterior pode ter se perdido.
func (a *App) WriteCheck(ctx context.Context, repo Repository, id, previous int64, c Check) (int64, error) {
	api, err := a.checks(ctx, repo)
	if err != nil {
		return 0, err
	}
	base := "/repos/" + repo.FullName
	external := fmt.Sprintf("releaselab:%d:%s:%d", repo.ID, c.SHA, previous)
	if id == 0 {
		if id, err = find(ctx, api, base, c.SHA, external); err != nil {
			return 0, err
		}
	}
	in := map[string]any{"name": CheckName, "status": c.Status, "output": map[string]string{"title": c.Title, "summary": c.Summary}}
	if c.DetailsURL != "" {
		in["details_url"] = c.DetailsURL
	}
	if c.Conclusion != "" {
		in["conclusion"] = c.Conclusion
	}
	if id != 0 {
		return id, api.Do(ctx, http.MethodPatch, base+"/check-runs/"+strconv.FormatInt(id, 10), in, nil)
	}
	in["head_sha"], in["external_id"] = c.SHA, external
	var out struct {
		ID int64 `json:"id"`
	}
	err = api.Do(ctx, http.MethodPost, base+"/check-runs", in, &out)
	return out.ID, err
}

func find(ctx context.Context, api *githubapi.Client, base, sha, external string) (int64, error) {
	var out struct {
		Runs []struct {
			ID       int64  `json:"id"`
			External string `json:"external_id"`
		} `json:"check_runs"`
	}
	if err := api.Do(ctx, http.MethodGet, base+"/commits/"+sha+"/check-runs?filter=all&per_page=100&check_name="+CheckName, nil, &out); err != nil {
		return 0, err
	}
	for _, r := range out.Runs {
		if r.External == external {
			return r.ID, nil
		}
	}
	return 0, nil
}

// Verify confere a assinatura de um webhook em tempo constante.
func Verify(secret, body []byte, header string) bool {
	got, err := hex.DecodeString(strings.TrimPrefix(header, "sha256="))
	if err != nil || len(secret) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// RegistrationURL abre, no GitHub, o formulário de criação da App com as permissões já marcadas. owner é
// a organização; vazio registra na conta da pessoa.
func RegistrationURL(owner, public string) string {
	path := "/settings/apps/new"
	if owner != "" {
		path = "/organizations/" + url.PathEscape(owner) + path
	}
	return githubapi.ServerURL() + path + "?" + url.Values{
		"name":           {CheckName},
		"url":            {"https://github.com/BrunoBianchi/skew"},
		"public":         {"false"},
		"webhook_active": {"true"},
		"webhook_url":    {strings.TrimSuffix(public, "/") + "/v1/integrations/github/webhook"},
		"events[]":       {"pull_request", "check_run"},
		"checks":         {"write"},
		"pull_requests":  {"read"},
	}.Encode()
}
