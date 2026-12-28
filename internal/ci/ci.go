// Package ci lê o que o GitHub Actions informa sobre a execução em andamento.
package ci

import (
	"encoding/json"
	"os"

	"github.com/BrunoBianchi/skew/internal/report"
)

// Event é a parte do evento do GitHub que interessa ao ReleaseLab.
type Event struct {
	Before      string `json:"before"`
	PullRequest struct {
		Number int `json:"number"`
		Base   ref `json:"base"`
		Head   ref `json:"head"`
	} `json:"pull_request"`
	MergeGroup struct {
		BaseSHA string `json:"base_sha"`
		BaseRef string `json:"base_ref"`
	} `json:"merge_group"`
	Release struct {
		Tag string `json:"tag_name"`
	} `json:"release"`
}

type ref struct {
	SHA string `json:"sha"`
	Ref string `json:"ref"`
}

// ReadEvent devolve o evento que disparou o workflow, ou um evento vazio.
func ReadEvent() (e Event) {
	if raw, err := os.ReadFile(os.Getenv("GITHUB_EVENT_PATH")); err == nil {
		_ = json.Unmarshal(raw, &e)
	}
	return e
}

// Tag devolve a tag que está sendo publicada, ou vazio.
func Tag() string {
	if tag := ReadEvent().Release.Tag; tag != "" {
		return tag
	}
	if os.Getenv("GITHUB_REF_TYPE") == "tag" {
		return os.Getenv("GITHUB_REF_NAME")
	}
	return ""
}

// Context identifica o pull request, a branch ou a tag em teste. Fora do GitHub Actions volta vazio.
func Context() report.Context {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return report.Context{}
	}
	repo := os.Getenv("GITHUB_REPOSITORY")
	c := report.Context{
		Repository: repo,
		Branch:     os.Getenv("GITHUB_REF_NAME"),
		Commit:     os.Getenv("GITHUB_SHA"),
		RunURL:     os.Getenv("GITHUB_SERVER_URL") + "/" + repo + "/actions/runs/" + os.Getenv("GITHUB_RUN_ID"),
	}
	// Em um pull request, GITHUB_SHA é um commit de merge temporário.
	if pr := ReadEvent().PullRequest; pr.Number != 0 {
		c.PullRequest, c.Branch, c.Commit = pr.Number, pr.Head.Ref, pr.Head.SHA
	}
	return c
}
