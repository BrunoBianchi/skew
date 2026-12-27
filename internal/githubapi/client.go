// Package githubapi faz as poucas chamadas à API do GitHub que o ReleaseLab usa.
package githubapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// ErrNotFound indica que o recurso não existe ou que o token não pode vê-lo.
var ErrNotFound = errors.New("não encontrado no GitHub")

// Error é uma resposta de erro da API.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("o GitHub respondeu HTTP %d: %s", e.Status, e.Message)
}

// Is trata 404 como ErrNotFound.
func (e *Error) Is(target error) bool {
	return target == ErrNotFound && e.Status == http.StatusNotFound
}

// Client chama a API com um token.
type Client struct {
	Base  string
	Token string
}

// FromEnv usa o endereço e o token do ambiente, os mesmos do GitHub Actions.
func FromEnv() *Client { return &Client{Base: APIURL(), Token: Token()} }

// APIURL é o endereço da API, que muda no GitHub Enterprise Server.
func APIURL() string {
	return strings.TrimSuffix(cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com"), "/")
}

// ServerURL é o endereço do site.
func ServerURL() string {
	return strings.TrimSuffix(cmp.Or(os.Getenv("GITHUB_SERVER_URL"), "https://github.com"), "/")
}

// Token devolve a credencial do ambiente, ou vazio.
func Token() string {
	return cmp.Or(os.Getenv("RELEASELAB_GITHUB_TOKEN"), os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
}

// Do envia in como JSON e decodifica a resposta em out. Os dois podem ser nil.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "releaselab")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&e)
		for _, x := range e.Errors {
			if x.Message != "" {
				e.Message += "; " + x.Message
			}
		}
		return &Error{Status: res.StatusCode, Message: cmp.Or(e.Message, http.StatusText(res.StatusCode))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
