// Package launcher compila e sobe versões da aplicação.
package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BrunoBianchi/skew/internal/childenv"
	"github.com/BrunoBianchi/skew/internal/config"
)

const (
	containerDataDir = "/releaselab-data"
	stopGrace        = 5 * time.Second
)

// Version é uma versão já baixada, pronta para subir quantas vezes for preciso.
type Version struct {
	Name   string
	Spec   config.Version
	Dir    string // pasta da aplicação; vazia para image e url
	Pinned string // a imagem pelo digest do registro, que não muda como uma tag; vazio se ela só existe aqui
}

// RunEnv identifica a execução a que uma instância pertence.
type RunEnv struct {
	RunID   string
	DataDir string
	Log     io.Writer
}

func (r RunEnv) vars(version string) map[string]string {
	return map[string]string{
		"RELEASELAB":          "1",
		"RELEASELAB_RUN_ID":   r.RunID,
		"RELEASELAB_DATA_DIR": r.DataDir,
		"RELEASELAB_VERSION":  version,
	}
}

// Instance é uma versão em execução.
type Instance struct {
	URL  *url.URL
	stop func()
	done <-chan struct{} // fecha se o processo terminar; nil quando não há processo próprio
}

// Stop encerra a instância.
func (i *Instance) Stop() {
	if i.stop != nil {
		i.stop()
	}
}

// Prepare compila a versão ou baixa a imagem. Devolve uma identificação estável para o relatório.
func (v *Version) Prepare(ctx context.Context, log io.Writer) (string, error) {
	switch {
	case v.Spec.Image != "":
		return v.prepareImage(ctx, log)
	case v.Spec.URL != "":
		return v.Spec.URL, nil
	}
	if _, err := os.Stat(v.Dir); err != nil {
		return "", fmt.Errorf("a pasta da aplicação não existe na versão %s: %w", v.Name, err)
	}
	if v.Spec.Build == "" {
		return "", nil
	}
	env, err := expandAll(v.Spec.Env, nil)
	if err != nil {
		return "", err
	}
	env["RELEASELAB_VERSION"] = v.Name
	if err := Shell(ctx, v.Spec.Build, v.Dir, env, log); err != nil {
		return "", fmt.Errorf("o build falhou: %w", err)
	}
	return "", nil
}

func (v *Version) prepareImage(ctx context.Context, log io.Writer) (string, error) {
	image := v.Spec.Image
	inspect := func() (string, error) {
		format := "{{.Id}}{{range .RepoDigests}} {{.}}{{end}}"
		out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", format, "--", image).Output()
		if err != nil {
			return "", err
		}
		ids := strings.Fields(string(out))
		if len(ids) == 0 {
			return "", fmt.Errorf("o Docker não informou o ID da imagem %s", image)
		}
		if v.Pinned = registryDigest(image, ids[1:]); v.Pinned != "" {
			_, digest, _ := strings.Cut(v.Pinned, "@")
			return digest, nil
		}
		return ids[0], nil
	}
	if id, err := inspect(); err == nil {
		return id, nil
	}
	pull := exec.CommandContext(ctx, "docker", "pull", "--", image)
	pull.Stdout, pull.Stderr = log, log
	if err := pull.Run(); err != nil {
		return "", fmt.Errorf("não foi possível baixar a imagem %s: %w", image, err)
	}
	return inspect()
}

// registryDigest escolhe, entre os digests conhecidos, o do repositório de onde a imagem foi pedida.
func registryDigest(image string, digests []string) string {
	for _, d := range digests {
		if repo, _, ok := strings.Cut(d, "@"); ok && repo == imageRepo(image) {
			return d
		}
	}
	return ""
}

// imageRepo tira a tag e o digest e usa o nome curto do Docker Hub, como o Docker faz.
func imageRepo(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return strings.TrimPrefix(strings.TrimPrefix(image, "docker.io/"), "library/")
}

// Start sobe a versão e espera o health check.
func (v *Version) Start(ctx context.Context, run RunEnv) (*Instance, error) {
	var inst *Instance
	var err error
	switch {
	case v.Spec.URL != "":
		inst, err = v.external(run)
	case v.Spec.Image != "":
		inst, err = v.docker(ctx, run)
	case v.Spec.Static != "":
		inst, err = v.static()
	default:
		inst, err = v.process(run)
	}
	if err != nil {
		return nil, fmt.Errorf("a versão %s não subiu: %w", v.Name, err)
	}
	if err := v.waitHealthy(ctx, inst); err != nil {
		inst.Stop()
		return nil, fmt.Errorf("a versão %s não ficou pronta: %w", v.Name, err)
	}
	return inst, nil
}

func (v *Version) external(run RunEnv) (*Instance, error) {
	raw, err := childenv.Expand(v.Spec.URL, run.vars(v.Name))
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(raw)
	return &Instance{URL: u}, err
}

func (v *Version) process(run RunEnv) (*Instance, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	vars := run.vars(v.Name)
	vars["PORT"] = strconv.Itoa(port)
	env, err := expandAll(v.Spec.Env, vars)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("sh", "-c", v.Spec.Start)
	cmd.Dir = v.Dir
	cmd.Env = childenv.Build(env, vars)
	cmd.Stdout, cmd.Stderr = run.Log, run.Log
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	return &Instance{
		URL:  localURL(port),
		done: done,
		stop: func() { stopGroup(cmd.Process.Pid, done) },
	}, nil
}

func (v *Version) docker(ctx context.Context, run RunEnv) (*Instance, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	vars := run.vars(v.Name)
	env, err := expandAll(v.Spec.Env, vars)
	if err != nil {
		return nil, err
	}
	vars["RELEASELAB_DATA_DIR"] = containerDataDir
	vars["PORT"] = strconv.Itoa(v.Spec.Port)
	name := "releaselab-" + run.RunID + "-" + strings.ToLower(v.Name)
	args := []string{
		"run", "--detach", "--name", name, "--label", "releaselab=1",
		"--publish", fmt.Sprintf("127.0.0.1:%d:%d", port, v.Spec.Port),
		"--volume", run.DataDir + ":" + containerDataDir,
		"--add-host", "host.docker.internal:host-gateway",
	}
	// Os valores vão pelo ambiente do cliente docker, fora da lista de processos.
	for _, m := range []map[string]string{env, vars} {
		for k := range m {
			args = append(args, "--env", k)
		}
	}
	for _, a := range v.Spec.DockerArgs {
		a, err := childenv.Expand(a, run.vars(v.Name))
		if err != nil {
			return nil, err
		}
		args = append(args, a)
	}
	cmd := exec.CommandContext(ctx, "docker", append(args, v.Spec.Image)...)
	cmd.Env = childenv.Build(env, vars)
	out, err := cmd.CombinedOutput()
	stop := func() {
		if logs, err := exec.Command("docker", "logs", name).CombinedOutput(); err == nil {
			run.Log.Write(logs)
		}
		exec.Command("docker", "rm", "--force", "--volumes", name).Run()
	}
	if err != nil {
		stop()
		return nil, fmt.Errorf("docker run: %s", strings.TrimSpace(string(out)))
	}
	done := make(chan struct{})
	go func() { exec.Command("docker", "wait", name).Run(); close(done) }()
	return &Instance{URL: localURL(port), stop: stop, done: done}, nil
}

func (v *Version) static() (*Instance, error) {
	dir := filepath.Join(v.Dir, v.Spec.Static)
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		return nil, fmt.Errorf("static: não há index.html em %s", v.Spec.Static)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: spa(dir)}
	go srv.Serve(ln)
	return &Instance{URL: localURL(ln.Addr().(*net.TCPAddr).Port), stop: func() { srv.Close() }}, nil
}

// spa serve arquivos e devolve index.html para rotas da aplicação. Um arquivo que não
// existe responde 404, como faz um servidor bem configurado.
func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := filepath.Join(dir, filepath.FromSlash(filepath.Clean("/"+r.URL.Path)))
		info, err := os.Stat(clean)
		exists := err == nil && !info.IsDir()
		if !exists && filepath.Ext(r.URL.Path) == "" {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		files.ServeHTTP(w, r)
	})
}

func (v *Version) waitHealthy(ctx context.Context, inst *Instance) error {
	ctx, cancel := context.WithTimeout(ctx, v.Spec.HealthTimeout)
	defer cancel()
	health := v.Spec.Health
	limit := 400
	if health == "" {
		// Sem rota declarada, basta o servidor responder: muitas APIs devolvem 404 em "/".
		health, limit = "/", 500
	}
	target := strings.TrimSuffix(inst.URL.String(), "/") + health
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	last := errors.New("sem resposta")
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		if res, err := client.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode < limit {
				return nil
			}
			last = fmt.Errorf("HTTP %d", res.StatusCode)
		}
		select {
		case <-inst.done:
			return errors.New("o processo terminou antes do health check; veja o log do servidor")
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("health check em %s falhou por %s (%v)", health, v.Spec.HealthTimeout, last)
			}
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// Shell executa um comando e espera ele terminar, encerrando os filhos se ctx for cancelado.
func Shell(ctx context.Context, command, dir string, env map[string]string, out io.Writer) error {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, out, out
	cmd.Env = childenv.Build(env)
	return RunGroup(ctx, cmd)
}

// RunGroup executa cmd em um grupo próprio, para que nenhum processo neto sobreviva.
func RunGroup(ctx context.Context, cmd *exec.Cmd) error {
	ownGroup(cmd)
	// Um neto em segundo plano herda a saída; sem o limite, Wait esperaria por ele para sempre.
	cmd.WaitDelay = stopGrace
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	var err error
	go func() { err = cmd.Wait(); close(done) }()
	select {
	case <-done:
		return err
	case <-ctx.Done():
		stopGroup(cmd.Process.Pid, done)
		return ctx.Err()
	}
}

func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func stopGroup(pid int, done <-chan struct{}) {
	syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(stopGrace):
	}
	// O shell pode sair antes dos filhos; garante que o grupo inteiro terminou.
	syscall.Kill(-pid, syscall.SIGKILL)
	<-done
}

func expandAll(env, vars map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(env))
	for k, val := range env {
		e, err := childenv.Expand(val, vars)
		if err != nil {
			return nil, fmt.Errorf("env.%s: %w", k, err)
		}
		out[k] = e
	}
	return out, nil
}

func localURL(port int) *url.URL {
	return &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
