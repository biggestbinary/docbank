//go:build docbank_eval

package evalkit

import (
	"bufio"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os/exec"
)

// MCP is a stdio client of `docbank mcp` for one scratch daemon.
type MCP struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	id     int
}

// StartMCP starts the MCP server and completes the initialize handshake.
func (d *Daemon) StartMCP(ctx context.Context) (*MCP, error) {
	cmd := exec.CommandContext(ctx, d.Bin, "mcp")
	cmd.Env = d.Env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	m := &MCP{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout)}
	if _, err := m.Call("initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "eval", "version": "1"},
	}); err != nil {
		_ = m.Close()
		return nil, err
	}
	notice, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if _, err := fmt.Fprintf(stdin, "%s\n", notice); err != nil {
		_ = m.Close()
		return nil, err
	}
	return m, nil
}

// Call sends one request and returns the matching response's "result".
// A JSON-RPC error is returned as an error.
func (m *MCP) Call(method string, params map[string]any) (map[string]any, error) {
	m.id++
	request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(m.stdin, "%s\n", request); err != nil {
		return nil, err
	}
	for {
		line, err := m.stdout.ReadBytes('\n')
		if err != nil {
			return nil, fmt.Errorf("mcp closed: %w", err)
		}
		var message struct {
			ID     *int           `json:"id"`
			Result map[string]any `json:"result"`
			Error  map[string]any `json:"error"`
		}
		if json.Unmarshal(line, &message) != nil || message.ID == nil || *message.ID != m.id {
			continue
		}
		if message.Error != nil {
			return nil, fmt.Errorf("mcp %s: %v", method, message.Error)
		}
		return message.Result, nil
	}
}

// Close ends the session.
func (m *MCP) Close() error {
	_ = m.stdin.Close()
	return m.cmd.Wait()
}
