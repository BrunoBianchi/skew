package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/githubapp"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/runner"
)

const (
	heartbeat = 5 * time.Second
	stale     = time.Minute // sem sinal por esse tempo, quem executava parou
	maxLog    = 1 << 20
)

const runColumns = `id::text, project, a, b, profile, scenario, status, error, coalesce(release_id::text, ''), created_at, started_at, finished_at`

func scanRun(row pgx.CollectableRow) (r api.Run, err error) {
	err = row.Scan(&r.ID, &r.Project, &r.A, &r.B, &r.Profile, &r.Scenario, &r.Status, &r.Error, &r.ReleaseID, &r.CreatedAt, &r.StartedAt, &r.FinishedAt)
	return r, err
}

// Uma ref vira argumento do git fetch, onde dois-pontos e sinal de mais teriam outro significado.
var refPattern = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._/-]{0,199}|deployed:[A-Za-z0-9._/-]{1,100})$`)

func validRef(ref string) bool {
	return ref == "" || refPattern.MatchString(ref) && !strings.Contains(ref, "..")
}

func overrides(r api.RunRequest) config.Overrides {
	return config.Overrides{RefA: r.A, RefB: r.B, Profile: r.Profile, Scenario: r.Scenario}
}

func (s *Server) startRun(w http.ResponseWriter, r *http.Request, who *principal) error {
	var req api.RunRequest
	if err := readJSON(w, r, &req); err != nil {
		return err
	}
	file, ok := s.projects[runnable{who.org, req.Project}]
	if !ok {
		return fail(http.StatusNotFound, "este servidor não executa o projeto %q; quem o opera declara os projetos ao subir", req.Project)
	}
	if !validRef(req.A) || !validRef(req.B) {
		return fail(http.StatusUnprocessableEntity, "a e b precisam ser uma branch, tag, SHA ou palavra-chave, como auto e deployed")
	}
	if _, err := config.Load(file, overrides(req)); err != nil {
		return fail(http.StatusUnprocessableEntity, "%s", strings.ReplaceAll(err.Error(), file, "releaselab.yml"))
	}
	run, err := s.enqueue(r.Context(), s.store.db, who.org, req, "", 0)
	if err != nil {
		return err
	}
	wake(s.runs)
	return writeJSON(w, http.StatusAccepted, run)
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *Server) enqueue(ctx context.Context, db querier, org int64, req api.RunRequest, commit string, pull int) (api.Run, error) {
	rows, err := db.Query(ctx, `insert into runs (org_id, project, a, b, profile, scenario, commit, pull_request)
		values ($1, $2, $3, $4, $5, $6, $7, $8) returning `+runColumns, org, req.Project, req.A, req.B, req.Profile, req.Scenario, commit, pull)
	if err != nil {
		return api.Run{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanRun)
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request, who *principal) error {
	limit, err := number(r.URL.Query().Get("limit"), 50, 200)
	if err != nil {
		return err
	}
	rows, err := s.store.db.Query(r.Context(), `select `+runColumns+` from runs where org_id = $1 and ($2 = '' or project = $2)
		order by created_at desc, id limit $3`, who.org, clean(r.URL.Query().Get("project")), limit)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanRun)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, orEmpty(list))
}

func (s *Server) findRun(ctx context.Context, org int64, id string) (api.Run, error) {
	if !uuidPattern.MatchString(id) {
		return api.Run{}, notFound
	}
	rows, err := s.store.db.Query(ctx, `select `+runColumns+` from runs where id = $1 and org_id = $2`, id, org)
	if err != nil {
		return api.Run{}, err
	}
	run, err := pgx.CollectExactlyOneRow(rows, scanRun)
	if errors.Is(err, pgx.ErrNoRows) {
		err = notFound
	}
	return run, err
}

func (s *Server) runStatus(w http.ResponseWriter, r *http.Request, who *principal) error {
	run, err := s.findRun(r.Context(), who.org, r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, run)
}

func (s *Server) runDir(id string) string { return filepath.Join(s.Data, "runs", id) }

func (s *Server) runLog(w http.ResponseWriter, r *http.Request, who *principal) error {
	run, err := s.findRun(r.Context(), who.org, r.PathValue("id"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	f, err := os.Open(filepath.Join(s.runDir(run.ID), "log.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return nil // ainda na fila
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > maxLog {
		f.Seek(-maxLog, io.SeekEnd)
	}
	_, err = io.Copy(w, f)
	return err
}

func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request, who *principal) error {
	run, err := s.findRun(r.Context(), who.org, r.PathValue("id"))
	if err != nil {
		return err
	}
	// O que está na fila sai dela na hora. O que está rodando para no próximo sinal de vida.
	if _, err := s.store.db.Exec(r.Context(), `update runs set cancel_requested = true,
			status = case when status = 'queued' then 'canceled' else status end,
			finished_at = case when status = 'queued' then now() else finished_at end
		where id = $1 and status in ('queued', 'running')`, run.ID); err != nil {
		return err
	}
	if run, err = s.findRun(r.Context(), who.org, run.ID); err != nil {
		return err
	}
	return writeJSON(w, http.StatusAccepted, run)
}

// runNext executa o próximo pedido da fila, se houver.
func (s *Server) runNext(ctx context.Context) (bool, error) {
	if _, err := s.store.db.Exec(ctx, `update runs set status = 'failed', finished_at = now(), error = 'o servidor parou durante a execução'
		where status = 'running' and heartbeat_at < now() - $1::interval`, stale); err != nil {
		return false, err
	}
	var orgs []int64
	var names []string
	for key := range s.projects {
		orgs, names = append(orgs, key.org), append(names, key.name)
	}
	var run api.Run
	var org int64
	var about report.Context
	err := s.store.db.QueryRow(ctx, `update runs set status = 'running', started_at = now(), heartbeat_at = now()
		where id = (select id from runs where status = 'queued' and (org_id, project) in (select * from unnest($1::bigint[], $2::text[]))
			order by created_at limit 1 for update skip locked)
		returning id::text, org_id, project, a, b, profile, scenario, commit, pull_request`, orgs, names).
		Scan(&run.ID, &org, &run.Project, &run.A, &run.B, &run.Profile, &run.Scenario, &about.Commit, &about.PullRequest)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.Log.Info("execução iniciada", "projeto", run.Project, "id", run.ID)
	if err := s.announce(ctx, org, run.Project, about, time.Now(), inProgress); err != nil {
		s.Log.Warn("check não atualizado", "erro", err)
	}
	release, canceled, err := s.perform(ctx, org, run, about)

	status, message := api.RunDone, ""
	switch {
	case canceled:
		status = api.RunCanceled
	case ctx.Err() != nil:
		status, message = api.RunFailed, "o servidor foi encerrado durante a execução"
	case err != nil:
		status, message = api.RunFailed, clean(err.Error())
	}
	s.Log.Info("execução encerrada", "projeto", run.Project, "id", run.ID, "estado", status)
	ctx = context.WithoutCancel(ctx)
	if release == nil {
		// Sem relatório, o check ficaria para sempre em andamento. O motivo fica no log do servidor.
		if err := s.announce(ctx, org, run.Project, about, time.Now(), githubapp.Check{Status: "completed", Conclusion: "failure",
			Title: "Não foi possível testar", Summary: "A execução " + run.ID + " terminou sem resultado. Isso não aprova nem reprova a versão."}); err != nil {
			s.Log.Warn("check não atualizado", "erro", err)
		}
	}
	_, err = s.store.db.Exec(ctx, `update runs set status = $2, error = $3, release_id = $4, finished_at = now() where id = $1`,
		run.ID, string(status), message, release)
	return true, err
}

// perform roda o motor e guarda o relatório como se ele tivesse chegado pela API.
func (s *Server) perform(ctx context.Context, org int64, run api.Run, about report.Context) (release *string, canceled bool, err error) {
	dir := s.runDir(run.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	log, err := os.Create(filepath.Join(dir, "log.txt"))
	if err != nil {
		return nil, false, err
	}
	defer log.Close()
	out := filepath.Join(dir, "report")
	defer os.RemoveAll(out)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopped := make(chan bool, 1)
	go func() { stopped <- s.watch(ctx, run.ID, cancel) }()
	defer func() {
		cancel()
		canceled = <-stopped
	}()

	cfg, err := config.Load(s.projects[runnable{org, run.Project}], overrides(run.RunRequest))
	if err != nil {
		return nil, false, err
	}
	if err := report.Prepare(out); err != nil {
		return nil, false, err
	}
	rep, err := runner.Run(ctx, runner.Options{Config: cfg, OutDir: out, Log: log, Tool: s.Tool, Context: about})
	if err != nil {
		fmt.Fprintf(log, "erro: %v\n", err)
		return nil, false, err
	}
	// Screenshots e traces ficam só com a mesma autorização que vale para quem envia de fora.
	if !cfg.Privacy.SendEvidence {
		rep = rep.WithoutEvidence()
	}
	got, err := s.save(ctx, org, rep)
	if err != nil {
		return nil, false, err
	}
	for _, name := range got.MissingEvidence {
		f, err := os.Open(filepath.Join(out, filepath.FromSlash(name)))
		if err != nil {
			continue // o relatório já diz o que aconteceu; faltar um arquivo não o invalida
		}
		err = s.storeEvidence(ctx, org, got.Release.ID, name, io.LimitReader(f, api.MaxEvidence))
		f.Close()
		if err != nil {
			return &got.Release.ID, false, err
		}
	}
	return &got.Release.ID, false, nil
}

// watch dá sinal de vida até ctx terminar. Se alguém pediu para cancelar, interrompe e devolve true.
func (s *Server) watch(ctx context.Context, id string, stop func()) (canceled bool) {
	for {
		select {
		case <-ctx.Done():
			return canceled
		case <-time.After(heartbeat):
		}
		err := s.store.db.QueryRow(ctx, `update runs set heartbeat_at = now() where id = $1 returning cancel_requested`, id).Scan(&canceled)
		if err == nil && canceled {
			stop()
			return true
		}
	}
}
