package mcpbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// ServeStdio runs the MCP JSON-RPC 2.0 stdio loop for `fleetdeck mcp`, bridging
// tool discovery and tool calls to the panel's authenticated Unix socket.
// It auto-detects newline-delimited JSON-RPC (standard MCP stdio) as well as
// Content-Length header framing.
func ServeStdio(ctx context.Context, socketPath, grantToken string, in io.Reader, out io.Writer) error {
	if socketPath == "" || grantToken == "" {
		return errors.New("missing FLEETDECK_MCP_SOCKET or FLEETDECK_MCP_GRANT")
	}
	reader := bufio.NewReaderSize(in, 64<<10)
	var writeMu sync.Mutex
	framedMode := false

	writeResp := func(resp rpcResponse) error {
		resp.JSONRPC = "2.0"
		raw, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if framedMode {
			header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(raw))
			if _, err := io.WriteString(out, header); err != nil {
				return err
			}
			_, err = out.Write(raw)
			return err
		}
		raw = append(raw, '\n')
		_, err = out.Write(raw)
		return err
	}

	for {
		payload, framed, err := readRPCFrame(reader)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if framed {
			framedMode = true
		}
		if len(bytes.TrimSpace(payload)) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			continue
		}
		// JSON-RPC notifications omit id and expect no reply.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}
		resp := handleStdioRequest(ctx, socketPath, grantToken, req)
		if err := writeResp(resp); err != nil {
			return err
		}
	}
}

func readRPCFrame(r *bufio.Reader) ([]byte, bool, error) {
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			return nil, false, err
		}
		trimmed := strings.TrimSpace(string(line))
		if trimmed == "" {
			if err != nil {
				return nil, false, err
			}
			continue
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "content-length:") {
			valStr := strings.TrimSpace(trimmed[len("content-length:"):])
			n, convErr := strconv.Atoi(valStr)
			if convErr != nil || n < 0 || n > 8<<20 {
				return nil, true, errors.New("invalid Content-Length header")
			}
			// Consume remaining headers until blank line.
			for {
				hdr, hErr := r.ReadString('\n')
				if hErr != nil {
					return nil, true, hErr
				}
				if strings.TrimSpace(hdr) == "" {
					break
				}
			}
			buf := make([]byte, n)
			if _, rErr := io.ReadFull(r, buf); rErr != nil {
				return nil, true, rErr
			}
			return buf, true, nil
		}
		return line, false, nil
	}
}

func handleStdioRequest(ctx context.Context, socketPath, grantToken string, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		proto := "2024-11-05"
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &initParams) == nil {
			switch initParams.ProtocolVersion {
			case "2024-11-05", "2025-03-26", "2025-06-18":
				proto = initParams.ProtocolVersion
			}
		}
		return rpcResponse{
			ID: req.ID,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "fleetdeck",
					"version": "1.0.0",
				},
			},
		}
	case "ping":
		return rpcResponse{ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		res, err := callHub(callCtx, socketPath, ipcRequest{Op: "list", Grant: grantToken})
		if err != nil {
			return rpcResponse{ID: req.ID, Error: &rpcError{Code: -32603, Message: err.Error()}}
		}
		if !res.OK {
			return rpcResponse{ID: req.ID, Error: &rpcError{Code: -32001, Message: res.Error}}
		}
		tools := res.Tools
		if tools == nil {
			tools = []ToolDef{}
		}
		return rpcResponse{
			ID:     req.ID,
			Result: map[string]any{"tools": tools},
		}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return rpcResponse{ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid tool call params"}}
		}
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		res, err := callHub(callCtx, socketPath, ipcRequest{
			Op:        "call",
			Grant:     grantToken,
			Tool:      p.Name,
			Arguments: p.Arguments,
		})
		if err != nil {
			return rpcResponse{ID: req.ID, Error: &rpcError{Code: -32603, Message: err.Error()}}
		}
		if !res.OK {
			return rpcResponse{
				ID: req.ID,
				Result: map[string]any{
					"isError": true,
					"content": []map[string]any{
						{"type": "text", "text": res.Error},
					},
				},
			}
		}
		return rpcResponse{
			ID: req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": res.Text},
				},
			},
		}
	default:
		return rpcResponse{ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method}}
	}
}
