package mcp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/llm"
)

type ServerConfig struct {
	Command   string            `json:"command"`
	Args      []string          `json:"args"`
	Env       map[string]string `json:"env"`
	URL       string            `json:"url"`
	Disabled  bool              `json:"disabled"`
	TimeoutMS int               `json:"timeout_ms"`
}

type Config struct {
	MCPServers map[string]ServerConfig `json:"mcpServers"`
	Servers    map[string]ServerConfig `json:"servers"`
}

type ToolInfo struct {
	Server      string
	Name        string
	Description string
	Schema      map[string]any
	// ReadOnlyHint comes from tools/list annotations; DestructiveHint defaults
	// to false when the server does not declare it.
	ReadOnlyHint    bool
	DestructiveHint bool
}

type Registry struct {
	mu    sync.Mutex
	tools map[string]ToolInfo
}

func LoadConfig(workDir string) (Config, error) {
	cfg := Config{MCPServers: map[string]ServerConfig{}}
	paths := []string{}
	if dir, err := config.Dir(); err == nil {
		paths = append(paths, filepath.Join(dir, "mcp.json"))
	}
	paths = append(paths,
		filepath.Join(workDir, ".mcp.json"),
		filepath.Join(workDir, ".opentmd", "mcp.json"),
	)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c Config
		if err := json.Unmarshal(data, &c); err != nil {
			return cfg, err
		}
		for k, v := range c.MCPServers {
			cfg.MCPServers[k] = v
		}
		for k, v := range c.Servers {
			if _, ok := cfg.MCPServers[k]; !ok {
				cfg.MCPServers[k] = v
			}
		}
	}
	return cfg, nil
}

func Connect(ctx context.Context, workDir string) (*Registry, error) {
	cfg, err := LoadConfig(workDir)
	if err != nil {
		return nil, err
	}
	reg := &Registry{tools: map[string]ToolInfo{}}
	for name, sc := range cfg.MCPServers {
		if sc.Disabled || sc.Command == "" {
			continue
		}
		client, err := newStdioClient(sc.Command, sc.Args, sc.Env, workDir)
		if err != nil {
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		tools, err := client.listTools(sctx)
		cancel()
		if err != nil {
			_ = client.Close()
			continue
		}
		for _, t := range tools {
			key := ToolKey(name, t.Name)
			reg.tools[key] = ToolInfo{
				Server: name, Name: t.Name, Description: t.Description, Schema: t.InputSchema,
				ReadOnlyHint: t.Annotations.ReadOnlyHint, DestructiveHint: t.Annotations.DestructiveHint,
			}
		}
		_ = client.Close()
	}
	return reg, nil
}

func ToolKey(server, tool string) string {
	raw := fmt.Sprintf("mcp__%s__%s", server, tool)
	if validToolName(raw) {
		return raw
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%d:%s", len(server), server, len(tool), tool)))
	hash := hex.EncodeToString(sum[:16]) // 32 chars
	base := sanitizeToolPart(server + "__" + tool)
	const maxBase = 64 - len("mcp__") - 2 - 32
	if len(base) > maxBase {
		base = base[:maxBase]
	}
	if base == "" {
		base = "tool"
	}
	return "mcp__" + base + "__" + hash
}

func validToolName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func sanitizeToolPart(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// ToolInfo returns the original server/tool metadata for a possibly sanitized
// key.
func (r *Registry) ToolInfo(key string) (ToolInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, ok := r.tools[key]
	return info, ok
}

// NewRegistry builds an in-memory registry from known tools (used by tests and
// by embedders that discover MCP tools themselves).
func NewRegistry(tools []ToolInfo) *Registry {
	reg := &Registry{tools: map[string]ToolInfo{}}
	for _, t := range tools {
		reg.tools[ToolKey(t.Server, t.Name)] = t
	}
	return reg
}

func (r *Registry) Definitions() []llm.ToolDefinition {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := make([]string, 0, len(r.tools))
	for key := range r.tools {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]llm.ToolDefinition, 0, len(keys))
	for _, key := range keys {
		t := r.tools[key]
		params := t.Schema
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		out = append(out, llm.ToolDefinition{
			Name:        key,
			Description: fmt.Sprintf("[MCP:%s] %s", t.Server, t.Description),
			Parameters:  params,
		})
	}
	return out
}

func (r *Registry) Execute(ctx context.Context, workDir, toolKey string, args json.RawMessage) (string, error) {
	r.mu.Lock()
	info, ok := r.tools[toolKey]
	r.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("unknown MCP tool %q", toolKey)
	}
	cfg, _ := LoadConfig(workDir)
	sc, ok := cfg.MCPServers[info.Server]
	if !ok {
		return "", fmt.Errorf("MCP server %q not configured", info.Server)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	client, err := newStdioClient(sc.Command, sc.Args, sc.Env, workDir)
	if err != nil {
		return "", err
	}
	defer client.Close()
	return client.callTool(ctx, info.Name, args)
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations struct {
		ReadOnlyHint    bool `json:"readOnlyHint"`
		DestructiveHint bool `json:"destructiveHint"`
	} `json:"annotations"`
}

type stdioClient struct {
	cmd *execWrapper
	id  atomic.Int64
	mu  sync.Mutex
}

type execWrapper struct {
	stdin  *bufio.Writer
	stdout *bufio.Scanner
	close  func() error
}

func newStdioClient(command string, args []string, env map[string]string, workDir string) (*stdioClient, error) {
	// implemented in client_stdio.go
	return dialStdio(command, args, env, workDir)
}

type jsonRPCReq struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int64           `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (c *stdioClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.id.Add(1)
	req := jsonRPCReq{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	data, _ := json.Marshal(req)
	if _, err := c.cmd.stdin.Write(append(data, '\n')); err != nil {
		return nil, err
	}
	if err := c.cmd.stdin.Flush(); err != nil {
		return nil, err
	}

	type lineResult struct {
		line []byte
		err  error
	}
	lines := make(chan lineResult, 1)
	go func() {
		if c.cmd.stdout.Scan() {
			line := append([]byte(nil), c.cmd.stdout.Bytes()...)
			lines <- lineResult{line: line}
			return
		}
		lines <- lineResult{err: c.cmd.stdout.Err()}
	}()

	var result lineResult
	select {
	case <-ctx.Done():
		_ = c.Close()
		return nil, ctx.Err()
	case result = <-lines:
	}
	if result.err != nil {
		return nil, fmt.Errorf("mcp read: %w", result.err)
	}
	var resp jsonRPCResp
	if err := json.Unmarshal(result.line, &resp); err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("mcp error: %s", resp.Error.Message)
	}
	return resp.Result, nil
}

func (c *stdioClient) listTools(ctx context.Context) ([]mcpTool, error) {
	_, _ = c.call(ctx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "opentmd", "version": "1.0"},
	})
	result, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Tools []mcpTool `json:"tools"`
	}
	if err := json.Unmarshal(result, &out); err != nil {
		return nil, err
	}
	return out.Tools, nil
}

func (c *stdioClient) callTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	var arguments any
	if len(args) > 0 {
		_ = json.Unmarshal(args, &arguments)
	}
	result, err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		return "", err
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(result, &out); err != nil {
		return string(result), nil
	}
	var parts []string
	for _, c := range out.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n"), nil
}

func (c *stdioClient) Close() error {
	if c.cmd != nil && c.cmd.close != nil {
		return c.cmd.close()
	}
	return nil
}

func SaveServer(path, name string, sc ServerConfig) error {
	cfg := Config{MCPServers: map[string]ServerConfig{}}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &cfg)
		if cfg.MCPServers == nil {
			cfg.MCPServers = map[string]ServerConfig{}
		}
	}
	cfg.MCPServers[name] = sc
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func DefaultConfigPath(global bool, workDir string) (string, error) {
	if global {
		dir, err := config.Dir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "mcp.json"), nil
	}
	projectPath := filepath.Join(workDir, ".opentmd", "mcp.json")
	if _, err := os.Stat(projectPath); err == nil {
		return projectPath, nil
	}
	return filepath.Join(workDir, ".mcp.json"), nil
}
