// Package server reúne os resultados do ReleaseLab, responde ao gate e, nos projetos que o operador
// declarou, executa os testes com o mesmo motor do comando.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/githubapp"
)

// Config é o que o operador define ao subir o servidor.
type Config struct {
	Data          string        // pasta das evidências e dos logs
	Projects      []Project     // o que este servidor pode executar
	Retention     time.Duration // zero guarda para sempre
	PublicURL     string        // endereço usado nos links dos checks; vazio omite os links
	GitHub        *githubapp.App
	WebhookSecret []byte
	Log           *slog.Logger
	Tool          string
}

// Project é um releaselab.yml que o servidor pode executar para uma organização.
type Project struct{ Org, File string }

type runnable struct {
	org  int64
	name string
}

// Server atende a API e cuida do trabalho em segundo plano.
type Server struct {
	Config
	store    *Store
	projects map[runnable]string // releaselab.yml de cada projeto executável
	runs     chan struct{}       // acorda a fila de execuções
	checks   chan struct{}       // acorda o sincronizador de checks
}

// New confere os projetos e prepara a pasta de dados.
func New(ctx context.Context, store *Store, cfg Config) (*Server, error) {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	data, err := filepath.Abs(cfg.Data)
	if err != nil {
		return nil, err
	}
	cfg.Data = data
	// Relatórios e logs são de quem opera o servidor; outros usuários da máquina não os leem.
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, err
	}
	s := &Server{
		Config: cfg, store: store, projects: map[runnable]string{},
		runs: make(chan struct{}, 1), checks: make(chan struct{}, 1),
	}
	for _, p := range cfg.Projects {
		c, err := config.Load(p.File, config.Overrides{})
		if err != nil {
			return nil, err
		}
		org, err := store.org(ctx, p.Org)
		if err != nil {
			return nil, err
		}
		key := runnable{org, c.Project}
		if other := s.projects[key]; other != "" {
			return nil, fmt.Errorf("o projeto %s está em dois arquivos: %s e %s", c.Project, other, p.File)
		}
		if s.projects[key], err = filepath.Abs(p.File); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Work executa a fila, sincroniza os checks e apaga o que venceu, até ctx terminar.
func (s *Server) Work(ctx context.Context) {
	var wg sync.WaitGroup
	loop := func(name string, wake <-chan struct{}, every time.Duration, step func(context.Context) (more bool, err error)) {
		wg.Go(func() {
			for ctx.Err() == nil {
				more, err := step(ctx)
				if err != nil && ctx.Err() == nil {
					s.Log.Error(name, "erro", err)
				}
				if more && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
				case <-wake:
				case <-time.After(every):
				}
			}
		})
	}
	if len(s.projects) > 0 {
		loop("fila de execuções", s.runs, 5*time.Second, s.runNext)
	}
	loop("execuções abandonadas", nil, stale, s.abandoned)
	if s.GitHub != nil {
		loop("checks do GitHub", s.checks, 10*time.Second, s.syncCheck)
	}
	loop("retenção", nil, time.Hour, s.cleanup)
	wg.Wait()
}

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Handler devolve as rotas.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := s.store.db.Ping(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "o banco de dados não respondeu")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	for route, x := range map[string]struct {
		role Role
		h    handler
	}{
		"GET /v1/overview": {Read, s.overview},
		"GET /v1/projects": {Read, s.listProjects},
		"GET /v1/projects/{project}/gates/{candidate}": {Read, s.gate},
		"POST /v1/projects/{project}/started":          {Write, s.started},
		"GET /v1/releases":                             {Read, s.listReleases},
		"POST /v1/releases":                            {Write, s.receive},
		"GET /v1/releases/{id}":                        {Read, s.release},
		"DELETE /v1/releases/{id}":                     {Admin, s.deleteRelease},
		"PUT /v1/releases/{id}/evidence/{path...}":     {Write, s.putEvidence},
		"GET /v1/runs":                                 {Read, s.listRuns},
		"POST /v1/runs":                                {Write, s.startRun},
		"GET /v1/runs/{id}":                            {Read, s.runStatus},
		"GET /v1/runs/{id}/log":                        {Read, s.runLog},
		"POST /v1/runs/{id}/cancel":                    {Write, s.cancelRun},
	} {
		mux.Handle(route, s.auth(x.role, false, x.h))
	}
	// Estas duas abrem no navegador, que pede o token como senha.
	mux.Handle("GET /v1/releases/{id}/report.html", s.auth(Read, true, s.reportPage))
	mux.Handle("GET /v1/releases/{id}/evidence/{path...}", s.auth(Read, true, s.getEvidence))
	if s.GitHub != nil {
		mux.HandleFunc("POST /v1/integrations/github/webhook", s.webhook)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

type handler func(http.ResponseWriter, *http.Request, *principal) error

// problem é um erro que quem chamou pode entender e corrigir.
type problem struct {
	status  int
	message string
}

func (p *problem) Error() string { return p.message }

func fail(status int, format string, args ...any) error {
	return &problem{status, fmt.Sprintf(format, args...)}
}

// notFound é a resposta também para o que existe em outra organização.
var notFound = fail(http.StatusNotFound, "não encontrado")

func (s *Server) auth(role Role, browser bool, h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok && browser {
			_, token, _ = r.BasicAuth()
		}
		who, err := s.store.authenticate(r.Context(), token)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		if who == nil {
			if browser {
				w.Header().Set("WWW-Authenticate", `Basic realm="ReleaseLab: use o token como senha", charset="UTF-8"`)
			}
			writeError(w, http.StatusUnauthorized, "token ausente, inválido ou revogado")
			return
		}
		if !who.role.includes(role) {
			writeError(w, http.StatusForbidden, fmt.Sprintf("este token tem o papel %s; esta operação exige %s", who.role, role))
			return
		}
		err = h(w, r, who)
		if p := new(problem); errors.As(err, &p) {
			writeError(w, p.status, p.message)
		} else if err != nil {
			s.internal(w, r, err)
		}
	})
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() == nil {
		s.Log.Error("requisição", "rota", r.Pattern, "erro", err)
	}
	writeError(w, http.StatusInternalServerError, "falha interna; veja o log do servidor")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, api.Error{Message: message})
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

// readJSON decodifica um corpo pequeno e recusa campos desconhecidos.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fail(http.StatusBadRequest, "o corpo do pedido não é válido: %v", err)
	}
	return nil
}
