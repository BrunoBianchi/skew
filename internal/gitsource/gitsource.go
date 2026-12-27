// Package gitsource baixa versões da aplicação do GitHub, ou de outro remoto git,
// para worktrees temporários, sem tocar na pasta de trabalho.
package gitsource

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BrunoBianchi/skew/internal/ci"
	"github.com/BrunoBianchi/skew/internal/githubapi"
)

// Checkout é uma versão pronta para uso em disco.
type Checkout struct {
	Ref    string // o que foi pedido
	Label  string // nome da tag ou da branch; vazio quando só há o commit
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
	// O endereço pode estar abreviado por uma regra insteadOf, que só o segundo comando expande.
	for _, args := range [][]string{{"config", "--get", "remote.origin.url"}, {"remote", "get-url", "origin"}} {
		if remote, err := git(ctx, root, args...); err == nil && s.slug == "" {
			s.slug = slugFromRemote(remote)
		}
	}
	return s, nil
}

// GitHub usa um repositório remoto, baixado para dir.
func GitHub(ctx context.Context, slug, dir string) (*Source, error) {
	return remote(ctx, githubapi.ServerURL()+"/"+slug+".git", slug, dir)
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

// Slug é dono/nome no GitHub, ou vazio se o remoto origin não for de lá.
func (s *Source) Slug() string { return s.slug }

// Checkout resolve ref, baixa o commit e cria um worktree em dir.
func (s *Source) Checkout(ctx context.Context, ref, dir string) (*Checkout, error) {
	c, err := s.resolve(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("não foi possível obter %q: %w", ref, err)
	}
	if _, err := git(ctx, s.repoDir, "worktree", "add", "--quiet", "--detach", dir, c.SHA); err != nil {
		return nil, fmt.Errorf("não foi possível extrair %s: %w", short(c.SHA), err)
	}
	c.Ref, c.Root, c.repo = ref, dir, s.repoDir
	return c, nil
}

// Remove apaga o worktree e o registro dele no repositório.
func (c *Checkout) Remove(ctx context.Context) error {
	_, err := git(ctx, c.repo, "worktree", "remove", "--force", c.Root)
	return err
}

// resolve descobre o commit e o nome de uma ref.
func (s *Source) resolve(ctx context.Context, ref string) (*Checkout, error) {
	keyword, environment, _ := strings.Cut(ref, ":")
	switch {
	case ref == "auto":
		return s.auto(ctx)
	case ref == "latest-release":
		return s.release(ctx)
	case ref == "base":
		return s.base(ctx)
	case keyword == "deployed":
		return s.deployed(ctx, cmp.Or(environment, "production"))
	}
	ref = strings.TrimPrefix(ref, "origin/")
	sha, notice, err := s.fetch(ctx, ref)
	c := &Checkout{SHA: sha, Notice: notice}
	if !strings.HasPrefix(sha, ref) {
		c.Label = branchOrTag(ref)
	}
	return c, err
}

// auto prefere o que está comprovadamente no ar: o último deploy, a última release, a base da mudança.
func (s *Source) auto(ctx context.Context) (*Checkout, error) {
	c, err := s.deployed(ctx, "production")
	var api *githubapi.Error
	denied := errors.As(err, &api) && api.Status == http.StatusForbidden
	// Qualquer outro erro para aqui: trocar a versão em silêncio daria um resultado sobre outra coisa.
	if !denied && !errors.Is(err, githubapi.ErrNotFound) {
		return c, err
	}
	if c, err = s.release(ctx); errors.Is(err, githubapi.ErrNotFound) {
		c, err = s.base(ctx)
	}
	if err == nil && denied {
		c.Notice += "; o token não pode ler os deploys (permissão deployments: read)"
	}
	return c, err
}

// deployed usa o último deploy que terminou com sucesso, registrado no GitHub por jobs com environment.
func (s *Source) deployed(ctx context.Context, environment string) (*Checkout, error) {
	if s.slug == "" {
		return nil, fmt.Errorf("deploy em %s: %w", environment, githubapi.ErrNotFound)
	}
	d, err := githubapi.FromEnv().LastDeployment(ctx, s.slug, environment, ci.Context().Commit)
	if err != nil {
		return nil, fmt.Errorf("deploy em %s: %w", environment, err)
	}
	sha, _, err := s.fetch(ctx, d.SHA)
	c := &Checkout{SHA: sha, Notice: "versão resolvida para o último deploy em " + environment}
	if !strings.HasPrefix(sha, d.Ref) {
		c.Label = branchOrTag(d.Ref)
	}
	return c, err
}

func (s *Source) release(ctx context.Context) (*Checkout, error) {
	if s.slug == "" {
		return nil, fmt.Errorf("última release: %w", githubapi.ErrNotFound)
	}
	tag, err := githubapi.FromEnv().LatestRelease(ctx, s.slug, ci.Tag())
	if err != nil {
		return nil, fmt.Errorf("última release (informe a versão com --a): %w", err)
	}
	sha, _, err := s.fetch(ctx, "refs/tags/"+tag)
	return &Checkout{Label: tag, SHA: sha, Notice: "versão resolvida para a release " + tag}, err
}

func branchOrTag(ref string) string {
	return strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/tags/")
}

// Describe identifica o código que está em dir: a branch e o commit. Com alterações não commitadas o commit
// volta vazio, porque ele não descreve o que vai ser testado.
func Describe(ctx context.Context, dir string) (branch, sha string) {
	sha, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return "", ""
	}
	if branch, err = git(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD"); err != nil {
		// O checkout do GitHub Actions não fica em uma branch.
		branch = cmp.Or(os.Getenv("GITHUB_HEAD_REF"), os.Getenv("GITHUB_REF_NAME"))
	}
	if changes, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=no", "--", "."); err != nil || changes != "" {
		sha = ""
	}
	return branch, sha
}

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// Uma ref vira argumento do git fetch, onde dois-pontos e sinal de mais teriam outro significado.
var refPattern = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._/-]{0,199}|deployed:[A-Za-z0-9._/-]{1,100})$`)

// ValidRef diz se uma ref pedida de fora, pela API ou por um agente, pode ser baixada e executada. As refs de
// pull requests ficam de fora: qualquer pessoa pode criá-las a partir de um fork.
func ValidRef(ref string) bool {
	for _, prefix := range []string{"refs/", "pull/", "merge-requests/"} {
		if strings.HasPrefix(ref, prefix) {
			return false
		}
	}
	return refPattern.MatchString(ref) && !strings.Contains(ref, "..")
}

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
func (s *Source) base(ctx context.Context) (*Checkout, error) {
	event := ci.ReadEvent()
	if base := event.PullRequest.Base; base.SHA != "" {
		sha, _, err := s.fetch(ctx, base.SHA)
		return &Checkout{Label: base.Ref, SHA: sha, Notice: "versão resolvida para a base do pull request (" + base.Ref + ")"}, err
	}
	if group := event.MergeGroup; group.BaseSHA != "" {
		sha, _, err := s.fetch(ctx, group.BaseSHA)
		return &Checkout{Label: branchOrTag(group.BaseRef), SHA: sha, Notice: "versão resolvida para a base da merge queue"}, err
	}
	if event.Before != "" && strings.Trim(event.Before, "0") != "" {
		// Depois de um force-push o commit anterior pode não existir mais no remoto.
		if sha, _, err := s.fetch(ctx, event.Before); err == nil {
			return &Checkout{SHA: sha, Notice: "versão resolvida para o commit anterior ao push"}, nil
		}
	}
	sha, _, err := s.fetch(ctx, "HEAD")
	return &Checkout{SHA: sha, Notice: "versão resolvida para a branch padrão do repositório"}, err
}

var remotePattern = regexp.MustCompile(`^(?:https?://(?:[^@/]+@)?|ssh://git@|git@)([^/:]+)[/:]([^/]+/[^/]+?)(?:\.git)?/?$`)

func slugFromRemote(remote string) string {
	m := remotePattern.FindStringSubmatch(remote)
	if m == nil || m[1] != strings.TrimPrefix(strings.TrimPrefix(githubapi.ServerURL(), "https://"), "http://") {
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
	if t := githubapi.Token(); t != "" && args[0] == "fetch" && !hasAuth(ctx, dir) {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + t))
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http."+githubapi.ServerURL()+"/.extraheader",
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
