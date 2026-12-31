package zakochan

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/internal/platform"
)

func TestTrayMenuConversionAndJSON(t *testing.T) {
	menu := &platform.Menu{
		Items: []*platform.MenuItem{
			{ID: 1, Type: platform.MenuItemNormal, Label: "Show", Enabled: true, Visible: true},
			{ID: 2, Type: platform.MenuItemNormal, Label: "Disabled Hidden", Enabled: false, Visible: false},
			{ID: 3, Type: platform.MenuItemSeparator, Enabled: true, Visible: true},
			{ID: 4, Type: platform.MenuItemCheckbox, Label: "Always On Top", Enabled: true, Visible: true, Checked: true},
			{
				ID: 10, Type: platform.MenuItemSubmenu, Label: "Mode", Enabled: true, Visible: true,
				Submenu: &platform.Menu{
					Items: []*platform.MenuItem{
						{ID: 11, Type: platform.MenuItemRadio, Label: "Calm", Enabled: true, Visible: true, Checked: true},
						{ID: 12, Type: platform.MenuItemRadio, Label: "Active", Enabled: false, Visible: true, Checked: false},
					},
				},
			},
		},
	}

	items := convertMenuToTrayItems(menu)
	raw, err := MarshalTrayMenuJSON(items)
	if err != nil {
		t.Fatalf("MarshalTrayMenuJSON failed: %v", err)
	}

	// Must explicitly serialize enabled:false and visible:false (never omitted!).
	if !strings.Contains(raw, `"enabled":false`) {
		t.Fatalf("expected explicit enabled:false in JSON, got %s", raw)
	}
	if !strings.Contains(raw, `"visible":false`) {
		t.Fatalf("expected explicit visible:false in JSON, got %s", raw)
	}

	var decoded []map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("invalid JSON %s: %v", raw, err)
	}
	if len(decoded) != 5 {
		t.Fatalf("len(decoded) = %d, want 5", len(decoded))
	}
	if decoded[1]["enabled"] != false || decoded[1]["visible"] != false {
		t.Fatalf("item[1] lost false booleans: %+v", decoded[1])
	}
	if decoded[2]["type"] != "separator" {
		t.Fatalf("item[2].type = %v, want separator", decoded[2]["type"])
	}
	if decoded[3]["type"] != "checkbox" || decoded[3]["checked"] != true {
		t.Fatalf("item[3] = %+v, want checked checkbox", decoded[3])
	}
	sub, ok := decoded[4]["children"].([]any)
	if !ok || len(sub) != 2 {
		t.Fatalf("item[4].children = %+v, want 2 radio items", decoded[4]["children"])
	}
	r0 := sub[0].(map[string]any)
	r1 := sub[1].(map[string]any)
	if r0["type"] != "radio" || r0["checked"] != true || r1["type"] != "radio" || r1["enabled"] != false {
		t.Fatalf("unexpected submenu radio items: %+v / %+v", r0, r1)
	}
}

func TestDecodePNGToStraightRGBA(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 128})
	img.SetNRGBA(1, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}

	pix, w, h, err := decodePNGToStraightRGBA(buf.Bytes(), false)
	if err != nil {
		t.Fatalf("decodePNGToStraightRGBA: %v", err)
	}
	if w != 2 || h != 2 || len(pix) != 16 {
		t.Fatalf("got %dx%d len=%d, want 2x2 len=16", w, h, len(pix))
	}
	if pix[0] != 10 || pix[1] != 20 || pix[2] != 30 || pix[3] != 128 {
		t.Fatalf("pixel(0,0) = %v, want [10 20 30 128]", pix[:4])
	}

	// Template tinting on dark theme should turn RGB to white while keeping alpha.
	tinted, _, _, err := decodePNGToStraightRGBA(buf.Bytes(), true)
	if err != nil {
		t.Fatalf("decodePNGToStraightRGBA(tintWhite): %v", err)
	}
	if tinted[0] != 255 || tinted[1] != 255 || tinted[2] != 255 || tinted[3] != 128 {
		t.Fatalf("tinted pixel(0,0) = %v, want [255 255 255 128]", tinted[:4])
	}
}

func TestLayerShellWindowOptionsMapping(t *testing.T) {
	// 1. Regular window => xdg_toplevel (Layer == nil).
	reg := buildPlatformWindowOptions(&platform.WindowOptions{
		Title:     "Main",
		Width:     800,
		Height:    600,
		Resizable: true,
		Focusable: true,
		Surface:   true,
	}, "MyApp", "com.example.myapp", 0, 0)
	if reg.Layer != nil {
		t.Fatalf("regular window should have Layer == nil, got %+v", reg.Layer)
	}
	if reg.Flags&WinResizable == 0 || reg.Flags&WinFocusable == 0 {
		t.Fatalf("regular flags = %#x, missing Resizable/Focusable", reg.Flags)
	}

	// 2. Non-focusable overlay window => LayerOverlay + KeyboardNone + ExclusiveZone -1.
	ovOpts := &platform.WindowOptions{
		AlwaysOnTop: true,
		SkipTaskbar: true,
		Frameless:   true,
		Transparent: true,
		Focusable:   false,
		Width:       300,
		Height:      200,
		X:           100,
		Y:           50,
		Surface:     true,
	}
	if !overlayWindow(ovOpts) {
		t.Fatalf("expected overlayWindow == true")
	}
	ov := buildPlatformWindowOptions(ovOpts, "Pet", "zero-beat", 0, 0)
	if ov.Layer == nil {
		t.Fatalf("overlay window must configure LayerOptions")
	}
	if ov.Layer.Layer != LayerOverlay || ov.Layer.Keyboard != KeyboardNone || ov.Layer.ExclusiveZone != -1 {
		t.Fatalf("overlay layer = %+v, want LayerOverlay/KeyboardNone/ExclusiveZone=-1", ov.Layer)
	}
	if ov.Layer.Anchors != AnchorTop|AnchorLeft {
		t.Fatalf("overlay default anchors = %#x, want Top|Left", ov.Layer.Anchors)
	}

	// 3. Focusable overlay window => KeyboardOnDemand.
	ovOpts.Focusable = true
	ovFocus := buildPlatformWindowOptions(ovOpts, "Pet", "zero-beat", 0, 0)
	if ovFocus.Layer.Keyboard != KeyboardOnDemand {
		t.Fatalf("focusable overlay keyboard = %d, want KeyboardOnDemand", ovFocus.Layer.Keyboard)
	}

	// 4. Panel => ExclusiveZone 0, KeyboardExclusive when focusable.
	panel := buildPlatformWindowOptions(&platform.WindowOptions{
		Panel:       true,
		AlwaysOnTop: true,
		SkipTaskbar: true,
		Focusable:   true,
		Center:      true,
		Width:       500,
		Height:      400,
		Surface:     true,
	}, "Launcher", "launcher", 0, 0)
	if panel.Layer == nil || panel.Layer.ExclusiveZone != 0 || panel.Layer.Keyboard != KeyboardExclusive || panel.Layer.Anchors != 0 {
		t.Fatalf("panel layer = %+v, want ExclusiveZone=0, KeyboardExclusive, Anchors=0", panel.Layer)
	}

	// 5. Bottom-right anchored track-change card with explicit ExclusiveZone=0, margins, display ID.
	ez := 0
	dispID := int64(42)
	card := buildPlatformWindowOptions(&platform.WindowOptions{
		AlwaysOnTop:        true,
		SkipTaskbar:        true,
		Frameless:          true,
		Transparent:        true,
		Focusable:          false,
		Center:             true, // should be ignored when LayerAnchor != 0
		Width:              320,
		Height:             96,
		LayerAnchor:        platform.AnchorBottom | platform.AnchorRight,
		LayerExclusiveZone: &ez,
		LayerMargins:       [4]int{0, 16, 16, 0},
		LayerDisplayID:     &dispID,
		Surface:            true,
	}, "ZeroBeat", "zero-beat", 0, 0)
	if card.Layer == nil {
		t.Fatalf("card must configure LayerOptions")
	}
	if card.Flags&WinCenter != 0 {
		t.Fatalf("WinCenter should not be set when LayerAnchor != 0")
	}
	if card.Layer.Anchors != AnchorBottom|AnchorRight {
		t.Fatalf("card anchors = %#x, want Bottom|Right", card.Layer.Anchors)
	}
	if card.Layer.ExclusiveZone != 0 {
		t.Fatalf("card exclusiveZone = %d, want 0", card.Layer.ExclusiveZone)
	}
	if card.Layer.Margins != [4]int32{0, 16, 16, 0} {
		t.Fatalf("card margins = %v, want [0 16 16 0]", card.Layer.Margins)
	}
	if !card.Layer.HasDisplayID || card.Layer.DisplayID != 42 {
		t.Fatalf("card display = (%v, %d), want (true, 42)", card.Layer.HasDisplayID, card.Layer.DisplayID)
	}
	if card.Layer.Keyboard != KeyboardNone {
		t.Fatalf("card keyboard = %d, want KeyboardNone", card.Layer.Keyboard)
	}

	// 6. Anchored layer window with AlwaysOnTop=false => LayerBottom.
	bottomCard := buildPlatformWindowOptions(&platform.WindowOptions{
		AlwaysOnTop: false,
		SkipTaskbar: true,
		Frameless:   true,
		Width:       200,
		Height:      100,
		LayerAnchor: platform.AnchorTop | platform.AnchorLeft,
		Surface:     true,
	}, "ZeroBeat", "zero-beat", 0, 0)
	if bottomCard.Layer == nil || bottomCard.Layer.Layer != LayerBottom {
		t.Fatalf("non-AlwaysOnTop anchored layer = %+v, want LayerBottom", bottomCard.Layer)
	}
}

func TestInputRegionAndNonSurfaceRejection(t *testing.T) {
	if r := inputRegionFromPlatform(nil); !r.FullSurface {
		t.Fatalf("nil input region should be FullSurface")
	}
	if r := inputRegionFromPlatform([]platform.Rect{}); r.FullSurface || len(r.Rects) != 0 {
		t.Fatalf("empty input region should be click-through, got %+v", r)
	}
	if r := inputRegionFromPlatform([]platform.Rect{{X: 10, Y: 20, Width: 30, Height: 40}}); r.FullSurface || len(r.Rects) != 1 || r.Rects[0] != (Rect{X: 10, Y: 20, Width: 30, Height: 40}) {
		t.Fatalf("rects input region mismatch: %+v", r)
	}

	b := New()
	if b.Name() != "linux/zakochan" {
		t.Fatalf("Name() = %q, want linux/zakochan", b.Name())
	}
	if b.WebViewAvailable() {
		t.Fatalf("WebViewAvailable() = true, want false")
	}
	if _, err := b.NewWindow(&platform.WindowOptions{Surface: false}, nil); !errors.Is(err, platform.ErrUnsupported) || !strings.Contains(err.Error(), "MYGO_LINUX_BACKEND=gtk") {
		t.Fatalf("non-Surface NewWindow err = %v, want ErrUnsupported with MYGO_LINUX_BACKEND=gtk hint", err)
	}
	s := &backendSurface{}
	if _, err := s.NewWebView(&platform.WindowOptions{}, nil); !errors.Is(err, platform.ErrUnsupported) {
		t.Fatalf("Surface.NewWebView err = %v, want ErrUnsupported", err)
	}
}

func TestPixelFormatAndSurfaceEventTranslation(t *testing.T) {
	// mygo/internal/raster produces premultiplied BGRA8 (zero-convert for wl_shm ARGB8888).
	if cpuSurfacePixelFormat != PixelPremulBGRA8 {
		t.Fatalf("cpuSurfacePixelFormat = %d, want PixelPremulBGRA8 (%d)", cpuSurfacePixelFormat, PixelPremulBGRA8)
	}

	dmg := damageRectsToZako([]image.Rectangle{
		image.Rect(0, 0, 0, 10), // empty -> dropped
		image.Rect(10, 20, 50, 80),
	})
	if len(dmg) != 1 || dmg[0] != (Rect{X: 10, Y: 20, Width: 40, Height: 60}) {
		t.Fatalf("damageRectsToZako = %+v, want [{10 20 40 60}]", dmg)
	}

	// PointerMove
	pev, handled, ok := translateSurfaceEvent(SurfaceEventData{
		Kind:        SurfEventPointerMove,
		X:           12.5,
		Y:           34.25,
		Mods:        ModCtrl | ModShift,
		PointerKind: PointerMouse,
		TimeSeconds: 1.5,
	})
	if !ok || handled != nil || pev.Kind != platform.PointerMove || pev.X != 12.5 || pev.Y != 34.25 || pev.Mods != platform.ModCtrl|platform.ModShift || pev.Time != 1500 {
		t.Fatalf("PointerMove translation mismatch: %+v (ok=%v)", pev, ok)
	}

	// KeyPressed with Handled pointer
	kpev, kHandled, ok := translateSurfaceEvent(SurfaceEventData{
		Kind:        SurfEventKeyPressed,
		Key:         KeyA,
		PhysicalKey: KeyA,
		KeyCode:     uint16(platform.CodeKeyA),
		Mods:        ModAlt,
		Flags:       SurfFlagRepeat,
	})
	if !ok || kHandled == nil || kpev.Handled != kHandled || kpev.Kind != platform.KeyPressed || kpev.Key != platform.KeyA || !kpev.Repeat {
		t.Fatalf("KeyPressed translation mismatch: %+v", kpev)
	}

	// TextComposition with CJK UTF-8 byte offset -> rune index
	comp, _, ok := translateSurfaceEvent(SurfaceEventData{
		Kind:           SurfEventTextComposition,
		Text:           "半拍go",
		Flags:          SurfFlagHasCaret | SurfFlagHasReplace,
		CaretBeginByte: 6, // "半拍" is 6 UTF-8 bytes = 2 runes
		ReplaceStart:   1,
		ReplaceEnd:     3,
	})
	if !ok || comp.Kind != platform.TextComposition || comp.Caret != 2 || !comp.Replace || comp.From != 1 || comp.To != 3 {
		t.Fatalf("TextComposition translation mismatch: %+v", comp)
	}

	// SetTextInput rune offset -> UTF-8 byte offset
	ti := buildPlatformTextInputOptions(platform.TextInputState{
		Active: true,
		Text:   "你好世界",
		Start:  1,
		End:    3,
		Caret:  platform.RectF{X: 10, Y: 20, W: 2, H: 16},
		Traits: platform.TextTraits{Multiline: true, Keyboard: platform.KeyboardSearch},
	})
	if !ti.Active || !ti.Multiline || ti.AnchorByte != 3 || ti.CursorByte != 9 || ti.KeyboardKind != TextKeyboardSearch {
		t.Fatalf("buildPlatformTextInputOptions mismatch: %+v", ti)
	}
}

type stubWindowHandler struct {
	platform.WindowHandler
	events  []platform.SurfaceEventKind
	onEvent func(platform.SurfaceEvent) bool
}

func (h *stubWindowHandler) SurfaceEvent(ev platform.SurfaceEvent) bool {
	h.events = append(h.events, ev.Kind)
	if h.onEvent != nil {
		return h.onEvent(ev)
	}
	return false
}

func TestHideResetsSurfaceAndRenewTriggersRedraw(t *testing.T) {
	b := New()
	var w *backendWindow
	h := &stubWindowHandler{}
	h.onEvent = func(ev platform.SurfaceEvent) bool {
		if ev.Kind == platform.SurfaceRenew {
			w.surf.RequestFrame()
		}
		return false
	}
	w = &backendWindow{
		b:       b,
		id:      1,
		h:       h,
		visible: true,
		focused: true,
		bounds:  platform.Rect{Width: 320, Height: 200},
	}
	w.surf = &backendSurface{
		w:            w,
		width:        320,
		height:       200,
		scale:        1,
		refreshHz:    60,
		configured:   true,
		drawn:        true,
		hasPresented: true,
	}
	b.windows[w.id] = w

	// Hide must reset configured & hasPresented so the next Show cannot think
	// a buffer was already presented on the newly mapped Wayland surface.
	w.Hide()
	if w.visible || w.focused {
		t.Fatalf("Hide did not clear visible=%v focused=%v", w.visible, w.focused)
	}
	if w.surf.configured || w.surf.hasPresented {
		t.Fatalf("Hide did not reset surface state: configured=%v hasPresented=%v", w.surf.configured, w.surf.hasPresented)
	}

	// Simulate Show -> compositor configure sequence: SurfEventRenew then SurfEventResize.
	w.visible = true
	b.onSurfaceEvent(w.id, SurfaceEventData{Kind: SurfEventRenew})
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:      SurfEventResize,
		X:         320,
		Y:         200,
		Scale:     1,
		RefreshHz: 60,
	})

	want := []platform.SurfaceEventKind{
		platform.SurfaceRenew,
		platform.SurfaceResize,
		platform.SurfaceFrame,
	}
	if len(h.events) != len(want) {
		t.Fatalf("surface events = %v, want %v", h.events, want)
	}
	for i := range want {
		if h.events[i] != want[i] {
			t.Fatalf("surface event[%d] = %v, want %v (all=%v)", i, h.events[i], want[i], h.events)
		}
	}

	// Standalone SurfEventRenew on an already-configured surface must also clear
	// hasPresented and schedule a frame when RequestFrame is called.
	w.surf.configured = true
	w.surf.hasPresented = true
	h.events = nil
	b.onSurfaceEvent(w.id, SurfaceEventData{Kind: SurfEventRenew})
	if w.surf.hasPresented {
		t.Fatal("SurfEventRenew did not clear hasPresented")
	}
	if len(h.events) != 1 || h.events[0] != platform.SurfaceRenew {
		t.Fatalf("standalone SurfEventRenew events = %v, want [SurfaceRenew]", h.events)
	}
	b.frameMu.Lock()
	_, scheduled := b.pendingFrames[w.id]
	b.frameMu.Unlock()
	if !scheduled {
		t.Fatal("expected standalone SurfEventRenew + RequestFrame to schedule a pending frame")
	}
	b.drainPendingFrames()
	if len(h.events) != 2 || h.events[1] != platform.SurfaceFrame {
		t.Fatalf("after drainPendingFrames events = %v, want [SurfaceRenew SurfaceFrame]", h.events)
	}
}

func TestBackendAtomicAppConcurrentAccess(t *testing.T) {
	b := New()
	b.signalable.Store(true)
	// Store a zero-handle App so atomic loads/stores and concurrent thread-safe
	// methods exercise the atomic.Pointer[App] + Exiting() paths under -race.
	b.app.Store(&App{})

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = b.IsMainThread()
				b.Signal()
				b.Wake()
				b.Quit()
			}
		}()
	}
	b.Exiting()
	wg.Wait()

	if b.app.Load() != nil {
		t.Fatal("expected b.app to be nil after Exiting()")
	}
}
