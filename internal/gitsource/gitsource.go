// Package gitsource baixa versões da aplicação do GitHub, ou de outro remoto git,
// para worktrees temporários, sem tocar na pasta de trabalho.
package gitsource

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Checkout é uma versão pronta para uso em disco.
type Checkout struct {
	Ref    string // o que foi pedido
	SHA    string // o commit exato
	Root   string // raiz do worktree
	Notice string // aviso a mostrar, se houver
	repo   string
}

// Source baixa refs de um repositório.
type Source struct {
	repoDir string
	slug    string // dono/nome no GitHub, se conhecido
	shallow bool
}

// Local usa o repositório que contém dir.
func Local(ctx context.Context, dir string) (*Source, error) {
	root, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%s não está em um repositório git: %w", dir, err)
	}
	s := &Source{repoDir: root}
	out, _ := git(ctx, root, "rev-parse", "--is-shallow-repository")
	s.shallow = out == "true"
	if remote, err := git(ctx, root, "remote", "get-url", "origin"); err == nil {
		s.slug = slugFromRemote(remote)
	}
	return s, nil
}

// GitHub usa um repositório remoto, baixado para dir.
func GitHub(ctx context.Context, slug, dir string) (*Source, error) {
	return remote(ctx, serverURL()+"/"+slug+".git", slug, dir)
}

func remote(ctx context.Context, url, slug, dir string) (*Source, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if _, err := git(ctx, dir, "init", "--quiet"); err != nil {
		return nil, err
	}
	if _, err := git(ctx, dir, "remote", "add", "origin", url); err != nil {
		return nil, err
	}
	return &Source{repoDir: dir, slug: slug, shallow: true}, nil
}

// Root é a raiz do repositório de origem.
func (s *Source) Root() string { return s.repoDir }

// Checkout resolve ref, baixa o commit e cria um worktree em dir.
func (s *Source) Checkout(ctx context.Context, ref, dir string) (*Checkout, error) {
	sha, notice, err := s.resolve(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("não foi possível obter %q: %w", ref, err)
	}
	if _, err := git(ctx, s.repoDir, "worktree", "add", "--quiet", "--detach", dir, sha); err != nil {
		return nil, fmt.Errorf("não foi possível extrair %s: %w", short(sha), err)
	}
	return &Checkout{Ref: ref, SHA: sha, Root: dir, Notice: notice, repo: s.repoDir}, nil
}

// Remove apaga o worktree e o registro dele no repositório.
func (c *Checkout) Remove(ctx context.Context) error {
	_, err := git(ctx, c.repo, "worktree", "remove", "--force", c.Root)
	return err
}

func (s *Source) resolve(ctx context.Context, ref string) (sha, notice string, err error) {
	switch ref {
	case "auto":
		tag, err := s.latestRelease(ctx)
		if errors.Is(err, errNoRelease) {
			return s.base(ctx)
		}
		if err != nil {
			return "", "", err
		}
		sha, _, err := s.fetch(ctx, "refs/tags/"+tag)
		return sha, "versão resolvida para a release " + tag, err
	case "latest-release":
		tag, err := s.latestRelease(ctx)
		if err != nil {
			return "", "", err
		}
		sha, _, err := s.fetch(ctx, "refs/tags/"+tag)
		return sha, "versão resolvida para a release " + tag, err
	case "base":
		return s.base(ctx)
	}
	return s.fetch(ctx, strings.TrimPrefix(ref, "origin/"))
}

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// fetch busca a ref no remoto. Sem rede, cai para o que existe localmente e avisa.
func (s *Source) fetch(ctx context.Context, ref string) (sha, notice string, err error) {
	if shaPattern.MatchString(ref) {
		if out, err := s.local(ctx, ref); err == nil {
			return out, "", nil
		}
	}
	args := []string{"fetch", "--quiet", "--no-tags"}
	// --depth em um clone completo truncaria o histórico de quem está usando a ferramenta.
	if s.shallow {
		args = append(args, "--depth=1")
	}
	if _, fetchErr := git(ctx, s.repoDir, append(args, "origin", ref)...); fetchErr != nil {
		if out, err := s.local(ctx, ref); err == nil {
			return out, "não foi possível atualizar " + ref + " pelo remoto; usando a cópia local", nil
		}
		return "", "", fetchErr
	}
	sha, err = s.local(ctx, "FETCH_HEAD")
	return sha, "", err
}

func (s *Source) local(ctx context.Context, ref string) (string, error) {
	return git(ctx, s.repoDir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
}

// base é o código que a mudança pretende substituir.
func (s *Source) base(ctx context.Context) (string, string, error) {
	event := readEvent()
	if event.PullRequest.Base.SHA != "" {
		sha, _, err := s.fetch(ctx, event.PullRequest.Base.SHA)
		return sha, "versão resolvida para a base do pull request (" + event.PullRequest.Base.Ref + ")", err
	}
	if event.Before != "" && strings.Trim(event.Before, "0") != "" {
		// Depois de um force-push o commit anterior pode não existir mais no remoto.
		if sha, _, err := s.fetch(ctx, event.Before); err == nil {
			return sha, "versão resolvida para o commit anterior ao push", nil
		}
	}
	sha, _, err := s.fetch(ctx, "HEAD")
	return sha, "versão resolvida para a branch padrão do repositório", err
}

type event struct {
	Before      string `json:"before"`
	PullRequest struct {
		Base struct {
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"base"`
	} `json:"pull_request"`
}

func readEvent() (e event) {
	if raw, err := os.ReadFile(os.Getenv("GITHUB_EVENT_PATH")); err == nil {
		_ = json.Unmarshal(raw, &e)
	}
	return e
}

var errNoRelease = errors.New("o repositório não tem release publicada no GitHub")

func (s *Source) latestRelease(ctx context.Context) (string, error) {
	if s.slug == "" {
		return "", errNoRelease
	}
	api := os.Getenv("GITHUB_API_URL")
	if api == "" {
		api = "https://api.github.com"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/repos/"+s.slug+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "releaselab")
	if t := token(); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("consulta à última release falhou (informe a versão com --a): %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return "", errNoRelease
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("consulta à última release falhou com HTTP %d (informe a versão com --a)", res.StatusCode)
	}
	var body struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return "", err
	}
	if body.Tag == "" {
		return "", errNoRelease
	}
	return body.Tag, nil
}

func token() string {
	for _, k := range []string{"RELEASELAB_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if t := os.Getenv(k); t != "" {
			return t
		}
	}
	return ""
}

func serverURL() string {
	if u := os.Getenv("GITHUB_SERVER_URL"); u != "" {
		return strings.TrimSuffix(u, "/")
	}
	return "https://github.com"
}

var remotePattern = regexp.MustCompile(`^(?:https?://(?:[^@/]+@)?|ssh://git@|git@)([^/:]+)[/:]([^/]+/[^/]+?)(?:\.git)?/?$`)

func slugFromRemote(remote string) string {
	m := remotePattern.FindStringSubmatch(remote)
	if m == nil || m[1] != strings.TrimPrefix(strings.TrimPrefix(serverURL(), "https://"), "http://") {
		return ""
	}
	return m[2]
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	// O token vai pelo ambiente: na linha de comando ele apareceria na lista de processos.
	// Se o repositório já tem credenciais próprias, elas prevalecem.
	if t := token(); t != "" && args[0] == "fetch" && !hasAuth(ctx, dir) {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + t))
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http."+serverURL()+"/.extraheader",
			"GIT_CONFIG_VALUE_0=AUTHORIZATION: basic "+basic)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("git %s: %s", args[0], msg)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// hasAuth detecta as credenciais que actions/checkout deixa configuradas. Enviar duas causaria erro 400.
func hasAuth(ctx context.Context, dir string) bool {
	cmd := exec.CommandContext(ctx, "git", "config", "--get-regexp", `^http\..*\.extraheader$`)
	cmd.Dir = dir
	return cmd.Run() == nil
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// InRepo traduz um caminho absoluto dentro do repositório para o caminho relativo à raiz.
func (s *Source) InRepo(abs string) (string, error) {
	root, err := filepath.EvalSymlinks(s.repoDir)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		// A pasta pode existir só na outra versão.
		real = filepath.Dir(abs)
	}
	rel, err := filepath.Rel(root, filepath.Join(real, filepath.Base(abs)))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s está fora do repositório", abs)
	}
	return rel, nil
}
