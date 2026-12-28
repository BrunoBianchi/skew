// Package upload envia resultados ao servidor do ReleaseLab. Nada aqui muda o veredito de uma execução.
package upload

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BrunoBianchi/skew/internal/api"
	"github.com/BrunoBianchi/skew/internal/report"
)

// Variáveis que ligam o envio. O endereço nunca vem do releaselab.yml: um pull request poderia trocá-lo e
// receber o token.
const (
	EnvURL   = "RELEASELAB_SERVER_URL"
	EnvToken = "RELEASELAB_SERVER_TOKEN"
)

// maxPending limita a fila local. Os mais antigos saem primeiro.
const maxPending = 20

// Client fala com um servidor.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// FromEnv devolve nil quando nenhum servidor foi configurado.
func FromEnv() (*Client, error) {
	address, token := os.Getenv(EnvURL), os.Getenv(EnvToken)
	switch {
	case address == "":
		return nil, nil
	case token == "":
		return nil, fmt.Errorf("%s está definida, mas %s não", EnvURL, EnvToken)
	}
	return New(address, token)
}

// New valida o endereço. O token só trafega por HTTPS, a não ser na própria máquina.
func New(address, token string) (*Client, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("%s não é um endereço válido", EnvURL)
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme == "http" && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("%s precisa usar https://: o token seria enviado sem proteção", EnvURL)
	}
	return &Client{
		base:  strings.TrimSuffix(address, "/"),
		token: token,
		// Um redirecionamento poderia levar o token e o relatório a outro lugar.
		http: &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// StatusError é uma resposta de erro do servidor.
type StatusError struct {
	Status  int
	Message string
	body    []byte
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("o servidor respondeu HTTP %d: %s", e.Status, e.Message)
}

// permanent diz se repetir o pedido daria no mesmo.
func permanent(err error) bool {
	var s *StatusError
	return errors.As(err, &s) && s.Status >= 400 && s.Status < 500 && s.Status != http.StatusRequestTimeout && s.Status != http.StatusTooManyRequests &&
		s.Status != http.StatusUnauthorized && s.Status != http.StatusForbidden
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, size int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "releaselab")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, api.MaxReport))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e api.Error
		_ = json.Unmarshal(raw, &e)
		return &StatusError{res.StatusCode, cmp.Or(e.Message, http.StatusText(res.StatusCode)), raw}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (c *Client) json(ctx context.Context, method, path string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return c.do(ctx, method, path, bytes.NewReader(raw), int64(len(raw)), out)
}

// Started avisa que o teste começou.
func (c *Client) Started(ctx context.Context, project string, at time.Time, about report.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.json(ctx, http.MethodPost, "/v1/projects/"+url.PathEscape(project)+"/started", api.Started{Context: about, StartedAt: at}, nil)
}

// Gate pergunta se a candidata foi aprovada. Uma reprovação volta sem erro, com Approved falso.
func (c *Client) Gate(ctx context.Context, project, candidate, baseline string) (*api.Gate, error) {
	path := "/v1/projects/" + url.PathEscape(project) + "/gates/" + url.PathEscape(candidate)
	if baseline != "" {
		path += "?baseline=" + url.QueryEscape(baseline)
	}
	var g api.Gate
	err := c.do(ctx, http.MethodGet, path, nil, 0, &g)
	// O servidor só responde 200 a uma candidata aprovada. A reprovada volta como conflito, com a explicação.
	if s := new(StatusError); errors.As(err, &s) && s.Status == http.StatusConflict {
		err = json.Unmarshal(s.body, &g)
		g.Approved = false
	}
	return &g, err
}

// Send envia o relatório que está em dir e os arquivos que o servidor ainda não tem. Sem evidence, o
// relatório vai sem screenshots, traces e logs.
func (c *Client) Send(ctx context.Context, dir string, evidence bool) (*api.Release, error) {
	raw, err := os.ReadFile(filepath.Join(dir, report.File))
	if err != nil {
		return nil, err
	}
	rep, err := report.Decode(raw)
	if err != nil {
		return nil, err
	}
	if !evidence {
		rep = rep.WithoutEvidence()
	}
	var got api.Received
	if err := c.json(ctx, http.MethodPost, "/v1/releases", rep, &got); err != nil {
		return nil, err
	}
	for _, name := range got.MissingEvidence {
		if !slices.ContainsFunc(rep.Files(), func(e report.Evidence) bool { return e.Path == name }) {
			return nil, fmt.Errorf("o servidor pediu um arquivo que não é do relatório: %q", name)
		}
		if err := c.file(ctx, got.Release.ID, dir, name); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return &got.Release, nil
}

func (c *Client) file(ctx context.Context, release, dir, name string) error {
	// OpenRoot impede que um link simbólico no relatório leve a um arquivo de fora.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > api.MaxEvidence {
		return nil
	}
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return c.do(ctx, http.MethodPut, "/v1/releases/"+release+"/"+strings.Join(parts, "/"), f, info.Size(), nil)
}

// Queue guarda, em uma pasta, relatórios que não puderam ser enviados.
type Queue struct{ Dir string }

// Add copia o relatório para a fila e devolve quantos esperam.
func (q Queue) Add(dir string, evidence bool) (int, error) {
	raw, err := os.ReadFile(filepath.Join(dir, report.File))
	if err != nil {
		return 0, err
	}
	target := filepath.Join(q.Dir, time.Now().UTC().Format("20060102T150405.000000000"))
	if evidence {
		err = os.CopyFS(filepath.Join(target, report.EvidenceDir), os.DirFS(filepath.Join(dir, report.EvidenceDir)))
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	if err = errors.Join(err, os.MkdirAll(target, 0o755)); err != nil {
		return 0, err
	}
	// O relatório vai por último: uma pasta sem ele é uma cópia interrompida e é ignorada.
	if err := os.WriteFile(filepath.Join(target, report.File), raw, 0o644); err != nil {
		return 0, err
	}
	list, err := q.list()
	for len(list) > maxPending {
		os.RemoveAll(list[0])
		list = list[1:]
	}
	return len(list), err
}

func (q Queue) list() (out []string, err error) {
	entries, err := os.ReadDir(q.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	for _, e := range entries {
		dir := filepath.Join(q.Dir, e.Name())
		if _, err := os.Stat(filepath.Join(dir, report.File)); err == nil {
			out = append(out, dir)
		}
	}
	return out, err
}

// Flush envia o que está na fila, do mais antigo ao mais novo, e para na primeira falha de conexão.
func (q Queue) Flush(ctx context.Context, c *Client) (sent, left int, err error) {
	list, err := q.list()
	if err != nil {
		return 0, 0, err
	}
	var rejected []error
	for i, dir := range list {
		_, statErr := os.Stat(filepath.Join(dir, report.EvidenceDir))
		_, err := c.Send(ctx, dir, statErr == nil)
		if err != nil && !permanent(err) {
			return sent, len(list) - i, errors.Join(append(rejected, err)...)
		}
		// O que o servidor recusa de vez seria recusado sempre; não fica preso na fila.
		if err != nil {
			rejected = append(rejected, fmt.Errorf("%s descartado: %w", filepath.Base(dir), err))
		} else {
			sent++
		}
		if err := os.RemoveAll(dir); err != nil {
			return sent, len(list) - i, err
		}
	}
	return sent, 0, errors.Join(rejected...)
}
