// Package childenv monta o ambiente dos processos filhos sem as credenciais do CI e do próprio ReleaseLab.
package childenv

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var stripped = map[string]bool{
	"GITHUB_TOKEN": true, "GH_TOKEN": true, "RELEASELAB_GITHUB_TOKEN": true,
	"ACTIONS_RUNTIME_TOKEN": true, "ACTIONS_ID_TOKEN_REQUEST_TOKEN": true,
	"ACTIONS_ID_TOKEN_REQUEST_URL": true,
	"RELEASELAB_SERVER_TOKEN":      true, "RELEASELAB_DATABASE_URL": true,
	"RELEASELAB_GITHUB_APP_KEY": true, "RELEASELAB_GITHUB_WEBHOOK_SECRET": true,
	"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true,
}

// Build devolve o ambiente atual, sem tokens, acrescido de extra.
func Build(extra ...map[string]string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !stripped[name] && !strings.HasPrefix(name, "INPUT_") {
			env = append(env, kv)
		}
	}
	for _, m := range extra {
		for k, v := range m {
			env = append(env, k+"="+v)
		}
	}
	return env
}

var variable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Expand troca ${NOME} pelos valores da execução ou do ambiente.
func Expand(s string, run map[string]string) (string, error) {
	var missing string
	out := variable.ReplaceAllStringFunc(s, func(m string) string {
		name := m[2 : len(m)-1]
		if v, ok := run[name]; ok {
			return v
		}
		if v, ok := os.LookupEnv(name); ok && !stripped[name] {
			return v
		}
		missing = name
		return ""
	})
	if missing != "" {
		return "", fmt.Errorf("variável ${%s} não está definida", missing)
	}
	return out, nil
}
