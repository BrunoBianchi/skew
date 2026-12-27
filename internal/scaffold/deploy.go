package scaffold

import (
	"os"
	"path/filepath"
	"regexp"

	"gopkg.in/yaml.v3"
)

// DeployJob é um job que publica ou implanta, e que por isso deveria esperar o teste.
type DeployJob struct {
	File        string // .github/workflows/deploy.yml
	Job         string
	Environment string // ambiente do GitHub, se o job declara um
}

var deployName = regexp.MustCompile(`(?i)deploy|publish|release|publicar|implantar`)

// deployJobs lê os workflows existentes. É só para orientar: nenhum deles é alterado.
func deployJobs(root string) (out []DeployJob) {
	files, _ := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var w struct {
			Jobs yaml.Node `yaml:"jobs"`
		}
		if yaml.Unmarshal(raw, &w) != nil || w.Jobs.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(w.Jobs.Content); i += 2 {
			name := w.Jobs.Content[i].Value
			env := environment(w.Jobs.Content[i+1])
			if env != "" || deployName.MatchString(name) {
				out = append(out, DeployJob{File: ".github/workflows/" + filepath.Base(file), Job: name, Environment: env})
			}
		}
	}
	return out
}

// environment aceita as duas formas do campo: um nome ou um objeto com name.
func environment(job *yaml.Node) string {
	var j struct {
		Environment yaml.Node `yaml:"environment"`
	}
	if job.Decode(&j) != nil {
		return ""
	}
	if j.Environment.Kind == yaml.ScalarNode {
		return j.Environment.Value
	}
	var e struct {
		Name string `yaml:"name"`
	}
	_ = j.Environment.Decode(&e)
	return e.Name
}
