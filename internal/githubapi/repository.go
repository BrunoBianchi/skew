package githubapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// LatestRelease devolve a tag da última release publicada, sem contar pré-releases. Quando a própria release
// está em teste, except a deixa de fora: comparar uma versão com ela mesma não diz nada.
func (c *Client) LatestRelease(ctx context.Context, repo, except string) (string, error) {
	type release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	var latest release
	if err := c.Do(ctx, http.MethodGet, "/repos/"+repo+"/releases/latest", nil, &latest); err != nil {
		return "", err
	}
	if latest.Tag != except {
		return latest.Tag, nil
	}
	var all []release
	if err := c.Do(ctx, http.MethodGet, "/repos/"+repo+"/releases?per_page=100", nil, &all); err != nil {
		return "", err
	}
	for _, r := range all {
		if !r.Draft && !r.Prerelease && r.Tag != except {
			return r.Tag, nil
		}
	}
	return "", ErrNotFound
}

// Deployment é um deploy registrado no GitHub.
type Deployment struct {
	ID  int64  `json:"id"`
	SHA string `json:"sha"`
	Ref string `json:"ref"`
}

// LastDeployment devolve o último deploy que terminou com sucesso no ambiente. Se o commit em teste já foi
// implantado, except o deixa de fora e vale o que estava no ar antes dele.
func (c *Client) LastDeployment(ctx context.Context, repo, environment, except string) (*Deployment, error) {
	var list []Deployment
	path := "/repos/" + repo + "/deployments"
	if err := c.Do(ctx, http.MethodGet, path+"?per_page=20&environment="+url.QueryEscape(environment), nil, &list); err != nil {
		return nil, err
	}
	replaced := false
	for _, d := range list {
		if d.SHA == except {
			replaced = true
			continue
		}
		// O estado mais recente vem primeiro. Um deploy substituído pode ficar como inactive.
		var statuses []struct {
			State string `json:"state"`
		}
		if err := c.Do(ctx, http.MethodGet, path+"/"+strconv.FormatInt(d.ID, 10)+"/statuses?per_page=1", nil, &statuses); err != nil {
			return nil, err
		}
		if len(statuses) > 0 && (statuses[0].State == "success" || replaced && statuses[0].State == "inactive") {
			return &d, nil
		}
	}
	return nil, ErrNotFound
}

// DefaultBranch devolve a branch padrão do repositório.
func (c *Client) DefaultBranch(ctx context.Context, repo string) (string, error) {
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	err := c.Do(ctx, http.MethodGet, "/repos/"+repo, nil, &r)
	return r.DefaultBranch, err
}

// Pull é um pull request aberto.
type Pull struct {
	URL string `json:"html_url"`
}

// FindPull procura um pull request aberto a partir de uma branch do próprio repositório.
func (c *Client) FindPull(ctx context.Context, repo, owner, branch string) (*Pull, error) {
	var list []Pull
	query := url.Values{"state": {"open"}, "head": {owner + ":" + branch}}
	if err := c.Do(ctx, http.MethodGet, "/repos/"+repo+"/pulls?"+query.Encode(), nil, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// OpenPull abre um pull request.
func (c *Client) OpenPull(ctx context.Context, repo, head, base, title, body string) (*Pull, error) {
	var p Pull
	in := map[string]string{"head": head, "base": base, "title": title, "body": body}
	err := c.Do(ctx, http.MethodPost, "/repos/"+repo+"/pulls", in, &p)
	return &p, err
}
