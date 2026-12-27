package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

// summary lista as colunas de uma api.Release, na ordem que scanRelease espera.
const summary = `id::text, project, verdict, approved, partial, note, a, b, scenarios_passed, scenarios_total,
	repository, branch, commit, pull_request, run_url, started_at, duration_ms, received_at`

func scanRelease(row pgx.CollectableRow) (r api.Release, err error) {
	err = row.Scan(&r.ID, &r.Project, &r.Verdict, &r.Approved, &r.Partial, &r.Note, &r.A, &r.B, &r.ScenariosPassed, &r.ScenariosTotal,
		&r.Context.Repository, &r.Context.Branch, &r.Context.Commit, &r.Context.PullRequest, &r.Context.RunURL,
		&r.StartedAt, &r.DurationMs, &r.ReceivedAt)
	return r, err
}

// clean tira o único caractere que o PostgreSQL não aceita em texto.
func clean(s string) string { return strings.ReplaceAll(s, "\x00", "") }

func cleanVersion(v report.Version) report.Version {
	v.Label, v.Ref, v.ID, v.Notice, v.Pinned = clean(v.Label), clean(v.Ref), clean(v.ID), clean(v.Notice), clean(v.Pinned)
	return v
}

// save guarda um relatório já conferido. O mesmo relatório, enviado de novo, devolve o registro que existe.
func (s *Server) save(ctx context.Context, org int64, rep *report.Report) (*api.Received, error) {
	raw, err := json.Marshal(rep)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	a, b, about := cleanVersion(rep.Versions["A"]), cleanVersion(rep.Versions["B"]), rep.Context
	var got api.Received
	err = s.store.tx(ctx, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `insert into releases (org_id, digest, report, project, verdict, approved, partial, note, a, b, a_id, b_id,
				scenarios_passed, scenarios_total, repository, branch, commit, pull_request, run_url, started_at, duration_ms)
			values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
			on conflict (org_id, digest) do nothing returning id::text`,
			org, digest[:], raw, clean(rep.Project), string(rep.Verdict), rep.Approved, rep.Partial, clean(rep.Note()), a, b, a.ID, b.ID,
			rep.Passed(), len(rep.Scenarios), clean(about.Repository), clean(about.Branch), clean(about.Commit), about.PullRequest,
			clean(about.RunURL), rep.StartedAt, rep.DurationMs).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.QueryRow(ctx, `select id::text from releases where org_id = $1 and digest = $2`, org, digest[:]).Scan(&id); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if err := s.saveParts(ctx, tx, org, id, rep); err != nil {
			return err
		}

		rows, err := tx.Query(ctx, `select `+summary+` from releases where id = $1`, id)
		if err != nil {
			return err
		}
		if got.Release, err = pgx.CollectExactlyOneRow(rows, scanRelease); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `select path from evidence where release_id = $1 and size is null order by path`, id)
		if err != nil {
			return err
		}
		got.MissingEvidence, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return nil, err
	}
	wake(s.checks)
	return &got, nil
}

func (s *Server) saveParts(ctx context.Context, tx pgx.Tx, org int64, id string, rep *report.Report) error {
	batch := &pgx.Batch{}
	for _, x := range rep.Scenarios {
		batch.Queue(`insert into scenarios (release_id, id, verdict) values ($1, $2, $3)`, id, clean(x.ID), string(x.Verdict))
	}
	for _, e := range rep.Files() {
		batch.Queue(`insert into evidence (release_id, path) values ($1, $2)`, id, e.Path)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return err
	}
	return s.concludeCheck(ctx, tx, org, id, rep)
}

func (s *Server) receive(w http.ResponseWriter, r *http.Request, who *principal) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, api.MaxReport))
	if err != nil {
		return fail(http.StatusRequestEntityTooLarge, "o relatório passa de %d MB", api.MaxReport>>20)
	}
	rep, err := report.Decode(raw)
	if err != nil {
		return fail(http.StatusUnprocessableEntity, "%v", err)
	}
	if err := notFuture(rep.StartedAt); err != nil {
		return err
	}
	got, err := s.save(r.Context(), who.org, rep)
	if err != nil {
		return err
	}
	s.Log.Info("relatório recebido", "projeto", rep.Project, "veredito", rep.Verdict, "id", got.Release.ID)
	return writeJSON(w, http.StatusCreated, got)
}

// notFuture recusa um horário adiantado, que passaria na frente de todos os resultados seguintes.
func notFuture(t time.Time) error {
	if time.Until(t) > time.Hour {
		return fail(http.StatusUnprocessableEntity, "o início do teste está no futuro (%s); confira o relógio da máquina", t.Format(time.RFC3339))
	}
	return nil
}

// loadReport lê o relatório guardado. Ele já foi conferido quando entrou.
func (s *Server) loadReport(ctx context.Context, org int64, id string) (*report.Report, error) {
	if !uuidPattern.MatchString(id) {
		return nil, notFound
	}
	var raw []byte
	err := s.store.db.QueryRow(ctx, `select report from releases where id = $1 and org_id = $2`, id, org).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound
	}
	if err != nil {
		return nil, err
	}
	var rep report.Report
	return &rep, json.Unmarshal(raw, &rep)
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (s *Server) release(w http.ResponseWriter, r *http.Request, who *principal) error {
	rep, err := s.loadReport(r.Context(), who.org, r.PathValue("id"))
	if err != nil {
		return err
	}
	rows, err := s.store.db.Query(r.Context(), `select `+summary+` from releases where id = $1 and org_id = $2`, r.PathValue("id"), who.org)
	if err != nil {
		return err
	}
	rel, err := pgx.CollectExactlyOneRow(rows, scanRelease)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, api.ReleaseDetail{Release: rel, Report: *rep})
}

func (s *Server) listReleases(w http.ResponseWriter, r *http.Request, who *principal) error {
	q := r.URL.Query()
	limit, err := number(q.Get("limit"), 50, 200)
	if err != nil {
		return err
	}
	pull, err := number(q.Get("pull"), 0, 1<<31-1)
	if err != nil {
		return err
	}
	before := time.Now().Add(24 * time.Hour)
	if v := q.Get("before"); v != "" {
		if before, err = time.Parse(time.RFC3339, v); err != nil {
			return fail(http.StatusBadRequest, "before precisa ser um horário RFC 3339, como 2026-01-31T12:00:00Z")
		}
	}
	rows, err := s.store.db.Query(r.Context(), `select `+summary+` from releases
		where org_id = $1 and ($2 = '' or project = $2) and ($3 = '' or verdict = $3) and ($4 = '' or branch = $4) and ($5 = 0 or pull_request = $5)
			and started_at < $6
		order by started_at desc, id limit $7`, who.org, clean(q.Get("project")), clean(q.Get("verdict")), clean(q.Get("branch")), pull, before, limit)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanRelease)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, orEmpty(list))
}

// orEmpty evita null no lugar de uma lista vazia.
func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

func number(s string, def, max int) (int, error) {
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > max {
		return 0, fail(http.StatusBadRequest, "%q não é um número entre 1 e %d", s, max)
	}
	return n, nil
}

func (s *Server) deleteRelease(w http.ResponseWriter, r *http.Request, who *principal) error {
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		return notFound
	}
	tag, err := s.store.db.Exec(r.Context(), `delete from releases where id = $1 and org_id = $2`, id, who.org)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return notFound
	}
	if err := s.removeFiles(id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) reportPage(w http.ResponseWriter, r *http.Request, who *principal) error {
	rep, err := s.loadReport(r.Context(), who.org, r.PathValue("id"))
	if err != nil {
		return err
	}
	page, err := report.HTML(rep)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	_, err = w.Write(page)
	return err
}

// gate responde 200 só quando a candidata foi aprovada, para que um script distraído não publique por engano.
// Execuções parciais não contam: elas não dizem nada sobre o que ficou de fora.
func (s *Server) gate(w http.ResponseWriter, r *http.Request, who *principal) error {
	project, candidate, baseline := r.PathValue("project"), r.PathValue("candidate"), r.URL.Query().Get("baseline")
	rows, err := s.store.db.Query(r.Context(), `select `+summary+` from releases
		where org_id = $1 and project = $2 and (b_id = $3 or commit = $3) and ($4 = '' or a_id = $4) and not partial
		order by started_at desc, received_at desc limit 1`, who.org, clean(project), clean(candidate), clean(baseline))
	if err != nil {
		return err
	}
	rel, err := pgx.CollectExactlyOneRow(rows, scanRelease)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(http.StatusNotFound, "não há um teste completo de %s no projeto %s", candidate, project)
	}
	if err != nil {
		return err
	}
	g := api.Gate{Project: project, Candidate: candidate, Approved: rel.Approved, Verdict: rel.Verdict, Baseline: rel.A.ID, ReleaseID: rel.ID}
	status := http.StatusOK
	switch {
	case !rel.Approved:
		status = http.StatusConflict
		g.Reason = "reprovada: " + rel.Note
		if rel.Verdict == verdict.Inconclusive {
			g.Reason = "inconclusiva: " + rel.Note
		}
	case rel.Verdict == verdict.Pass:
		g.Reason = "aprovada: as jornadas sobrevivem à troca de " + rel.A.Label + " por " + rel.B.Label
	default:
		g.Reason = "aprovada pela política do projeto, com ressalva: " + rel.Note
	}
	return writeJSON(w, status, g)
}
