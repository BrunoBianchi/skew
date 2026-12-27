// Package proxy mantém uma origem única enquanto a versão por trás dela muda.
package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BrunoBianchi/skew/internal/sanitize"
	"github.com/BrunoBianchi/skew/internal/timeline"
)

const (
	maxBody    = 16 << 10
	closeGrace = 2 * time.Second
)

// Upstream é a versão que atende as requisições.
type Upstream struct {
	Version string
	URL     *url.URL
}

// Options configura o proxy.
type Options struct {
	Origin        string
	Timeline      *timeline.Timeline
	Sanitizer     *sanitize.Sanitizer
	CaptureBodies bool
}

// Proxy encaminha cada requisição para o upstream ativo no momento em que ela chega.
type Proxy struct {
	opt      Options
	origin   string
	active   atomic.Pointer[Upstream]
	server   *http.Server
	upstream *http.Transport
}

type exchange struct {
	event int
	up    *Upstream
	start time.Time
	body  *capture
}

type ctxKey struct{}

// Start abre a porta em 127.0.0.1. Sem porta na origem, uma livre é escolhida.
func Start(opt Options, first *Upstream) (*Proxy, error) {
	u, err := url.Parse(opt.Origin)
	if err != nil {
		return nil, err
	}
	port := u.Port()
	if port == "" {
		port = "0"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return nil, fmt.Errorf("não foi possível abrir a origem %s: %w", opt.Origin, err)
	}
	p := &Proxy{opt: opt}
	p.active.Store(first)
	p.origin = "http://" + net.JoinHostPort(u.Hostname(), fmt.Sprint(ln.Addr().(*net.TCPAddr).Port))
	// Transporte próprio: o proxy de saída do ambiente não deve interceptar tráfego local.
	p.upstream = &http.Transport{MaxIdleConnsPerHost: 32, DisableCompression: true}

	rp := &httputil.ReverseProxy{
		Transport:      p.upstream,
		FlushInterval:  -1,
		ErrorLog:       log.New(io.Discard, "", 0),
		Rewrite:        rewrite,
		ModifyResponse: p.onResponse,
		ErrorHandler:   p.onError,
	}
	p.server = &http.Server{
		ReadHeaderTimeout: 30 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ex := p.begin(r)
			defer p.finish(ex)
			rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, ex)))
		}),
	}
	go p.server.Serve(ln)
	return p, nil
}

// Origin é o endereço que o navegador usa durante toda a execução.
func (p *Proxy) Origin() string { return p.origin }

// Active devolve o upstream atual.
func (p *Proxy) Active() *Upstream { return p.active.Load() }

// Switch passa a encaminhar novas requisições para up.
func (p *Proxy) Switch(up *Upstream) { p.active.Store(up) }

// Close espera as respostas em andamento, para que a linha do tempo fique completa, e encerra o proxy.
func (p *Proxy) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), closeGrace)
	defer cancel()
	p.server.Shutdown(ctx)
	p.server.Close()
	p.upstream.CloseIdleConnections()
}

func (p *Proxy) begin(r *http.Request) *exchange {
	ex := &exchange{up: p.active.Load(), start: time.Now()}
	ex.event = p.opt.Timeline.Add(timeline.Event{
		Kind:     timeline.KindRequest,
		Version:  ex.up.Version,
		Method:   r.Method,
		Path:     p.opt.Sanitizer.URL(r.URL),
		Resource: resource(r),
	})
	if p.opt.CaptureBodies && r.Body != nil && r.Body != http.NoBody && r.Method != http.MethodGet && r.Method != http.MethodHead {
		ex.body = &capture{ReadCloser: r.Body}
		r.Body = ex.body
	}
	return ex
}

func (p *Proxy) finish(ex *exchange) {
	p.opt.Timeline.Update(ex.event, func(e *timeline.Event) {
		e.DurationMs = time.Since(ex.start).Milliseconds()
	})
}

func rewrite(r *httputil.ProxyRequest) {
	ex := r.In.Context().Value(ctxKey{}).(*exchange)
	r.SetURL(ex.up.URL)
	r.SetXForwarded()
	// A aplicação enxerga a origem pública, como atrás de um balanceador.
	r.Out.Host = r.In.Host
}

func (p *Proxy) onResponse(res *http.Response) error {
	ex := res.Request.Context().Value(ctxKey{}).(*exchange)
	ct := res.Header.Get("Content-Type")
	p.opt.Timeline.Update(ex.event, func(e *timeline.Event) {
		e.Status = res.StatusCode
		e.ContentType = ct
		e.Anomaly = anomaly(e.Resource, res.StatusCode, ct)
		if ex.body != nil {
			e.RequestBody = ex.body.text(p.opt.Sanitizer, res.Request.Header.Get("Content-Type"), "")
		}
	})
	if p.opt.CaptureBodies && res.StatusCode >= 400 && res.Body != nil {
		res.Body = &capture{ReadCloser: res.Body, onClose: func(c *capture) {
			body := c.text(p.opt.Sanitizer, ct, res.Header.Get("Content-Encoding"))
			p.opt.Timeline.Update(ex.event, func(e *timeline.Event) { e.ResponseBody = body })
		}}
	}
	return nil
}

func (p *Proxy) onError(w http.ResponseWriter, r *http.Request, err error) {
	ex := r.Context().Value(ctxKey{}).(*exchange)
	// Navegador desistiu da requisição (navegação, fechamento da aba): não é falha do servidor.
	if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
		p.opt.Timeline.Update(ex.event, func(e *timeline.Event) { e.Message = "cancelada pelo navegador" })
		return
	}
	p.opt.Timeline.Update(ex.event, func(e *timeline.Event) {
		e.Status = http.StatusBadGateway
		e.Anomaly = "a versão " + ex.up.Version + " não respondeu"
		e.Message = p.opt.Sanitizer.Text(err.Error())
	})
	http.Error(w, "releaselab: a versão "+ex.up.Version+" não respondeu", http.StatusBadGateway)
}

// resource diz o que o navegador pediu. Origens http que não são localhost não recebem
// Sec-Fetch-Dest; nesse caso a extensão é o melhor indício.
func resource(r *http.Request) string {
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" {
		return dest
	}
	switch path.Ext(r.URL.Path) {
	case ".js", ".mjs":
		return "script"
	case ".css":
		return "style"
	}
	return ""
}

func anomaly(resource string, status int, contentType string) string {
	if status >= 400 {
		return fmt.Sprintf("HTTP %d", status)
	}
	mt, _, _ := mime.ParseMediaType(contentType)
	if mt == "text/html" {
		switch resource {
		case "script", "style", "worker", "serviceworker":
			return "o navegador pediu " + resource + " e recebeu HTML"
		}
	}
	return ""
}

// capture guarda o início de um corpo enquanto ele passa, sem atrasar o fluxo.
type capture struct {
	io.ReadCloser
	mu      sync.Mutex // o servidor pode responder antes de o corpo terminar de ser lido
	buf     bytes.Buffer
	over    bool
	onClose func(*capture)
}

func (c *capture) Read(b []byte) (int, error) {
	n, err := c.ReadCloser.Read(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := maxBody - c.buf.Len(); n > room {
		c.over = true
		c.buf.Write(b[:room])
	} else {
		c.buf.Write(b[:n])
	}
	return n, err
}

func (c *capture) Close() error {
	err := c.ReadCloser.Close()
	if c.onClose != nil {
		c.onClose(c)
		c.onClose = nil
	}
	return err
}

func (c *capture) text(s *sanitize.Sanitizer, contentType, encoding string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.over {
		return "[omitido: maior que 16 KB]"
	}
	body := c.buf.Bytes()
	switch strings.ToLower(encoding) {
	case "":
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return "[omitido: gzip inválido]"
		}
		if body, err = io.ReadAll(io.LimitReader(zr, maxBody+1)); err != nil || len(body) > maxBody {
			return "[omitido]"
		}
	default:
		return "[omitido: codificação " + encoding + "]"
	}
	return s.Body(contentType, body)
}
