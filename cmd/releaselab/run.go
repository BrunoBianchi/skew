package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/BrunoBianchi/skew/internal/ci"
	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/runner"
	"github.com/BrunoBianchi/skew/internal/upload"
	"github.com/BrunoBianchi/skew/internal/verdict"
	"github.com/BrunoBianchi/skew/internal/version"
)

// job é uma execução pedida na linha de comando.
type job struct {
	file string
	out  string
	json bool
	config.Overrides
}

func (j *job) flags(f *flag.FlagSet) {
	f.StringVar(&j.file, "c", "releaselab.yml", "arquivo de configuração")
	f.StringVar(&j.out, "out", "", "pasta do relatório (padrão: .releaselab/report ao lado da configuração)")
	f.StringVar(&j.Profile, "profile", "", "perfil: quick, release ou um declarado em profiles")
	f.StringVar(&j.Scenario, "scenario", "", "executa só este cenário")
	f.IntVar(&j.Repeat, "repeat", 0, "repetições de cada transição")
	f.BoolVar(&j.json, "json", false, "escreve o relatório em JSON na saída padrão e o progresso na saída de erro")
}

func cmdRun(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("run", stderr)
	var j job
	j.flags(f)
	f.StringVar(&j.RefA, "a", "", "ref git da versão A: branch, tag, SHA, auto, deployed, latest-release ou base")
	f.StringVar(&j.RefB, "b", "", "ref git da versão B; sem ela, vale o que estiver na configuração")
	f.StringVar(&j.ImageA, "image-a", "", "imagem Docker da versão A")
	f.StringVar(&j.ImageB, "image-b", "", "imagem Docker da versão B")
	f.StringVar(&j.Transition, "transition", "", "executa só esta transição: A-A, B-B ou A-B")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	return j.run(ctx, stdout, stderr)
}

func cmdCompare(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("compare", stderr)
	var j job
	j.flags(f)
	f.StringVar(&j.ImageA, "baseline", "", "imagem em uso hoje, de preferência com digest")
	f.StringVar(&j.ImageB, "candidate", "", "imagem que será publicada, de preferência com digest")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	if j.ImageA == "" || j.ImageB == "" {
		return 0, errors.New("informe --baseline e --candidate")
	}
	return j.run(ctx, stdout, stderr)
}

func cmdReproduce(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("reproduce", stderr)
	var j job
	j.flags(f)
	from := f.String("report", "", "pasta do relatório a repetir (padrão: o último desta configuração)")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	last, err := lastReport(j.file, *from)
	if err != nil {
		return 0, err
	}
	pinned := runner.Pin(last.Versions)
	pinned.Profile, pinned.Repeat, pinned.Scenario = j.Profile, j.Repeat, j.Scenario
	for _, s := range last.Scenarios {
		if pinned.Scenario == "" && s.Verdict != verdict.Pass {
			pinned.Scenario = s.ID
		}
	}
	if pinned.Scenario == "" {
		return 0, errors.New("tudo passou no último relatório; escolha o que repetir com --scenario")
	}
	j.Overrides = pinned
	if j.out == "" {
		cfg, err := config.Load(j.file, config.Overrides{})
		if err != nil {
			return 0, err
		}
		// O relatório que está sendo investigado não é substituído.
		if j.out, err = stateDir(cfg.Dir, "reproduce"); err != nil {
			return 0, &runner.InternalError{Err: err}
		}
	}
	return j.run(ctx, stdout, stderr)
}

func cmdReport(_ context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("report", stderr)
	file := f.String("c", "releaselab.yml", "arquivo de configuração")
	from := f.String("report", "", "pasta do relatório (padrão: o último desta configuração)")
	format := f.String("format", "markdown", "markdown, html, junit ou json")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	rep, err := lastReport(*file, *from)
	if err != nil {
		return 0, err
	}
	var out []byte
	switch *format {
	case "markdown":
		out = []byte(report.Markdown(rep))
	case "html":
		out, err = report.HTML(rep)
	case "junit":
		out, err = report.JUnit(rep)
	case "json":
		out, err = json.MarshalIndent(rep, "", "  ")
	default:
		return 0, fmt.Errorf("formato desconhecido: %q", *format)
	}
	if err == nil {
		_, err = stdout.Write(out)
	}
	return 0, err
}

// lastReport lê o relatório de dir ou, sem dir, o último da configuração.
func lastReport(file, dir string) (*report.Report, error) {
	if dir == "" {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(filepath.Dir(abs), ".releaselab", "report")
	}
	raw, err := os.ReadFile(filepath.Join(dir, report.File))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("não há relatório em %s; rode releaselab run antes", dir)
	}
	if err != nil {
		return nil, err
	}
	return report.Decode(raw)
}

func (j *job) run(ctx context.Context, stdout, stderr io.Writer) (int, error) {
	progress := stdout
	if j.json {
		progress = stderr
	}
	cfg, err := config.Load(j.file, j.Overrides)
	if err != nil {
		writeGitHub(untested, "ERROR", false, "")
		return 0, err
	}
	server, err := upload.FromEnv()
	if err != nil {
		fmt.Fprintf(stderr, "aviso: nada será enviado ao servidor: %v\n", err)
	}
	about := ci.Context()
	if server != nil && about.Commit != "" {
		if err := server.Started(ctx, cfg.Project, time.Now().UTC(), about); err != nil {
			fmt.Fprintf(stderr, "aviso: o servidor não foi avisado do início: %v\n", err)
		}
	}
	rep, dir, err := execute(ctx, cfg, j.out, about, progress)
	if err != nil {
		writeGitHub(untested, "ERROR", false, dir)
		return 0, err
	}
	writeGitHub(report.Markdown(rep), string(rep.Verdict), rep.Approved, dir)
	fmt.Fprintf(progress, "\nrelatório: %s\n", filepath.Join(dir, "report.html"))
	if server != nil {
		deliver(ctx, server, cfg, dir, progress, stderr)
	}
	if j.json {
		if err := json.NewEncoder(stdout).Encode(rep); err != nil {
			return 0, &runner.InternalError{Err: err}
		}
	}
	return rep.Conclude(), nil
}

const untested = "## ReleaseLab: não foi possível testar\n\nVeja o log da etapa.\n"

// execute roda os cenários e grava o relatório. A pasta volta preenchida mesmo com erro, se já existir.
func execute(ctx context.Context, cfg *config.Config, out string, about report.Context, log io.Writer) (*report.Report, string, error) {
	var err error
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
	rep, err := runner.Run(ctx, runner.Options{Config: cfg, OutDir: dir, Log: log, Tool: version.Name("releaselab"), Context: about})
	if err != nil {
		return nil, dir, err
	}
	if err := report.Write(dir, rep); err != nil {
		return nil, dir, &runner.InternalError{Err: err}
	}
	return rep, dir, nil
}

// deliver envia o resultado. Uma falha vira aviso: o código de saída é sempre o do teste.
func deliver(ctx context.Context, server *upload.Client, cfg *config.Config, dir string, stdout, stderr io.Writer) {
	state, err := stateDir(cfg.Dir, "pending")
	if err != nil {
		fmt.Fprintf(stderr, "aviso: %v\n", err)
		return
	}
	queue := upload.Queue{Dir: state}
	rel, err := server.Send(ctx, dir, cfg.Privacy.SendEvidence)
	if err != nil {
		n, queueErr := queue.Add(dir, cfg.Privacy.SendEvidence)
		if queueErr != nil {
			fmt.Fprintf(stderr, "aviso: o resultado não foi enviado (%v) nem guardado (%v)\n", err, queueErr)
			return
		}
		fmt.Fprintf(stderr, "aviso: o resultado não foi enviado: %v\n%d resultado(s) na fila; envie com releaselab sync\n", err, n)
		return
	}
	fmt.Fprintf(stdout, "enviado ao servidor: %s\n", rel.ID)
	if _, left, err := queue.Flush(ctx, server); err != nil {
		fmt.Fprintf(stderr, "aviso: %d resultado(s) antigos continuam na fila: %v\n", left, err)
	}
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

func client() (*upload.Client, error) {
	server, err := upload.FromEnv()
	if err == nil && server == nil {
		err = fmt.Errorf("defina %s e %s", upload.EnvURL, upload.EnvToken)
	}
	return server, err
}

func cmdSync(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("sync", stderr)
	file := f.String("c", "releaselab.yml", "arquivo de configuração")
	dir := f.String("report", "", "envia este relatório, em vez da fila")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	server, err := client()
	if err != nil {
		return 0, err
	}
	cfg, err := config.Load(*file, config.Overrides{})
	if err != nil {
		return 0, err
	}
	if *dir != "" {
		rel, err := server.Send(ctx, *dir, cfg.Privacy.SendEvidence)
		if err == nil {
			fmt.Fprintf(stdout, "enviado: %s\n", rel.ID)
		}
		return 0, err
	}
	state, err := stateDir(cfg.Dir, "pending")
	if err != nil {
		return 0, err
	}
	sent, left, err := upload.Queue{Dir: state}.Flush(ctx, server)
	fmt.Fprintf(stdout, "%d enviado(s), %d na fila\n", sent, left)
	return 0, err
}

func cmdGate(ctx context.Context, args []string, stdout, stderr io.Writer) (int, error) {
	f := newFlags("gate", stderr)
	file := f.String("c", "releaselab.yml", "arquivo de configuração, de onde sai o nome do projeto")
	project := f.String("project", "", "nome do projeto; dispensa a configuração")
	candidate := f.String("candidate", "", "commit ou digest da imagem que será publicada")
	baseline := f.String("baseline", "", "exige que a comparação tenha sido com este commit ou digest")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	if *candidate == "" {
		return 0, errors.New("informe --candidate")
	}
	server, err := client()
	if err != nil {
		return 0, err
	}
	if *project == "" {
		cfg, err := config.Load(*file, config.Overrides{})
		if err != nil {
			return 0, err
		}
		*project = cfg.Project
	}
	// Sem resposta não há aprovação: qualquer erro aqui sai com o código de inconclusivo.
	g, err := server.Gate(ctx, *project, *candidate, *baseline)
	if err != nil {
		return 0, err
	}
	fmt.Fprintln(stdout, g.Reason)
	switch {
	case g.Approved:
		return verdict.ExitPass, nil
	case g.Verdict == verdict.Inconclusive:
		return verdict.ExitInconclusive, nil
	}
	return verdict.ExitFail, nil
}
