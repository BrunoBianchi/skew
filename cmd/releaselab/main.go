// Comando releaselab testa se jornadas em andamento sobrevivem a um deploy.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"

	"github.com/BrunoBianchi/skew/internal/ci"
	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/runner"
	"github.com/BrunoBianchi/skew/internal/verdict"
	"github.com/BrunoBianchi/skew/internal/version"
	"github.com/BrunoBianchi/skew/sdk"
)

const usage = `releaselab testa se quem está usando a aplicação sobrevive ao próximo deploy.

Uso:
  releaselab init            cria releaselab.yml, um teste de exemplo e o workflow do GitHub
  releaselab run             executa os cenários do releaselab.yml
  releaselab validate        confere a configuração sem executar nada
  releaselab github install  abre um pull request que automatiza o teste a cada mudança e a cada release
  releaselab hooks install   cria hooks locais do git: confere no commit, testa rápido no push
  releaselab sdk             instala a fixture no projeto de testes em Node, para o editor reconhecer os tipos
  releaselab version         mostra a versão

Códigos de saída: 0 aprovado, 1 reprovado, 2 inconclusivo ou erro de configuração e ambiente,
3 falha interna do ReleaseLab. Só o 0 libera a entrega.
Use "releaselab <comando> -h" para ver as opções.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) (code int) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(stderr, "falha interna: %v\n%s", p, debug.Stack())
			code = verdict.ExitInternal
		}
	}()
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return verdict.ExitInconclusive
	}
	commands := map[string]func(context.Context, []string, io.Writer, io.Writer) (int, error){
		"run": cmdRun, "validate": cmdValidate, "init": cmdInit, "sdk": cmdSDK, "github": cmdGitHub, "hooks": cmdHooks,
		"version": func(_ context.Context, _ []string, out, _ io.Writer) (int, error) {
			fmt.Fprintln(out, version.Name("releaselab"))
			return 0, nil
		},
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "comando desconhecido: %s\n\n%s", args[0], usage)
		return verdict.ExitInconclusive
	}
	code, err := cmd(ctx, args[1:], stdout, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "erro: %v\n", err)
		if internal := new(runner.InternalError); errors.As(err, &internal) {
			return verdict.ExitInternal
		}
		return verdict.ExitInconclusive
	}
	return code
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	f := flag.NewFlagSet("releaselab "+name, flag.ContinueOnError)
	f.SetOutput(stderr)
	return f
}

func parse(f *flag.FlagSet, args []string) error {
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("argumento inesperado: %s", f.Arg(0))
	}
	return nil
}

func cmdRun(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("run", stderr)
	var o config.Overrides
	file := f.String("c", "releaselab.yml", "arquivo de configuração")
	out := f.String("out", "", "pasta do relatório (padrão: .releaselab/report ao lado da configuração)")
	f.StringVar(&o.Profile, "profile", "", "perfil: quick, release ou um declarado em profiles")
	f.StringVar(&o.RefA, "a", "", "ref git da versão A: branch, tag, SHA, auto, deployed, latest-release ou base")
	f.StringVar(&o.RefB, "b", "", "ref git da versão B; sem ela, vale o que estiver na configuração")
	f.StringVar(&o.ImageA, "image-a", "", "imagem Docker da versão A")
	f.StringVar(&o.ImageB, "image-b", "", "imagem Docker da versão B")
	f.StringVar(&o.Scenario, "scenario", "", "executa só este cenário")
	f.StringVar(&o.Transition, "transition", "", "executa só esta transição: A-A, B-B ou A-B")
	f.IntVar(&o.Repeat, "repeat", 0, "repetições de cada transição")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	rep, dir, err := execute(ctx, *file, *out, o, stdout)
	if err != nil {
		writeGitHub("## ReleaseLab: não foi possível testar\n\nVeja o log da etapa.\n", "ERROR", false, dir)
		return 0, err
	}
	writeGitHub(report.Markdown(rep), string(rep.Verdict), rep.Approved, dir)
	fmt.Fprintf(stdout, "\nrelatório: %s\n", filepath.Join(dir, "report.html"))
	return rep.Conclude(), nil
}

// execute roda os cenários e grava o relatório. A pasta volta preenchida mesmo com erro, se já existir.
func execute(ctx context.Context, file, out string, o config.Overrides, log io.Writer) (*report.Report, string, error) {
	cfg, err := config.Load(file, o)
	if err != nil {
		return nil, "", err
	}
	if out == "" {
		if out, err = stateDir(cfg.Dir, "report"); err != nil {
			return nil, "", &runner.InternalError{Err: err}
		}
	}
	dir, err := filepath.Abs(out)
	if err != nil {
		return nil, "", err
	}
	if err := report.Prepare(dir); err != nil {
		return nil, "", err
	}
	rep, err := runner.Run(ctx, runner.Options{
		Config: cfg, OutDir: dir, Log: log, Tool: version.Name("releaselab"), Context: ci.Context(),
	})
	if err != nil {
		return nil, dir, err
	}
	if err := report.Write(dir, rep); err != nil {
		return nil, dir, &runner.InternalError{Err: err}
	}
	return rep, dir, nil
}

// stateDir devolve uma pasta dentro de .releaselab, que o git ignora sozinho.
func stateDir(root, name string) (string, error) {
	state := filepath.Join(root, ".releaselab")
	if err := os.MkdirAll(state, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(state, name), os.WriteFile(filepath.Join(state, ".gitignore"), []byte("*\n"), 0o644)
}

// writeGitHub publica o resumo e as saídas quando roda no GitHub Actions.
func writeGitHub(summary, status string, approved bool, dir string) {
	for _, x := range []struct{ env, text string }{
		{"GITHUB_STEP_SUMMARY", summary},
		{"GITHUB_OUTPUT", fmt.Sprintf("verdict=%s\napproved=%t\nreport=%s\n", status, approved, dir)},
	} {
		path := os.Getenv(x.env)
		if path == "" {
			continue
		}
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			io.WriteString(f, x.text)
			f.Close()
		}
	}
}

func cmdValidate(_ context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("validate", stderr)
	file := f.String("c", "releaselab.yml", "arquivo de configuração")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	cfg, err := config.Load(*file, config.Overrides{})
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(stdout, "%s: configuração válida, %d cenário(s)\n", *file, len(cfg.Scenarios))
	return 0, nil
}

func cmdSDK(_ context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("sdk", stderr)
	dir := f.String("dir", ".", "pasta do projeto de testes")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	if _, err := os.Stat(filepath.Join(*dir, "package.json")); err != nil {
		return 0, fmt.Errorf("não há package.json em %s; em Python, instale o pacote releaselab com o pip", *dir)
	}
	target, err := sdk.InstallNode(*dir)
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(stdout, "fixture instalada em %s\n", target)
	return 0, nil
}
