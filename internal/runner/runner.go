// Package runner orquestra a matriz de transições.
package runner

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BrunoBianchi/skew/internal/childenv"
	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/control"
	"github.com/BrunoBianchi/skew/internal/gitsource"
	"github.com/BrunoBianchi/skew/internal/launcher"
	"github.com/BrunoBianchi/skew/internal/playwright"
	"github.com/BrunoBianchi/skew/internal/proxy"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/sanitize"
	"github.com/BrunoBianchi/skew/internal/timeline"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

const (
	hookTimeout  = 5 * time.Minute
	probeTimeout = 30 * time.Second
)

// Options são os parâmetros de uma execução.
type Options struct {
	Config  *config.Config
	OutDir  string
	Log     io.Writer // progresso para a pessoa
	Tool    string
	Context report.Context // o que está em teste, quando quem chama sabe
}

// InternalError é uma falha do próprio ReleaseLab, não da configuração nem da aplicação.
type InternalError struct{ Err error }

func (e *InternalError) Error() string { return "falha interna: " + e.Err.Error() }
func (e *InternalError) Unwrap() error { return e.Err }

type runner struct {
	Options
	cfg      *config.Config
	tmp      string
	tests    *playwright.Project
	san      *sanitize.Sanitizer
	versions map[string]*launcher.Version
	report   *report.Report
}

// Run executa todos os cenários. O erro indica que não foi possível testar;
// falhas da aplicação aparecem no relatório.
func Run(ctx context.Context, opt Options) (*report.Report, error) {
	tmp, err := os.MkdirTemp("", "releaselab-")
	if err != nil {
		return nil, &InternalError{err}
	}
	defer os.RemoveAll(tmp)
	pw := opt.Config.Playwright
	r := &runner{
		Options: opt,
		cfg:     opt.Config,
		tmp:     tmp,
		tests: &playwright.Project{
			Dir: filepath.Join(opt.Config.Dir, pw.Dir), Root: opt.Config.Dir, Temp: tmp,
			Config: pw.Config, Name: pw.Project, Python: pw.Python,
		},
		san:      Sanitizer(opt.Config),
		versions: map[string]*launcher.Version{},
		report: &report.Report{
			SchemaVersion: report.SchemaVersion,
			Tool:          opt.Tool,
			Project:       opt.Config.Project,
			Profile:       opt.Config.Profile,
			Partial:       opt.Config.Partial,
			Context:       opt.Context,
			Allow:         opt.Config.Policy.Allow,
			StartedAt:     time.Now().UTC(),
			Versions:      map[string]report.Version{},
		},
	}
	if err := r.run(ctx); err != nil {
		return nil, err
	}
	r.report.DurationMs = time.Since(r.report.StartedAt).Milliseconds()
	r.report.Conclude()
	return r.report, nil
}

// Sanitizer mascara o que os processos em teste escrevem, inclusive os segredos que eles recebem no ambiente.
func Sanitizer(cfg *config.Config) *sanitize.Sanitizer {
	env := os.Environ()
	for _, v := range cfg.Versions {
		for name, value := range v.Env {
			env = append(env, name+"="+value)
		}
	}
	return sanitize.New(cfg.Privacy.RedactKeys, env)
}

func (r *runner) logf(format string, args ...any) { fmt.Fprintf(r.Log, format+"\n", args...) }

func (r *runner) run(ctx context.Context) error {
	var tests []string
	for _, s := range r.cfg.Scenarios {
		tests = append(tests, s.Test)
	}
	if err := r.tests.Prepare(ctx, tests); err != nil {
		return err
	}
	for _, name := range []string{"A", "B"} {
		if !r.needs(name) {
			continue
		}
		cleanup, err := r.fetch(ctx, name)
		if cleanup != nil {
			defer cleanup()
		}
		if err != nil {
			return fmt.Errorf("versão %s: %w", name, err)
		}
	}
	if a, b := r.report.Versions["A"], r.report.Versions["B"]; a.ID != "" && a.ID == b.ID {
		r.logf("aviso: A e B são a mesma versão (%s); o teste não vai encontrar diferenças", shortID(a.ID))
	}
	// O teardown vale mesmo se o setup falhar no meio ou a execução for interrompida.
	if r.cfg.Hooks.Teardown != "" {
		defer func() {
			if err := r.hook(context.WithoutCancel(ctx), r.cfg.Hooks.Teardown, nil, r.Log); err != nil {
				r.logf("aviso: o hook teardown falhou: %v", err)
			}
		}()
	}
	if err := r.hook(ctx, r.cfg.Hooks.Setup, nil, r.Log); err != nil {
		return fmt.Errorf("o hook setup falhou: %w", err)
	}
	for _, name := range []string{"A", "B"} {
		if v := r.versions[name]; v != nil {
			if err := r.prepare(ctx, v); err != nil {
				return fmt.Errorf("versão %s: %w", name, err)
			}
		}
	}
	// O limite do perfil vale para os testes: baixar e compilar depende da rede e do cache.
	if limit := r.cfg.MaxDuration; limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, limit,
			fmt.Errorf("a execução passou do limite de %s do perfil %s (max_duration)", limit, r.cfg.Profile))
		defer cancel()
	}
	for _, s := range r.cfg.Scenarios {
		res, err := r.scenario(ctx, s)
		if err != nil {
			return err
		}
		r.report.Scenarios = append(r.report.Scenarios, res)
	}
	return nil
}

// needs diz se alguma transição usa a versão, para não baixar o que não será testado.
func (r *runner) needs(name string) bool {
	for _, s := range r.cfg.Scenarios {
		for _, t := range s.Transitions {
			if strings.Contains(t, name) {
				return true
			}
		}
	}
	return false
}

func (r *runner) fetch(ctx context.Context, name string) (cleanup func(), err error) {
	spec := r.cfg.Versions[name]
	v := &launcher.Version{Name: name, Spec: spec}
	r.versions[name] = v
	info := report.Version{}
	defer func() { r.report.Versions[name] = info }()

	switch {
	case spec.Image != "":
		info = report.Version{Source: "image", Ref: spec.Image, Label: spec.Image}
	case spec.URL != "":
		info = report.Version{Source: "url", Ref: spec.URL, Label: spec.URL}
	case spec.Git == "":
		v.Dir = filepath.Join(r.cfg.Dir, spec.Path)
		info = r.local(ctx, name, v.Dir, spec.Path)
	default:
		src, rel, err := r.source(ctx, name, spec)
		if err != nil {
			return nil, err
		}
		co, err := src.Checkout(ctx, spec.Git, filepath.Join(r.tmp, "version-"+name))
		if err != nil {
			return nil, err
		}
		cleanup = func() { co.Remove(context.WithoutCancel(ctx)) }
		v.Dir = filepath.Join(co.Root, rel)
		info = report.Version{Source: "git", Ref: spec.Git, Label: cmp.Or(co.Label, shortID(co.SHA)), ID: co.SHA, Notice: co.Notice}
		if spec.Repo != "" {
			info.Ref = spec.Repo + "@" + spec.Git
		}
		if name == "B" {
			r.describe(src.Slug(), co.Label, co.SHA)
		}
	}
	if spec.Label != "" {
		if info.Label, err = childenv.Expand(spec.Label, nil); err != nil {
			return cleanup, err
		}
	}
	label := info.Label
	if id := shortID(info.ID); id != "" && id != label {
		label += " (" + id + ")"
	}
	r.logf("versão %s: %s", name, label)
	if info.Notice != "" {
		r.logf("          %s", info.Notice)
	}
	return cleanup, nil
}

// local identifica uma versão que está em uma pasta. Se as duas estão, o commit não as distingue.
func (r *runner) local(ctx context.Context, name, dir, path string) report.Version {
	info := report.Version{Source: "path", Ref: cmp.Or(path, "."), Label: "cópia de trabalho"}
	isLocal := func(v config.Version) bool { return v.Git == "" && v.Image == "" && v.URL == "" }
	if isLocal(r.cfg.Versions["A"]) && isLocal(r.cfg.Versions["B"]) {
		info.Label = cmp.Or(path, info.Label)
		return info
	}
	branch, sha := gitsource.Describe(ctx, dir)
	if sha != "" {
		info.ID, info.Label = sha, cmp.Or(branch, info.Label)
	}
	if name == "B" {
		slug := ""
		if src, err := gitsource.Local(ctx, dir); err == nil {
			slug = src.Slug()
		}
		r.describe(slug, branch, sha)
	}
	return info
}

// describe completa o contexto com o que se sabe da candidata, sem passar por cima do que o CI informou.
func (r *runner) describe(repo, branch, commit string) {
	c := &r.report.Context
	c.Repository = cmp.Or(c.Repository, repo)
	c.Branch = cmp.Or(c.Branch, branch)
	c.Commit = cmp.Or(c.Commit, commit)
}

// source localiza o repositório e a pasta da aplicação dentro dele. No repositório local, path é
// relativo ao releaselab.yml, e a mesma pasta é usada na outra versão.
func (r *runner) source(ctx context.Context, name string, spec config.Version) (*gitsource.Source, string, error) {
	if spec.Repo != "" {
		if spec.Path != "" && !filepath.IsLocal(spec.Path) {
			return nil, "", fmt.Errorf("path %q sai do repositório", spec.Path)
		}
		src, err := gitsource.GitHub(ctx, spec.Repo, filepath.Join(r.tmp, "repo-"+name))
		return src, spec.Path, err
	}
	src, err := gitsource.Local(ctx, r.cfg.Dir)
	if err != nil {
		return nil, "", err
	}
	rel, err := src.InRepo(filepath.Join(r.cfg.Dir, spec.Path))
	return src, rel, err
}

func (r *runner) prepare(ctx context.Context, v *launcher.Version) error {
	if v.Spec.Build != "" {
		r.logf("versão %s: build", v.Name)
	}
	var out bytes.Buffer
	id, err := v.Prepare(ctx, &out)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, tail(r.san.Text(out.String()), 40))
	}
	if id != "" && v.Spec.Image != "" {
		info := r.report.Versions[v.Name]
		info.ID, info.Pinned = id, v.Pinned
		r.report.Versions[v.Name] = info
	}
	return nil
}

func (r *runner) scenario(ctx context.Context, s config.Scenario) (report.Scenario, error) {
	res := report.Scenario{ID: s.ID, Test: s.Test, Critical: s.Required(), Reproduce: r.reproduce(s)}
	cells := map[string]verdict.Status{}
	r.logf("\ncenário %s", s.ID)
	for _, t := range verdict.Transitions {
		if !slices.Contains(s.Transitions, t) {
			continue
		}
		cell := report.Cell{Transition: t}
		var statuses []verdict.Status
		for i := 1; i <= s.Repeat; i++ {
			run := r.once(ctx, s, t, i)
			if errors.Is(ctx.Err(), context.Canceled) {
				return res, errors.New("execução interrompida")
			}
			cell.Runs = append(cell.Runs, run)
			statuses = append(statuses, run.Status)
			r.logf("  %s  #%d  %-12s  %5.1fs  %s", t, i, run.Status, float64(run.DurationMs)/1000, firstLine(run.Error))
			for _, w := range run.Warnings {
				r.logf("            aviso: %s", w)
			}
		}
		cell.Status = verdict.Cell(statuses)
		cells[t] = cell.Status
		res.Cells = append(res.Cells, cell)
	}
	res.Verdict, res.Reason = verdict.Scenario(cells)
	res.Divergence = divergence(res.Cells)
	r.logf("  => %s  %s", res.Verdict, res.Reason)
	return res, nil
}

// divergence compara a primeira execução A-B com falha às execuções dos controles.
func divergence(cells []report.Cell) *report.Divergence {
	var controls [][]timeline.Event
	for _, c := range cells {
		if c.Transition != verdict.Transition {
			for _, run := range c.Runs {
				controls = append(controls, run.Timeline)
			}
		}
	}
	for _, c := range cells {
		if c.Transition != verdict.Transition {
			continue
		}
		for _, run := range c.Runs {
			if run.Status != verdict.Fail {
				continue
			}
			if e := timeline.FirstDivergence(run.Timeline, controls); e != nil {
				return &report.Divergence{Run: run.Index, Event: *e}
			}
		}
	}
	return nil
}

// once executa uma transição em um ambiente que não compartilha nada com as outras execuções.
func (r *runner) once(ctx context.Context, s config.Scenario, transition string, index int) (run report.Run) {
	started := time.Now()
	run = report.Run{Index: index, Status: verdict.Inconclusive, Timeline: []timeline.Event{}, Evidence: []report.Evidence{}}
	defer func() { run.DurationMs = time.Since(started).Milliseconds() }()
	fail := func(err error) report.Run {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		run.Error = r.san.Text(err.Error())
		return run
	}
	if ctx.Err() != nil {
		return fail(nil)
	}

	from, to, _ := strings.Cut(transition, "-")
	dir := filepath.Join(r.OutDir, report.EvidenceDir, s.ID, fmt.Sprintf("%s-%d", transition, index))
	dataDir := filepath.Join(r.tmp, "data", newID())
	for _, d := range []string{dir, dataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fail(err)
		}
	}
	logs := &logFiles{dir: dir}
	defer func() {
		logs.close(r.san)
		run.Evidence = append(run.Evidence, r.collectLogs(dir)...)
	}()

	env := launcher.RunEnv{RunID: newID(), DataDir: dataDir}
	vars := map[string]string{
		"RELEASELAB": "1", "RELEASELAB_RUN_ID": env.RunID,
		"RELEASELAB_DATA_DIR": env.DataDir, "RELEASELAB_TRANSITION": transition,
	}
	if err := r.hook(ctx, r.cfg.Hooks.BeforeEach, vars, logs.open("before-each.log")); err != nil {
		return fail(fmt.Errorf("o hook before_each falhou: %w", err))
	}

	var mu sync.Mutex
	var instances []*launcher.Instance
	start := func(ctx context.Context, name string) (*proxy.Upstream, error) {
		e := env
		e.Log = logs.open("server-" + name + ".log")
		inst, err := r.versions[name].Start(ctx, e)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		instances = append(instances, inst)
		mu.Unlock()
		return &proxy.Upstream{Version: name, URL: inst.URL}, nil
	}
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		for _, i := range instances {
			i.Stop()
		}
	}()

	first, err := start(ctx, from)
	if err != nil {
		return fail(err)
	}
	tl := timeline.New()
	px, err := proxy.Start(proxy.Options{
		Origin: r.cfg.Origin, Timeline: tl, Sanitizer: r.san,
		CaptureBodies: r.cfg.Privacy.CaptureBodies == nil || *r.cfg.Privacy.CaptureBodies,
	}, first)
	if err != nil {
		return fail(err)
	}
	defer px.Close()

	ctl, err := control.Start(control.Handlers{
		Switch: func(ctx context.Context) error {
			if from == to {
				tl.MarkSwitch(timeline.Event{Version: to, Message: "checkpoint do controle: a versão continua " + to})
				return nil
			}
			next, err := start(ctx, to)
			if err != nil {
				return err
			}
			px.Switch(next)
			tl.MarkSwitch(timeline.Event{Version: to, Message: "deploy simulado: " + from + " → " + to})
			return nil
		},
		Probe: func(ctx context.Context, name string) (any, error) {
			return r.probe(ctx, name, px.Active().URL, vars)
		},
	}, tl, r.san)
	if err != nil {
		return fail(err)
	}
	defer ctl.Close()

	testCtx, cancel := context.WithTimeout(ctx, r.cfg.Playwright.Timeout)
	defer cancel()
	res, err := r.tests.Run(testCtx, playwright.Request{
		Test:      s.Test,
		Grep:      s.Grep,
		OutputDir: dir,
		Log:       logs.open("playwright.log"),
		Env:       r.testEnv(vars, px.Origin(), ctl, to),
	})
	px.Close()
	run.Timeline = tl.Snapshot()
	if errors.Is(err, context.DeadlineExceeded) {
		return fail(fmt.Errorf("o teste passou do limite de %s", r.cfg.Playwright.Timeout))
	}
	if err != nil {
		return fail(err)
	}
	run.Evidence = append(run.Evidence, r.attachments(res.Attachments)...)
	run.Error = r.san.Text(res.Error)
	run.Status, run.Error = classify(observed{
		res: res, state: ctl.State(), transition: from != to,
		requests: count(run.Timeline, timeline.KindRequest), python: playwright.IsPython(s.Test),
	}, run.Error)
	if run.Status == verdict.Pass {
		run.Warnings = warnings(run.Timeline, from != to, to)
	}
	return run
}

func (r *runner) testEnv(vars map[string]string, origin string, ctl *control.Server, to string) map[string]string {
	host := ""
	if u, err := url.Parse(origin); err == nil {
		host = u.Hostname()
	}
	env := map[string]string{
		"RELEASELAB_ORIGIN":            origin,
		"RELEASELAB_CONTROL_URL":       ctl.URL,
		"RELEASELAB_CONTROL_TOKEN":     ctl.Token,
		"RELEASELAB_SWITCH_TIMEOUT_MS": fmt.Sprint(r.cfg.Versions[to].HealthTimeout.Milliseconds()),
		// O tráfego do teste é local mesmo em máquinas que usam um proxy de saída.
		"NO_PROXY": strings.Join([]string{os.Getenv("NO_PROXY"), "localhost", "127.0.0.1", host}, ","),
	}
	env["no_proxy"] = env["NO_PROXY"]
	for k, v := range vars {
		env[k] = v
	}
	return env
}

// observed é o que uma execução deixou para ser classificado.
type observed struct {
	res        *playwright.Result
	state      control.State
	transition bool
	requests   int // quantas passaram pela origem do ReleaseLab
	python     bool
}

func count(events []timeline.Event, kind string) (n int) {
	for _, e := range events {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// classify decide se a execução testou o que deveria antes de olhar para o resultado do teste.
func classify(o observed, msg string) (verdict.Status, string) {
	because := func(reason string) (verdict.Status, string) {
		if msg != "" {
			reason += "\n" + msg
		}
		return verdict.Inconclusive, reason
	}
	fixture, call := "importe test de 'releaselab/playwright'", "release.switchTo('B')"
	if o.python {
		fixture, call = "receba release como parâmetro do teste", `release.switch_to("B")`
	}
	res, st := o.res, o.state
	switch {
	case st.Begins == 0 && res.Failed > 0:
		return because("o teste falhou antes de começar a jornada")
	case st.Begins == 0 && res.Ran == 0:
		return because("nenhum teste foi executado; confira test, grep e project")
	case st.Begins == 0:
		return because("o teste não usa a fixture release; " + fixture)
	case st.Begins > 1:
		return because("mais de um teste usou release no mesmo cenário; separe em cenários com grep")
	case st.SwitchError != "":
		return verdict.Inconclusive, st.SwitchError
	case o.requests == 0:
		return because("o navegador não passou pelo ReleaseLab: abra a aplicação com caminhos relativos, como '/', " +
			"e não fixe outro endereço base nos testes")
	case !st.Switched && res.Failed == 0:
		return because("o teste terminou sem chamar " + call)
	case !st.Switched && o.transition:
		return because("a jornada falhou antes da troca de versão")
	case res.Failed > 0:
		return verdict.Fail, msg
	}
	return verdict.Pass, ""
}

// warnings aponta execuções aprovadas que podem não ter exercitado o que a pessoa imagina.
func warnings(events []timeline.Event, transition bool, to string) []string {
	if !transition {
		return nil
	}
	var requests, reloads int
	for _, e := range events {
		if e.Kind == timeline.KindRequest && e.AfterSwitch {
			requests++
			if e.Resource == "document" {
				reloads++
			}
		}
	}
	var out []string
	if requests == 0 {
		out = append(out, "nenhuma requisição chegou à versão "+to+" depois da troca")
	}
	if reloads > 0 {
		out = append(out, "a página foi recarregada depois da troca; confira se nada do que a pessoa digitou se perde")
	}
	return out
}

func (r *runner) hook(ctx context.Context, command string, env map[string]string, out io.Writer) error {
	if command == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	return launcher.Shell(ctx, command, r.cfg.Dir, env, out)
}

func (r *runner) probe(ctx context.Context, name string, base *url.URL, vars map[string]string) (any, error) {
	p, ok := r.cfg.Probes[name]
	if !ok {
		return nil, fmt.Errorf("a probe %q não está declarada em %s", name, r.cfg.File)
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	var raw []byte
	if p.Command != "" {
		cmd := exec.Command("sh", "-c", p.Command)
		var stdout, stderr bytes.Buffer
		cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.Env = r.cfg.Dir, &stdout, &stderr, childenv.Build(vars)
		if err := launcher.RunGroup(ctx, cmd); err != nil {
			return nil, fmt.Errorf("a probe %s falhou: %v: %s", name, err, tail(r.san.Text(stderr.String()), 5))
		}
		raw = stdout.Bytes()
	} else {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(base.String(), "/")+p.HTTP, nil)
		if err != nil {
			return nil, err
		}
		client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
		res, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("a probe %s falhou: %w", name, err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("a probe %s respondeu HTTP %d", name, res.StatusCode)
		}
		if raw, err = io.ReadAll(io.LimitReader(res.Body, 1<<20)); err != nil {
			return nil, err
		}
	}
	return probeValue(name, raw, p.Field)
}

// probeValue interpreta a saída como JSON; se não for, usa o texto.
func probeValue(name string, raw []byte, field string) (any, error) {
	raw = bytes.TrimSpace(raw)
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		v = string(raw)
	}
	if field == "" {
		return v, nil
	}
	for _, key := range strings.Split(field, ".") {
		m, ok := v.(map[string]any)
		if !ok || m[key] == nil {
			return nil, fmt.Errorf("a probe %s não devolveu o campo %q", name, field)
		}
		v = m[key]
	}
	return v, nil
}

func (r *runner) attachments(list []playwright.Attachment) []report.Evidence {
	var out []report.Evidence
	for _, a := range list {
		rel, err := filepath.Rel(r.OutDir, a.Path)
		if a.Path == "" || err != nil || !filepath.IsLocal(rel) {
			continue
		}
		kind := "file"
		switch {
		case a.Name == "trace":
			kind = "trace"
		case strings.HasPrefix(a.ContentType, "image/"):
			kind = "image"
		case strings.HasPrefix(a.ContentType, "video/"):
			kind = "video"
		}
		name := map[string]string{
			"releaselab-checkpoint": "Antes da troca",
			"releaselab-final":      "Fim da jornada",
			"trace":                 "Trace do Playwright",
		}[a.Name]
		out = append(out, report.Evidence{Name: cmp.Or(name, a.Name), Path: filepath.ToSlash(rel), Kind: kind})
	}
	return out
}

func (r *runner) collectLogs(dir string) []report.Evidence {
	var out []report.Evidence
	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	for _, f := range files {
		if info, err := os.Stat(f); err != nil || info.Size() == 0 {
			continue
		}
		if rel, err := filepath.Rel(r.OutDir, f); err == nil {
			out = append(out, report.Evidence{Name: filepath.Base(f), Path: filepath.ToSlash(rel), Kind: "log"})
		}
	}
	return out
}

// reproduce fixa os commits e as imagens exatas, para que o comando dê o mesmo resultado amanhã.
func (r *runner) reproduce(s config.Scenario) string {
	cmd := []string{"releaselab run -c", quote(r.cfg.File), "--scenario", quote(s.ID)}
	o := Pin(r.report.Versions)
	for _, x := range []struct{ flag, value string }{{"--a", o.RefA}, {"--image-a", o.ImageA}, {"--b", o.RefB}, {"--image-b", o.ImageB}} {
		if x.value != "" {
			cmd = append(cmd, x.flag, quote(x.value))
		}
	}
	return strings.Join(cmd, " ")
}

// Pin escolhe exatamente as versões que um relatório testou. A cópia de trabalho não tem como ser fixada.
func Pin(versions map[string]report.Version) (o config.Overrides) {
	for name, x := range map[string]struct{ ref, image *string }{"A": {&o.RefA, &o.ImageA}, "B": {&o.RefB, &o.ImageB}} {
		switch v := versions[name]; v.Source {
		case "git":
			*x.ref = v.ID
		case "image":
			*x.image = cmp.Or(v.Pinned, v.Ref)
		}
	}
	return o
}

func quote(s string) string {
	safe := func(c rune) bool {
		return strings.ContainsRune("-_./:@", c) || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	if s != "" && strings.IndexFunc(s, func(c rune) bool { return !safe(c) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// logFiles abre os logs de uma execução e fecha todos juntos.
type logFiles struct {
	dir   string
	mu    sync.Mutex
	files []*os.File
}

func (l *logFiles) open(name string) io.Writer {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.Create(filepath.Join(l.dir, name))
	if err != nil {
		return io.Discard
	}
	l.files = append(l.files, f)
	return f
}

// close fecha os registros e mascara o que a aplicação escreveu neles.
func (l *logFiles) close(san *sanitize.Sanitizer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, f := range l.files {
		f.Close()
		san.File(f.Name())
	}
}

func newID() string {
	b := make([]byte, 5)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
