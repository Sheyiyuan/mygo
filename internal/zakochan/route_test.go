package zakochan

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveBackendRouting(t *testing.T) {
	// Create a real temporary Unix domain socket to test Wayland socket probing.
	tmpDir := t.TempDir()
	sockPath := filepath.Join(tmpDir, "wayland-0")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("failed to create temp unix socket: %v", err)
	}
	defer ln.Close()

	// Create a regular file (NOT a socket) to verify ModeSocket check.
	regularPath := filepath.Join(tmpDir, "not-a-socket")
	if err := os.WriteFile(regularPath, []byte("x"), 0o600); err != nil {
		t.Fatalf("failed to write temp file: %v", err)
	}

	// Create a zombie (stale) Unix socket file: exists with os.ModeSocket,
	// but no listener is bound so net.DialTimeout fails with ECONNREFUSED.
	staleSockPath := filepath.Join(tmpDir, "wayland-stale")
	staleLn, err := net.Listen("unix", staleSockPath)
	if err != nil {
		t.Fatalf("failed to create temp stale unix socket: %v", err)
	}
	staleLn.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := staleLn.Close(); err != nil {
		t.Fatalf("failed to close stale unix listener: %v", err)
	}
	if info, err := os.Stat(staleSockPath); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("expected stale socket file to remain with ModeSocket, got info=%v err=%v", info, err)
	}

	probeOK := func() error { return nil }
	probeFail := func() error { return errors.New("dlopen libzakochan.so failed") }

	tests := []struct {
		name      string
		env       map[string]string
		probe     func() error
		wantSel   Selection
		wantErr   bool
		errSubstr string
	}{
		{
			name:    "auto_with_valid_wayland_socket_and_probe_ok",
			env:     map[string]string{"XDG_RUNTIME_DIR": tmpDir, "WAYLAND_DISPLAY": "wayland-0"},
			probe:   probeOK,
			wantSel: SelectZakochan,
		},
		{
			name:    "explicit_auto_with_wayland_socket_env",
			env:     map[string]string{EnvBackend: "auto", "WAYLAND_SOCKET": "3"},
			probe:   probeOK,
			wantSel: SelectZakochan,
		},
		{
			name:    "auto_with_wayland_socket_fd_zero",
			env:     map[string]string{EnvBackend: "auto", "WAYLAND_SOCKET": "0"},
			probe:   probeOK,
			wantSel: SelectZakochan,
		},
		{
			name:    "auto_falls_back_to_gtk_when_wayland_socket_non_integer",
			env:     map[string]string{EnvBackend: "auto", "WAYLAND_SOCKET": "not-an-fd"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "auto_falls_back_to_gtk_when_wayland_socket_negative",
			env:     map[string]string{EnvBackend: "auto", "WAYLAND_SOCKET": "-1"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "auto_falls_back_to_gtk_when_wayland_socket_is_stale_zombie",
			env:     map[string]string{"XDG_RUNTIME_DIR": tmpDir, "WAYLAND_DISPLAY": "wayland-stale"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "auto_falls_back_to_gtk_when_gdk_backend_x11",
			env:     map[string]string{"GDK_BACKEND": "x11", "XDG_RUNTIME_DIR": tmpDir, "WAYLAND_DISPLAY": "wayland-0"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "auto_falls_back_to_gtk_when_no_wayland_env",
			env:     map[string]string{"DISPLAY": ":0"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "auto_falls_back_to_gtk_when_wayland_display_is_regular_file",
			env:     map[string]string{"XDG_RUNTIME_DIR": tmpDir, "WAYLAND_DISPLAY": "not-a-socket"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "auto_falls_back_to_gtk_when_probe_fails",
			env:     map[string]string{"XDG_RUNTIME_DIR": tmpDir, "WAYLAND_DISPLAY": "wayland-0"},
			probe:   probeFail,
			wantSel: SelectGTK,
		},
		{
			name:    "explicit_gtk_forces_gtk",
			env:     map[string]string{EnvBackend: "gtk", "XDG_RUNTIME_DIR": tmpDir, "WAYLAND_DISPLAY": "wayland-0"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "explicit_gtk4_forces_gtk",
			env:     map[string]string{EnvBackend: "GTK4", "WAYLAND_SOCKET": "5"},
			probe:   probeOK,
			wantSel: SelectGTK,
		},
		{
			name:    "explicit_zakochan_forces_zakochan_even_with_gdk_x11",
			env:     map[string]string{EnvBackend: "zakochan", "GDK_BACKEND": "x11"},
			probe:   probeOK,
			wantSel: SelectZakochan,
		},
		{
			name:      "explicit_zakochan_surfaces_probe_error",
			env:       map[string]string{EnvBackend: "zakochan"},
			probe:     probeFail,
			wantSel:   SelectZakochan,
			wantErr:   true,
			errSubstr: "dlopen libzakochan.so failed",
		},
		{
			name:      "explicit_wayland_surfaces_probe_error",
			env:       map[string]string{EnvBackend: "wayland"},
			probe:     probeFail,
			wantSel:   SelectZakochan,
			wantErr:   true,
			errSubstr: "MYGO_LINUX_BACKEND=wayland",
		},
		{
			name:      "unknown_backend_returns_error",
			env:       map[string]string{EnvBackend: "bogus"},
			probe:     probeOK,
			wantSel:   SelectZakochan,
			wantErr:   true,
			errSubstr: "unknown MYGO_LINUX_BACKEND",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(k string) string { return tc.env[k] }
			sel, err := ResolveBackend(getenv, os.Stat, tc.probe)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (sel=%q)", tc.errSubstr, sel)
				}
				if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.errSubstr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if sel != tc.wantSel {
				t.Fatalf("selection = %q, want %q", sel, tc.wantSel)
			}
		})
	}
}

func TestCandidateLibraryPathsEnvPriority(t *testing.T) {
	t.Setenv("ZAKOCHAN_LIB", "/opt/custom/libzakochan.so")
	paths := candidateLibraryPaths("")
	if len(paths) < 2 {
		t.Fatalf("expected at least 2 candidate paths, got %v", paths)
	}
	if paths[0] != "/opt/custom/libzakochan.so" {
		t.Fatalf("paths[0] = %q, want ZAKOCHAN_LIB first", paths[0])
	}
	if paths[1] != "libzakochan.so" {
		t.Fatalf("paths[1] = %q, want default soname second", paths[1])
	}

	explicit := candidateLibraryPaths("/explicit/libzakochan.so")
	if len(explicit) != 1 || explicit[0] != "/explicit/libzakochan.so" {
		t.Fatalf("explicit paths = %v, want single explicit entry", explicit)
	}
}
