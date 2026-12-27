package proxy

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BrunoBianchi/skew/internal/sanitize"
	"github.com/BrunoBianchi/skew/internal/timeline"
)

func upstream(t *testing.T, name string, h http.HandlerFunc) *Upstream {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	return &Upstream{Version: name, URL: u}
}

func start(t *testing.T, up *Upstream) (*Proxy, *timeline.Timeline) {
	t.Helper()
	tl := timeline.New()
	p, err := Start(Options{Origin: "http://localhost", Timeline: tl, Sanitizer: sanitize.New(nil, nil), CaptureBodies: true}, up)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p, tl
}

func get(t *testing.T, url string) string {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func say(s string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, s, " ", r.Host) }
}

func TestSwitchKeepsOriginAndFinishesInFlight(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	a := upstream(t, "A", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lento" {
			close(arrived)
			<-release
		}
		say("A")(w, r)
	})
	p, tl := start(t, a)
	host := strings.TrimPrefix(p.Origin(), "http://")

	slow := make(chan string, 1)
	go func() {
		res, err := http.Get(p.Origin() + "/lento")
		if err != nil {
			slow <- err.Error()
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		slow <- string(b)
	}()
	<-arrived
	p.Switch(upstream(t, "B", say("B")))
	if got := get(t, p.Origin()+"/"); got != "B "+host {
		t.Errorf("depois da troca: %q, esperado B com a origem pública %s", got, host)
	}
	close(release)
	if got := <-slow; got != "A "+host {
		t.Errorf("a requisição em andamento mudou de versão: %q", got)
	}
	if ev := tl.Snapshot(); ev[0].Version != "A" || ev[1].Version != "B" {
		t.Errorf("versões registradas: %s, %s", ev[0].Version, ev[1].Version)
	}
}

func TestRecordsSanitizedBodiesOnError(t *testing.T) {
	a := upstream(t, "A", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(400)
		zw := gzip.NewWriter(w)
		io.WriteString(zw, `{"error":"campo quantity ausente"}`)
		zw.Close()
	})
	p, tl := start(t, a)
	res, err := http.Post(p.Origin()+"/api", "application/json", strings.NewReader(`{"quantidade":10,"senha":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	p.Close()
	e := tl.Snapshot()[0]
	if e.Status != 400 || e.Anomaly != "HTTP 400" ||
		e.RequestBody != `{"quantidade":10,"senha":"[REMOVIDO]"}` || e.ResponseBody != `{"error":"campo quantity ausente"}` {
		t.Errorf("evento inesperado: %+v", e)
	}
}

func TestLargeBodyPassesThroughUnrecorded(t *testing.T) {
	want := 3 * maxBody
	a := upstream(t, "A", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		fmt.Fprint(w, len(b))
	})
	p, tl := start(t, a)
	res, err := http.Post(p.Origin(), "application/json", strings.NewReader(strings.Repeat("x", want)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if b, _ := io.ReadAll(res.Body); string(b) != fmt.Sprint(want) {
		t.Errorf("a aplicação recebeu %s bytes, esperado %d", b, want)
	}
	if got := tl.Snapshot()[0].RequestBody; !strings.HasPrefix(got, "[omitido") {
		t.Errorf("corpo grande foi gravado: %.40s", got)
	}
}

func TestAnomalies(t *testing.T) {
	for _, c := range []struct {
		resource    string
		status      int
		contentType string
		want        bool
	}{
		{"script", 200, "text/html; charset=utf-8", true},
		{"script", 200, "text/javascript", false},
		{"document", 200, "text/html", false},
		{"document", 404, "text/html", true},
		{"script", 304, "", false},
	} {
		if got := anomaly(c.resource, c.status, c.contentType) != ""; got != c.want {
			t.Errorf("anomaly(%+v) = %v", c, got)
		}
	}
}

func TestDeadUpstreamIsReported(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	u, _ := url.Parse("http://" + ln.Addr().String())
	ln.Close()
	p, tl := start(t, &Upstream{Version: "B", URL: u})
	res, err := http.Get(p.Origin())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if e := tl.Snapshot()[0]; res.StatusCode != 502 || !strings.Contains(e.Anomaly, "versão B") {
		t.Errorf("HTTP %d, evento %+v", res.StatusCode, e)
	}
}

func TestStreamingAndUpgrade(t *testing.T) {
	a := upstream(t, "A", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			conn, rw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: eco\r\n\r\n")
			rw.Flush()
			line, _ := rw.ReadString('\n')
			rw.WriteString("eco " + line)
			rw.Flush()
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: 1\n")
		http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
	p, _ := start(t, a)

	res, err := http.Get(p.Origin() + "/sse")
	if err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(res.Body).ReadString('\n'); line != "data: 1\n" {
		t.Errorf("SSE não foi entregue imediatamente: %q", line)
	}
	res.Body.Close()

	conn, err := net.Dial("tcp", strings.Replace(strings.TrimPrefix(p.Origin(), "http://"), "localhost", "127.0.0.1", 1))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(conn, "GET /ws HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: eco\r\n\r\n")
	br := bufio.NewReader(conn)
	upgraded, err := http.ReadResponse(br, nil)
	if err != nil || upgraded.StatusCode != 101 {
		t.Fatalf("upgrade recusado: %v, %+v", err, upgraded)
	}
	// Uma conexão aberta continua na versão antiga depois da troca.
	p.Switch(upstream(t, "B", say("B")))
	fmt.Fprint(conn, "oi\n")
	b, _ := br.ReadString('\n')
	if !strings.HasSuffix(b, "eco oi\n") {
		t.Errorf("upgrade falhou: %q", b)
	}
}
