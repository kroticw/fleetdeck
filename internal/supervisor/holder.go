package supervisor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// lsofPath finds lsof by absolute path first: an app started from the Dock
// has only the system's four directories as PATH, and on macOS lsof is in
// /usr/sbin.
func lsofPath() (string, error) {
	for _, p := range []string{"/usr/sbin/lsof", "/usr/bin/lsof"} {
		if FileExists(p) {
			return p, nil
		}
	}
	return exec.LookPath("lsof")
}

// holderGone bounds the wait for a panel that has been killed to let go of
// its port. SIGKILL is not refused; this only covers the kernel closing the
// socket.
const holderGone = 5 * time.Second

// StopHolder stops the fleetdeck panel that answers at panelURL, whoever
// started it -- this window, an earlier one, a terminal. An update replaces
// the panel that holds the port, not only one it knows the PID of.
//
// The PID is the kernel's answer to "who listens on this port" (lsof), not
// anything the holder says about itself. And only a holder that answers as a
// fleetdeck panel is stopped: anything else on the port is left alone and
// reported, never signalled. Stopping means SIGTERM first, as Panel.Stop
// does, and SIGKILL only after grace; done means nothing listens on the port
// any more -- which is what the next panel needs, and which a finished process
// its parent has not yet reaped satisfies too.
//
// Nothing answering at panelURL is nothing to stop, and not an error.
func StopHolder(ctx context.Context, panelURL string, grace time.Duration) error {
	if !answers(ctx, panelURL) {
		return nil
	}
	if !isPanel(ctx, panelURL) {
		return fmt.Errorf("what answers at %s is not a fleetdeck panel; it has been left alone", panelURL)
	}
	port, err := portOf(panelURL)
	if err != nil {
		return err
	}
	pid, err := listenerPID(ctx, port)
	if err != nil {
		return err
	}
	if pid == 0 {
		return nil
	}
	// The panel is being replaced, not closed: what it owns goes on to the
	// next one. A panel too old to know the route stops as it always did.
	announceHandover(ctx, panelURL)
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("stop the panel (pid %d): %w", pid, err)
	}
	if portFreed(ctx, port, grace) {
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("kill the panel (pid %d): %w", pid, err)
	}
	if portFreed(ctx, port, holderGone) {
		return nil
	}
	return fmt.Errorf("the panel (pid %d) still holds port %d after SIGKILL", pid, port)
}

// isPanel reports whether panelURL answers as a fleetdeck panel: a snapshot
// that carries a build fingerprint.
func isPanel(ctx context.Context, panelURL string) bool {
	_, ok := holderBuild(ctx, panelURL)
	return ok
}

func portOf(panelURL string) (int, error) {
	u, err := url.Parse(panelURL)
	if err != nil {
		return 0, err
	}
	_, p, err := net.SplitHostPort(u.Host)
	if err != nil {
		return 0, fmt.Errorf("no port in %s: %w", panelURL, err)
	}
	return strconv.Atoi(p)
}

// listenerPID is the process listening on the TCP port, or 0 when none is.
func listenerPID(ctx context.Context, port int) (int, error) {
	lsof, err := lsofPath()
	if err != nil {
		return 0, fmt.Errorf("find who holds port %d: %w", port, err)
	}
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, lsof, "-nP", "-t", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN")
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		// lsof exits 1 when it finds nothing, and says nothing.
		if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 && strings.TrimSpace(errOut.String()) == "" {
			return 0, nil
		}
		return 0, fmt.Errorf("lsof on port %d: %w %s", port, err, strings.TrimSpace(errOut.String()))
	}
	pids := map[int]bool{}
	for _, f := range strings.Fields(out.String()) {
		if pid, err := strconv.Atoi(f); err == nil {
			pids[pid] = true
		}
	}
	switch len(pids) {
	case 0:
		return 0, nil
	case 1:
		for pid := range pids {
			return pid, nil
		}
	}
	return 0, fmt.Errorf("%d processes listen on port %d; not choosing one to stop", len(pids), port)
}

// executableOf is the binary the process pid runs, as the kernel has it: the
// first text file lsof lists for the process is its executable, named with
// every symlink in its path resolved.
func executableOf(ctx context.Context, pid int) (string, error) {
	lsof, err := lsofPath()
	if err != nil {
		return "", fmt.Errorf("find the binary of pid %d: %w", pid, err)
	}
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, lsof, "-a", "-p", strconv.Itoa(pid), "-d", "txt", "-Fn")
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("lsof on pid %d: %w %s", pid, err, strings.TrimSpace(errOut.String()))
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if name, ok := strings.CutPrefix(line, "n"); ok && name != "" {
			return name, nil
		}
	}
	return "", fmt.Errorf("lsof lists no binary for pid %d", pid)
}

// InstalledPanelOn checks the actual listener before a dev panel sends
// a handoff summary. An HTTP build fingerprint alone is self-reported.
func InstalledPanelOn(ctx context.Context, port int) bool {
	pid, err := listenerPID(ctx, port)
	if err != nil || pid == 0 {
		return false
	}
	exe, err := executableOf(ctx, pid)
	if err != nil {
		return false
	}
	dirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	for _, dir := range dirs {
		if exe == realPath(filepath.Join(dir, "fleetdeck.app", "Contents", "MacOS", "fleetdeck")) {
			return true
		}
	}
	return false
}

// portFreed waits up to d for nothing to listen on port.
func portFreed(ctx context.Context, port int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if pid, err := listenerPID(ctx, port); err == nil && pid == 0 {
			return true
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// announceHandover tells the panel at panelURL that another replaces it.
// Best effort and bounded: a panel that does not answer is stopped anyway.
func announceHandover(ctx context.Context, panelURL string) {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(panelURL, "/")+"/api/handover", strings.NewReader("{}"))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if res, err := http.DefaultClient.Do(req); err == nil {
		_ = res.Body.Close()
	}
}
