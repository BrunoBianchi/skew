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

	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/runner"
	"github.com/BrunoBianchi/skew/internal/verdict"
	"github.com/BrunoBianchi/skew/sdk"
)

const exitUsage = 2

// version é definida no build de release.
var version = ""

const usage = `releaselab testa se quem está usando a aplicação sobrevive ao próximo deploy.

Uso:
  releaselab run       executa os cenários do releaselab.yml
  releaselab validate  confere a configuração sem executar nada
  releaselab init      cria releaselab.yml, um teste de exemplo e o workflow do GitHub
  releaselab sdk       instala a fixture no projeto de testes, para o editor reconhecer os tipos
  releaselab version   mostra a versão

Códigos de saída: 0 aprovado, 1 reprovado, 2 erro de uso ou de ambiente, 3 inconclusivo.
Use "releaselab <comando> -h" para ver as opções.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	commands := map[string]func(context.Context, []string, io.Writer, io.Writer) (int, error){
		"run": cmdRun, "validate": cmdValidate, "init": cmdInit, "sdk": cmdSDK,
		"version": func(_ context.Context, _ []string, out, _ io.Writer) (int, error) {
			fmt.Fprintln(out, toolName())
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
		return exitUsage
	}
	code, err := cmd(ctx, args[1:], stdout, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "erro: %v\n", err)
		return exitUsage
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
	f.StringVar(&o.RefA, "a", "", "ref git da versão A: branch, tag, SHA, auto, base ou latest-release")
	f.StringVar(&o.RefB, "b", "", "ref git da versão B; sem ela, vale o que estiver na configuração")
	f.StringVar(&o.ImageA, "image-a", "", "imagem Docker da versão A")
	f.StringVar(&o.ImageB, "image-b", "", "imagem Docker da versão B")
	f.StringVar(&o.Scenario, "scenario", "", "executa só este cenário")
	f.StringVar(&o.Transition, "transition", "", "executa só esta transição: A-A, B-B ou A-B")
	f.IntVar(&o.Repeat, "repeat", 0, "repetições de cada transição")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	rep, dir, allow, err := execute(ctx, *file, *out, o, stdout)
	if err != nil {
		writeGitHub("## ReleaseLab: não foi possível testar\n\nVeja o log da etapa.\n", "ERROR", dir)
		return 0, err
	}
	writeGitHub(report.Markdown(rep), string(rep.Verdict), dir)
	fmt.Fprintf(stdout, "\nrelatório: %s\n", filepath.Join(dir, "report.html"))
	var all []verdict.Status
	for _, s := range rep.Scenarios {
		all = append(all, s.Verdict)
	}
	return verdict.ExitCode(all, allow), nil
}

func execute(ctx context.Context, file, out string, o config.Overrides, stdout io.Writer) (*report.Report, string, []string, error) {
	cfg, err := config.Load(file, o)
	if err != nil {
		return nil, "", nil, err
	}
	if out == "" {
		state := filepath.Join(cfg.Dir, ".releaselab")
		if err := os.MkdirAll(state, 0o755); err != nil {
			return nil, "", nil, err
		}
		if err := os.WriteFile(filepath.Join(state, ".gitignore"), []byte("*\n"), 0o644); err != nil {
			return nil, "", nil, err
		}
		out = filepath.Join(state, "report")
	}
	dir, err := filepath.Abs(out)
	if err != nil {
		return nil, "", nil, err
	}
	if err := report.Prepare(dir); err != nil {
		return nil, "", nil, err
	}
	rep, err := runner.Run(ctx, runner.Options{Config: cfg, OutDir: dir, Log: stdout, Tool: toolName()})
	if err != nil {
		return nil, dir, nil, err
	}
	return rep, dir, cfg.Policy.Allow, report.Write(dir, rep)
}

// writeGitHub publica o resumo e as saídas quando roda no GitHub Actions.
func writeGitHub(summary, status, dir string) {
	for _, x := range []struct{ env, text string }{
		{"GITHUB_STEP_SUMMARY", summary},
		{"GITHUB_OUTPUT", "verdict=" + status + "\nreport=" + dir + "\n"},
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
	target, err := sdk.Install(*dir)
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(stdout, "fixture instalada em %s\n", target)
	return 0, nil
}

func toolName() string {
	v := version
	if v == "" {
		v = "dev"
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = info.Main.Version
		}
	}
	return "releaselab " + v
}
