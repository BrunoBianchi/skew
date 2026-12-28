// Package config lê, completa e valida o releaselab.yml.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/BrunoBianchi/skew/internal/verdict"
)

const (
	defaultHealthTimeout = 60 * time.Second
	defaultTestTimeout   = 5 * time.Minute
)

// Config é o conteúdo do releaselab.yml.
type Config struct {
	Project    string             `yaml:"project"`
	Origin     string             `yaml:"origin"`
	App        Version            `yaml:"app"`
	Versions   map[string]Version `yaml:"versions"`
	Playwright Playwright         `yaml:"playwright"`
	Scenarios  []Scenario         `yaml:"scenarios"`
	Repeat     int                `yaml:"repeat"`
	Profiles   map[string]Profile `yaml:"profiles"`
	Hooks      Hooks              `yaml:"hooks"`
	Probes     map[string]Probe   `yaml:"probes"`
	Policy     Policy             `yaml:"policy"`
	Privacy    Privacy            `yaml:"privacy"`

	// Os campos abaixo são preenchidos por Load.
	File        string        `yaml:"-"`
	Dir         string        `yaml:"-"`
	Profile     string        `yaml:"-"` // perfil escolhido, se houver
	Partial     bool          `yaml:"-"` // a execução deixa de fora cenários ou transições
	MaxDuration time.Duration `yaml:"-"` // limite de tempo do perfil
}

// Version descreve de onde vem e como subir uma versão da aplicação.
type Version struct {
	Label string `yaml:"label"`

	Git   string `yaml:"git"`
	Repo  string `yaml:"repo"`
	Path  string `yaml:"path"`
	Image string `yaml:"image"`
	URL   string `yaml:"url"`

	Build  string `yaml:"build"`
	Start  string `yaml:"start"`
	Static string `yaml:"static"`

	Port       int      `yaml:"port"`
	DockerArgs []string `yaml:"docker_args"`

	Env           map[string]string `yaml:"env"`
	Health        string            `yaml:"health"`
	HealthTimeout time.Duration     `yaml:"health_timeout"`
}

// Playwright localiza os testes existentes do projeto, em Node ou em Python.
type Playwright struct {
	Dir     string        `yaml:"dir"`
	Config  string        `yaml:"config"`
	Project string        `yaml:"project"`
	Python  string        `yaml:"python"`
	Timeout time.Duration `yaml:"timeout"`
}

// Scenario é uma jornada executada em cada transição.
type Scenario struct {
	ID          string   `yaml:"id"`
	Test        string   `yaml:"test"`
	Grep        string   `yaml:"grep"`
	Transitions []string `yaml:"transitions"`
	Repeat      int      `yaml:"repeat"`
	Critical    *bool    `yaml:"critical"`
}

// Required diz se o cenário pode reprovar a entrega. É o padrão.
func (s Scenario) Required() bool { return s.Critical == nil || *s.Critical }

// Profile ajusta o tamanho da execução ao momento: rápida antes do push, completa antes da release.
type Profile struct {
	Transitions []string      `yaml:"transitions"`
	Repeat      int           `yaml:"repeat"`
	MaxDuration time.Duration `yaml:"max_duration"`
}

var builtinProfiles = map[string]Profile{
	"quick":   {Transitions: []string{verdict.Transition}, MaxDuration: 3 * time.Minute},
	"release": {Transitions: verdict.Transitions, MaxDuration: 15 * time.Minute},
}

// Hooks são comandos de shell executados na pasta do releaselab.yml.
type Hooks struct {
	Setup      string `yaml:"setup"`
	BeforeEach string `yaml:"before_each"`
	Teardown   string `yaml:"teardown"`
}

// Probe é uma verificação somente leitura chamada pelo teste.
type Probe struct {
	Command string `yaml:"command"`
	HTTP    string `yaml:"http"`
	Field   string `yaml:"field"`
}

// Policy define quais vereditos não bloqueiam a entrega.
type Policy struct {
	Allow []string `yaml:"allow"`
}

// Privacy controla o que o proxy grava e o que sai da máquina.
type Privacy struct {
	RedactKeys    []string `yaml:"redact_keys"`
	CaptureBodies *bool    `yaml:"capture_bodies"`
	SendEvidence  bool     `yaml:"send_evidence"`
}

// Overrides são os valores vindos da linha de comando.
type Overrides struct {
	RefA, RefB     string
	ImageA, ImageB string
	Profile        string
	Scenario       string
	Transition     string
	Repeat         int
}

// Load lê o arquivo, aplica os overrides e os padrões e valida o resultado.
func Load(file string, o Overrides) (*Config, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("não foi possível ler a configuração: %w", err)
	}
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	c.File, c.Dir = file, filepath.Dir(abs)

	if err := c.applyOverrides(o); err != nil {
		return nil, err
	}
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s:\n%w", file, err)
	}
	return &c, nil
}

func (c *Config) applyOverrides(o Overrides) error {
	if c.Versions == nil {
		c.Versions = map[string]Version{}
	}
	for _, x := range []struct{ name, ref, image string }{{"A", o.RefA, o.ImageA}, {"B", o.RefB, o.ImageB}} {
		if x.ref == "" && x.image == "" {
			continue
		}
		if x.ref != "" && x.image != "" {
			return fmt.Errorf("versão %s: informe uma ref ou uma imagem, não as duas", x.name)
		}
		v := c.Versions[x.name]
		v.Git, v.Image, v.URL = x.ref, x.image, ""
		c.Versions[x.name] = v
	}
	if o.Profile != "" {
		if err := c.applyProfile(o.Profile); err != nil {
			return err
		}
	}
	if o.Repeat != 0 {
		c.Repeat = o.Repeat
		for i := range c.Scenarios {
			c.Scenarios[i].Repeat = 0
		}
	}
	if o.Scenario != "" {
		i := slices.IndexFunc(c.Scenarios, func(s Scenario) bool { return s.ID == o.Scenario })
		if i < 0 {
			return fmt.Errorf("cenário %q não existe em %s", o.Scenario, c.File)
		}
		// O cenário escolhido é o que a pessoa quer saber se passa.
		c.Partial = c.Partial || len(c.Scenarios) > 1
		c.Scenarios = c.Scenarios[i : i+1]
		c.Scenarios[0].Critical = nil
	}
	if o.Transition != "" {
		c.Partial = true
		for i := range c.Scenarios {
			c.Scenarios[i].Transitions = []string{o.Transition}
		}
	}
	return nil
}

// ProfileNames lista os perfis que esta configuração aceita.
func (c *Config) ProfileNames() []string {
	names := map[string]Profile{}
	maps.Copy(names, builtinProfiles)
	maps.Copy(names, c.Profiles)
	return slices.Sorted(maps.Keys(names))
}

func (c *Config) applyProfile(name string) error {
	p, builtin := builtinProfiles[name]
	custom, ok := c.Profiles[name]
	if !ok && !builtin {
		return fmt.Errorf("perfil %q não existe em %s", name, c.File)
	}
	if custom.Transitions != nil {
		p.Transitions = custom.Transitions
	}
	if custom.Repeat != 0 {
		p.Repeat = custom.Repeat
	}
	if custom.MaxDuration != 0 {
		p.MaxDuration = custom.MaxDuration
	}
	c.Profile, c.MaxDuration = name, p.MaxDuration
	c.Partial = p.Transitions != nil && len(p.Transitions) < len(verdict.Transitions)
	for i := range c.Scenarios {
		if p.Transitions != nil {
			c.Scenarios[i].Transitions = slices.Clone(p.Transitions)
		}
		if p.Repeat != 0 {
			c.Scenarios[i].Repeat = p.Repeat
		}
	}
	return nil
}

func (c *Config) applyDefaults() {
	if c.Origin == "" {
		c.Origin = "http://localhost"
	}
	if c.Repeat == 0 {
		c.Repeat = 1
	}
	if c.Playwright.Dir == "" {
		c.Playwright.Dir = "."
	}
	if c.Playwright.Timeout == 0 {
		c.Playwright.Timeout = defaultTestTimeout
	}
	// Sem versão B declarada, a candidata é o código que está na pasta.
	if _, ok := c.Versions["B"]; !ok {
		c.Versions["B"] = Version{}
	}
	for name, v := range c.Versions {
		c.Versions[name] = merge(v, c.App)
	}
	for i := range c.Scenarios {
		s := &c.Scenarios[i]
		if len(s.Transitions) == 0 {
			s.Transitions = slices.Clone(verdict.Transitions)
		}
		if s.Repeat == 0 {
			s.Repeat = c.Repeat
		}
	}
}

// merge completa v com os valores comuns de app. A origem do código (git, image, url)
// só é herdada quando a versão não escolhe outra.
func merge(v, app Version) Version {
	if v.Git == "" && v.Image == "" && v.URL == "" {
		v.Git, v.Image, v.URL = app.Git, app.Image, app.URL
	}
	str := func(dst *string, def string) {
		if *dst == "" {
			*dst = def
		}
	}
	if v.Image == "" && v.URL == "" {
		str(&v.Repo, app.Repo)
		str(&v.Path, app.Path)
		str(&v.Build, app.Build)
		if v.Start == "" && v.Static == "" {
			v.Start, v.Static = app.Start, app.Static
		}
	}
	str(&v.Health, app.Health)
	if v.Port == 0 {
		v.Port = app.Port
	}
	if v.DockerArgs == nil {
		v.DockerArgs = app.DockerArgs
	}
	if v.HealthTimeout == 0 {
		v.HealthTimeout = app.HealthTimeout
	}
	if v.HealthTimeout == 0 {
		v.HealthTimeout = defaultHealthTimeout
	}
	env := map[string]string{}
	for k, val := range app.Env {
		env[k] = val
	}
	for k, val := range v.Env {
		env[k] = val
	}
	v.Env = env
	return v
}

var (
	idPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
)

func (c *Config) validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf("  - "+format, args...)) }

	if c.Project == "" {
		bad("project é obrigatório")
	}
	if c.App.Label != "" {
		bad("app não aceita label: cada versão tem o seu nome")
	}
	if u, err := url.Parse(c.Origin); err != nil || u.Scheme != "http" || u.Hostname() == "" || (u.Path != "" && u.Path != "/") {
		bad("origin deve ser um endereço http:// sem caminho, como http://localhost:8080")
	}
	for name := range c.Versions {
		if name != "A" && name != "B" {
			bad("versions aceita apenas A e B, não %q", name)
		}
	}
	if _, ok := c.Versions["A"]; !ok {
		bad("versions.A é obrigatória: é a versão em uso hoje")
	}
	for _, name := range []string{"A", "B"} {
		if v, ok := c.Versions[name]; ok {
			v.validate(func(f string, a ...any) { bad("versions."+name+": "+f, a...) })
		}
	}
	if len(c.Scenarios) == 0 {
		bad("declare pelo menos um cenário em scenarios")
	}
	if len(c.Scenarios) > 0 && !slices.ContainsFunc(c.Scenarios, Scenario.Required) {
		bad("pelo menos um cenário precisa ser critical, senão nada reprova a entrega")
	}
	for name, p := range c.Profiles {
		if !idPattern.MatchString(name) {
			bad("perfil %q: use letras, números, ponto, hífen ou sublinhado", name)
		}
		if p.Repeat < 0 || p.MaxDuration < 0 {
			bad("perfil %s: repeat e max_duration não podem ser negativos", name)
		}
		for _, t := range p.Transitions {
			if !slices.Contains(verdict.Transitions, t) {
				bad("perfil %s: transição %q não é suportada (use A-A, B-B ou A-B)", name, t)
			}
		}
	}
	seen := map[string]bool{}
	for i, s := range c.Scenarios {
		label := s.ID
		if !idPattern.MatchString(s.ID) {
			label = fmt.Sprintf("#%d", i+1)
			bad("cenário %s: id deve usar letras, números, ponto, hífen ou sublinhado", label)
		}
		if seen[s.ID] {
			bad("cenário %s: id repetido", label)
		}
		seen[s.ID] = true
		if s.Test == "" {
			bad("cenário %s: test é obrigatório", label)
		}
		if s.Repeat < 1 {
			bad("cenário %s: repeat deve ser pelo menos 1", label)
		}
		for j, t := range s.Transitions {
			if !slices.Contains(verdict.Transitions, t) {
				bad("cenário %s: transição %q não é suportada (use A-A, B-B ou A-B)", label, t)
			}
			if slices.Contains(s.Transitions[:j], t) {
				bad("cenário %s: transição %s repetida; use repeat", label, t)
			}
		}
	}
	for name, p := range c.Probes {
		if (p.Command == "") == (p.HTTP == "") {
			bad("probe %s: informe command ou http", name)
		}
		if p.HTTP != "" && !strings.HasPrefix(p.HTTP, "/") {
			bad("probe %s: http deve ser um caminho, como /api/pedidos/total", name)
		}
	}
	for _, s := range c.Policy.Allow {
		if !slices.Contains([]string{"FLAKY", "INCONCLUSIVE"}, s) {
			bad("policy.allow aceita FLAKY e INCONCLUSIVE, não %q", s)
		}
	}
	return errors.Join(errs...)
}

func (v Version) validate(bad func(string, ...any)) {
	sources := 0
	for _, s := range []string{v.Git, v.Image, v.URL} {
		if s != "" {
			sources++
		}
	}
	if sources > 1 {
		bad("escolha só um entre git, image e url")
		return
	}
	if v.Health != "" && !strings.HasPrefix(v.Health, "/") {
		bad("health deve ser um caminho, como /healthz")
	}
	if strings.HasPrefix(v.Git, "-") {
		bad("ref git inválida: %q", v.Git)
	}
	switch {
	case v.Image != "":
		if v.Port == 0 {
			bad("port é obrigatória com image: é a porta que a aplicação escuta no container")
		}
	case v.URL != "":
		if u, err := url.Parse(v.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			bad("url inválida: %q", v.URL)
		}
	default:
		if v.Repo != "" && !repoPattern.MatchString(v.Repo) {
			bad("repo deve ter o formato dono/nome")
		}
		if v.Repo != "" && v.Git == "" {
			bad("repo exige git com a ref a baixar")
		}
		if (v.Start == "") == (v.Static == "") {
			bad("informe start (comando) ou static (pasta gerada pelo build)")
		}
	}
}
