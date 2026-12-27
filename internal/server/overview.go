package server

import (
	"cmp"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/verdict"
)

const defaultDays = 30

func period(r *http.Request) (days int, since time.Time, err error) {
	days, err = number(r.URL.Query().Get("days"), defaultDays, 366)
	return days, time.Now().AddDate(0, 0, -days), err
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request, who *principal) error {
	days, since, err := period(r)
	if err != nil {
		return err
	}
	project := clean(r.URL.Query().Get("project"))
	out := api.Overview{Days: days}
	err = s.store.db.QueryRow(r.Context(), `select count(*), count(distinct project), coalesce(sum(scenarios_passed), 0), coalesce(sum(scenarios_total), 0)
		from releases where org_id = $1 and started_at >= $2 and ($3 = '' or project = $3)`, who.org, since, project).
		Scan(&out.Releases, &out.Projects, &out.ScenariosPassed, &out.ScenariosTotal)
	if err != nil {
		return err
	}

	// Uma regressão fica aberta até a mesma jornada voltar a passar na mesma branch. Um resultado
	// inconclusivo não prova que ela foi corrigida.
	rows, err := s.store.db.Query(r.Context(), `
		with results as (
			select r.project, r.branch, s.id as scenario, r.id::text as release_id, r.started_at, s.verdict = $4 as broke,
				max(r.started_at) filter (where s.verdict = $5) over (partition by r.project, r.branch, s.id) as passed_at
			from releases r join scenarios s on s.release_id = r.id
			where r.org_id = $1 and r.started_at >= $2 and ($3 = '' or r.project = $3) and s.verdict in ($4, $5)
		)
		select project, branch, scenario, (array_agg(release_id order by started_at desc))[1],
			min(started_at) filter (where passed_at is null or started_at > passed_at)
		from results where broke group by project, branch, scenario order by max(started_at) desc`,
		who.org, since, project, string(verdict.TransitionRegression), string(verdict.Pass))
	if err != nil {
		return err
	}
	var item api.Regression
	var open *time.Time
	_, err = pgx.ForEachRow(rows, []any{&item.Project, &item.Branch, &item.Scenario, &item.ReleaseID, &open}, func() error {
		if open == nil {
			out.RegressionsFixed++
			return nil
		}
		item.Since = *open
		out.RegressionsOpen = append(out.RegressionsOpen, item)
		return nil
	})
	if err != nil {
		return err
	}
	out.RegressionsOpen = orEmpty(out.RegressionsOpen)
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request, who *principal) error {
	_, since, err := period(r)
	if err != nil {
		return err
	}
	rows, err := s.store.db.Query(r.Context(), `select `+summary+` from releases where org_id = $1 and started_at >= $2 order by started_at, received_at`, who.org, since)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanRelease)
	if err != nil {
		return err
	}
	byName := map[string]*api.Project{}
	get := func(name string) *api.Project {
		if byName[name] == nil {
			byName[name] = &api.Project{Name: name, OnAir: []api.OnAir{}}
		}
		return byName[name]
	}
	for i := range list {
		rel := &list[i]
		p := get(rel.Project)
		p.Latest = rel
		// A versão A de cada análise é a que estava em uso naquele momento.
		if n := len(p.OnAir); n == 0 || p.OnAir[n-1].ID != rel.A.ID || p.OnAir[n-1].Label != rel.A.Label {
			p.OnAir = append(p.OnAir, api.OnAir{Label: rel.A.Label, ID: rel.A.ID, Since: rel.StartedAt})
		}
	}
	for key := range s.projects {
		if key.org == who.org {
			get(key.name).Runnable = true
		}
	}
	out := make([]api.Project, 0, len(byName))
	for _, p := range byName {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b api.Project) int { return cmp.Compare(a.Name, b.Name) })
	return writeJSON(w, http.StatusOK, out)
}
