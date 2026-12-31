package zakochan

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/transfer"
)

// --- AppController ---

type appController struct{ b *Backend }

var _ platform.AppController = appController{}

func (appController) SetActivationPolicy(string) {}
func (appController) AllowForeground()           {}

func (a appController) WithActivationToken(token string, fn func()) {
	a.b.withActivationToken(token, fn)
}

func (b *Backend) withActivationToken(token string, fn func()) {
	if fn == nil {
		return
	}
	if token != "" {
		if app := b.app.Load(); app != nil {
			_ = app.SetActivationToken(token)
			defer func() {
				if cur := b.app.Load(); cur != nil {
					_ = cur.SetActivationToken("")
				}
			}()
		}
	}
	fn()
}

func (a appController) Activate() {
	for _, w := range a.b.windows {
		if !w.closed && w.visible {
			w.Focus()
			return
		}
	}
}

func (a appController) Hide() {
	for _, w := range a.b.windows {
		if !w.closed && w.visible {
			w.Hide()
		}
	}
}

func (a appController) Unhide() {
	for _, w := range a.b.windows {
		if !w.closed && !w.visible {
			w.Show()
		}
	}
}

func (appController) IsHidden() bool { return false }

func (a appController) IsActive() bool {
	for _, w := range a.b.windows {
		if !w.closed && w.IsFocused() {
			return true
		}
	}
	return false
}

func (appController) SetBadge(string)                       {}
func (appController) Badge() string                         { return "" }
func (appController) Bounce(bool) int                       { return 0 }
func (appController) CancelBounce(int)                      {}
func (appController) SetDockIcon([]byte) error              { return nil }
func (appController) SetDockMenu(*platform.Menu)            {}
func (appController) ShowAboutPanel(platform.AboutPanelOptions) {}
func (appController) Package() (platform.PackageInfo, bool) { return platform.PackageInfo{}, false }
func (appController) AddRecentDocument(string) error        { return platform.ErrUnsupported }
func (appController) ClearRecentDocuments() error           { return platform.ErrUnsupported }
func (appController) SetJumpList(platform.JumpList) error   { return nil }

func (appController) NewDataStore(platform.DataStoreOptions) (platform.DataStore, error) {
	return nil, platform.ErrUnsupported
}

func (appController) ClearBrowsingData(_ platform.DataStore, _ platform.SiteData, done func(error)) {
	if done != nil {
		done(platform.ErrUnsupported)
	}
}

func (appController) ListCookies(_ platform.DataStore, _ string, done func([]platform.Cookie, error)) {
	if done != nil {
		done(nil, platform.ErrUnsupported)
	}
}

func (appController) SetCookie(_ platform.DataStore, _ platform.Cookie, done func(error)) {
	if done != nil {
		done(platform.ErrUnsupported)
	}
}

func (appController) DeleteCookie(_ platform.DataStore, _ platform.CookieKey, done func(error)) {
	if done != nil {
		done(platform.ErrUnsupported)
	}
}

func (appController) ClearCookies(_ platform.DataStore, done func(error)) {
	if done != nil {
		done(platform.ErrUnsupported)
	}
}

func (appController) CompileContentRules(_, _, _ string, done func(any, error)) {
	if done != nil {
		done(nil, platform.ErrUnsupported)
	}
}

func (appController) PreferredLanguages() []string {
	locale := envLocale("LC_MESSAGES")
	var out []string
	if locale != "" {
		for l := range strings.SplitSeq(os.Getenv("LANGUAGE"), ":") {
			if l != "" {
				out = append(out, l)
			}
		}
		out = append(out, locale)
	}
	return out
}

func envLocale(category string) string {
	for _, env := range []string{"LC_ALL", category, "LANG"} {
		if v := os.Getenv(env); v != "" {
			if v == "C" || v == "POSIX" || strings.HasPrefix(v, "C.") {
				return ""
			}
			return v
		}
	}
	return ""
}

func (appController) Region() platform.Region {
	return platform.Region{Locale: envLocale("LC_TIME"), FirstWeekday: -1}
}

func (appController) SavedLocale() (string, bool)     { return "", false }
func (appController) SaveLocale(string) bool          { return false }
func (appController) SetLanguages([]string, bool)     {}
func (appController) RegisterURLScheme(string, string, string) error   { return platform.ErrUnsupported }
func (appController) UnregisterURLScheme(string, string, string) error { return platform.ErrUnsupported }
func (appController) IsURLSchemeRegistered(string, string, string) bool { return false }
func (appController) SetOpenAtLogin(bool, string, string, string, string) error {
	return platform.ErrUnsupported
}
func (appController) OpenAtLogin(string, string, string, string) bool { return false }
func (appController) OpenedAtLogin() bool                             { return false }

// --- Screen ---

type screen struct{ b *Backend }

var _ platform.Screen = screen{}

func (s screen) Displays() []platform.Display {
	if s.b == nil {
		return nil
	}
	app := s.b.app.Load()
	if app == nil {
		return nil
	}
	list, err := app.Displays()
	if err != nil || len(list) == 0 {
		return nil
	}
	out := make([]platform.Display, len(list))
	for i, d := range list {
		scale := d.ScaleFactor
		if scale <= 0 {
			scale = 1.0
		}
		out[i] = platform.Display{
			ID:          d.ID,
			Label:       d.Label,
			Bounds:      rectFromZako(d.Bounds),
			WorkArea:    rectFromZako(d.WorkArea),
			ScaleFactor: scale,
			Rotation:    int(d.Rotation),
			Internal:    d.Internal,
			Primary:     d.Primary,
		}
	}
	for i, d := range out {
		if d.Primary && i > 0 {
			out[0], out[i] = out[i], out[0]
			break
		}
	}
	return out
}

func (s screen) CursorPoint() platform.Point {
	if s.b == nil {
		return platform.Point{}
	}
	s.b.cursorMu.Lock()
	p := s.b.cursorPos
	s.b.cursorMu.Unlock()
	return p
}

// --- Theme ---

type theme struct{ b *Backend }

var _ platform.Theme = theme{}

func (b *Backend) systemDark() bool {
	if app := b.app.Load(); app != nil {
		if dark, err := app.ThemeIsDark(); err == nil {
			b.themeDark = dark
		}
	}
	return b.themeDark
}

func (t theme) IsDark() bool {
	if t.b == nil {
		return false
	}
	switch t.b.themeSource {
	case "light":
		return false
	case "dark":
		return true
	default:
		return t.b.systemDark()
	}
}

func (t theme) SetSource(source string) {
	if t.b == nil {
		return
	}
	prev := t.IsDark()
	t.b.themeSource = source
	if t.b.h != nil && t.IsDark() != prev {
		t.b.h.ThemeChanged()
	}
}

func (theme) UIFont() string { return "" }

func (theme) FontRendering() platform.FontRendering {
	return platform.FontRendering{Antialias: "gray", Hinting: "slight"}
}

func (theme) Preferences() platform.Preferences {
	return platform.Preferences{
		TextScale:  1,
		Pointer:    platform.PointerFine,
		AnyPointer: platform.PointerFine,
	}
}

// --- Clipboard ---

type clipboard struct{ b *Backend }

var _ platform.Clipboard = clipboard{}

func (clipboard) WatchChanges(func()) (func(), error) {
	return nil, platform.ErrUnsupported
}

func (c clipboard) ReadData(formats []transfer.Format) (transfer.Data, error) {
	if c.b == nil {
		return transfer.Data{}, transfer.ErrFormat
	}
	app := c.b.app.Load()
	if app == nil {
		return transfer.Data{}, transfer.ErrFormat
	}
	wantText := len(formats) == 0
	wantPNG := len(formats) == 0
	for _, f := range formats {
		switch f {
		case transfer.Text:
			wantText = true
		case transfer.PNG:
			wantPNG = true
		}
	}
	var reps []transfer.Representation
	if wantText {
		if txt, err := app.ClipboardReadText(); err == nil && txt != "" {
			reps = append(reps, transfer.Bytes(transfer.Text, []byte(txt)))
		}
	}
	if wantPNG {
		if pngBytes, err := app.ClipboardReadPNG(); err == nil && len(pngBytes) > 0 {
			reps = append(reps, transfer.Bytes(transfer.PNG, pngBytes))
		}
	}
	if len(reps) == 0 {
		if len(formats) > 0 {
			return transfer.Data{}, transfer.ErrFormat
		}
		return transfer.Data{}, nil
	}
	return transfer.New(transfer.NewItem(reps...)), nil
}

func (c clipboard) WriteData(data transfer.Data, _ bool, released func()) error {
	if c.b == nil {
		return platform.ErrUnsupported
	}
	app := c.b.app.Load()
	if app == nil {
		return platform.ErrUnsupported
	}
	var wrote bool
	for _, item := range data.Items() {
		if b, err := item.Read(transfer.Text); err == nil {
			if err := app.ClipboardWriteText(string(b)); err != nil {
				return err
			}
			wrote = true
		} else if b, err := item.Read(transfer.PNG); err == nil {
			if err := app.ClipboardWritePNG(b); err != nil {
				return err
			}
			wrote = true
		}
	}
	if !wrote {
		return transfer.ErrFormat
	}
	if released != nil {
		released()
	}
	return nil
}

func (c clipboard) Formats() []transfer.Format {
	if c.b == nil {
		return nil
	}
	app := c.b.app.Load()
	if app == nil {
		return nil
	}
	var out []transfer.Format
	if txt, err := app.ClipboardReadText(); err == nil && txt != "" {
		out = append(out, transfer.Text)
	}
	if pngBytes, err := app.ClipboardReadPNG(); err == nil && len(pngBytes) > 0 {
		out = append(out, transfer.PNG)
	}
	return out
}

func (clipboard) Flush() error { return nil }
func (clipboard) Close()       {}

func (c clipboard) ReadText() string {
	if c.b == nil {
		return ""
	}
	app := c.b.app.Load()
	if app == nil {
		return ""
	}
	txt, err := app.ClipboardReadText()
	if err != nil {
		return ""
	}
	return txt
}

func (c clipboard) WriteText(text string) {
	if c.b != nil {
		if app := c.b.app.Load(); app != nil {
			_ = app.ClipboardWriteText(text)
		}
	}
}

func (clipboard) ReadHTML() string { return "" }
func (clipboard) WriteHTML(string) {}

func (c clipboard) ReadImage() []byte {
	if c.b == nil {
		return nil
	}
	app := c.b.app.Load()
	if app == nil {
		return nil
	}
	pngBytes, err := app.ClipboardReadPNG()
	if err != nil {
		return nil
	}
	return pngBytes
}

func (c clipboard) WriteImage(png []byte) error {
	if c.b == nil {
		return platform.ErrUnsupported
	}
	app := c.b.app.Load()
	if app == nil {
		return platform.ErrUnsupported
	}
	if len(png) == 0 {
		return errors.New("mygo: empty clipboard image")
	}
	return app.ClipboardWritePNG(png)
}

func (c clipboard) Clear() {
	if c.b != nil {
		if app := c.b.app.Load(); app != nil {
			_ = app.ClipboardClear()
		}
	}
}

func (c clipboard) AvailableFormats() []string {
	fmts := c.Formats()
	out := make([]string, len(fmts))
	for i, f := range fmts {
		out[i] = string(f)
	}
	return out
}

// --- Shell & FileManager (pure Go, zero GTK/GLib) ---

type shell struct{}

var _ platform.Shell = shell{}

func (shell) OpenExternal(url string) error {
	return xdgOpen(url)
}

func (shell) OpenPath(path string) error {
	return xdgOpen(path)
}

func xdgOpen(target string) error {
	cmd := exec.Command("xdg-open", target)
	return cmd.Start()
}

func (shell) TrashItem(string) error                          { return platform.ErrUnsupported }
func (shell) TrashItemResult(string) (string, error)          { return "", platform.ErrUnsupported }
func (shell) PreviewItem(string) error                        { return platform.ErrUnsupported }
func (shell) Beep()                                           {}
func (shell) FileIcon(string, int) ([]byte, error)            { return nil, platform.ErrUnsupported }
func (shell) TypeIcon(string, int) ([]byte, error)            { return nil, platform.ErrUnsupported }
func (shell) OpenApplication(string) error                    { return platform.ErrUnsupported }
func (shell) DefaultApp(string) (platform.Application, error) { return platform.Application{}, platform.ErrUnsupported }

// FileManager reveals items using pure-Go xdg-open on the parent folder.
type FileManager struct{}

var _ platform.FileManager = FileManager{}

func (FileManager) ShowItemInFolder(path string) {
	_ = xdgOpen(filepath.Dir(path))
}

func (FileManager) RevealItem(path string, done func(error)) {
	err := xdgOpen(filepath.Dir(path))
	if done != nil {
		done(err)
	}
}

// --- Safe fallback stubs for M1-uncovered services ---

type dialogs struct{}

var _ platform.Dialogs = dialogs{}

func (dialogs) ShowOpenDialog(_ platform.Window, _ *platform.OpenDialogOptions, cb func([]string, error)) {
	if cb != nil {
		cb(nil, platform.ErrUnsupported)
	}
}

func (dialogs) ShowSaveDialog(_ platform.Window, _ *platform.SaveDialogOptions, cb func(string, error)) {
	if cb != nil {
		cb("", platform.ErrUnsupported)
	}
}

func (dialogs) ShowMessageBox(_ platform.Window, _ *platform.MessageBoxOptions, cb func(platform.MessageBoxResult, error)) {
	if cb != nil {
		cb(platform.MessageBoxResult{}, platform.ErrUnsupported)
	}
}

type power struct{}

var _ platform.Power = power{}

func (power) Watch()                                {}
func (power) KeepAwake(bool, string) func()         { return func() {} }
func (power) KeepRunning(string) func()             { return func() {} }
func (power) OnBattery() bool                       { return false }
func (power) IdleTime() time.Duration               { return 0 }

type network struct{}

var _ platform.Network = network{}

func (network) Watch()                         {}
func (network) Status() platform.NetworkStatus { return platform.NetworkStatus{Online: true} }

type nowPlaying struct{}

var _ platform.NowPlaying = nowPlaying{}

func (nowPlaying) Set(*platform.NowPlayingInfo) {}

type secrets struct{}

var _ platform.Secrets = secrets{}

func (secrets) SetSecret(string, string, []byte, platform.SecretOptions) error {
	return platform.ErrUnsupported
}
func (secrets) Secret(string, string, string) ([]byte, error) { return nil, platform.ErrUnsupported }
func (secrets) DeleteSecret(string, string) error             { return platform.ErrUnsupported }
