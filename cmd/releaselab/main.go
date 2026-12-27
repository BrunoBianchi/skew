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

	"github.com/BrunoBianchi/skew/internal/childenv"
	"github.com/BrunoBianchi/skew/internal/config"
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
  releaselab compare         executa os cenários entre duas imagens Docker
  releaselab reproduce       repete um cenário do último relatório, com as mesmas versões
  releaselab report          mostra o último relatório em outro formato
  releaselab github install  abre um pull request que automatiza o teste a cada mudança e a cada release
  releaselab hooks install   cria hooks locais do git: confere no commit, testa rápido no push
  releaselab gate            pergunta ao servidor se uma versão foi aprovada
  releaselab sync            envia ao servidor os resultados que ainda não chegaram
  releaselab mcp             oferece os testes a um agente de programação, pelo Model Context Protocol
  releaselab sdk             instala a fixture no projeto de testes em Node, para o editor reconhecer os tipos
  releaselab version         mostra a versão

Códigos de saída: 0 aprovado, 1 reprovado, 2 inconclusivo ou erro de configuração e ambiente,
3 falha interna do ReleaseLab. Só o 0 libera a entrega.
Use "releaselab <comando> -h" para ver as opções.
`

func main() {
	childenv.Protect()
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
		"run": cmdRun, "compare": cmdCompare, "reproduce": cmdReproduce, "report": cmdReport, "validate": cmdValidate,
		"init": cmdInit, "sdk": cmdSDK, "github": cmdGitHub, "hooks": cmdHooks, "gate": cmdGate, "sync": cmdSync, "mcp": cmdMCP,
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
