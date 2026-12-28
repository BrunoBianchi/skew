package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/githubapp"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

const (
	maxWebhook  = 25 << 20 // o limite do próprio GitHub
	maxAttempts = 12       // por mudança de estado; com a espera crescente, cerca de seis horas
	maxSummary  = 60000    // o GitHub aceita 65535 caracteres
)

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// LinkRepository associa um repositório a um projeto. Só quem opera o servidor faz isso: pela API, uma
// organização poderia escrever checks no repositório de outra.
func (s *Store) LinkRepository(ctx context.Context, app *githubapp.App, org, project, repository string) error {
	if strings.TrimSpace(project) == "" {
		return errors.New("informe o projeto, com o mesmo nome do releaselab.yml")
	}
	repo, err := app.Find(ctx, repository)
	if err != nil {
		return err
	}
	var id int64
	err = s.db.QueryRow(ctx, `select id from orgs where name = $1`, strings.TrimSpace(org)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("a organização %q não existe; ela nasce com o primeiro token", org)
	}
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		var owner int64
		err := tx.QueryRow(ctx, `select org_id from github_repositories where id = $1 and active`, repo.ID).Scan(&owner)
		if err == nil && owner != id {
			return fmt.Errorf("%s já está ligado a outra organização", repository)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `delete from github_repositories where org_id = $1 and project = $2 and id <> $3`, id, project, repo.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `insert into github_repositories (id, full_name, installation_id, org_id, project) values ($1, $2, $3, $4, $5)
			on conflict (id) do update set full_name = excluded.full_name, installation_id = excluded.installation_id,
				org_id = excluded.org_id, project = excluded.project, active = true`, repo.ID, repo.FullName, repo.Installation, id, project)
		return err
	})
}

// event é a parte dos webhooks que interessa.
type event struct {
	Action      string `json:"action"`
	Number      int    `json:"number"`
	PullRequest struct {
		Head struct {
			SHA  string `json:"sha"`
			Repo struct {
				ID int64 `json:"id"`
			} `json:"repo"`
		} `json:"head"`
	} `json:"pull_request"`
	CheckRun struct {
		ID           int64  `json:"id"`
		SHA          string `json:"head_sha"`
		PullRequests []struct {
			Number int `json:"number"`
		} `json:"pull_requests"`
	} `json:"check_run"`
	Repository struct {
		ID       int64  `json:"id"`
		FullName string `json:"full_name"`
	} `json:"repository"`
	Installation struct {
		ID int64 `json:"id"`
	} `json:"installation"`
	Removed []struct {
		ID int64 `json:"id"`
	} `json:"repositories_removed"`
}

// webhook confere a assinatura, descarta repetições e anota o que o check deve mostrar. A resposta sai sem
// esperar o GitHub: quem fala com ele é o sincronizador.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhook))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "corpo grande demais")
		return
	}
	if !githubapp.Verify(s.WebhookSecret, body, r.Header.Get("X-Hub-Signature-256")) {
		writeError(w, http.StatusUnauthorized, "assinatura inválida")
		return
	}
	var e event
	delivery := clean(r.Header.Get("X-GitHub-Delivery"))
	if err := json.Unmarshal(body, &e); err != nil || delivery == "" {
		writeError(w, http.StatusBadRequest, "evento inválido")
		return
	}
	err = s.store.tx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `insert into github_deliveries (id) values ($1) on conflict do nothing`, delivery)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return s.apply(r.Context(), tx, r.Header.Get("X-GitHub-Event"), e)
	})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	wake(s.checks)
	wake(s.runs)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) apply(ctx context.Context, tx pgx.Tx, kind string, e event) error {
	exec := func(sql string, args ...any) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
	switch kind + " " + e.Action {
	case "installation deleted", "installation suspend":
		return exec(`update github_repositories set active = false where installation_id = $1`, e.Installation.ID)
	case "installation unsuspend":
		return exec(`update github_repositories set active = true where installation_id = $1`, e.Installation.ID)
	case "installation_repositories removed":
		for _, r := range e.Removed {
			if err := exec(`update github_repositories set active = false where id = $1`, r.ID); err != nil {
				return err
			}
		}
		return nil
	}
	if e.Repository.ID == 0 {
		return nil
	}
	if err := exec(`update github_repositories set full_name = $2 where id = $1 and full_name <> $2`, e.Repository.ID, clean(e.Repository.FullName)); err != nil {
		return err
	}
	switch kind + " " + e.Action {
	case "pull_request opened", "pull_request synchronize", "pull_request reopened":
		c := githubapp.Check{SHA: e.PullRequest.Head.SHA, Status: "queued", Title: "Aguardando o teste",
			Summary: "O resultado aparece aqui quando o workflow do ReleaseLab terminar."}
		if e.PullRequest.Head.Repo.ID != e.Repository.ID {
			// Um fork não recebe o token que envia o resultado, e nunca deve receber.
			c.Status, c.Conclusion, c.Title = "completed", "action_required", "Pull request de um fork"
			c.Summary = "O teste roda no workflow, mas um fork não envia o resultado para cá. Confira a execução do workflow ReleaseLab antes de aprovar, " +
				"ou leve o commit para uma branch deste repositório."
		}
		// Eventos chegam fora de ordem: um resultado que já está aqui não volta a ficar pendente.
		return exec(`insert into github_checks (repository_id, sha, status, conclusion, title, summary)
			select id, $2, $3, $4, $5, $6 from github_repositories where id = $1 and active on conflict do nothing`,
			e.Repository.ID, c.SHA, c.Status, c.Conclusion, c.Title, c.Summary)
	case "check_run rerequested":
		return s.rerun(ctx, tx, e)
	}
	return nil
}

// rerun atende ao botão Re-run do check. Se o servidor pode executar o projeto, a execução entra na fila;
// senão, o check volta a ficar pendente e explica onde repetir.
func (s *Server) rerun(ctx context.Context, tx pgx.Tx, e event) error {
	var org int64
	var project string
	var started time.Time
	err := tx.QueryRow(ctx, `select r.org_id, r.project, c.started_at from github_repositories r join github_checks c on c.repository_id = r.id
		where r.id = $1 and r.active and c.sha = $2 and c.check_run_id = $3 and c.conclusion <> 'action_required'`,
		e.Repository.ID, e.CheckRun.SHA, e.CheckRun.ID).Scan(&org, &project, &started)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // não é um check nosso
	}
	if err != nil {
		return err
	}
	summary := "Para repetir o teste, use **Re-run jobs** na execução do workflow ReleaseLab. A GitHub App não tem permissão para reexecutar workflows."
	if s.projects[runnable{org, project}] != "" {
		summary = "Uma nova execução entrou na fila do servidor."
		pull := 0
		if len(e.CheckRun.PullRequests) > 0 {
			pull = e.CheckRun.PullRequests[0].Number
		}
		if _, err := s.enqueue(ctx, tx, org, api.RunRequest{Project: project, B: e.CheckRun.SHA}, e.CheckRun.SHA, pull); err != nil {
			return err
		}
	}
	// O horário continua o do último teste: o relógio daqui não é o mesmo de quem vai testar.
	return s.setCheck(ctx, tx, e.Repository.ID, started, githubapp.Check{SHA: e.CheckRun.SHA, Status: "queued", Title: "Nova execução pedida", Summary: summary})
}

// setCheck anota o novo estado. Um estado produzido por um teste mais antigo não substitui um mais novo.
func (s *Server) setCheck(ctx context.Context, tx pgx.Tx, repository int64, started time.Time, c githubapp.Check) error {
	_, err := tx.Exec(ctx, `insert into github_checks (repository_id, sha, status, conclusion, title, summary, details_url, started_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8)
		on conflict (repository_id, sha) do update set status = excluded.status, conclusion = excluded.conclusion, title = excluded.title,
			summary = excluded.summary, details_url = excluded.details_url, started_at = excluded.started_at,
			revision = github_checks.revision + 1, attempts = 0, next_attempt_at = now()
		where github_checks.started_at <= excluded.started_at`,
		repository, c.SHA, c.Status, c.Conclusion, clean(c.Title), clean(c.Summary), clean(c.DetailsURL), started)
	return err
}

// linked acha o repositório ligado ao projeto, se for o mesmo que o relatório cita.
func linked(ctx context.Context, tx pgx.Tx, org int64, project string, about report.Context) (id int64, err error) {
	if !commitPattern.MatchString(about.Commit) {
		return 0, nil
	}
	err = tx.QueryRow(ctx, `select id from github_repositories where org_id = $1 and project = $2 and active and ($3 = '' or lower(full_name) = lower($3))`,
		org, clean(project), clean(about.Repository)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// mark anota um estado no check do commit testado, se o projeto estiver ligado a um repositório.
func (s *Server) mark(ctx context.Context, tx pgx.Tx, org int64, project string, about report.Context, at time.Time, c githubapp.Check) error {
	repo, err := linked(ctx, tx, org, project, about)
	if err != nil || repo == 0 {
		return err
	}
	c.SHA, c.DetailsURL = about.Commit, about.RunURL
	return s.setCheck(ctx, tx, repo, at, c)
}

func (s *Server) announce(ctx context.Context, org int64, project string, about report.Context, at time.Time, c githubapp.Check) error {
	err := s.store.tx(ctx, func(tx pgx.Tx) error { return s.mark(ctx, tx, org, project, about, at, c) })
	if err == nil {
		wake(s.checks)
	}
	return err
}

var inProgress = githubapp.Check{Status: "in_progress", Title: "Testando", Summary: "A versão em uso e a candidata estão sendo comparadas."}

func (s *Server) started(w http.ResponseWriter, r *http.Request, who *principal) error {
	var in api.Started
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := notFuture(in.StartedAt); err != nil {
		return err
	}
	if err := s.announce(r.Context(), who.org, r.PathValue("project"), in.Context, in.StartedAt, inProgress); err != nil {
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// concludeCheck leva o resultado ao commit que foi testado, e só a ele.
func (s *Server) concludeCheck(ctx context.Context, tx pgx.Tx, org int64, id string, rep *report.Report) error {
	return s.mark(ctx, tx, org, rep.Project, rep.Context, rep.StartedAt, s.checkFor(id, rep))
}

func (s *Server) checkFor(id string, rep *report.Report) githubapp.Check {
	c := githubapp.Check{Status: "completed", Conclusion: "failure"}
	note := rep.Note()
	switch {
	case rep.Approved && rep.Partial:
		c.Conclusion, c.Title = "neutral", "O que rodou passou, mas a execução foi parcial"
	case rep.Approved && rep.Verdict == verdict.Pass:
		c.Conclusion, c.Title = "success", "As jornadas sobrevivem ao deploy"
	case rep.Approved:
		c.Conclusion, c.Title = "neutral", "Aprovado pela política, com ressalva: "+note
	case rep.Verdict == verdict.Inconclusive:
		c.Title = "Inconclusivo: " + note
	default:
		c.Title = note
	}
	c.Title = truncate(c.Title, 200)
	c.Summary = truncate(report.Markdown(rep), maxSummary)
	if s.PublicURL != "" {
		c.Summary += fmt.Sprintf("\n\n[Relatório completo](%s/v1/releases/%s/report.html)\n", strings.TrimSuffix(s.PublicURL, "/"), id)
	}
	return c
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

// syncCheck leva ao GitHub um estado pendente. A linha fica reservada por alguns minutos, sem segurar uma
// transação enquanto a chamada acontece.
//
// Um check concluído não é reaberto: se o teste vai se repetir, a reserva já troca o check atual por um novo, e o resultado
// anterior continua no histórico do commit. Isso é gravado antes da chamada, porque a resposta dela pode se perder.
func (s *Server) syncCheck(ctx context.Context) (bool, error) {
	var repo githubapp.Repository
	var c githubapp.Check
	var id, previous, revision int64
	var attempts int
	err := s.store.db.QueryRow(ctx, `update github_checks c set attempts = attempts + 1, next_attempt_at = now() + interval '3 minutes',
			previous_id = case when c.closed and c.status <> 'completed' then c.check_run_id else c.previous_id end,
			check_run_id = case when c.closed and c.status <> 'completed' then null else c.check_run_id end,
			closed = c.closed and c.status = 'completed'
		from github_repositories r
		where r.id = c.repository_id and (c.repository_id, c.sha) = (
			select c.repository_id, c.sha from github_checks c join github_repositories r on r.id = c.repository_id
			where c.synced < c.revision and c.next_attempt_at <= now() and c.attempts < $1 and r.active
			order by c.next_attempt_at limit 1 for update of c skip locked)
		returning r.id, r.full_name, r.installation_id, c.sha, c.status, c.conclusion, c.title, c.summary, c.details_url,
			coalesce(c.check_run_id, 0), c.previous_id, c.revision, c.attempts`, maxAttempts).
		Scan(&repo.ID, &repo.FullName, &repo.Installation, &c.SHA, &c.Status, &c.Conclusion, &c.Title, &c.Summary, &c.DetailsURL,
			&id, &previous, &revision, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	written, callErr := s.GitHub.WriteCheck(ctx, repo, id, previous, c)
	if callErr != nil {
		// 1, 2, 4… minutos, até uma hora.
		delay := min(time.Minute<<(attempts-1), time.Hour)
		_, err = s.store.db.Exec(ctx, `update github_checks set next_attempt_at = now() + $3::interval, last_error = $4
			where repository_id = $1 and sha = $2 and revision = $5`, repo.ID, c.SHA, delay, clean(callErr.Error()), revision)
		return true, errors.Join(fmt.Errorf("%s, tentativa %d: %w", repo.FullName, attempts, callErr), err)
	}
	// Se o estado mudou durante a chamada, revision passou de synced e a linha volta para a fila.
	_, err = s.store.db.Exec(ctx, `update github_checks set check_run_id = $3, closed = $4, synced = $5, last_error = '',
			attempts = 0, next_attempt_at = now()
		where repository_id = $1 and sha = $2`, repo.ID, c.SHA, written, c.Status == "completed", revision)
	return true, err
}
