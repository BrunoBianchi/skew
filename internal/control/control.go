// Package control é a API local que o SDK usa para conversar com o runner.
package control

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/BrunoBianchi/skew/internal/sanitize"
	"github.com/BrunoBianchi/skew/internal/timeline"
)

// TokenHeader autentica o SDK.
const TokenHeader = "X-Releaselab-Token"

// Handlers são as ações que pertencem ao runner.
type Handlers struct {
	Switch func(context.Context) error
	Probe  func(ctx context.Context, name string) (any, error)
}

// State resume o que o teste pediu.
type State struct {
	Begins      int
	Switched    bool
	SwitchError string
}

// Server atende um único teste.
type Server struct {
	URL   string
	Token string

	h   Handlers
	tl  *timeline.Timeline
	san *sanitize.Sanitizer
	srv *http.Server

	switchMu sync.Mutex // serializa trocas concorrentes
	mu       sync.Mutex
	state    State
}

// Start abre a API em uma porta livre de 127.0.0.1.
func Start(h Handlers, tl *timeline.Timeline, san *sanitize.Sanitizer) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	s := &Server{URL: "http://" + ln.Addr().String(), Token: hex.EncodeToString(raw), h: h, tl: tl, san: san}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /begin", s.begin)
	mux.HandleFunc("POST /switch", s.doSwitch)
	mux.HandleFunc("POST /event", s.event)
	mux.HandleFunc("POST /probe", s.probe)
	s.srv = &http.Server{Handler: s.auth(mux), ReadHeaderTimeout: 10 * time.Second}
	go s.srv.Serve(ln)
	return s, nil
}

// Close encerra a API.
func (s *Server) Close() { s.srv.Close() }

// State devolve uma cópia do estado.
func (s *Server) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(TokenHeader)), []byte(s.Token)) != 1 {
			reply(w, http.StatusUnauthorized, map[string]any{"error": "token inválido"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) begin(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.state.Begins++
	s.mu.Unlock()
	s.tl.Add(timeline.Event{Kind: timeline.KindBegin, Message: "teste iniciado"})
	reply(w, http.StatusOK, map[string]any{})
}

func (s *Server) doSwitch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To string `json:"to"`
	}
	if !read(w, r, &in) {
		return
	}
	if in.To != "B" {
		reply(w, http.StatusBadRequest, map[string]any{"error": "switchTo aceita apenas 'B': o teste sempre começa na versão atual"})
		return
	}
	s.switchMu.Lock()
	defer s.switchMu.Unlock()
	if s.State().Switched {
		reply(w, http.StatusOK, map[string]any{})
		return
	}
	err := s.h.Switch(r.Context())
	s.mu.Lock()
	if err != nil {
		s.state.SwitchError = err.Error()
	} else {
		s.state.Switched = true
	}
	s.mu.Unlock()
	if err != nil {
		reply(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	reply(w, http.StatusOK, map[string]any{})
}

func (s *Server) event(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	}
	if !read(w, r, &in) {
		return
	}
	names := map[string]string{
		timeline.KindConsole:       "erro no console",
		timeline.KindPageError:     "exceção na página",
		timeline.KindRequestFailed: "requisição sem resposta",
	}
	anomaly, ok := names[in.Kind]
	if !ok {
		reply(w, http.StatusBadRequest, map[string]any{"error": "tipo de evento desconhecido"})
		return
	}
	if len(in.Message) > 2000 {
		in.Message = in.Message[:2000] + "…"
	}
	s.tl.Add(timeline.Event{Kind: in.Kind, Message: s.san.Text(in.Message), Anomaly: anomaly})
	reply(w, http.StatusOK, map[string]any{})
}

func (s *Server) probe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !read(w, r, &in) {
		return
	}
	value, err := s.h.Probe(r.Context(), in.Name)
	if err != nil {
		reply(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	shown, _ := json.Marshal(value)
	s.tl.Add(timeline.Event{
		Kind:    timeline.KindProbe,
		Message: in.Name + " = " + s.san.Body("application/json", shown),
	})
	reply(w, http.StatusOK, map[string]any{"value": value})
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		reply(w, http.StatusBadRequest, map[string]any{"error": "corpo inválido"})
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
