// Package docs não tem código: estes testes impedem que a documentação fique para trás.
package docs

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/BrunoBianchi/skew/internal/config"
)

const root = ".."

// fields lista os nomes que o releaselab.yml aceita, em todos os níveis.
func fields(t reflect.Type) []string {
	names := map[string]bool{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return
		}
		for i := range t.NumField() {
			if name := t.Field(i).Tag.Get("yaml"); name != "" && name != "-" {
				names[name] = true
				walk(t.Field(i).Type)
			}
		}
	}
	walk(t)
	return slices.Sorted(maps.Keys(names))
}

func read(t *testing.T, path string) string {
	raw, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestEveryFieldIsDocumented(t *testing.T) {
	code := regexp.MustCompile("`[^`\n]+`")
	for _, path := range []string{"docs/CONFIGURACAO.md", "agent/skills/transition-test/references/config.md"} {
		documented := strings.Join(code.FindAllString(read(t, path), -1), " ")
		for _, name := range fields(reflect.TypeFor[config.Config]()) {
			if !regexp.MustCompile(`\b` + name + `\b`).MatchString(documented) {
				t.Errorf("%s não descreve o campo %s", path, name)
			}
		}
	}
}

func TestEveryInputIsDocumented(t *testing.T) {
	inputs, secrets := reusable(t)
	for _, declared := range []map[string]any{action(t), inputs, secrets} {
		for name := range declared {
			if !strings.Contains(read(t, "docs/GITHUB.md"), "`"+name+"`") {
				t.Errorf("docs/GITHUB.md não descreve a entrada %s", name)
			}
		}
	}
}

func TestEveryRouteIsDocumented(t *testing.T) {
	routes := regexp.MustCompile(`"((?:GET|POST|PUT|DELETE) /[^"]+)"`).FindAllStringSubmatch(read(t, "internal/server/server.go"), -1)
	if len(routes) < 15 {
		t.Fatalf("só %d rotas encontradas; o teste ainda as reconhece?", len(routes))
	}
	for _, m := range routes {
		if !regexp.MustCompile("`" + regexp.QuoteMeta(m[1]) + "[`?]").MatchString(read(t, "docs/SERVIDOR.md")) {
			t.Errorf("docs/SERVIDOR.md não descreve %s", m[1])
		}
	}
}

// markdown devolve os textos deste repositório, pelo caminho a partir da raiz.
func markdown(t *testing.T) map[string]string {
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if slices.Contains([]string{".git", "node_modules", ".venv", ".releaselab", "dist", "testdata", "template"}, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".md") {
			rel, _ := filepath.Rel(root, path)
			files[rel] = read(t, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestLinks(t *testing.T) {
	files := markdown(t)
	fence := regexp.MustCompile("(?ms)^ *```.*?^ *```$")
	link := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	heading := regexp.MustCompile(`(?m)^#{1,6} (.+)$`)
	punctuation := regexp.MustCompile(`[^\p{L}\p{N}_ -]`)
	// anchors segue a regra do GitHub: minúsculas, sem pontuação e com hífen no lugar do espaço.
	anchors := func(text string) map[string]bool {
		found := map[string]bool{}
		for _, m := range heading.FindAllStringSubmatch(fence.ReplaceAllString(text, ""), -1) {
			found[strings.ReplaceAll(punctuation.ReplaceAllString(strings.ToLower(m[1]), ""), " ", "-")] = true
		}
		return found
	}
	for from, text := range files {
		for _, m := range link.FindAllStringSubmatch(fence.ReplaceAllString(text, ""), -1) {
			target, anchor, _ := strings.Cut(m[1], "#")
			if strings.Contains(target, ":") {
				continue
			}
			to := from
			if target != "" {
				to = filepath.Join(filepath.Dir(from), target)
			}
			if _, err := os.Stat(filepath.Join(root, to)); err != nil {
				t.Errorf("%s aponta para %s, que não existe", from, m[1])
			} else if anchor != "" && !anchors(files[to])[anchor] {
				t.Errorf("%s aponta para %s, mas não há esse título", from, m[1])
			}
		}
	}
}

// Todo YAML que a documentação manda escrever precisa ser aceito: pelo comando, se é um releaselab.yml, ou pela action
// e pelo workflow deste repositório, se é um workflow que os chama.
func TestDocumentedYAML(t *testing.T) {
	block := regexp.MustCompile("(?ms)^```ya?ml\n(.*?)^```")
	top := reflect.TypeFor[config.Config]()
	isConfig := func(keys map[string]any) bool {
		for i := range top.NumField() {
			if name := top.Field(i).Tag.Get("yaml"); name != "-" && keys[name] != nil {
				return true
			}
		}
		return false
	}
	configs, calls := 0, 0
	check := func(path, text string) {
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			t.Errorf("%s: %v\n%s", path, err, text)
			return
		}
		if isConfig(doc) {
			configs++
			dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
			dec.KnownFields(true)
			if err := dec.Decode(new(config.Config)); err != nil {
				t.Errorf("%s: %v\n%s", path, err, text)
			}
		}
		calls += checkCalls(t, path, doc)
	}
	for path, text := range markdown(t) {
		for _, m := range block.FindAllStringSubmatch(text, -1) {
			check(path, m[1])
		}
	}
	ready, err := filepath.Glob(filepath.Join(root, "*/*/*releaselab*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	evals, err := filepath.Glob(filepath.Join(root, "agent/evals/*/files/releaselab*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range append(ready, evals...) {
		rel, _ := filepath.Rel(root, path)
		check(rel, read(t, rel))
	}
	if configs < 10 || calls < 5 {
		t.Errorf("poucos exemplos encontrados: %d configurações e %d chamadas; o teste ainda os reconhece?", configs, calls)
	}
}

// checkCalls confere as entradas e os segredos de cada `uses` que aponta para este repositório.
func checkCalls(t *testing.T, path string, node any) int {
	found := 0
	switch x := node.(type) {
	case []any:
		for _, item := range x {
			found += checkCalls(t, path, item)
		}
	case map[string]any:
		uses, _ := x["uses"].(string)
		inputs, secrets := map[string]any{}, map[string]any{}
		switch {
		case strings.HasPrefix(uses, "BrunoBianchi/skew@"):
			inputs, found = action(t), 1
		case strings.HasPrefix(uses, "BrunoBianchi/skew/.github/workflows/transition.yml@"):
			inputs, secrets = reusable(t)
			found = 1
		}
		if found == 1 {
			for kind, declared := range map[string]map[string]any{"with": inputs, "secrets": secrets} {
				given, _ := x[kind].(map[string]any)
				for name := range given {
					if _, ok := declared[name]; !ok {
						t.Errorf("%s: %s não aceita %s.%s", path, uses, kind, name)
					}
				}
			}
			return found
		}
		for _, item := range x {
			found += checkCalls(t, path, item)
		}
	}
	return found
}

// action devolve as entradas da action deste repositório.
func action(t *testing.T) map[string]any {
	var a struct{ Inputs map[string]any }
	if err := yaml.Unmarshal([]byte(read(t, "action.yml")), &a); err != nil {
		t.Fatal(err)
	}
	return a.Inputs
}

// reusable devolve as entradas e os segredos do workflow que outros repositórios chamam.
func reusable(t *testing.T) (inputs, secrets map[string]any) {
	var w struct {
		On struct {
			Call struct{ Inputs, Secrets map[string]any } `yaml:"workflow_call"`
		}
	}
	if err := yaml.Unmarshal([]byte(read(t, ".github/workflows/transition.yml")), &w); err != nil {
		t.Fatal(err)
	}
	return w.On.Call.Inputs, w.On.Call.Secrets
}
