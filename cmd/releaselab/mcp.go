package main

import (
	"context"
	"io"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BrunoBianchi/skew/internal/ci"
	"github.com/BrunoBianchi/skew/internal/config"
	"github.com/BrunoBianchi/skew/internal/mcpserver"
	"github.com/BrunoBianchi/skew/internal/report"
	"github.com/BrunoBianchi/skew/internal/version"
)

type list []string

func (l *list) String() string     { return "" }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func cmdMCP(ctx context.Context, args []string, _, stderr io.Writer) (int, error) {
	f := newFlags("mcp", stderr)
	var files list
	f.Var(&files, "c", "configuração que o agente pode usar; repita para oferecer mais de uma (padrão: releaselab.yml)")
	if err := parse(f, args); err != nil {
		return 0, err
	}
	if len(files) == 0 {
		files = list{"releaselab.yml"}
	}
	// A saída padrão é do protocolo: o progresso do teste vai para quem chama Execute.
	return 0, mcpserver.Serve(ctx, &mcp.StdioTransport{}, mcpserver.Options{
		Files: files, Version: version.Name("")[1:], Patience: 45 * time.Second,
		Execute: func(ctx context.Context, cfg *config.Config, log io.Writer) (*report.Report, string, error) {
			return execute(ctx, cfg, "", ci.Context(), log)
		},
	})
}
