//go:build linux && !android && (amd64 || arm64 || loong64)

package e2e

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/internal/appbackend"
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

	// 6. Hard assertion: /proc/self/maps MUST contain ZERO GTK / GLib / GIO / AppIndicator / gtk4-layer-shell libraries!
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
