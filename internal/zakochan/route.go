package zakochan

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const waylandDialTimeout = 150 * time.Millisecond

// EnvBackend selects the Linux backend for mygo:
//   - "gtk" or "gtk4": force the GTK4 + WebKitGTK6 backend (internal/linux)
//   - "zakochan" or "wayland": force the native Wayland zakochan backend
//   - "" or "auto" (default): auto-select zakochan when Wayland + libzakochan.so
//     are available and GDK_BACKEND is not explicitly "x11", else fall back to GTK4.
const EnvBackend = "MYGO_LINUX_BACKEND"

// Selection identifies the chosen Linux platform backend.
type Selection string

const (
	SelectGTK      Selection = "gtk"
	SelectZakochan Selection = "zakochan"
)

// ResolveBackend determines which Linux backend to use based on environment,
// Wayland socket presence, and libzakochan.so availability.
//
// When MYGO_LINUX_BACKEND explicitly requests "zakochan" or "wayland", probe is
// NOT swallowed on failure: the error is returned directly so the caller can
// surface it instead of falling back silently.
func ResolveBackend(
	getenv func(string) string,
	stat func(string) (os.FileInfo, error),
	probe func() error,
) (Selection, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if stat == nil {
		stat = os.Stat
	}

	mode := strings.ToLower(strings.TrimSpace(getenv(EnvBackend)))
	switch mode {
	case "gtk", "gtk4":
		return SelectGTK, nil
	case "zakochan", "wayland":
		if probe != nil {
			if err := probe(); err != nil {
				return SelectZakochan, fmt.Errorf("mygo: %s=%s failed to load libzakochan.so: %w", EnvBackend, mode, err)
			}
		}
		return SelectZakochan, nil
	case "", "auto":
		if strings.EqualFold(strings.TrimSpace(getenv("GDK_BACKEND")), "x11") {
			return SelectGTK, nil
		}
		if !hasWaylandSocket(getenv, stat) {
			return SelectGTK, nil
		}
		if probe != nil {
			if err := probe(); err != nil {
				return SelectGTK, nil
			}
		}
		return SelectZakochan, nil
	default:
		return SelectZakochan, fmt.Errorf("mygo: unknown %s=%q (expected auto, gtk, or zakochan)", EnvBackend, mode)
	}
}

// hasWaylandSocket reports whether the process environment points to an active
// Wayland socket (valid non-negative WAYLAND_SOCKET FD, or a live Unix socket
// at $XDG_RUNTIME_DIR/$WAYLAND_DISPLAY).
func hasWaylandSocket(getenv func(string) string, stat func(string) (os.FileInfo, error)) bool {
	if rawFD := strings.TrimSpace(getenv("WAYLAND_SOCKET")); rawFD != "" {
		fd, err := strconv.Atoi(rawFD)
		return err == nil && fd >= 0
	}
	display := strings.TrimSpace(getenv("WAYLAND_DISPLAY"))
	if display == "" {
		return false
	}
	var socketPath string
	if filepath.IsAbs(display) {
		socketPath = display
	} else {
		runtimeDir := strings.TrimSpace(getenv("XDG_RUNTIME_DIR"))
		if runtimeDir == "" {
			return false
		}
		socketPath = filepath.Join(runtimeDir, display)
	}
	info, err := stat(socketPath)
	if err != nil || info == nil || info.Mode()&os.ModeSocket == 0 {
		return false
	}
	conn, err := net.DialTimeout("unix", socketPath, waylandDialTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// SelectBackend runs ResolveBackend against the real process environment and
// probes libzakochan.so. When SelectZakochan is returned with err == nil, lib
// is the already-opened *Lib (avoiding redundant dlopen/dlclose cycles).
func SelectBackend() (sel Selection, lib *Lib, err error) {
	var opened *Lib
	sel, err = ResolveBackend(os.Getenv, os.Stat, func() error {
		l, openErr := Open("")
		if openErr != nil {
			return openErr
		}
		opened = l
		return nil
	})
	if sel != SelectZakochan && opened != nil {
		_ = opened.Close()
		opened = nil
	}
	return sel, opened, err
}
