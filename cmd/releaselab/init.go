package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BrunoBianchi/skew/internal/installer"
	"github.com/BrunoBianchi/skew/internal/scaffold"
)

func cmdInit(_ context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("init", stderr)
	dir := f.String("dir", ".", "raiz do repositório da aplicação")
	tests := f.String("tests", "", "linguagem dos testes: node ou python (padrão: a que o projeto usa)")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return 0, err
	}
	project, err := scaffold.Detect(abs, "", filepath.Base(abs), *tests)
	if err != nil {
		return 0, err
	}
	files, err := project.Files(scaffold.Options{})
	if err != nil {
		return 0, err
	}
	missing, existing, err := scaffold.Missing(abs, files)
	if err != nil {
		return 0, err
	}
	if err := scaffold.Write(abs, missing); err != nil {
		return 0, err
	}
	for _, x := range missing {
		fmt.Fprintf(stdout, "criado   %s\n", x.Path)
	}
	for _, x := range existing {
		fmt.Fprintf(stdout, "mantido  %s (já existe)\n", x.Path)
	}
	if project.Guessed {
		fmt.Fprintln(stdout, "\nNão encontrei como a aplicação sobe: troque start no releaselab.yml.")
	}
	fmt.Fprint(stdout, `
1. Confira em releaselab.yml como a aplicação sobe e troque a jornada de exemplo pela sua.
2. Teste aqui:            releaselab run
3. Automatize no GitHub:  releaselab github install
`)
	return 0, nil
}

func cmdGitHub(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 || args[0] != "install" {
		return 0, errors.New(`use "releaselab github install"; as opções aparecem com -h`)
	}
	f := newFlags("github install", stderr)
	var o installer.Options
	f.StringVar(&o.Dir, "dir", ".", "pasta da aplicação, dentro do repositório")
	f.StringVar(&o.Tests, "tests", "", "linguagem dos testes: node ou python (padrão: a que o projeto usa)")
	f.StringVar(&o.Branch, "branch", "releaselab/instalar", "branch que leva a mudança")
	f.StringVar(&o.ToolRef, "tool-ref", "main", "versão do ReleaseLab que o workflow usa")
	f.BoolVar(&o.Claude, "claude", false, "recomenda o plugin do Claude Code a quem abrir o projeto")
	f.BoolVar(&o.Diagnose, "diagnose", false, "liga o agente de IA que explica as falhas (exige ANTHROPIC_API_KEY nos segredos)")
	dryRun := f.Bool("dry-run", false, "mostra os arquivos e o pull request sem enviar nada")
	yes := f.Bool("yes", false, "não pede confirmação")
	if err := parse(f, args[1:]); err != nil {
		return 0, err
	}
	plan, err := installer.Prepare(ctx, o)
	if err != nil {
		return 0, err
	}
	defer plan.Close()

	if len(plan.Create) == 0 {
		fmt.Fprintf(stdout, "%s já tem a automação na branch %s; nada a fazer.\n", plan.Repo, plan.Base)
		return 0, nil
	}
	fmt.Fprintf(stdout, "repositório  %s, branch %s\n", plan.Repo, plan.Base)
	for _, x := range plan.Create {
		note := ""
		if slices.Contains(plan.Local, x.Path) {
			note = " (o da sua pasta)"
		}
		fmt.Fprintf(stdout, "criar        %s%s\n", x.Path, note)
	}
	for _, x := range plan.Keep {
		fmt.Fprintf(stdout, "manter       %s\n", x.Path)
	}
	if *dryRun {
		for _, x := range plan.Create {
			fmt.Fprintf(stdout, "\n--- %s\n%s", x.Path, x.Content)
		}
		fmt.Fprintf(stdout, "\n--- pull request: %s\n%s\nNada foi enviado.\n", plan.Title, plan.Body)
		return 0, nil
	}
	if !*yes && !confirm(stdout, fmt.Sprintf("\nEnviar a branch %s e abrir o pull request em %s?", plan.Branch, plan.Repo)) {
		return 0, errors.New("nada foi enviado; confirme com s ou use --yes")
	}
	result, err := plan.Apply(ctx)
	if err != nil {
		return 0, err
	}
	if result.Opened {
		fmt.Fprintf(stdout, "\nPull request aberto: %s\nEle explica o que conferir antes de aprovar.\n", result.URL)
		return 0, nil
	}
	fmt.Fprintf(stdout, "\nA branch foi enviada, mas o pull request não foi aberto: %s.\nAbra por aqui: %s\n", result.Reason, result.URL)
	return 0, nil
}

// confirm pergunta no terminal. Sem resposta, vale não.
func confirm(out io.Writer, question string) bool {
	fmt.Fprint(out, question+" [s/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "s" || answer == "sim"
}

func cmdHooks(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	if len(args) == 0 || args[0] != "install" {
		return 0, errors.New(`use "releaselab hooks install"; as opções aparecem com -h`)
	}
	f := newFlags("hooks install", stderr)
	file := f.String("c", "releaselab.yml", "arquivo de configuração, relativo à raiz do repositório")
	if err := parse(f, args[1:]); err != nil {
		return 0, err
	}
	hooks, managed, err := installer.InstallHooks(ctx, ".", *file)
	if err != nil {
		return 0, err
	}
	for _, h := range hooks {
		switch {
		case h.Created:
			fmt.Fprintf(stdout, "criado   %s: %s\n", h.Name, h.Purpose)
		case managed != "":
			fmt.Fprintf(stdout, "os hooks deste repositório ficam em %s; acrescente em %s:  %s\n", managed, h.Name, h.Command)
		default:
			fmt.Fprintf(stdout, "mantido  %s, que já existe; para usar os dois, acrescente nele:  %s\n", h.Name, h.Command)
		}
	}
	return 0, nil
}
