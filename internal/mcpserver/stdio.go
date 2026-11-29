package mcpserver

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"circuitwb/internal/server"
)

// RunStdio serves MCP on stdin/stdout and forwards every tool call and
// resource read to the /mcp endpoint of a running server, so stdio-only
// agents get exactly the same tools and results, and the running server
// stays the single writer. The upstream session is opened lazily with the
// agent's own client name, so edits are attributed to the agent.
func RunStdio(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("mcp-stdio", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	def := os.Getenv("CIRCUITWB_SERVER")
	if def == "" {
		def = "http://localhost:8080"
	}
	serverURL := fs.String("server", def, "base URL of the running circuitwb server (env CIRCUITWB_SERVER)")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("mcp-stdio: %w (usage: circuitwb mcp-stdio --server http://localhost:8080)", err)
	}
	endpoint := strings.TrimRight(*serverURL, "/") + "/mcp"
	p, err := NewProxy(ctx, endpoint)
	if err != nil {
		return err
	}
	defer p.Close()
	return p.Server.Run(ctx, &mcp.StdioTransport{})
}

// Proxy is a local MCP server that mirrors a remote one.
type Proxy struct {
	Server   *mcp.Server
	endpoint string
	mu       sync.Mutex
	upstream map[string]*mcp.ClientSession // by agent name
}

func dial(ctx context.Context, endpoint, name string) (*mcp.ClientSession, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: name, Version: server.Version}, nil)
	cs, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w (is `circuitwb serve` running?)", endpoint, err)
	}
	return cs, nil
}

// NewProxy discovers the remote tools and resources and registers forwarders.
func NewProxy(ctx context.Context, endpoint string) (*Proxy, error) {
	probe, err := dial(ctx, endpoint, "circuitwb-mcp-stdio")
	if err != nil {
		return nil, err
	}
	defer probe.Close()
	init := probe.InitializeResult()
	impl := &mcp.Implementation{Name: Name, Version: server.Version}
	opts := &mcp.ServerOptions{}
	if init != nil {
		if init.ServerInfo != nil {
			impl = init.ServerInfo
		}
		opts.Instructions = init.Instructions
	}
	p := &Proxy{Server: mcp.NewServer(impl, opts), endpoint: endpoint, upstream: map[string]*mcp.ClientSession{}}

	tools, err := probe.ListTools(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list tools: %w", err)
	}
	for _, t := range tools.Tools {
		name := t.Name
		p.Server.AddTool(t, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			cs, err := p.session(ctx, req.Session)
			if err != nil {
				return nil, err
			}
			return cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: req.Params.Arguments})
		})
	}
	read := func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		cs, err := p.session(ctx, req.Session)
		if err != nil {
			return nil, err
		}
		return cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: req.Params.URI})
	}
	if res, err := probe.ListResources(ctx, nil); err == nil {
		for _, r := range res.Resources {
			p.Server.AddResource(r, read)
		}
	}
	if res, err := probe.ListResourceTemplates(ctx, nil); err == nil {
		for _, r := range res.ResourceTemplates {
			p.Server.AddResourceTemplate(r, read)
		}
	}
	return p, nil
}

// session returns the upstream session for the calling agent, named after it.
func (p *Proxy) session(ctx context.Context, ss *mcp.ServerSession) (*mcp.ClientSession, error) {
	name := "agent"
	if ss != nil {
		if ip := ss.InitializeParams(); ip != nil && ip.ClientInfo != nil && ip.ClientInfo.Name != "" {
			name = ip.ClientInfo.Name
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cs, ok := p.upstream[name]; ok {
		return cs, nil
	}
	cs, err := dial(ctx, p.endpoint, name)
	if err != nil {
		return nil, err
	}
	p.upstream[name] = cs
	return cs, nil
}

// Close ends upstream sessions.
func (p *Proxy) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var errs []error
	for _, cs := range p.upstream {
		errs = append(errs, cs.Close())
	}
	return errors.Join(errs...)
}
