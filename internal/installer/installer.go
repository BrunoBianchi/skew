// Package installer põe a automação do ReleaseLab em um repositório do GitHub, por um pull request.
package installer

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/githubapi"
	"github.com/BrunoBianchi/skew/internal/gitsource"
	"github.com/BrunoBianchi/skew/internal/scaffold"
)

// Options escolhe onde e como instalar.
type Options struct {
	Dir    string // pasta da aplicação, em qualquer nível do repositório
	Tests  string // node ou python; vazio detecta
	Branch string
	scaffold.Options
}

// Plan descreve o que será enviado. Até Apply, nada muda no GitHub nem na pasta de quem instala.
type Plan struct {
	Repo    string // dono/nome
	Base    string // branch padrão, que recebe o pull request
	Branch  string
	Pushed  bool // a branch já está no GitHub, de uma tentativa anterior
	Project *scaffold.Project
	Create  []scaffold.File
	Keep    []scaffold.File
	Local   []string // arquivos copiados da pasta de quem instala, em vez do modelo
	Title   string
	Body    string

	root     string
	tmp      string
	checkout *gitsource.Checkout
}

// Prepare monta o plano a partir da branch padrão que está no GitHub.
func Prepare(ctx context.Context, o Options) (_ *Plan, err error) {
	source, err := gitsource.Local(ctx, o.Dir)
	if err != nil {
		return nil, err
	}
	if source.Slug() == "" {
		return nil, fmt.Errorf("o remoto origin não aponta para %s", githubapi.ServerURL())
	}
	p := &Plan{Repo: source.Slug(), Branch: o.Branch, root: source.Root()}
	if p.Base, p.Pushed, err = remoteState(ctx, p.root, p.Branch); err != nil {
		return nil, err
	}
	dir, err := within(p.root, o.Dir)
	if err != nil {
		return nil, err
	}

	if p.tmp, err = os.MkdirTemp("", "releaselab-instalar-"); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			p.Close()
		}
	}()
	if p.checkout, err = source.Checkout(ctx, "refs/heads/"+p.Base, filepath.Join(p.tmp, "repo")); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(p.checkout.Root, filepath.FromSlash(dir))); err != nil {
		return nil, fmt.Errorf("a pasta %s ainda não está na branch %s do GitHub; envie a aplicação antes de instalar", dir, p.Base)
	}
	if p.Project, err = scaffold.Detect(p.checkout.Root, dir, path.Base(p.Repo), o.Tests); err != nil {
		return nil, err
	}
	files, err := p.Project.Files(o.Options)
	if err != nil {
		return nil, err
	}
	if files, err = p.adjusted(files); err != nil {
		return nil, err
	}
	if p.Create, p.Keep, err = scaffold.Missing(p.checkout.Root, files); err != nil {
		return nil, err
	}
	p.Title, p.Body, err = p.Project.PullRequest(o.Options, p.Create, p.Keep)
	return p, err
}

// adjusted troca os modelos pelos arquivos que a pessoa já preparou na própria pasta e ainda não enviou.
// Com uma configuração pronta, os testes são os que ela declara, e não o de exemplo.
func (p *Plan) adjusted(files []scaffold.File) ([]scaffold.File, error) {
	name := files[0].Path
	remote, local := filepath.Join(p.checkout.Root, filepath.FromSlash(name)), filepath.Join(p.root, filepath.FromSlash(name))
	file := local
	if _, err := os.Stat(remote); err == nil {
		file = remote
	} else if _, err := os.Stat(local); err != nil {
		file = ""
	}
	if file != "" {
		cfg, err := config.Load(file, config.Overrides{})
		if err != nil {
			return nil, fmt.Errorf("corrija a configuração antes de instalar: %w", err)
		}
		files = slices.Delete(files, 1, 2)
		for _, s := range cfg.Scenarios {
			test := path.Join(p.Project.Dir, filepath.ToSlash(cfg.Playwright.Dir), s.Test)
			if !slices.ContainsFunc(files, func(f scaffold.File) bool { return f.Path == test }) {
				files = append(files, scaffold.File{Path: test})
			}
		}
	}
	for i, f := range files {
		if _, err := os.Stat(filepath.Join(p.checkout.Root, filepath.FromSlash(f.Path))); err == nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(p.root, filepath.FromSlash(f.Path)))
		if err == nil {
			files[i].Content = string(raw)
			p.Local = append(p.Local, f.Path)
		} else if f.Content == "" {
			return nil, fmt.Errorf("o teste %s, declarado em %s, não existe", f.Path, name)
		}
	}
	return files, nil
}

// Close remove a cópia temporária do repositório.
func (p *Plan) Close() {
	if p.checkout != nil {
		_ = p.checkout.Remove(context.Background())
	}
	os.RemoveAll(p.tmp)
}

// Result é o fim da instalação: o pull request aberto ou o endereço em que a pessoa o abre.
type Result struct {
	URL    string
	Opened bool
	Reason string // por que o pull request não foi aberto por aqui
}

// Apply envia a branch e abre o pull request. Rodar de novo devolve o que já existe.
func (p *Plan) Apply(ctx context.Context) (*Result, error) {
	if !p.Pushed {
		if err := p.push(ctx); err != nil {
			return nil, err
		}
	}
	owner, _, _ := strings.Cut(p.Repo, "/")
	manual := &Result{URL: fmt.Sprintf("%s/%s/compare/%s...%s?expand=1", githubapi.ServerURL(), p.Repo, p.Base, p.Branch)}
	api := &githubapi.Client{Base: githubapi.APIURL(), Token: token(ctx)}
	if api.Token == "" {
		manual.Reason = "não encontrei um token do GitHub (gh auth login ou GITHUB_TOKEN)"
		return manual, nil
	}
	pull, err := api.FindPull(ctx, p.Repo, owner, p.Branch)
	if errors.Is(err, githubapi.ErrNotFound) {
		pull, err = api.OpenPull(ctx, p.Repo, p.Branch, p.Base, p.Title, p.Body)
	}
	if err != nil {
		// A branch já foi enviada: falta só abrir o pull request, e isso a pessoa pode fazer pelo site.
		manual.Reason = err.Error()
		return manual, nil
	}
	return &Result{URL: pull.URL, Opened: true}, nil
}

func (p *Plan) push(ctx context.Context) error {
	dir := p.checkout.Root
	if err := scaffold.Write(dir, p.Create); err != nil {
		return err
	}
	add := []string{"add", "--"}
	for _, f := range p.Create {
		add = append(add, f.Path)
	}
	for _, args := range [][]string{
		add,
		{"commit", "--quiet", "-m", "ci: testar cada release com o ReleaseLab"},
		{"push", "--quiet", "origin", "HEAD:refs/heads/" + p.Branch},
	} {
		if _, err := git(ctx, dir, args...); err != nil {
			if strings.Contains(err.Error(), "`workflow` scope") {
				return errors.New("a sua credencial do GitHub não pode criar workflows; rode gh auth refresh -s workflow e tente de novo")
			}
			return err
		}
	}
	return nil
}

var headPattern = regexp.MustCompile(`(?m)^ref: refs/heads/(\S+)\s+HEAD$`)

// remoteState pergunta ao GitHub qual é a branch padrão e se a branch da instalação já existe.
func remoteState(ctx context.Context, root, branch string) (base string, pushed bool, err error) {
	out, err := git(ctx, root, "ls-remote", "--symref", "origin", "HEAD", "refs/heads/"+branch)
	if err != nil {
		return "", false, err
	}
	m := headPattern.FindStringSubmatch(out)
	if m == nil {
		return "", false, errors.New("o repositório no GitHub ainda não tem commits")
	}
	return m[1], strings.Contains(out, "\trefs/heads/"+branch), nil
}

// within devolve dir relativo à raiz do repositório.
func within(root, dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return "", err
	}
	return filepath.Rel(root, abs)
}

// token usa a credencial do ambiente ou a do gh, sem guardar nenhuma das duas.
func token(ctx context.Context) string {
	if t := githubapi.Token(); t != "" {
		return t
	}
	host := strings.TrimPrefix(strings.TrimPrefix(githubapi.ServerURL(), "https://"), "http://")
	out, _ := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", host).Output()
	return strings.TrimSpace(string(out))
}

// git roda com a identidade e as credenciais de quem instala.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], cmp.Or(strings.TrimSpace(stderr.String()), err.Error()))
	}
	return stdout.String(), nil
}
