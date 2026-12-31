package zakochan

import (
	"math"

	"github.com/egoist/mygo/internal/platform"
)

var (
	_ platform.Window            = (*backendWindow)(nil)
	_ platform.InputRegionWindow = (*backendWindow)(nil)
)

// overlayWindow reports whether o describes a floating overlay window
// (always-on-top, skip-taskbar, frameless, non-panel, non-flyout, top-level)
// that should use zwlr_layer_shell_v1 on Wayland.
func overlayWindow(o *platform.WindowOptions) bool {
	if o == nil {
		return false
	}
	return o.AlwaysOnTop && o.SkipTaskbar && o.Frameless && !o.Panel && o.Flyout == nil && o.Parent == nil
}

// buildPlatformWindowOptions translates platform.WindowOptions into a zakochan
// WindowOptions struct (including native zwlr_layer_shell_v1 LayerOptions when
// Panel, overlayWindow, or explicit LayerAnchor is requested).
func buildPlatformWindowOptions(o *platform.WindowOptions, appName, appID string, parentID, flyoutTrayID uint64) WindowOptions {
	var flags uint32
	if o.Resizable {
		flags |= WinResizable
	}
	if o.Focusable {
		flags |= WinFocusable
	}
	if o.Frameless {
		flags |= WinFrameless
	}
	if o.Transparent {
		flags |= WinTransparent
	}
	if o.AlwaysOnTop {
		flags |= WinAlwaysOnTop
	}
	if o.SkipTaskbar {
		flags |= WinSkipTaskbar
	}
	if o.Center && o.LayerAnchor == 0 {
		flags |= WinCenter
	}
	if o.FullScreen {
		flags |= WinFullscreen
	}
	if o.Maximized {
		flags |= WinMaximized
	}
	if o.Movable {
		flags |= WinMovable
	}
	if o.Minimizable {
		flags |= WinMinimizable
	}
	if o.Maximizable {
		flags |= WinMaximizable
	}
	if o.Closable {
		flags |= WinClosable
	}
	if o.HasShadow {
		flags |= WinHasShadow
	}
	if o.Modal {
		flags |= WinModal
	}

	opacity := o.Opacity
	if opacity <= 0 || opacity > 1 {
		opacity = 1
	}

	wopts := WindowOptions{
		Flags:          flags,
		Title:          o.Title,
		AppID:          appID,
		ParentWindowID: parentID,
		Opacity:        opacity,
		HasOpacity:     opacity < 1,
		Bounds: Rect{
			X:      int32(o.X),
			Y:      int32(o.Y),
			Width:  int32(max(o.Width, 1)),
			Height: int32(max(o.Height, 1)),
		},
		MinSize: Size{
			Width:  uint32(max(o.MinSize.Width, 0)),
			Height: uint32(max(o.MinSize.Height, 0)),
		},
		MaxSize: Size{
			Width:  uint32(max(o.MaxSize.Width, 0)),
			Height: uint32(max(o.MaxSize.Height, 0)),
		},
	}

	if o.BackgroundColor != nil {
		wopts.BackgroundColor = Color{
			R: o.BackgroundColor.R,
			G: o.BackgroundColor.G,
			B: o.BackgroundColor.B,
			A: o.BackgroundColor.A,
		}
		wopts.HasBackgroundColor = true
	}

	if o.Flyout != nil {
		side := uint8(o.Flyout.Side)
		if side > SideLeft {
			side = SideBottom
		}
		align := uint8(o.Flyout.Align)
		if align > AlignEnd {
			align = AlignStart
		}
		wopts.Flyout = &FlyoutOptions{
			ParentWindowID: parentID,
			TrayID:         flyoutTrayID,
			Anchor: Rect{
				X:      int32(o.Flyout.Anchor.X),
				Y:      int32(o.Flyout.Anchor.Y),
				Width:  int32(o.Flyout.Anchor.Width),
				Height: int32(o.Flyout.Anchor.Height),
			},
			Gap:       int32(o.Flyout.Gap),
			Side:      side,
			Align:     align,
			Focusable: o.Flyout.Focusable,
			// On Wayland xdg_popup, popover grab dismisses focusable flyouts on outside click.
			Popover: o.Flyout.Popover || o.Flyout.Focusable,
		}
		return wopts
	}

	isOverlay := overlayWindow(o)
	if o.Panel || isOverlay || o.LayerAnchor != 0 {
		ns := appName
		if ns == "" {
			ns = appID
		}
		if ns == "" {
			ns = "mygo"
		}

		anchors := uint32(o.LayerAnchor)
		if anchors == 0 && !o.Center {
			anchors = AnchorTop | AnchorLeft
		}

		var exclusiveZone int32
		if o.LayerExclusiveZone != nil {
			exclusiveZone = int32(*o.LayerExclusiveZone)
		} else if o.Panel {
			exclusiveZone = 0
		} else {
			exclusiveZone = -1
		}

		var keyboard uint32
		switch {
		case !o.Focusable:
			keyboard = KeyboardNone
		case o.Panel:
			keyboard = KeyboardExclusive
		default:
			keyboard = KeyboardOnDemand
		}

		layer := uint32(LayerOverlay)
		if !o.AlwaysOnTop && !o.Panel {
			layer = LayerBottom
		}

		layerOpts := &LayerOptions{
			Layer:         layer,
			NamespaceName: ns,
			Anchors:       anchors,
			ExclusiveZone: exclusiveZone,
			Margins: [4]int32{
				int32(o.LayerMargins[0]),
				int32(o.LayerMargins[1]),
				int32(o.LayerMargins[2]),
				int32(o.LayerMargins[3]),
			},
			Keyboard: keyboard,
		}
		if o.LayerDisplayID != nil {
			layerOpts.DisplayID = *o.LayerDisplayID
			layerOpts.HasDisplayID = true
		}
		wopts.Layer = layerOpts
	}

	return wopts
}

type backendWindow struct {
	b      *Backend
	id     uint64
	native *Window
	h      platform.WindowHandler
	surf   *backendSurface
	opts   platform.WindowOptions

	closed      bool
	visible     bool
	focused     bool
	title       string
	bounds      platform.Rect
	opacity     float64
	resizable   bool
	movable     bool
	minimizable bool
	maximizable bool
	closable    bool
	alwaysOnTop bool
	minimized   bool
	maximized   bool
	fullscreen  bool
	hasShadow   bool
	skipTaskbar bool
	ignoreMouse bool
}

func (b *Backend) NewWindow(opts *platform.WindowOptions, h platform.WindowHandler) (platform.Window, error) {
	if opts == nil {
		opts = &platform.WindowOptions{Width: 800, Height: 600}
	}
	if !opts.Surface {
		return nil, platform.Unsupported("zakochan backend only supports native UI (Surface) windows; set MYGO_LINUX_BACKEND=gtk for WebView windows")
	}
	app := b.app.Load()
	if app == nil {
		return nil, platform.Unsupported("zakochan backend is not initialized")
	}

	var parentID uint64
	if pw, ok := opts.Parent.(*backendWindow); ok && pw != nil {
		parentID = pw.id
	}
	var flyoutTrayID uint64
	if opts.Flyout != nil {
		if pt, ok := opts.Flyout.Tray.(*backendTray); ok && pt != nil {
			flyoutTrayID = pt.id
		}
	}

	wopts := buildPlatformWindowOptions(opts, b.name, b.appID, parentID, flyoutTrayID)
	nw, err := app.CreateWindow(wopts)
	if err != nil {
		return nil, err
	}

	bounds := platform.Rect{
		X:      opts.X,
		Y:      opts.Y,
		Width:  max(opts.Width, 1),
		Height: max(opts.Height, 1),
	}
	if rawBounds, err := nw.GetBounds(); err == nil && rawBounds.Width > 0 && rawBounds.Height > 0 {
		bounds = rectFromZako(rawBounds)
	}

	opacity := opts.Opacity
	if opacity <= 0 || opacity > 1 {
		opacity = 1
	}

	w := &backendWindow{
		b:           b,
		id:          nw.ID(),
		native:      nw,
		h:           h,
		opts:        *opts,
		title:       opts.Title,
		bounds:      bounds,
		opacity:     opacity,
		resizable:   opts.Resizable,
		movable:     opts.Movable,
		minimizable: opts.Minimizable,
		maximizable: opts.Maximizable,
		closable:    opts.Closable,
		alwaysOnTop: opts.AlwaysOnTop,
		hasShadow:   opts.HasShadow,
		skipTaskbar: opts.SkipTaskbar,
	}
	w.surf = newBackendSurface(w)
	b.windows[w.id] = w
	return w, nil
}

func (b *Backend) onWindowEvent(windowID uint64, ev WindowEventData) uint8 {
	w := b.windows[windowID]
	if w == nil || w.closed {
		return EventIgnored
	}
	switch ev.Kind {
	case WinEventShouldClose:
		if w.h == nil || w.h.ShouldClose() {
			return EventConsumed
		}
		return EventIgnored
	case WinEventClosed:
		w.closeInternal(true)
	case WinEventFocused:
		if w.focused {
			return EventIgnored
		}
		w.focused = true
		if w.h != nil {
			w.h.Focused()
		}
	case WinEventBlurred:
		if !w.focused {
			return EventIgnored
		}
		w.focused = false
		if w.h != nil {
			w.h.Blurred()
		}
	case WinEventResized:
		w.bounds = rectFromZako(ev.Bounds)
		if w.h != nil {
			w.h.Resized()
		}
	case WinEventMoved:
		w.bounds = rectFromZako(ev.Bounds)
		if w.h != nil {
			w.h.Moved()
		}
	case WinEventMinimized:
		if w.minimized {
			return EventIgnored
		}
		w.minimized = true
		if w.h != nil {
			w.h.Minimized()
		}
	case WinEventRestored:
		wasMinOrMax := w.minimized || w.maximized
		w.minimized = false
		w.maximized = false
		if wasMinOrMax && w.h != nil {
			w.h.Restored()
		}
	case WinEventMaximized:
		if w.maximized {
			return EventIgnored
		}
		w.maximized = true
		w.minimized = false
		if w.h != nil {
			w.h.Maximized()
		}
	case WinEventUnmaximized:
		if !w.maximized {
			return EventIgnored
		}
		w.maximized = false
		if w.h != nil {
			w.h.Unmaximized()
		}
	case WinEventEnteredFullscreen:
		if w.fullscreen {
			return EventIgnored
		}
		w.fullscreen = true
		if w.h != nil {
			w.h.EnteredFullScreen()
		}
	case WinEventLeftFullscreen:
		if !w.fullscreen {
			return EventIgnored
		}
		w.fullscreen = false
		if w.h != nil {
			w.h.LeftFullScreen()
		}
	}
	return EventIgnored
}

func (w *backendWindow) closeInternal(notify bool) {
	if w.closed {
		return
	}
	w.closed = true
	w.visible = false
	w.focused = false
	delete(w.b.windows, w.id)
	w.b.frameMu.Lock()
	delete(w.b.pendingFrames, w.id)
	w.b.frameMu.Unlock()
	if w.native != nil {
		_ = w.native.Destroy()
		w.native = nil
	}
	if notify && w.h != nil {
		w.h.Closed()
	}
}

// Handle always returns 0 on zakochan (never masquerades as a GtkWindow*).
func (w *backendWindow) Handle() uintptr { return 0 }

func (w *backendWindow) Surface() platform.Surface {
	if w.surf == nil {
		return nil
	}
	return w.surf
}

func (w *backendWindow) SetTitle(title string) {
	w.title = title
	if !w.closed && w.native != nil {
		_ = w.native.SetTitle(title)
	}
}

func (w *backendWindow) Title() string { return w.title }

func (w *backendWindow) SetRepresentedFile(string) {}
func (w *backendWindow) SetDocumentEdited(bool)    {}

func (w *backendWindow) SetBounds(r platform.Rect) {
	if w.closed || w.native == nil {
		return
	}
	w.bounds = r
	_ = w.native.SetBounds(rectToZako(r))
}

func (w *backendWindow) Bounds() platform.Rect {
	if !w.closed && w.native != nil {
		if r, err := w.native.GetBounds(); err == nil && (r.Width > 0 || r.Height > 0) {
			w.bounds = rectFromZako(r)
		}
	}
	return w.bounds
}

func (w *backendWindow) SetContentBounds(r platform.Rect) { w.SetBounds(r) }
func (w *backendWindow) ContentBounds() platform.Rect     { return w.Bounds() }

func (w *backendWindow) SetMinimumSize(s platform.Size) {
	if !w.closed && w.native != nil {
		_ = w.native.SetMinSize(Size{Width: uint32(max(s.Width, 0)), Height: uint32(max(s.Height, 0))})
	}
}

func (w *backendWindow) SetMaximumSize(s platform.Size) {
	if !w.closed && w.native != nil {
		_ = w.native.SetMaxSize(Size{Width: uint32(max(s.Width, 0)), Height: uint32(max(s.Height, 0))})
	}
}

func (w *backendWindow) SetResizable(v bool) {
	w.resizable = v
	if !w.closed && w.native != nil {
		_ = w.native.SetResizable(v)
	}
}
func (w *backendWindow) IsResizable() bool { return w.resizable }

func (w *backendWindow) SetMovable(v bool) { w.movable = v }
func (w *backendWindow) IsMovable() bool   { return w.movable }

func (w *backendWindow) SetMinimizable(v bool) { w.minimizable = v }
func (w *backendWindow) IsMinimizable() bool   { return w.minimizable }

func (w *backendWindow) SetMaximizable(v bool) { w.maximizable = v }
func (w *backendWindow) IsMaximizable() bool   { return w.maximizable }

func (w *backendWindow) SetClosable(v bool) { w.closable = v }
func (w *backendWindow) IsClosable() bool   { return w.closable }

func (w *backendWindow) SetAlwaysOnTop(v bool) {
	w.alwaysOnTop = v
	if !w.closed && w.native != nil {
		_ = w.native.SetAlwaysOnTop(v)
	}
}
func (w *backendWindow) IsAlwaysOnTop() bool { return w.alwaysOnTop }

func (w *backendWindow) Show() {
	if w.closed || w.native == nil {
		return
	}
	if w.opts.Flyout != nil && !w.opts.Flyout.Focusable {
		w.ShowInactive()
		return
	}
	w.visible = true
	_ = w.native.Show()
	if w.surf != nil && (w.surf.frameWanted || !w.surf.hasPresented) {
		_ = w.native.RequestFrame()
	}
}

func (w *backendWindow) ShowInactive() {
	if w.closed || w.native == nil {
		return
	}
	w.visible = true
	_ = w.native.ShowInactive()
	if w.surf != nil && (w.surf.frameWanted || !w.surf.hasPresented) {
		_ = w.native.RequestFrame()
	}
}

func (w *backendWindow) Hide() {
	if w.closed {
		return
	}
	w.visible = false
	w.maximized = false
	w.fullscreen = false
	if w.surf != nil {
		w.surf.configured = false
		w.surf.hasPresented = false
	}
	if w.native != nil {
		_ = w.native.Hide()
	}
	// Do not clear w.focused before w.native.Hide() so any synchronous
	// WinEventBlurred drives WindowHandler.Blurred() normally; if w.focused
	// is still true after Hide returns (e.g. queued/async event or no native
	// handle), synchronize focus state and emit Blurred() once here.
	if w.focused {
		w.focused = false
		if w.h != nil {
			w.h.Blurred()
		}
	}
}

func (w *backendWindow) IsVisible() bool {
	if w.closed || w.native == nil {
		return false
	}
	if vis, err := w.native.IsVisible(); err == nil {
		w.visible = vis
	}
	return w.visible
}

func (w *backendWindow) Focus() {
	if w.closed || w.native == nil || !w.opts.Focusable {
		return
	}
	_ = w.native.Focus()
}

func (w *backendWindow) Blur() {
	if w.closed || w.native == nil {
		return
	}
	_ = w.native.Blur()
}

func (w *backendWindow) IsFocused() bool {
	if w.closed || w.native == nil {
		return false
	}
	if f, err := w.native.IsFocused(); err == nil {
		return f
	}
	return w.focused
}

func (w *backendWindow) CornerRadius() float64 { return 0 }

func (w *backendWindow) Minimize() {
	if !w.closed && w.native != nil {
		_ = w.native.Minimize()
	}
}
func (w *backendWindow) IsMinimized() bool { return w.minimized }

func (w *backendWindow) Maximize() {
	if !w.closed && w.native != nil {
		_ = w.native.Maximize()
	}
}
func (w *backendWindow) Unmaximize() {
	if !w.closed && w.native != nil {
		_ = w.native.Unmaximize()
	}
}
func (w *backendWindow) IsMaximized() bool { return w.maximized }

func (w *backendWindow) Restore() {
	if !w.closed && w.native != nil {
		_ = w.native.Restore()
	}
}

func (w *backendWindow) SetFullScreen(v bool) {
	if !w.closed && w.native != nil {
		_ = w.native.SetFullscreen(v)
	}
}
func (w *backendWindow) IsFullScreen() bool { return w.fullscreen }

func (w *backendWindow) Center() {
	if w.closed || w.native == nil {
		return
	}
	displays := w.b.Screen().Displays()
	work := platform.PrimaryWorkArea(displays)
	if work.Width <= 0 || work.Height <= 0 {
		return
	}
	b := w.Bounds()
	b.X = work.X + (work.Width-b.Width)/2
	b.Y = work.Y + (work.Height-b.Height)/2
	w.SetBounds(b)
}

func (w *backendWindow) SetBackgroundColor(platform.Color) {}

func (w *backendWindow) SetOpacity(v float64) {
	v = math.Min(math.Max(v, 0), 1)
	w.opacity = v
	if !w.closed && w.native != nil {
		_ = w.native.SetOpacity(v)
	}
}
func (w *backendWindow) Opacity() float64 { return w.opacity }

func (w *backendWindow) SetHasShadow(v bool) { w.hasShadow = v }
func (w *backendWindow) HasShadow() bool     { return w.hasShadow }

func (w *backendWindow) SetIgnoreMouseEvents(v bool) {
	w.ignoreMouse = v
	if !w.closed && w.native != nil {
		_ = w.native.SetIgnoreMouseEvents(v)
	}
}

func (w *backendWindow) IgnoresMouseEvents() bool {
	if !w.closed && w.native != nil {
		if ig, err := w.native.IgnoresMouseEvents(); err == nil {
			w.ignoreMouse = ig
		}
	}
	return w.ignoreMouse
}

// SetInputRegion implements platform.InputRegionWindow.
//   - region == nil: entire surface accepts input (FullInputRegion)
//   - len(region) == 0: click-through (EmptyInputRegion)
//   - len(region) > 0: union of logical DIP rects (RectsInputRegion)
func (w *backendWindow) SetInputRegion(region []platform.Rect) {
	if w.closed || w.native == nil {
		return
	}
	_ = w.native.SetInputRegion(inputRegionFromPlatform(region))
}

func inputRegionFromPlatform(region []platform.Rect) InputRegion {
	if region == nil {
		return FullInputRegion()
	}
	if len(region) == 0 {
		return EmptyInputRegion()
	}
	rects := make([]Rect, len(region))
	for i, r := range region {
		rects[i] = rectToZako(r)
	}
	return RectsInputRegion(rects...)
}

func (w *backendWindow) SetContentProtection(bool)              {}
func (w *backendWindow) SetVibrancy(string)                     {}
func (w *backendWindow) SetVibrancyTint(*platform.Color)        {}
func (w *backendWindow) SetActiveAppearance(bool)               {}
func (w *backendWindow) SetWindowButtonsTheme(string)           {}
func (w *backendWindow) SetProgressBar(string, float64)         {}
func (w *backendWindow) FlashFrame(bool)                        {}
func (w *backendWindow) SetAspectRatio(float64)                 {}
func (w *backendWindow) SetVisibleOnAllWorkspaces(bool)         {}
func (w *backendWindow) SetIcon([]byte) error                   { return nil }
func (w *backendWindow) SetMenu(*platform.Menu)                 {}
func (w *backendWindow) SetAutoHideMenu(bool)                   {}
func (w *backendWindow) TitleBar() platform.TitleBar            { return platform.TitleBar{} }
func (w *backendWindow) TitleBarDoubleClicked()                 {}
func (w *backendWindow) PlaceFlyout(f platform.Flyout, size platform.Size) {
	if w.closed || w.opts.Flyout == nil {
		return
	}
	flyoutCopy := f
	w.opts.Flyout = &flyoutCopy
	reqW := max(size.Width, 1)
	reqH := max(size.Height, 1)
	if f.Tray != nil && w.b != nil {
		work := platform.PrimaryWorkArea(w.b.Screen().Displays())
		if work.Width > 0 && work.Height > 0 {
			w.SetBounds(platform.Centered(platform.Size{Width: reqW, Height: reqH}, work))
			return
		}
	}
	b := w.Bounds()
	b.Width = reqW
	b.Height = reqH
	w.SetBounds(b)
}

func (w *backendWindow) SetSkipTaskbar(v bool) {
	w.skipTaskbar = v
	if !w.closed && w.native != nil {
		_ = w.native.SetSkipTaskbar(v)
	}
}

func (w *backendWindow) StartDrag() {
	if !w.closed && w.native != nil && w.movable {
		_ = w.native.StartDrag()
	}
}

// StartResize begins an interactive compositor resize along edge (Resize*).
func (w *backendWindow) StartResize(edge uint32) {
	if !w.closed && w.native != nil && w.resizable {
		_ = w.native.StartResize(edge)
	}
}

// Close destroys the window without asking WindowHandler.ShouldClose,
// matching platform.Window.Close semantics.
func (w *backendWindow) Close() {
	w.closeInternal(true)
}

// --- Stub platform.Page methods (Surface windows have no webview) ---

func (*backendWindow) WebViewHandle() uintptr                            { return 0 }
func (*backendWindow) LoadURL(string)                                    {}
func (*backendWindow) LoadHTML(string, string)                           {}
func (*backendWindow) LoadFile(string, string)                           {}
func (*backendWindow) Reload(bool)                                       {}
func (*backendWindow) StopLoading()                                      {}
func (*backendWindow) GoBack()                                           {}
func (*backendWindow) GoForward()                                        {}
func (*backendWindow) CanGoBack() bool                                   { return false }
func (*backendWindow) CanGoForward() bool                                { return false }
func (*backendWindow) URL() string                                       { return "" }
func (*backendWindow) IsLoading() bool                                   { return false }
func (*backendWindow) Eval(string)                                       {}
func (*backendWindow) SetUserScripts([]platform.UserScript)              {}
func (*backendWindow) SetContentRules([]any)                             {}
func (*backendWindow) CallAsyncFunction(_ string, cb func(string, error)) {
	if cb != nil {
		cb("", platform.ErrUnsupported)
	}
}
func (*backendWindow) SetZoom(float64)                                      {}
func (*backendWindow) Zoom() float64                                        { return 1 }
func (*backendWindow) SetUserAgent(string)                                  {}
func (*backendWindow) UserAgent() string                                    { return "" }
func (*backendWindow) ProcessID() int                                       { return 0 }
func (*backendWindow) GPUProcessID() int                                    { return 0 }
func (*backendWindow) IsAudible() bool                                      { return false }
func (*backendWindow) SetAudioMuted(bool)                                   {}
func (*backendWindow) IsAudioMuted() bool                                   { return false }
func (*backendWindow) CaptureState(platform.CaptureKind) platform.CaptureState {
	return platform.CaptureNone
}
func (*backendWindow) SetCaptureState(platform.CaptureKind, platform.CaptureState) {}
func (*backendWindow) TogglePictureInPicture()                                     {}
func (*backendWindow) PictureInPictureActive(cb func(bool)) {
	if cb != nil {
		cb(false)
	}
}
func (*backendWindow) SetMemoryTarget(platform.MemoryTarget) {}
func (*backendWindow) Suspend(cb func(error)) {
	if cb != nil {
		cb(platform.ErrUnsupported)
	}
}
func (*backendWindow) Resume()                       {}
func (*backendWindow) IsSuspended() bool             { return false }
func (*backendWindow) SessionState() []byte          { return nil }
func (*backendWindow) RestoreSessionState([]byte) bool { return false }
func (*backendWindow) OpenDevTools()                 {}
func (*backendWindow) CloseDevTools()                {}
func (*backendWindow) IsDevToolsOpened() bool        { return false }
func (*backendWindow) CapturePage(cb func([]byte, error)) {
	if cb != nil {
		cb(nil, platform.ErrUnsupported)
	}
}
func (*backendWindow) PrintToPDF(_ platform.PDFOptions, cb func([]byte, error)) {
	if cb != nil {
		cb(nil, platform.ErrUnsupported)
	}
}
func (w *backendWindow) DroppedFiles() []string {
	if w == nil || w.b == nil || len(w.b.droppedFiles) == 0 {
		return nil
	}
	return append([]string(nil), w.b.droppedFiles...)
}
func (*backendWindow) Print()                 {}

func rectToZako(r platform.Rect) Rect {
	return Rect{
		X:      int32(r.X),
		Y:      int32(r.Y),
		Width:  int32(r.Width),
		Height: int32(r.Height),
	}
}

func rectFromZako(r Rect) platform.Rect {
	return platform.Rect{
		X:      int(r.X),
		Y:      int(r.Y),
		Width:  int(r.Width),
		Height: int(r.Height),
	}
}
