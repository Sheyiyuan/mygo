//go:build linux && !android && (amd64 || arm64 || loong64)

package zakochan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/egoist/mygo/internal/inotify"
	"github.com/egoist/mygo/internal/platform"
)

var (
	_ platform.Backend     = (*Backend)(nil)
	_ platform.ExitBackend = (*Backend)(nil)
)

// Backend is the native Linux Wayland implementation of platform.Backend
// backed by libzakochan.so (C ABI v0) with zero GTK/GLib dependencies.
type Backend struct {
	lib       *Lib
	initErr   error
	app       atomic.Pointer[App]
	h         platform.AppHandler
	name      string
	appID     string
	running   bool
	exited    atomic.Bool

	windows map[uint64]*backendWindow
	trays   map[uint64]*backendTray

	signaled   atomic.Bool
	signalable atomic.Bool

	// pendingFrames holds windows awaiting a synthetic main-thread SurfaceFrame
	// (e.g. hidden first-frame rendering before mapping, or first configure).
	frameMu       sync.Mutex
	pendingFrames map[uint64]*backendWindow

	// theme state
	themeDark   bool
	themeSource string // "", "system", "light", "dark"

	// last known global pointer coordinates (DIPs) updated on pointer events.
	cursorMu  sync.Mutex
	cursorPos platform.Point

	// tray counter for stable default IDs
	trayCount int

	// active portal notification IDs for RemoveAllNotifications
	notifIDs map[string]struct{}

	// most recent file paths delivered via AppEventOpenFiles
	droppedFiles []string

	// currently staged XDG activation token for nested withActivationToken scopes
	activationTokenMu sync.Mutex
	activationToken   string

	// frame presentation observability counters
	presentOK  atomic.Uint64
	presentErr atomic.Uint64
}

// New creates a zakochan backend that loads libzakochan.so during Init.
func New() *Backend {
	return newBackend(nil, nil)
}

// NewWithLib creates a zakochan backend using an already-opened *Lib.
func NewWithLib(lib *Lib) *Backend {
	return newBackend(lib, nil)
}

// NewWithError creates a zakochan backend whose Init returns err immediately.
// Used when MYGO_LINUX_BACKEND explicitly forces zakochan but library loading failed.
func NewWithError(err error) *Backend {
	return newBackend(nil, err)
}

func newBackend(lib *Lib, initErr error) *Backend {
	return &Backend{
		lib:           lib,
		initErr:       initErr,
		windows:       make(map[uint64]*backendWindow),
		trays:         make(map[uint64]*backendTray),
		pendingFrames: make(map[uint64]*backendWindow),
		notifIDs:      make(map[string]struct{}),
	}
}

func (b *Backend) Name() string { return "linux/zakochan" }

// IsMainThread reports whether the caller runs on the thread that created
// ZakoApp (or the process main thread before Init). Safe from any goroutine.
func (b *Backend) IsMainThread() bool {
	if b != nil {
		if app := b.app.Load(); app != nil {
			return app.IsMainThread()
		}
	}
	return syscall.Gettid() == syscall.Getpid()
}

func (b *Backend) Init(h platform.AppHandler, opts platform.AppOptions) error {
	if b.initErr != nil {
		return b.initErr
	}
	b.h = h
	b.name = opts.Name
	b.appID = resolveAppID(opts)

	if b.lib == nil {
		lib, err := Open("")
		if err != nil {
			return fmt.Errorf("mygo: zakochan backend init failed: %w", err)
		}
		b.lib = lib
	}

	app, err := b.lib.CreateApp(AppOptions{
		Background: opts.Background,
		Name:       b.name,
		AppID:      b.appID,
	}, Callbacks{
		OnAppEvent:     b.onAppEvent,
		OnWindowEvent:  b.onWindowEvent,
		OnSurfaceEvent: b.onSurfaceEvent,
		OnTrayEvent:    b.onTrayEvent,
	})
	if err != nil {
		return fmt.Errorf("mygo: zakochan CreateApp failed: %w", err)
	}
	b.app.Store(app)

	if dark, err := app.ThemeIsDark(); err == nil {
		b.themeDark = dark
	}

	b.signalable.Store(true)
	b.Signal()
	return nil
}

func resolveAppID(opts platform.AppOptions) string {
	if opts.Slug != "" {
		return opts.Slug
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return filepath.Base(exe)
	}
	if opts.Name != "" {
		return opts.Name
	}
	return "mygo"
}

func (b *Backend) Run() error {
	app := b.app.Load()
	if app == nil {
		return errors.New("mygo: zakochan backend not initialized")
	}
	b.running = true
	defer func() {
		b.running = false
		if b.exited.Load() {
			if cur := b.app.Load(); cur != nil {
				if cur.Destroy() == nil {
					b.app.CompareAndSwap(cur, nil)
				}
			}
		}
	}()
	return app.Run()
}

func (b *Backend) Quit() {
	if app := b.app.Load(); app != nil {
		_ = app.Quit()
	}
}

// Exiting implements platform.ExitBackend, tearing down native handles cleanly.
func (b *Backend) Exiting() {
	if b.exited.CompareAndSwap(false, true) {
		b.signalable.Store(false)

		for id, t := range b.trays {
			t.destroyInternal()
			delete(b.trays, id)
		}
		for id, w := range b.windows {
			w.closeInternal(false)
			delete(b.windows, id)
		}
	}
	if app := b.app.Load(); app != nil {
		if app.Destroy() == nil {
			b.app.CompareAndSwap(app, nil)
		}
	}
}

func (b *Backend) Signal() {
	if !b.signalable.Load() {
		return
	}
	app := b.app.Load()
	if app == nil {
		return
	}
	if !b.signaled.CompareAndSwap(false, true) {
		return
	}
	if err := app.Signal(); err != nil {
		b.signaled.Store(false)
	}
}

func (b *Backend) Step() {
	if app := b.app.Load(); app != nil {
		_ = app.Step()
	}
}

func (b *Backend) Wake() {
	if app := b.app.Load(); app != nil {
		_ = app.Wake()
	}
}

func (b *Backend) scheduleFrame(w *backendWindow) {
	if w == nil || w.closed {
		return
	}
	b.frameMu.Lock()
	b.pendingFrames[w.id] = w
	b.frameMu.Unlock()
	b.Signal()
}

func (b *Backend) drainPendingFrames() {
	b.frameMu.Lock()
	if len(b.pendingFrames) == 0 {
		b.frameMu.Unlock()
		return
	}
	batch := make([]*backendWindow, 0, len(b.pendingFrames))
	for id, w := range b.pendingFrames {
		batch = append(batch, w)
		delete(b.pendingFrames, id)
	}
	b.frameMu.Unlock()

	for _, w := range batch {
		if w.closed || w.surf == nil {
			continue
		}
		if w.surf.frameWanted || !w.surf.drawn {
			w.surf.deliverFrame(0)
		}
	}
}

func (b *Backend) onAppEvent(ev AppEventData) uint8 {
	switch ev.Kind {
	case AppEventReady:
		if b.h != nil {
			b.h.Ready()
		}
		b.drainPendingFrames()
	case AppEventDispatch:
		b.signaled.Store(false)
		if b.h != nil {
			b.h.Dispatch()
		}
		b.drainPendingFrames()
	case AppEventQuitRequested:
		if b.h == nil || b.h.QuitRequested() {
			return EventConsumed
		}
		return EventIgnored
	case AppEventTerminating:
		if b.h != nil {
			b.h.Terminating()
		}
	case AppEventThemeChanged:
		dark := ev.IsDark()
		prevSystem := b.themeDark
		b.themeDark = dark
		if prevSystem != dark {
			for _, t := range b.trays {
				t.onSystemThemeChanged(dark)
			}
			if b.h != nil && (b.themeSource == "" || b.themeSource == "system") {
				b.h.ThemeChanged()
			}
		}
	case AppEventDisplaysChanged:
		if b.h != nil {
			b.h.DisplaysChanged()
		}
	case AppEventOpenFiles:
		if paths := ev.OpenFiles(); len(paths) > 0 {
			b.droppedFiles = append([]string(nil), paths...)
			if b.h != nil {
				b.h.OpenFiles(paths)
			}
			return EventConsumed
		}
	}
	return EventIgnored
}

func (b *Backend) SetApplicationMenu(*platform.Menu) {}

func (b *Backend) PopupMenu(*platform.Menu, platform.Window, *platform.Point) {}

func (b *Backend) UpdateMenuItem(item *platform.MenuItem) {
	if item == nil {
		return
	}
	for _, t := range b.trays {
		t.updateMenuItem(item)
	}
}

func (b *Backend) App() platform.AppController { return appController{b} }
func (b *Backend) Dialogs() platform.Dialogs   { return dialogs{b} }
func (b *Backend) Clipboard() platform.Clipboard {
	return clipboard{b}
}
func (b *Backend) Shell() platform.Shell           { return shell{b} }
func (b *Backend) Screen() platform.Screen         { return screen{b} }
func (b *Backend) Theme() platform.Theme           { return theme{b} }
func (b *Backend) Power() platform.Power           { return power{} }
func (b *Backend) Network() platform.Network       { return network{} }
func (b *Backend) NowPlaying() platform.NowPlaying { return nowPlaying{} }
func (b *Backend) Secrets() platform.Secrets       { return secrets{} }

func (b *Backend) Applications() ([]platform.Application, error) {
	return nil, platform.ErrUnsupported
}

func (b *Backend) NewFileWatch(notify func(platform.FileWatchNotice)) (platform.FileWatch, error) {
	return inotify.New(notify)
}

func (b *Backend) ReplaceFile(target, replacement string) error {
	if info, err := os.Stat(target); err == nil {
		if err := os.Chmod(replacement, info.Mode().Perm()|info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky)); err != nil {
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			_ = os.Lchown(replacement, int(st.Uid), int(st.Gid))
		}
	}
	return os.Rename(replacement, target)
}

func (b *Backend) RegisterHotkey(int, string, platform.HotkeyOptions) error {
	return platform.ErrUnsupported
}

func (b *Backend) UnregisterHotkey(int) {}

func (b *Backend) NotificationsSupported() bool {
	if b == nil {
		return false
	}
	return b.app.Load() != nil || os.Getenv("DBUS_SESSION_BUS_ADDRESS") != ""
}

func (b *Backend) ShowNotification(n *platform.Notification, done func(error)) {
	err := b.showNotification(n)
	if done != nil {
		done(err)
	}
}

func (b *Backend) showNotification(n *platform.Notification) error {
	if b == nil {
		return platform.ErrUnsupported
	}
	opts, err := buildNotificationOptions(n)
	if err != nil {
		return err
	}
	app := b.app.Load()
	if app == nil {
		return platform.ErrUnsupported
	}
	if err := app.PortalShowNotification(opts); err != nil {
		return err
	}
	if b.notifIDs == nil {
		b.notifIDs = make(map[string]struct{})
	}
	b.notifIDs[opts.ID] = struct{}{}
	return nil
}

func (b *Backend) RemoveNotification(id string) {
	if b == nil || id == "" {
		return
	}
	delete(b.notifIDs, id)
	if app := b.app.Load(); app != nil {
		_ = app.PortalRemoveNotification(id)
	}
}

func (b *Backend) RemoveAllNotifications() {
	if b == nil || len(b.notifIDs) == 0 {
		return
	}
	ids := make([]string, 0, len(b.notifIDs))
	for id := range b.notifIDs {
		ids = append(ids, id)
	}
	for _, id := range ids {
		b.RemoveNotification(id)
	}
}

// WebViewAvailable reports false on the pure-Wayland zakochan backend.
// Apps requiring WebKitGTK webviews can force MYGO_LINUX_BACKEND=gtk.
func (b *Backend) WebViewAvailable() bool { return false }

// PresentCount returns the number of frames successfully presented via PresentDamage.
func (b *Backend) PresentCount() uint64 { return b.presentOK.Load() }

// PresentErrors returns the number of PresentDamage calls that returned an error.
func (b *Backend) PresentErrors() uint64 { return b.presentErr.Load() }
