package zakochan

import (
	"bytes"
	"errors"
	"image/png"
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
	if b == nil || token == "" {
		fn()
		return
	}
	app := b.app.Load()
	if app == nil {
		fn()
		return
	}
	b.activationTokenMu.Lock()
	prev := b.activationToken
	b.activationToken = token
	b.activationTokenMu.Unlock()

	_ = app.SetActivationToken(token)
	defer func() {
		b.activationTokenMu.Lock()
		restore := ""
		changed := false
		if b.activationToken == token {
			b.activationToken = prev
			restore = prev
			changed = true
		}
		b.activationTokenMu.Unlock()
		if changed {
			if cur := b.app.Load(); cur != nil {
				_ = cur.SetActivationToken(restore)
			}
		}
	}()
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
	if len(data.Formats()) == 0 {
		_ = app.ClipboardClear()
		if released != nil {
			released()
		}
		return nil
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
		return []transfer.Format{}
	}
	app := c.b.app.Load()
	if app == nil {
		return []transfer.Format{}
	}
	mask, err := app.ClipboardFormats()
	if err != nil || mask == 0 {
		return []transfer.Format{}
	}
	out := make([]transfer.Format, 0, 2)
	if mask&ClipboardFormatText != 0 {
		out = append(out, transfer.Text)
	}
	if mask&ClipboardFormatPNG != 0 {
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

func (c clipboard) WriteImage(pngBytes []byte) error {
	if c.b == nil {
		return platform.ErrUnsupported
	}
	app := c.b.app.Load()
	if app == nil {
		return platform.ErrUnsupported
	}
	if len(pngBytes) == 0 {
		return errors.New("mygo: empty clipboard image")
	}
	if _, err := png.DecodeConfig(bytes.NewReader(pngBytes)); err != nil {
		return err
	}
	return app.ClipboardWritePNG(pngBytes)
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

// --- Shell & FileManager (XDG Desktop Portal OpenURI with pure-Go xdg-open fallback) ---

type shell struct{ b *Backend }

var _ platform.Shell = shell{}

func (s shell) OpenExternal(url string) error {
	target := strings.TrimSpace(url)
	if target == "" {
		return &StatusError{Op: "zako_portal_open_uri", Status: StatusInvalidArg}
	}
	if s.b != nil {
		if app := s.b.app.Load(); app != nil {
			err := app.PortalOpenURI(target)
			if err == nil || errors.Is(err, ErrInvalidArg) {
				return err
			}
		}
	}
	return xdgOpen(target)
}

func (s shell) OpenPath(path string) error {
	target := strings.TrimSpace(path)
	if target == "" {
		return &StatusError{Op: "zako_portal_open_uri", Status: StatusInvalidArg}
	}
	portalTarget := target
	if !strings.HasPrefix(portalTarget, "/") && !strings.HasPrefix(strings.ToLower(portalTarget), "file://") {
		if abs, err := filepath.Abs(portalTarget); err == nil {
			portalTarget = abs
		}
	}
	if s.b != nil {
		if app := s.b.app.Load(); app != nil {
			err := app.PortalOpenURI(portalTarget)
			if err == nil || errors.Is(err, ErrInvalidArg) {
				return err
			}
		}
	}
	return xdgOpen(target)
}

func xdgOpen(target string) error {
	cmd := exec.Command("xdg-open", target)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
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

// --- XDG Desktop Portal Dialogs & Notification Option Builders ---

type dialogs struct{ b *Backend }

var _ platform.Dialogs = dialogs{}

func (d dialogs) ShowOpenDialog(_ platform.Window, o *platform.OpenDialogOptions, cb func([]string, error)) {
	if cb == nil {
		return
	}
	if d.b == nil {
		cb(nil, platform.ErrUnsupported)
		return
	}
	app := d.b.app.Load()
	if app == nil {
		cb(nil, platform.ErrUnsupported)
		return
	}
	paths, err := app.PortalOpenFile(buildOpenDialogOptions(o))
	cb(paths, err)
}

func (d dialogs) ShowSaveDialog(_ platform.Window, o *platform.SaveDialogOptions, cb func(string, error)) {
	if cb == nil {
		return
	}
	if d.b == nil {
		cb("", platform.ErrUnsupported)
		return
	}
	app := d.b.app.Load()
	if app == nil {
		cb("", platform.ErrUnsupported)
		return
	}
	path, err := app.PortalSaveFile(buildSaveDialogOptions(o))
	cb(path, err)
}

func (dialogs) ShowMessageBox(_ platform.Window, _ *platform.MessageBoxOptions, cb func(platform.MessageBoxResult, error)) {
	if cb != nil {
		cb(platform.MessageBoxResult{}, platform.ErrUnsupported)
	}
}

func buildOpenDialogOptions(o *platform.OpenDialogOptions) FileDialogOptions {
	if o == nil {
		o = &platform.OpenDialogOptions{}
	}
	tx := platform.CurrentTexts()
	title := o.Title
	if title == "" {
		if o.OpenDirectories {
			title = tx.SelectFolder
		} else {
			title = tx.Open
		}
	}
	dir, _ := splitDialogDefaultPath(o.DefaultPath, false)
	return FileDialogOptions{
		Title:       title,
		AcceptLabel: o.ButtonLabel,
		Directory:   dir,
		FiltersSpec: formatPortalFiltersSpec(o.Filters),
		Multiple:    o.Multiple,
		Folders:     o.OpenDirectories,
		Modal:       true,
	}
}

func buildSaveDialogOptions(o *platform.SaveDialogOptions) FileDialogOptions {
	if o == nil {
		o = &platform.SaveDialogOptions{}
	}
	title := o.Title
	if title == "" {
		title = platform.CurrentTexts().Save
	}
	dir, name := splitDialogDefaultPath(o.DefaultPath, true)
	return FileDialogOptions{
		Title:       title,
		AcceptLabel: o.ButtonLabel,
		Directory:   dir,
		DefaultName: name,
		FiltersSpec: formatPortalFiltersSpec(o.Filters),
		Modal:       true,
	}
}

// splitDialogDefaultPath resolves an existing initial directory and optional
// default filename from defaultPath, avoiding nonexistent directories that
// ashpd's current_folder would reject.
func splitDialogDefaultPath(defaultPath string, save bool) (dir, name string) {
	if defaultPath == "" {
		return "", ""
	}
	trailingSep := strings.HasSuffix(defaultPath, string(filepath.Separator))
	bareName := !strings.ContainsRune(defaultPath, filepath.Separator) && defaultPath != "." && defaultPath != ".."

	absPath := defaultPath
	if !filepath.IsAbs(absPath) {
		if abs, err := filepath.Abs(absPath); err == nil {
			absPath = abs
		}
	} else {
		absPath = filepath.Clean(absPath)
	}

	if st, err := os.Stat(absPath); err == nil && st.IsDir() {
		return absPath, ""
	}
	if bareName {
		if save {
			return "", defaultPath
		}
		return "", ""
	}
	parent := filepath.Dir(absPath)
	if parent != "" && parent != "." {
		if st, err := os.Stat(parent); err == nil && st.IsDir() {
			dir = parent
		}
	}
	if save && !trailingSep {
		base := filepath.Base(absPath)
		if base != "" && base != "." && base != string(filepath.Separator) {
			name = base
		}
	}
	return dir, name
}

var (
	portalLabelReplacer = strings.NewReplacer("|", " ", "\n", " ", "\r", " ", ";", " ")
	portalPatReplacer   = strings.NewReplacer("|", "", "\n", "", "\r", "", ";", "")
)

// formatPortalFiltersSpec encodes platform.FileFilter slices into zakochan's
// '\n'-separated "Label|*.ext;mime/type" portal filter specification.
func formatPortalFiltersSpec(filters []platform.FileFilter) string {
	if len(filters) == 0 {
		return ""
	}
	var lines []string
	for _, f := range filters {
		var pats []string
		for _, ext := range f.Extensions {
			e := strings.TrimSpace(portalPatReplacer.Replace(ext))
			if e == "" {
				continue
			}
			if e == "*" || e == "*.*" {
				pats = append(pats, "*")
				continue
			}
			e = strings.TrimPrefix(e, "*")
			e = strings.TrimPrefix(e, ".")
			e = strings.TrimSpace(e)
			if e == "" {
				continue
			}
			if e == "*" {
				pats = append(pats, "*")
				continue
			}
			pats = append(pats, "*."+e)
			if up := strings.ToUpper(e); up != e {
				pats = append(pats, "*."+up)
			}
		}
		for _, mime := range f.MIMETypes {
			m := strings.TrimSpace(portalPatReplacer.Replace(mime))
			if m != "" {
				pats = append(pats, m)
			}
		}
		if len(pats) == 0 {
			continue
		}
		label := strings.TrimSpace(portalLabelReplacer.Replace(f.Name))
		if label == "" {
			label = strings.Join(pats, ", ")
		}
		lines = append(lines, label+"|"+strings.Join(pats, ";"))
	}
	return strings.Join(lines, "\n")
}

func buildNotificationOptions(n *platform.Notification) (NotificationOptions, error) {
	if n == nil {
		return NotificationOptions{}, &StatusError{Op: "zako_portal_show_notification", Status: StatusInvalidArg}
	}
	if strings.TrimSpace(n.ID) == "" || strings.TrimSpace(n.Title) == "" {
		return NotificationOptions{}, &StatusError{Op: "zako_portal_show_notification", Status: StatusInvalidArg}
	}
	body := n.Body
	if n.Subtitle != "" {
		if body != "" {
			body = n.Subtitle + "\n" + body
		} else {
			body = n.Subtitle
		}
	}
	return NotificationOptions{
		ID:    n.ID,
		Title: n.Title,
		Body:  body,
	}, nil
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
