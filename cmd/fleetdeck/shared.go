package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/kroticw/fleetdeck/internal/board"
	"github.com/kroticw/fleetdeck/internal/config"
	"github.com/kroticw/fleetdeck/internal/executor"
	"github.com/kroticw/fleetdeck/internal/fleet"
	"github.com/kroticw/fleetdeck/internal/orchestrator"
	"github.com/kroticw/fleetdeck/internal/server"
	"github.com/kroticw/fleetdeck/internal/supervisor"
)

// The installed panel owns the live transfer gate. Two processes writing
// even the same journal would still race on their in-memory reservations.
type sharedPanel struct {
	origin string
	client *http.Client
}

var errMainUnavailable = errors.New("open the main Fleetdeck window to manage shared sessions")

func installedPanel() *sharedPanel {
	const address = "127.0.0.1:7777"
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != address {
			return nil, errMainUnavailable
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		conn, err := new(net.Dialer).DialContext(ctx, network, addr)
		if err != nil {
			return nil, errMainUnavailable
		}
		if !supervisor.InstalledPanelOn(ctx, 7777) {
			_ = conn.Close()
			return nil, errMainUnavailable
		}
		return conn, nil
	}}
	return &sharedPanel{origin: "http://" + address, client: &http.Client{
		Transport: transport, Timeout: 3 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func primaryTransfers() *orchestrator.Transfers {
	return orchestrator.NewTransfers(filepath.Join(filepath.Dir(config.DefaultPath()), "transfers"))
}

func (o runOpts) useMainTransfer(f fleet.Fleet, id string, req orchestrator.TransferRequest) (bool, error) {
	if id != "" {
		if local, ok := o.transfers.Request(f.Name, id); ok {
			req = local
			if req.Kind == "card" && req.ExpectedSession != "" {
				return false, executor.ErrConflict
			}
		} else {
			stored, ok := primaryTransfers().Request(f.Name, id)
			if !ok {
				return false, executor.ErrConflict
			}
			req = stored
		}
	}
	if req.Kind == "orchestrator" {
		return false, errSharedLead
	}
	if req.Kind != "card" {
		return false, orchestrator.ErrBadRequest
	}
	root, err := filepath.EvalSymlinks(f.BoardPath)
	if err != nil || filepath.Dir(req.Card) != board.CardsDir(root) {
		return false, executor.ErrConflict
	}
	// With no source there is no session to retire. Preserve executor
	// selection for new cards even on a dev-only board.
	return req.ExpectedSession != "", nil
}

func (p *sharedPanel) resume(key string) error {
	if _, _, err := executor.ParseKey(key); err != nil {
		return executor.ErrConflict
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	resp, err := p.call(ctx, http.MethodPost, "/api/sessions/"+url.PathEscape(key)+"/resume", nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode == http.StatusConflict {
		return server.ErrSessionNotResumable
	}
	return panelFailure(resp)
}

func (p *sharedPanel) call(ctx context.Context, method, path string, data []byte) (*http.Response, error) {
	if p == nil {
		return nil, errMainUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, method, p.origin+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		if errors.Is(err, errMainUnavailable) {
			return nil, errMainUnavailable
		}
		return nil, errors.New("lost contact with the main panel. Check session status before trying again")
	}
	return resp, nil
}

func panelFailure(resp *http.Response) error {
	var failure struct{ Error string }
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&failure) == nil && failure.Error != "" {
		return errors.New(failure.Error)
	}
	return errors.New("the main panel refused the session operation")
}

func (p *sharedPanel) transfer(ctx context.Context, name, id string, r orchestrator.TransferRequest) (orchestrator.TransferView, error) {
	var view orchestrator.TransferView
	method, path := http.MethodPost, "/api/transfers/preview"
	if id != "" {
		path = "/api/transfers/" + url.PathEscape(id)
		if r.Action == "" {
			method = http.MethodGet
		} else {
			path += "/actions"
		}
	}
	var body []byte
	if method == http.MethodPost {
		var err error
		body, err = json.Marshal(r)
		if err != nil {
			return view, err
		}
	}
	resp, err := p.call(ctx, method, path+"?fleet="+url.QueryEscape(name), body)
	if err != nil {
		return view, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusConflict {
		return view, panelFailure(resp)
	}
	var result struct {
		orchestrator.TransferView
		Error string
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, holderBodyLimit)).Decode(&result); err != nil {
		return view, err
	}
	if result.Error != "" {
		return view, errors.New(result.Error)
	}
	if result.ID == "" || (id != "" && result.ID != id) {
		return view, executor.ErrConflict
	}
	if resp.StatusCode == http.StatusConflict {
		return result.TransferView, executor.ErrConflict
	}
	return result.TransferView, nil
}
