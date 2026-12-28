package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/githubapp"
	"github.com/BrunoBianchi/skew/internal/gitsource"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/runner"
)

const (
	heartbeat = 5 * time.Second
	stale     = time.Minute // sem sinal por esse tempo, quem executava parou
	maxLog    = 1 << 20
)

const runColumns = `id::text, project, a, b, profile, scenario, status, error, coalesce(release_id::text, ''), created_at, started_at, finished_at`

func runFields(r *api.Run) []any {
	return []any{&r.ID, &r.Project, &r.A, &r.B, &r.Profile, &r.Scenario, &r.Status, &r.Error, &r.ReleaseID, &r.CreatedAt, &r.StartedAt, &r.FinishedAt}
}

func scanRun(row pgx.CollectableRow) (r api.Run, err error) {
	err = row.Scan(runFields(&r)...)
	return r, err
}

// job é uma execução com o que só o servidor usa: a organização e o commit cujo check ela atualiza.
type job struct {
	api.Run
	org   int64
	about report.Context
}

const jobColumns = runColumns + `, org_id, commit, pull_request`

func scanJob(row pgx.CollectableRow) (j job, err error) {
	err = row.Scan(append(runFields(&j.Run), &j.org, &j.about.Commit, &j.about.PullRequest)...)
	return j, err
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
	if req.A != "" && !gitsource.ValidRef(req.A) || req.B != "" && !gitsource.ValidRef(req.B) {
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
	if err := s.endRuns(r.Context(), `update runs set cancel_requested = true,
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

// abandoned encerra as execuções de um servidor que parou sem avisar.
func (s *Server) abandoned(ctx context.Context) (bool, error) {
	return false, s.endRuns(ctx, `update runs set status = 'failed', finished_at = now(), error = 'o servidor parou durante a execução'
		where status = 'running' and heartbeat_at < now() - $1::interval`, stale)
}

// endRuns muda o estado de execuções e fecha o check das que acabaram sem relatório: sem isso, ele ficaria para sempre
// em andamento. O motivo não vai para o GitHub; fica na execução, para quem tem um token.
func (s *Server) endRuns(ctx context.Context, sql string, args ...any) error {
	err := s.store.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql+` returning `+jobColumns, args...)
		if err != nil {
			return err
		}
		jobs, err := pgx.CollectRows(rows, scanJob)
		if err != nil {
			return err
		}
		for _, j := range jobs {
			if j.Status == api.RunRunning || j.ReleaseID != "" {
				continue
			}
			at := time.Now()
			if j.StartedAt != nil {
				at = *j.StartedAt // um resultado que começou depois desta execução continua valendo
			}
			if err := s.mark(ctx, tx, j.org, j.Project, j.about, at, githubapp.Check{Status: "completed", Conclusion: "failure",
				Title: "Não foi possível testar", Summary: "A execução " + j.ID + " terminou sem resultado. Isso não aprova nem reprova a versão."}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		wake(s.checks)
	}
	return err
}

// runNext executa o próximo pedido da fila, se houver.
func (s *Server) runNext(ctx context.Context) (bool, error) {
	var orgs []int64
	var names []string
	for key := range s.projects {
		orgs, names = append(orgs, key.org), append(names, key.name)
	}
	// O horário é o deste processo, o mesmo que o relatório vai usar.
	rows, err := s.store.db.Query(ctx, `update runs set status = 'running', started_at = $3, heartbeat_at = now()
		where id = (select id from runs where status = 'queued' and (org_id, project) in (select * from unnest($1::bigint[], $2::text[]))
			order by created_at limit 1 for update skip locked)
		returning `+jobColumns, orgs, names, time.Now())
	if err != nil {
		return false, err
	}
	j, err := pgx.CollectExactlyOneRow(rows, scanJob)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.Log.Info("execução iniciada", "projeto", j.Project, "id", j.ID)
	if err := s.announce(ctx, j.org, j.Project, j.about, *j.StartedAt, inProgress); err != nil {
		s.Log.Warn("check não atualizado", "erro", err)
	}
	release, canceled, err := s.perform(ctx, j)

	status, message := api.RunDone, ""
	switch {
	case canceled:
		status = api.RunCanceled
	case ctx.Err() != nil:
		status, message = api.RunFailed, "o servidor foi encerrado durante a execução"
	case err != nil:
		status, message = api.RunFailed, clean(err.Error())
	}
	s.Log.Info("execução encerrada", "projeto", j.Project, "id", j.ID, "estado", status)
	return true, s.endRuns(context.WithoutCancel(ctx), `update runs set status = $2, error = $3, release_id = $4, finished_at = now() where id = $1`,
		j.ID, string(status), message, release)
}

// perform roda o motor e guarda o relatório como se ele tivesse chegado pela API.
func (s *Server) perform(ctx context.Context, j job) (release *string, canceled bool, err error) {
	dir := s.runDir(j.ID)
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
	go func() { stopped <- s.watch(ctx, j.ID, cancel) }()
	defer func() {
		cancel()
		canceled = <-stopped
	}()

	cfg, err := config.Load(s.projects[runnable{j.org, j.Project}], overrides(j.RunRequest))
	if err != nil {
		return nil, false, err
	}
	if err := report.Prepare(out); err != nil {
		return nil, false, err
	}
	// Um hook de setup escreve direto no registro; ele é mascarado assim que a execução termina.
	defer func() { runner.Sanitizer(cfg).File(log.Name()) }()
	rep, err := runner.Run(ctx, runner.Options{Config: cfg, OutDir: out, Log: log, Tool: s.Tool, Context: j.about})
	if err != nil {
		fmt.Fprintf(log, "erro: %v\n", err)
		return nil, false, err
	}
	// Screenshots e traces ficam só com a mesma autorização que vale para quem envia de fora.
	if !cfg.Privacy.SendEvidence {
		rep = rep.WithoutEvidence()
	}
	got, err := s.save(ctx, j.org, rep)
	if err != nil {
		return nil, false, err
	}
	for _, name := range got.MissingEvidence {
		f, err := os.Open(filepath.Join(out, filepath.FromSlash(name)))
		if err != nil {
			continue // o relatório já diz o que aconteceu; faltar um arquivo não o invalida
		}
		err = s.storeEvidence(ctx, j.org, got.Release.ID, name, io.LimitReader(f, api.MaxEvidence))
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
