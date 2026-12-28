package mcpbridge

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	ErrUnauthorized = errors.New("unauthorized mcp grant")
	ErrForbidden    = errors.New("tool not permitted for session role")
)

// HandlerFunc executes an authorized MCP tool call inside the running panel.
type HandlerFunc func(ctx context.Context, grant Grant, tool string, args json.RawMessage) (any, error)

type ipcRequest struct {
	Op        string          `json:"op"`
	Grant     string          `json:"grant"`
	Tool      string          `json:"tool,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type ipcResponse struct {
	OK    bool      `json:"ok"`
	Tools []ToolDef `json:"tools,omitempty"`
	Text  string    `json:"text,omitempty"`
	Error string    `json:"error,omitempty"`
}

// Hub listens on a private Unix domain socket owned by the panel process and
// validates per-session capability grants before dispatching tool calls.
type Hub struct {
	mu       sync.RWMutex
	grants   map[string]Grant
	sockDir  string
	ownsDir  bool
	sockPath string
	ln       net.Listener
	handler  HandlerFunc
	exe      string
}

// Listen creates a private 0700 directory and 0600 Unix socket for MCP bridges.
// If baseDir produces a socket path exceeding Unix sun_path limits (~96 bytes),
// Listen falls back to a private 0700 directory in /tmp.
func Listen(baseDir, exe string, handler HandlerFunc) (*Hub, error) {
	if handler == nil {
		return nil, errors.New("mcpbridge: nil handler")
	}
	sockDir := filepath.Join(baseDir, "mcp")
	ownsDir := false
	if baseDir == "" || len(filepath.Join(sockDir, "mcp.sock")) > 94 {
		tmp, err := os.MkdirTemp("/tmp", "fdmcp-")
		if err != nil {
			return nil, err
		}
		if err := os.Chmod(tmp, 0700); err != nil {
			_ = os.RemoveAll(tmp)
			return nil, err
		}
		sockDir = tmp
		ownsDir = true
	} else {
		if err := os.MkdirAll(sockDir, 0700); err != nil {
			return nil, err
		}
		_ = os.Chmod(sockDir, 0700)
	}
	sockPath := filepath.Join(sockDir, "mcp.sock")
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		if ownsDir {
			_ = os.RemoveAll(sockDir)
		}
		return nil, err
	}
	if err := os.Chmod(sockPath, 0600); err != nil {
		_ = ln.Close()
		if ownsDir {
			_ = os.RemoveAll(sockDir)
		}
		return nil, err
	}
	h := &Hub{
		grants:   make(map[string]Grant),
		sockDir:  sockDir,
		ownsDir:  ownsDir,
		sockPath: sockPath,
		ln:       ln,
		handler:  handler,
		exe:      exe,
	}
	go h.acceptLoop()
	return h, nil
}

func (h *Hub) SocketPath() string {
	if h == nil {
		return ""
	}
	return h.sockPath
}

func (h *Hub) Close() error {
	if h == nil {
		return nil
	}
	err := h.ln.Close()
	_ = os.Remove(h.sockPath)
	if h.ownsDir && h.sockDir != "" {
		_ = os.RemoveAll(h.sockDir)
	}
	return err
}

// Issue registers a fresh 256-bit grant token for a session, revoking any older
// grant bound to the same non-empty SessionKey.
func (h *Hub) Issue(g Grant) (Binding, Grant, error) {
	if h == nil {
		return Binding{}, Grant{}, errors.New("mcpbridge: hub not running")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Binding{}, Grant{}, err
	}
	g.Token = hex.EncodeToString(raw[:])
	h.mu.Lock()
	if g.SessionKey != "" {
		for tok, existing := range h.grants {
			if existing.SessionKey == g.SessionKey {
				delete(h.grants, tok)
			}
		}
	}
	h.grants[g.Token] = g
	h.mu.Unlock()
	return Binding{Exe: h.exe, SocketPath: h.sockPath, GrantToken: g.Token}, g, nil
}

// BindSession attaches or updates the SessionKey on an issued grant token when
// the session key becomes known right after startup.
func (h *Hub) BindSession(token, sessionKey string) {
	if h == nil || token == "" || sessionKey == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if g, ok := h.grants[token]; ok {
		g.SessionKey = sessionKey
		h.grants[token] = g
	}
}

// RevokeSession invalidates every grant associated with sessionKey.
func (h *Hub) RevokeSession(sessionKey string) {
	if h == nil || sessionKey == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for tok, g := range h.grants {
		if g.SessionKey == sessionKey {
			delete(h.grants, tok)
		}
	}
}

// RevokeToken invalidates one specific grant token.
func (h *Hub) RevokeToken(token string) {
	if h == nil || token == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.grants, token)
}

func (h *Hub) lookupGrant(token string) (Grant, bool) {
	if len(token) != 64 {
		return Grant{}, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for k, g := range h.grants {
		if len(k) == len(token) && subtle.ConstantTimeCompare([]byte(k), []byte(token)) == 1 {
			return g, true
		}
	}
	return Grant{}, false
}

func (h *Hub) acceptLoop() {
	for {
		conn, err := h.ln.Accept()
		if err != nil {
			return
		}
		go h.serveConn(conn)
	}
}

func (h *Hub) serveConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	sc := bufio.NewScanner(conn)
	sc.Buffer(nil, 4<<20)
	enc := json.NewEncoder(conn)
	for sc.Scan() {
		var req ipcRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			_ = enc.Encode(ipcResponse{Error: "invalid request frame"})
			return
		}
		g, ok := h.lookupGrant(req.Grant)
		if !ok {
			_ = enc.Encode(ipcResponse{Error: ErrUnauthorized.Error()})
			continue
		}
		switch req.Op {
		case "list":
			_ = enc.Encode(ipcResponse{OK: true, Tools: ToolsForGrant(g)})
		case "call":
			if !AllowedTool(g, req.Tool) {
				_ = enc.Encode(ipcResponse{Error: fmt.Sprintf("%s: %s", ErrForbidden.Error(), req.Tool)})
				continue
			}
			args := req.Arguments
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			res, err := h.handler(ctx, g, req.Tool, args)
			cancel()
			if err != nil {
				_ = enc.Encode(ipcResponse{OK: false, Error: err.Error()})
				continue
			}
			var text string
			switch v := res.(type) {
			case string:
				text = v
			default:
				raw, mErr := json.Marshal(v)
				if mErr != nil {
					_ = enc.Encode(ipcResponse{OK: false, Error: mErr.Error()})
					continue
				}
				if len(raw) > 256<<10 {
					raw = raw[:256<<10]
				}
				text = string(raw)
			}
			_ = enc.Encode(ipcResponse{OK: true, Text: text})
		default:
			_ = enc.Encode(ipcResponse{Error: "unknown operation"})
		}
	}
}

func callHub(ctx context.Context, socketPath string, req ipcRequest) (ipcResponse, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return ipcResponse{}, err
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return ipcResponse{}, err
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(nil, 4<<20)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return ipcResponse{}, err
		}
		return ipcResponse{}, errors.New("empty response from panel mcp socket")
	}
	var resp ipcResponse
	if err := json.Unmarshal(sc.Bytes(), &resp); err != nil {
		return ipcResponse{}, err
	}
	return resp, nil
}
