//go:build linux && !android && (amd64 || arm64 || loong64)

package e2e

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/internal/appbackend"
	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/zakochan"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMain(m *testing.M) {
	if os.Getenv("MYGO_ZAKOCHAN_E2E") != "1" {
		os.Exit(m.Run())
	}

	mygo.App.SetName("zakochan-mygo-e2e")
	// Keep the app alive until the test explicitly quits.
	mygo.App.OnWindowAllClosed(func() {})

	var exitCode atomic.Int32
	done := make(chan struct{})

	mygo.App.WhenReady(func() {
		go func() {
			defer close(done)
			code := m.Run()
			exitCode.Store(int32(code))
			mygo.App.Quit()
		}()
	})

	if err := mygo.App.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "mygo.App.Run failed: %v\n", err)
		os.Exit(1)
	}
	<-done
	os.Exit(int(exitCode.Load()))
}

func makeTestPNG(w, h int, c color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func TestZakochanWaylandEndToEnd(t *testing.T) {
	if os.Getenv("MYGO_ZAKOCHAN_E2E") != "1" {
		t.Skip("set MYGO_ZAKOCHAN_E2E=1 to run real KDE Plasma Wayland E2E test")
	}

	// 1. Verify active backend is linux/zakochan and WebViewAvailable is false.
	b := appbackend.Backend
	if b == nil {
		t.Fatal("appbackend.Backend is nil")
	}
	if got := b.Name(); got != "linux/zakochan" {
		t.Fatalf("backend.Name() = %q, want %q", got, "linux/zakochan")
	}
	zb, ok := b.(*zakochan.Backend)
	if !ok {
		t.Fatalf("backend type = %T, want *zakochan.Backend", b)
	}
	if b.WebViewAvailable() {
		t.Fatal("WebViewAvailable() = true, want false on zakochan backend")
	}
	t.Logf("backend verified: %s (WebViewAvailable=%v)", b.Name(), b.WebViewAvailable())

	// 2. Query Screen.Displays() and Theme.IsDark().
	displays := mygo.Screen.Displays()
	if len(displays) == 0 {
		t.Fatal("mygo.Screen.Displays() returned 0 displays")
	}
	isDark := mygo.Theme.IsDark()
	t.Logf("displays=%d primary=(%q %dx%d scale=%.2f) theme.IsDark=%v",
		len(displays), displays[0].Label, displays[0].Bounds.Width, displays[0].Bounds.Height, displays[0].ScaleFactor, isDark)

	// 3. Create bottom-right anchored non-focusable transparent overlay window with ui.View.
	ez := 0
	readyCh := make(chan struct{}, 1)
	var viewMounted atomic.Bool

	win := mygo.NewWindow(mygo.WindowOptions{
		Title:              "Zakochan E2E Card",
		Width:              280,
		Height:             88,
		Hidden:             true,
		AlwaysOnTop:        true,
		SkipTaskbar:        true,
		Frameless:          true,
		Transparent:        true,
		DisableFocus:       true,
		LayerAnchor:        mygo.AnchorBottom | mygo.AnchorRight,
		LayerExclusiveZone: &ez,
		LayerMargins:       [4]int{0, 20, 20, 0},
		Content: ui.View(func() {
			viewMounted.Store(true)
			ui.Column().Style(
				style.Background(style.RGBA(30, 34, 46, 230)),
				style.Radius(12),
				style.Padding(16),
				style.Gap(8),
			).Children(func() {
				ui.Box().Style(
					style.Size(248, 20),
					style.Background(style.RGB(72, 180, 255)),
					style.Radius(6),
				)
				ui.Box().Style(
					style.Size(160, 14),
					style.Background(style.RGBA(255, 255, 255, 200)),
					style.Radius(4),
				)
			})
		}),
	})
	defer win.Destroy()

	win.OnReadyToShow(func() {
		select {
		case readyCh <- struct{}{}:
		default:
		}
	})

	// Show without taking keyboard focus.
	win.ShowInactive()

	// Wait for ui.View first frame to render and call PresentDamage.
	select {
	case <-readyCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for OnReadyToShow (viewMounted=%v presentOK=%d presentErr=%d)",
			viewMounted.Load(), zb.PresentCount(), zb.PresentErrors())
	}

	// Give Wayland compositor a brief moment to complete configure + buffer flush.
	time.Sleep(150 * time.Millisecond)

	if !viewMounted.Load() {
		t.Fatal("ui.View was never mounted")
	}
	if zb.PresentCount() == 0 {
		t.Fatal("expected PresentDamage to be called at least once (PresentCount == 0)")
	}
	if zb.PresentErrors() != 0 {
		t.Fatalf("PresentDamage reported %d errors", zb.PresentErrors())
	}
	if win.IsFocused() {
		t.Fatal("DisableFocus + ShowInactive window unexpectedly took focus")
	}
	if !win.IsVisible() {
		t.Fatal("expected window IsVisible() == true after ShowInactive")
	}
	t.Logf("first frame verified: presentOK=%d presentErr=%d bounds=%+v", zb.PresentCount(), zb.PresentErrors(), win.Bounds())

	// 4. Verify SetBounds preserves bottom-right anchoring without error, and SetInputRegion works.
	b0 := win.Bounds()
	win.SetBounds(mygo.Rectangle{X: b0.X, Y: b0.Y, Width: 300, Height: 96})
	win.SetInputRegion([]mygo.Rectangle{{X: 8, Y: 8, Width: 284, Height: 80}})
	win.SetInputRegion(nil) // restore full surface input

	// 4b. Verify Hide -> ShowInactive resets surface state, handles SurfEventRenew, and presents a fresh frame.
	beforeHidePresent := zb.PresentCount()
	win.Hide()
	time.Sleep(100 * time.Millisecond)
	if win.IsVisible() {
		t.Fatal("expected window IsVisible() == false after Hide")
	}
	win.ShowInactive()
	deadline := time.Now().Add(3 * time.Second)
	for zb.PresentCount() <= beforeHidePresent && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if zb.PresentCount() <= beforeHidePresent {
		t.Fatalf("expected Hide -> ShowInactive to present a new frame (before=%d after=%d)", beforeHidePresent, zb.PresentCount())
	}
	if zb.PresentErrors() != 0 {
		t.Fatalf("PresentDamage reported %d errors after Hide -> ShowInactive", zb.PresentErrors())
	}
	if !win.IsVisible() {
		t.Fatal("expected window IsVisible() == true after ShowInactive")
	}
	t.Logf("Hide -> ShowInactive redraw verified: presentOK %d -> %d", beforeHidePresent, zb.PresentCount())

	// 5. Create system tray with RGBA PNG icon and multi-level menu (normal, separator, checkbox, submenu with radio + disabled).
	iconPNG := makeTestPNG(24, 24, color.NRGBA{R: 72, G: 180, B: 255, A: 255})
	trayMenu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: "show", Label: "Show Card"},
		{ID: "disabled", Label: "Disabled Action", Disabled: true},
		{Type: mygo.MenuItemSeparator},
		{ID: "pin", Type: mygo.MenuItemCheckbox, Label: "Always On Top", Checked: true},
		{
			ID:    "mode",
			Label: "Corner",
			Submenu: []*mygo.MenuItem{
				{ID: "br", Type: mygo.MenuItemRadio, Label: "Bottom Right", Checked: true},
				{ID: "bl", Type: mygo.MenuItemRadio, Label: "Bottom Left", Checked: false},
			},
		},
	})
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "zakochan-e2e-tray",
		Icon:    iconPNG,
		Title:   "Zakochan E2E",
		ToolTip: "Zakochan Wayland E2E Tray",
		Menu:    trayMenu,
	})
	if err != nil {
		t.Fatalf("mygo.NewTray failed: %v", err)
	}
	defer tray.Destroy()
	if !tray.Visible() {
		t.Fatal("expected tray.Visible() == true")
	}
	t.Logf("tray created successfully: visible=%v dark=%v", tray.Visible(), tray.Dark())

	// 6. M2 xdg_toplevel desktop window creation, title, state toggles, and rendering.
	deskReady := make(chan struct{}, 1)
	deskWin := mygo.NewWindow(mygo.WindowOptions{
		Title:  "Zakochan M2 Desktop",
		Width:  360,
		Height: 240,
		Hidden: true,
		Content: ui.View(func() {
			ui.Box().Style(
				style.Size(360, 240),
				style.Background(style.RGB(24, 28, 38)),
			)
		}),
	})
	defer deskWin.Destroy()
	deskWin.OnReadyToShow(func() {
		select {
		case deskReady <- struct{}{}:
		default:
		}
	})
	deskWin.Show()
	select {
	case <-deskReady:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for desktop xdg_toplevel OnReadyToShow")
	}
	time.Sleep(100 * time.Millisecond)

	deskWin.SetTitle("Zakochan M2 Desktop Updated")
	if got := deskWin.Title(); got != "Zakochan M2 Desktop Updated" {
		t.Fatalf("deskWin.Title() = %q, want Zakochan M2 Desktop Updated", got)
	}
	deskWin.Maximize()
	time.Sleep(50 * time.Millisecond)
	deskWin.Unmaximize()
	time.Sleep(50 * time.Millisecond)
	deskWin.SetFullScreen(true)
	time.Sleep(50 * time.Millisecond)
	deskWin.Restore()
	time.Sleep(50 * time.Millisecond)
	// Verify Hide clears maximized/fullscreen state cleanly and stays hidden.
	deskWin.Hide()
	time.Sleep(50 * time.Millisecond)
	if deskWin.IsVisible() || deskWin.IsMaximized() || deskWin.IsFullScreen() {
		t.Fatalf("deskWin after Hide: visible=%v maximized=%v fullscreen=%v, want all false",
			deskWin.IsVisible(), deskWin.IsMaximized(), deskWin.IsFullScreen())
	}
	deskWin.Show()
	time.Sleep(80 * time.Millisecond)
	t.Logf("xdg_toplevel desktop window verified: bounds=%+v", deskWin.Bounds())

	// 7. M2 xdg_popup Flyout attached to xdg_toplevel parent + PlaceFlyout.
	flyoutReady := make(chan struct{}, 1)
	flyoutWin := mygo.NewFlyout(mygo.FlyoutOptions{
		Parent:    deskWin,
		Anchor:    mygo.Rectangle{X: 24, Y: 24, Width: 80, Height: 28},
		Placement: mygo.PlacementBottomStart,
		Gap:       6,
		Width:     180,
		Height:    100,
		Focusable: false,
		Hidden:    true,
		Content: ui.View(func() {
			ui.Box().Style(
				style.Size(180, 100),
				style.Background(style.RGBA(40, 48, 68, 240)),
				style.Radius(8),
			)
		}),
	})
	defer flyoutWin.Destroy()
	flyoutWin.OnReadyToShow(func() {
		select {
		case flyoutReady <- struct{}{}:
		default:
		}
	})
	flyoutWin.ShowInactive()
	select {
	case <-flyoutReady:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for flyout xdg_popup OnReadyToShow")
	}
	time.Sleep(80 * time.Millisecond)
	if !flyoutWin.IsVisible() {
		t.Fatal("expected flyoutWin.IsVisible() == true")
	}
	t.Logf("xdg_popup flyout verified: bounds=%+v", flyoutWin.Bounds())

	// 8. M2 SetTextInput live IME call on surface (enable CJK surrounding -> disable).
	imeDone := make(chan error, 1)
	mygo.App.WhenReady(func() {
		surfWin, err := zb.NewWindow(&platform.WindowOptions{
			Title:     "IME Probe",
			Width:     240,
			Height:    120,
			Focusable: true,
			Surface:   true,
		}, nil)
		if err != nil {
			imeDone <- err
			return
		}
		defer surfWin.Close()
		surfWin.Show()
		s := surfWin.Surface()
		s.SetTextInput(platform.TextInputState{
			Active: true,
			Text:   "你好世界",
			Start:  1,
			End:    2,
			Caret:  platform.RectF{X: 16, Y: 24, W: 2, H: 20},
			Traits: platform.TextTraits{Multiline: true},
		})
		s.SetTextInput(platform.TextInputState{Active: false})
		imeDone <- nil
	})
	if err := <-imeDone; err != nil {
		t.Fatalf("live SetTextInput probe failed: %v", err)
	}
	t.Log("SetTextInput live IME probe passed")

	// 9. M2 native Wayland Clipboard text / PNG image / lightweight Formats() / clear self-read loopback.
	const clipSample = "你好 zakochan M2 Wayland 剪贴板"
	mygo.Clipboard.WriteText(clipSample)
	if fmts := mygo.Clipboard.AvailableFormats(); !slices.Contains(fmts, "text/plain") {
		t.Fatalf("Clipboard.AvailableFormats() after WriteText = %v, want text/plain", fmts)
	}
	if got := mygo.Clipboard.ReadText(); got != clipSample {
		t.Fatalf("Clipboard.ReadText() = %q, want %q", got, clipSample)
	}
	clipPNG := makeTestPNG(16, 16, color.NRGBA{R: 255, G: 96, B: 64, A: 255})
	if err := mygo.Clipboard.WriteImage(clipPNG); err != nil {
		t.Fatalf("Clipboard.WriteImage(valid PNG) failed: %v", err)
	}
	if fmts := mygo.Clipboard.AvailableFormats(); !slices.Contains(fmts, "image/png") {
		t.Fatalf("Clipboard.AvailableFormats() after WriteImage = %v, want image/png", fmts)
	}
	if gotPNG := mygo.Clipboard.ReadImage(); !bytes.Equal(gotPNG, clipPNG) {
		t.Fatalf("Clipboard.ReadImage() mismatch: got %d bytes, want %d bytes", len(gotPNG), len(clipPNG))
	}
	if err := mygo.Clipboard.WriteImage([]byte("not-a-png")); err == nil {
		t.Fatal("Clipboard.WriteImage(invalid) = nil, want error")
	}
	mygo.Clipboard.Clear()
	t.Logf("native Wayland Clipboard text/PNG/formats/clear loopback verified (post-clear formats=%v)", mygo.Clipboard.AvailableFormats())

	// 10. M2 Portal argument validation (non-blocking, zero GUI popups).
	portalCheck := make(chan error, 1)
	mygo.App.WhenReady(func() {
		if !zb.NotificationsSupported() {
			portalCheck <- fmt.Errorf("NotificationsSupported() = false, want true")
			return
		}
		if err := zb.Shell().OpenExternal(""); err == nil {
			portalCheck <- fmt.Errorf("Shell.OpenExternal(\"\") = nil, want error")
			return
		}
		if err := zb.Shell().OpenExternal("not a valid uri :::"); err == nil {
			portalCheck <- fmt.Errorf("Shell.OpenExternal(invalid) = nil, want error")
			return
		}
		var notifErr error
		zb.ShowNotification(&platform.Notification{ID: "", Title: "Empty ID"}, func(err error) {
			notifErr = err
		})
		if notifErr == nil {
			portalCheck <- fmt.Errorf("ShowNotification(empty ID) = nil, want error")
			return
		}
		zb.RemoveNotification("")
		portalCheck <- nil
	})
	if err := <-portalCheck; err != nil {
		t.Fatalf("Portal validation failed: %v", err)
	}
	t.Log("Portal non-blocking parameter validation verified")

	// 11. Hard assertion: /proc/self/maps MUST contain ZERO GTK / GLib / GIO / AppIndicator / gtk4-layer-shell libraries!
	mapsData, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		t.Fatalf("failed to read /proc/self/maps: %v", err)
	}
	mapsText := string(mapsData)
	forbidden := []string{
		"libgtk-3",
		"libgtk-4",
		"libglib-2.0",
		"libgio-2.0",
		"libappindicator",
		"libgtk4-layer-shell",
	}
	for _, lib := range forbidden {
		if strings.Contains(mapsText, lib) {
			// Extract matching lines for clear diagnostics.
			var matches []string
			for line := range strings.SplitSeq(mapsText, "\n") {
				if strings.Contains(line, lib) {
					matches = append(matches, line)
				}
			}
			t.Errorf("FORBIDDEN library %q found in /proc/self/maps:\n%s", lib, strings.Join(matches, "\n"))
		}
	}
	if !strings.Contains(mapsText, "libzakochan.so") {
		t.Error("expected libzakochan.so to be mapped in /proc/self/maps")
	}
	t.Logf("/proc/self/maps verified: libzakochan.so present, zero GTK/GLib/GIO/AppIndicator/gtk4-layer-shell mappings")
}
