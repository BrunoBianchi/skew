// Comando releaselab-api é o servidor do ReleaseLab.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/BrunoBianchi/skew/internal/childenv"
	"github.com/BrunoBianchi/skew/internal/githubapp"
	"github.com/BrunoBianchi/skew/internal/server"
	"github.com/BrunoBianchi/skew/internal/version"
)

const usage = `releaselab-api é o servidor do ReleaseLab.

Uso:
  releaselab-api serve          atende a API e executa a fila
  releaselab-api token create   cria um token para uma organização
  releaselab-api token list     lista os tokens
  releaselab-api token revoke   desativa um token
  releaselab-api github app     mostra como registrar a GitHub App
  releaselab-api github link    liga um repositório a um projeto

O banco vem de RELEASELAB_DATABASE_URL. Use "releaselab-api <comando> -h" para ver as opções.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "erro: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	childenv.Protect()
	name := strings.Join(args[:min(2, len(args))], " ")
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, usage)
		return nil
	}
	switch {
	case args[0] == "version":
		fmt.Fprintln(stdout, version.Name("releaselab-api"))
		return nil
	case args[0] == "serve":
		return serve(ctx, args[1:], stderr)
	}
	commands := map[string]func(context.Context, *flag.FlagSet, []string, io.Writer) error{
		"token create": tokenCreate, "token list": tokenList, "token revoke": tokenRevoke,
		"github app": githubApp, "github link": githubLink,
	}
	command, ok := commands[name]
	if !ok {
		return fmt.Errorf("comando desconhecido: %s\n\n%s", name, usage)
	}
	return command(ctx, flags(name, stderr), args[2:], stdout)
}

func flags(name string, stderr io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet("releaselab-api "+name, flag.ContinueOnError)
	f.SetOutput(stderr)
	return f
}

func parse(f *flag.FlagSet, args []string, required ...string) error {
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("argumento inesperado: %s", f.Arg(0))
	}
	for _, name := range required {
		if f.Lookup(name).Value.String() == "" {
			return fmt.Errorf("informe --%s", name)
		}
	}
	return nil
}

// secret lê uma variável e a tira do ambiente, para que nenhum processo filho a herde.
func secret(name string) string {
	v := os.Getenv(name)
	os.Unsetenv(name)
	return v
}

func open(ctx context.Context) (*server.Store, error) {
	url := secret("RELEASELAB_DATABASE_URL")
	if url == "" {
		return nil, errors.New("defina RELEASELAB_DATABASE_URL, como postgres://usuario:senha@localhost:5432/releaselab")
	}
	return server.OpenStore(ctx, url)
}

// github devolve nil quando a App não foi configurada. A chave pode ser o próprio PEM ou o caminho dele.
func github() (*githubapp.App, []byte, error) {
	id, key, hook := os.Getenv("RELEASELAB_GITHUB_APP_ID"), secret("RELEASELAB_GITHUB_APP_KEY"), secret("RELEASELAB_GITHUB_WEBHOOK_SECRET")
	if id == "" && key == "" && hook == "" {
		return nil, nil, nil
	}
	if id == "" || key == "" || hook == "" {
		return nil, nil, errors.New("a GitHub App precisa das três variáveis: RELEASELAB_GITHUB_APP_ID, RELEASELAB_GITHUB_APP_KEY e RELEASELAB_GITHUB_WEBHOOK_SECRET")
	}
	if !strings.HasPrefix(strings.TrimSpace(key), "-----BEGIN") {
		raw, err := os.ReadFile(key)
		if err != nil {
			return nil, nil, fmt.Errorf("RELEASELAB_GITHUB_APP_KEY precisa ser a chave em PEM ou o caminho do arquivo: %w", err)
		}
		key = string(raw)
	}
	app, err := githubapp.New(id, []byte(key))
	return app, []byte(hook), err
}

type projects []server.Project

func (p *projects) String() string { return "" }

func (p *projects) Set(s string) error {
	org, file, ok := strings.Cut(s, "=")
	if !ok || org == "" || file == "" {
		return errors.New("use organização=/caminho/releaselab.yml")
	}
	*p = append(*p, server.Project{Org: org, File: file})
	return nil
}

func serve(ctx context.Context, args []string, stderr io.Writer) error {
	f := flags("serve", stderr)
	listen := f.String("listen", "127.0.0.1:8080", "endereço em que a API atende; para expor, ponha um proxy com HTTPS na frente")
	data := f.String("data", "releaselab-data", "pasta das evidências e dos logs")
	days := f.Int("retention-days", 90, "dias que um resultado fica guardado; 0 guarda para sempre")
	public := f.String("public-url", "", "endereço público do servidor, usado nos links dos checks")
	var list projects
	f.Var(&list, "project", "projeto que este servidor pode executar, como acme=/srv/loja/releaselab.yml; pode repetir")
	if err := parse(f, args); err != nil {
		return err
	}
	if *days < 0 {
		return errors.New("--retention-days não pode ser negativo")
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	app, hook, err := github()
	if err != nil {
		return err
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	s, err := server.New(ctx, store, server.Config{
		Data: *data, Projects: list, Retention: time.Duration(*days) * 24 * time.Hour, PublicURL: *public,
		GitHub: app, WebhookSecret: hook, Log: log, Tool: version.Name("releaselab-api"),
	})
	if err != nil {
		return err
	}
	web := &http.Server{
		Addr: *listen, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 5 * time.Minute,
		WriteTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute, ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	background := make(chan struct{})
	go func() {
		s.Work(ctx)
		close(background)
	}()
	failed := make(chan error, 1)
	go func() { failed <- web.ListenAndServe() }()
	log.Info("servidor no ar", "endereço", *listen, "projetos", len(list), "github", app != nil)
	select {
	case err = <-failed:
	case <-ctx.Done():
		end, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		err = web.Shutdown(end)
	}
	cancel()
	<-background
	return err
}

func tokenCreate(ctx context.Context, f *flag.FlagSet, args []string, stdout io.Writer) error {
	org := f.String("org", "", "organização dona do token; é criada se não existir")
	name := f.String("name", "", "para que serve, como ci-loja")
	role := f.String("role", "write", "read consulta, write também envia resultados e pede execuções, admin também apaga")
	if err := parse(f, args, "org", "name"); err != nil {
		return err
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	token, err := store.CreateToken(ctx, *org, *name, server.Role(*role))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s\n\nGuarde agora: o servidor só tem o hash e não consegue mostrar de novo.\n", token)
	return nil
}

func tokenList(ctx context.Context, f *flag.FlagSet, args []string, stdout io.Writer) error {
	if err := parse(f, args); err != nil {
		return err
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	list, err := store.Tokens(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "Nº\tORGANIZAÇÃO\tNOME\tPAPEL\tCRIADO\tÚLTIMO USO\tESTADO")
	day := func(t *time.Time) string {
		if t == nil {
			return "nunca"
		}
		return t.Local().Format("2006-01-02")
	}
	for _, t := range list {
		state := "ativo"
		if t.Revoked != nil {
			state = "revogado"
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", t.ID, t.Org, t.Name, t.Role, day(&t.Created), day(t.LastUsed), state)
	}
	return w.Flush()
}

func tokenRevoke(ctx context.Context, f *flag.FlagSet, args []string, stdout io.Writer) error {
	id := f.String("id", "", "número do token, mostrado por token list")
	if err := parse(f, args, "id"); err != nil {
		return err
	}
	n, err := strconv.ParseInt(*id, 10, 64)
	if err != nil {
		return fmt.Errorf("%q não é um número", *id)
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.RevokeToken(ctx, n); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "revogado")
	return nil
}

func githubApp(_ context.Context, f *flag.FlagSet, args []string, stdout io.Writer) error {
	public := f.String("public-url", "", "endereço público deste servidor, com https://")
	owner := f.String("owner", "", "organização do GitHub que será dona da App; vazio usa a sua conta")
	if err := parse(f, args, "public-url"); err != nil {
		return err
	}
	fmt.Fprintf(stdout, `1. Abra este endereço. As permissões já vêm marcadas: escrever checks e ler pull requests, nada mais.

   %s

2. Antes de criar, preencha Webhook secret com um valor aleatório, como o de: openssl rand -hex 32
3. Depois de criar, gere uma chave privada (Private keys) e instale a App só nos repositórios que vai usar.
4. Suba o servidor com:

   RELEASELAB_GITHUB_APP_ID          o App ID
   RELEASELAB_GITHUB_APP_KEY         a chave privada, ou o caminho do arquivo .pem
   RELEASELAB_GITHUB_WEBHOOK_SECRET  o valor do passo 2

5. Ligue cada repositório ao projeto dele:

   releaselab-api github link --org acme --project loja --repo dono/nome
`, githubapp.RegistrationURL(*owner, *public))
	return nil
}

func githubLink(ctx context.Context, f *flag.FlagSet, args []string, stdout io.Writer) error {
	org := f.String("org", "", "organização, a mesma dos tokens")
	project := f.String("project", "", "nome do projeto no releaselab.yml")
	repo := f.String("repo", "", "repositório, como dono/nome")
	if err := parse(f, args, "org", "project", "repo"); err != nil {
		return err
	}
	app, _, err := github()
	if err != nil {
		return err
	}
	if app == nil {
		return errors.New("configure a GitHub App antes; veja releaselab-api github app -h")
	}
	store, err := open(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.LinkRepository(ctx, app, *org, *project, *repo); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s publica checks em %s\n", *project, *repo)
	return nil
}
