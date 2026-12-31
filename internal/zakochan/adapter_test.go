package zakochan

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/transfer"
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
	events       []platform.SurfaceEventKind
	onEvent      func(platform.SurfaceEvent) bool
	blurredCount int
}

func (h *stubWindowHandler) Blurred() {
	h.blurredCount++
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
	if h.blurredCount != 1 {
		t.Fatalf("Hide blurredCount = %d, want 1", h.blurredCount)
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

type mockTextInputClient struct {
	text        string
	sel         platform.TextSelection
	marked      platform.TextRange
	hasMarked   bool
	replaced    []string
	replaceRng  []*platform.TextRange
	markedCalls []struct {
		replace *platform.TextRange
		text    string
		sel     platform.TextRange
	}
	unmarkCount int
}

func (c *mockTextInputClient) TextForRange(r platform.TextRange) (string, platform.TextRange) {
	total := platform.UTF16Len(c.text)
	r = platform.NormalizeTextRange(r)
	start := min(r.Start, total)
	end := min(r.End, total)
	sb := platform.UTF16ByteOffset(c.text, start)
	eb := platform.UTF16ByteOffset(c.text, end)
	return c.text[sb:eb], platform.TextRange{Start: start, End: end}
}

func (c *mockTextInputClient) Selection() platform.TextSelection { return c.sel }

func (c *mockTextInputClient) MarkedRange() (platform.TextRange, bool) {
	return c.marked, c.hasMarked
}

func (c *mockTextInputClient) ReplaceText(r *platform.TextRange, s string) {
	var cp *platform.TextRange
	if r != nil {
		v := *r
		cp = &v
	}
	c.replaceRng = append(c.replaceRng, cp)
	c.replaced = append(c.replaced, s)
	c.hasMarked = false
	c.marked = platform.TextRange{}
}

func (c *mockTextInputClient) SetMarkedText(r *platform.TextRange, s string, sel platform.TextRange) {
	var cp *platform.TextRange
	if r != nil {
		v := *r
		cp = &v
	}
	c.markedCalls = append(c.markedCalls, struct {
		replace *platform.TextRange
		text    string
		sel     platform.TextRange
	}{replace: cp, text: s, sel: sel})
	if s == "" {
		c.hasMarked = false
		c.marked = platform.TextRange{}
		return
	}
	c.hasMarked = true
	base := c.sel.Range.Start
	c.marked = platform.TextRange{Start: base, End: base + platform.UTF16Len(s)}
}

func (c *mockTextInputClient) UnmarkText() {
	c.unmarkCount++
	c.hasMarked = false
	c.marked = platform.TextRange{}
}

func (c *mockTextInputClient) BoundsForRange(platform.TextRange) (platform.RectF, platform.TextRange, bool) {
	return platform.RectF{}, platform.TextRange{}, false
}

func (c *mockTextInputClient) IndexForPoint(float64, float64) (int, bool) { return 0, false }

func TestM2IMEUTF8RuneAndUTF16IndexConversions(t *testing.T) {
	// 1. Mid-character UTF-8 byte offsets must never slice half a rune or panic.
	// "你好😀a": '你'(0..3), '好'(3..6), '😀'(6..10, 2 UTF-16 units), 'a'(10..11)
	const sample = "你好😀a"
	if got := utf8ByteOffsetToRune(sample, -5); got != 0 {
		t.Fatalf("negative byteOff -> rune = %d, want 0", got)
	}
	if got := utf8ByteOffsetToRune(sample, 1); got != 0 {
		t.Fatalf("mid-'你' byteOff=1 -> rune = %d, want 0", got)
	}
	if got := utf8ByteOffsetToRune(sample, 2); got != 0 {
		t.Fatalf("mid-'你' byteOff=2 -> rune = %d, want 0", got)
	}
	if got := utf8ByteOffsetToRune(sample, 3); got != 1 {
		t.Fatalf("byteOff=3 -> rune = %d, want 1", got)
	}
	if got := utf8ByteOffsetToRune(sample, 8); got != 2 {
		t.Fatalf("mid-'😀' byteOff=8 -> rune = %d, want 2", got)
	}
	if got := utf8ByteOffsetToRune(sample, 10); got != 3 {
		t.Fatalf("byteOff=10 -> rune = %d, want 3", got)
	}
	if got := utf8ByteOffsetToRune(sample, 999); got != 4 {
		t.Fatalf("overshoot byteOff -> rune = %d, want 4", got)
	}

	// Replace range floors start and ceils end on multi-byte boundaries.
	fromR, toR := utf8ReplaceRangeToRunes(sample, 4, 7) // inside '好' (3..6) to inside '😀' (6..10)
	if fromR != 1 || toR != 3 {
		t.Fatalf("utf8ReplaceRangeToRunes(4, 7) = (%d, %d), want (1, 3)", fromR, toR)
	}
	fromU16, toU16 := utf8ReplaceRangeToUTF16(sample, 3, 10) // "好😀" -> UTF-16 [1, 4)
	if fromU16 != 1 || toU16 != 4 {
		t.Fatalf("utf8ReplaceRangeToUTF16(3, 10) = (%d, %d), want (1, 4)", fromU16, toU16)
	}

	// 2. Plain widget SetTextInput + delete_surrounding + commit (CJK UTF-8 -> runes).
	b := New()
	var gotEvents []platform.SurfaceEvent
	h := &stubWindowHandler{
		onEvent: func(ev platform.SurfaceEvent) bool {
			gotEvents = append(gotEvents, ev)
			return true
		},
	}
	w := &backendWindow{b: b, id: 10, h: h}
	w.surf = &backendSurface{w: w}
	b.windows[w.id] = w

	w.surf.SetTextInput(platform.TextInputState{
		Active: true,
		Text:   "你好世界", // 12 bytes, 4 runes
		Start:  1,
		End:    2,
		Caret:  platform.RectF{X: math.NaN(), Y: math.Inf(1), W: -5, H: 18},
	})
	if w.surf.lastSurrounding != "你好世界" {
		t.Fatalf("lastSurrounding = %q, want 你好世界", w.surf.lastSurrounding)
	}
	sanitized := buildPlatformTextInputOptions(platform.TextInputState{
		Active: true,
		Text:   "你好世界",
		Start:  1,
		End:    2,
		Caret:  platform.RectF{X: math.NaN(), Y: math.Inf(1), W: -5, H: 18},
	})
	if sanitized.Caret.X != 0 || sanitized.Caret.Y != 0 || sanitized.Caret.Width != 0 || sanitized.Caret.Height != 18 {
		t.Fatalf("non-finite caret not sanitized: %+v", sanitized.Caret)
	}

	// Rust sends replace=(3, 6) UTF-8 bytes ("好") -> must map to runes From=1, To=2!
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:         SurfEventTextInput,
		Flags:        SurfFlagHasReplace,
		Text:         "半拍",
		ReplaceStart: 3,
		ReplaceEnd:   6,
	})
	// Canceled composition must deliver empty TextComposition.
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:           SurfEventTextComposition,
		Flags:          SurfFlagCanceled,
		Text:           "ignored",
		CaretBeginByte: -1,
		CaretEndByte:   -1,
	})
	if len(gotEvents) != 2 {
		t.Fatalf("plain IME events count = %d, want 2 (%+v)", len(gotEvents), gotEvents)
	}
	if gotEvents[0].Kind != platform.TextInput || !gotEvents[0].Replace || gotEvents[0].From != 1 || gotEvents[0].To != 2 || gotEvents[0].Text != "半拍" {
		t.Fatalf("TextInput replace conversion mismatch: %+v", gotEvents[0])
	}
	if gotEvents[1].Kind != platform.TextComposition || gotEvents[1].Text != "" {
		t.Fatalf("canceled TextComposition mismatch: %+v", gotEvents[1])
	}

	// 3. TextInputClient mode: reversed selection, preedit selection range, replace, cancel.
	client := &mockTextInputClient{
		text: "你好😀世界", // UTF-16: 你(0) 好(1) 😀(2..4) 世(4) 界(5), len=6
		sel: platform.TextSelection{
			Range:    platform.TextRange{Start: 1, End: 4}, // "好😀"
			Reversed: true,                                 // Caret at Start=1, Anchor at End=4
		},
	}
	tiOpts := buildPlatformTextInputOptions(platform.TextInputState{
		Active: true,
		Client: client,
	})
	if tiOpts.CursorByte != 3 || tiOpts.AnchorByte != 10 {
		t.Fatalf("reversed TextInputClient bytes = (cursor=%d, anchor=%d), want (3, 10)", tiOpts.CursorByte, tiOpts.AnchorByte)
	}

	w.surf.SetTextInput(platform.TextInputState{Active: true, Client: client})
	// Preedit with selection over "😀" (UTF-8 bytes 3..7 in "你😀a" -> UTF-16 [1, 3)).
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:           SurfEventTextComposition,
		Flags:          SurfFlagHasCaret,
		Text:           "你😀a",
		CaretBeginByte: 3,
		CaretEndByte:   7,
	})
	if len(client.markedCalls) != 1 || client.markedCalls[0].text != "你😀a" ||
		client.markedCalls[0].sel != (platform.TextRange{Start: 1, End: 3}) {
		t.Fatalf("SetMarkedText call mismatch: %+v", client.markedCalls)
	}
	// Cancel composition calls SetMarkedText("") + UnmarkText().
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:  SurfEventTextComposition,
		Flags: SurfFlagCanceled,
	})
	if client.hasMarked || client.unmarkCount == 0 {
		t.Fatalf("canceled composition did not unmark client: hasMarked=%v unmarkCount=%d", client.hasMarked, client.unmarkCount)
	}
	// Commit with UTF-8 replace range [3, 10) ("好😀" -> UTF-16 [1, 4)).
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:         SurfEventTextInput,
		Flags:        SurfFlagHasReplace,
		Text:         "OK",
		ReplaceStart: 3,
		ReplaceEnd:   10,
	})
	if len(client.replaced) != 1 || client.replaced[0] != "OK" ||
		client.replaceRng[0] == nil || *client.replaceRng[0] != (platform.TextRange{Start: 1, End: 4}) {
		t.Fatalf("TextInputClient ReplaceText mismatch: texts=%v ranges=%+v", client.replaced, client.replaceRng)
	}
}

func TestM2FlyoutWindowOptionsAndClamp(t *testing.T) {
	wopts := buildPlatformWindowOptions(&platform.WindowOptions{
		Width:       220,
		Height:      140,
		Frameless:   true,
		Transparent: true,
		SkipTaskbar: true,
		Surface:     true,
		Flyout: &platform.Flyout{
			Anchor:    platform.Rect{X: 16, Y: 32, Width: 80, Height: 28},
			Side:      platform.SideTop,
			Align:     platform.AlignEnd,
			Gap:       8,
			Focusable: true,
			Popover:   false, // Focusable implies Wayland popup grab (Popover=true)
		},
	}, "App", "dev.mygo.app", 42, 7)

	if wopts.Layer != nil {
		t.Fatalf("flyout window must not configure LayerOptions")
	}
	if wopts.Flyout == nil {
		t.Fatalf("expected FlyoutOptions to be populated")
	}
	if wopts.Flyout.ParentWindowID != 42 || wopts.Flyout.TrayID != 7 ||
		wopts.Flyout.Side != SideTop || wopts.Flyout.Align != AlignEnd ||
		wopts.Flyout.Gap != 8 || !wopts.Flyout.Focusable || !wopts.Flyout.Popover {
		t.Fatalf("unexpected FlyoutOptions: %+v", *wopts.Flyout)
	}

	// Out-of-range side/align must clamp safely to valid ABI values.
	clamped := buildPlatformWindowOptions(&platform.WindowOptions{
		Width:   100,
		Height:  80,
		Surface: true,
		Flyout: &platform.Flyout{
			Side:  platform.Side(99),
			Align: platform.Align(99),
		},
	}, "App", "dev.mygo.app", 1, 0)
	if clamped.Flyout.Side != SideBottom || clamped.Flyout.Align != AlignStart || clamped.Flyout.Popover {
		t.Fatalf("unexpected clamped FlyoutOptions: %+v", *clamped.Flyout)
	}
}

type recordingWindowHandler struct {
	platform.WindowHandler
	events []string
}

func (h *recordingWindowHandler) Focused()           { h.events = append(h.events, "focused") }
func (h *recordingWindowHandler) Blurred()           { h.events = append(h.events, "blurred") }
func (h *recordingWindowHandler) Maximized()         { h.events = append(h.events, "maximized") }
func (h *recordingWindowHandler) Unmaximized()       { h.events = append(h.events, "unmaximized") }
func (h *recordingWindowHandler) EnteredFullScreen() { h.events = append(h.events, "entered_fs") }
func (h *recordingWindowHandler) LeftFullScreen()    { h.events = append(h.events, "left_fs") }
func (h *recordingWindowHandler) Minimized()         { h.events = append(h.events, "minimized") }
func (h *recordingWindowHandler) Restored()          { h.events = append(h.events, "restored") }

func TestM2WindowStateEventDeduplicationAndTouchCancel(t *testing.T) {
	b := New()
	h := &recordingWindowHandler{}
	w := &backendWindow{b: b, id: 1, h: h}
	b.windows[w.id] = w

	// Duplicate transitions must not re-fire callbacks.
	seq := []uint32{
		WinEventFocused, WinEventFocused,
		WinEventMaximized, WinEventMaximized,
		WinEventUnmaximized, WinEventUnmaximized,
		WinEventEnteredFullscreen, WinEventEnteredFullscreen,
		WinEventLeftFullscreen, WinEventLeftFullscreen,
		WinEventMinimized, WinEventMinimized,
		WinEventRestored, WinEventRestored,
		WinEventBlurred, WinEventBlurred,
	}
	for _, k := range seq {
		b.onWindowEvent(w.id, WindowEventData{Kind: k})
	}

	want := []string{
		"focused", "maximized", "unmaximized",
		"entered_fs", "left_fs", "minimized", "restored", "blurred",
	}
	if strings.Join(h.events, ",") != strings.Join(want, ",") {
		t.Fatalf("window events = %v, want %v", h.events, want)
	}

	// Touch PointerDown / PointerCancel & KeyReleased translation.
	td, _, ok := translateSurfaceEvent(SurfaceEventData{
		Kind:        SurfEventPointerDown,
		X:           55,
		Y:           66,
		Button:      ButtonPrimary,
		Clicks:      1,
		PointerKind: PointerTouch,
		TimeSeconds: 2.0,
	})
	if !ok || td.Kind != platform.PointerDown || td.Pointer != platform.PointerTouch || !td.Touch {
		t.Fatalf("touch PointerDown translation mismatch: %+v", td)
	}
	tc, _, ok := translateSurfaceEvent(SurfaceEventData{
		Kind:        SurfEventPointerCancel,
		X:           55,
		Y:           66,
		Mods:        ModShift,
		PointerKind: PointerTouch,
		TimeSeconds: 2.5,
	})
	if !ok || tc.Kind != platform.PointerCancel || tc.Pointer != platform.PointerTouch || !tc.Touch || tc.Mods != platform.ModShift || tc.Time != 2500 {
		t.Fatalf("touch PointerCancel translation mismatch: %+v", tc)
	}
	kr, _, ok := translateSurfaceEvent(SurfaceEventData{
		Kind:        SurfEventKeyReleased,
		Key:         KeyEnter,
		PhysicalKey: KeyEnter,
		KeyCode:     uint16(platform.CodeEnter),
		Mods:        ModCtrl,
	})
	if !ok || kr.Kind != platform.KeyReleased || kr.Key != platform.KeyEnter || kr.Mods != platform.ModCtrl {
		t.Fatalf("KeyReleased translation mismatch: %+v", kr)
	}
}

type recordingAppHandler struct {
	platform.AppHandler
	openedFiles [][]string
}

func (h *recordingAppHandler) OpenFiles(paths []string) {
	h.openedFiles = append(h.openedFiles, paths)
}

func TestM2PortalHelpersAndOpenFilesEvent(t *testing.T) {
	// Filters spec encoding
	spec := formatPortalFiltersSpec([]platform.FileFilter{
		{Name: "Images|All", Extensions: []string{".png", "jpg"}, MIMETypes: []string{"image/webp"}},
		{Name: "", Extensions: []string{"*"}},
		{Name: "Empty"},
	})
	wantSpec := "Images All|*.png;*.PNG;*.jpg;*.JPG;image/webp\n*|*"
	if spec != wantSpec {
		t.Fatalf("formatPortalFiltersSpec = %q, want %q", spec, wantSpec)
	}

	// Default path splitting: existing dir, file in existing dir, bare filename, nonexistent dir
	tmpDir := t.TempDir()
	if d, n := splitDialogDefaultPath(tmpDir, true); d != tmpDir || n != "" {
		t.Fatalf("splitDialogDefaultPath(dir) = (%q, %q), want (%q, \"\")", d, n, tmpDir)
	}
	if d, n := splitDialogDefaultPath(filepath.Join(tmpDir, "out.png"), true); d != tmpDir || n != "out.png" {
		t.Fatalf("splitDialogDefaultPath(dir/file) = (%q, %q), want (%q, out.png)", d, n, tmpDir)
	}
	if d, n := splitDialogDefaultPath("export.pdf", true); d != "" || n != "export.pdf" {
		t.Fatalf("splitDialogDefaultPath(bare) = (%q, %q), want (\"\", export.pdf)", d, n)
	}
	if d, n := splitDialogDefaultPath("/nonexistent-zakochan-dir/file.txt", true); d != "" || n != "file.txt" {
		t.Fatalf("splitDialogDefaultPath(missing dir) = (%q, %q), want (\"\", file.txt)", d, n)
	}

	openOpts := buildOpenDialogOptions(&platform.OpenDialogOptions{
		Title:           "Pick",
		ButtonLabel:     "Select",
		DefaultPath:     tmpDir,
		OpenDirectories: true,
		Multiple:        true,
	})
	if openOpts.Title != "Pick" || openOpts.AcceptLabel != "Select" || openOpts.Directory != tmpDir || !openOpts.Folders || !openOpts.Multiple || !openOpts.Modal {
		t.Fatalf("buildOpenDialogOptions mismatch: %+v", openOpts)
	}
	saveOpts := buildSaveDialogOptions(&platform.SaveDialogOptions{
		DefaultPath: filepath.Join(tmpDir, "shot.png"),
	})
	if saveOpts.Directory != tmpDir || saveOpts.DefaultName != "shot.png" || !saveOpts.Modal {
		t.Fatalf("buildSaveDialogOptions mismatch: %+v", saveOpts)
	}

	// Notification builder validation & subtitle composition
	if _, err := buildNotificationOptions(nil); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("nil notification err = %v, want ErrInvalidArg", err)
	}
	if _, err := buildNotificationOptions(&platform.Notification{ID: "", Title: "T"}); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("empty ID notification err = %v, want ErrInvalidArg", err)
	}
	if _, err := buildNotificationOptions(&platform.Notification{ID: "n1", Title: ""}); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("empty Title notification err = %v, want ErrInvalidArg", err)
	}
	nopts, err := buildNotificationOptions(&platform.Notification{
		ID:       "n1",
		Title:    "新消息",
		Subtitle: "来自半拍",
		Body:     "测试内容",
	})
	if err != nil || nopts.ID != "n1" || nopts.Title != "新消息" || nopts.Body != "来自半拍\n测试内容" {
		t.Fatalf("buildNotificationOptions = (%+v, %v), unexpected", nopts, err)
	}

	// Clipboard WriteImage rejects invalid PNG cleanly (without needing native app open).
	b := New()
	b.app.Store(&App{})
	if err := b.Clipboard().WriteImage([]byte("not a png")); err == nil {
		t.Fatalf("Clipboard.WriteImage(corrupt) = nil, want error")
	}
	b.app.Store(nil)

	// OpenFiles app event delivers to AppHandler.OpenFiles and records DroppedFiles.
	ah := &recordingAppHandler{}
	b.h = ah
	w := &backendWindow{b: b, id: 1}
	ret := b.onAppEvent(AppEventData{
		Kind: AppEventOpenFiles,
		Text: "/tmp/a.png\n/tmp/中文.txt\n",
	})
	if ret != EventConsumed {
		t.Fatalf("onAppEvent(OpenFiles) = %d, want EventConsumed", ret)
	}
	if len(ah.openedFiles) != 1 || len(ah.openedFiles[0]) != 2 || ah.openedFiles[0][1] != "/tmp/中文.txt" {
		t.Fatalf("AppHandler.OpenFiles = %+v, unexpected", ah.openedFiles)
	}
	dropped := w.DroppedFiles()
	if len(dropped) != 2 || dropped[0] != "/tmp/a.png" {
		t.Fatalf("DroppedFiles() = %+v, want [/tmp/a.png /tmp/中文.txt]", dropped)
	}

	// Shell empty URI/path validation.
	if err := b.Shell().OpenExternal("   "); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("Shell.OpenExternal(blank) = %v, want ErrInvalidArg", err)
	}
	if err := b.Shell().OpenPath(""); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("Shell.OpenPath(empty) = %v, want ErrInvalidArg", err)
	}
	_ = os.Getenv("DBUS_SESSION_BUS_ADDRESS")
}

// docTextInputClient mutates its underlying UTF-8 document on ReplaceText and
// SetMarkedText so multi-step IME composition, cancel, and consecutive Done
// replacement ranges can be verified end-to-end.
type docTextInputClient struct {
	text        string
	sel         platform.TextSelection
	marked      platform.TextRange
	hasMarked   bool
	unmarkCount int
	setMarkLog  []string
}

func (c *docTextInputClient) TextForRange(r platform.TextRange) (string, platform.TextRange) {
	total := platform.UTF16Len(c.text)
	r = platform.NormalizeTextRange(r)
	start := min(r.Start, total)
	end := min(r.End, total)
	sb := platform.UTF16ByteOffset(c.text, start)
	eb := platform.UTF16ByteOffset(c.text, end)
	return c.text[sb:eb], platform.TextRange{Start: start, End: end}
}

func (c *docTextInputClient) Selection() platform.TextSelection { return c.sel }

func (c *docTextInputClient) MarkedRange() (platform.TextRange, bool) {
	return c.marked, c.hasMarked
}

func (c *docTextInputClient) replaceUTF16Range(r platform.TextRange, s string) {
	total := platform.UTF16Len(c.text)
	r = platform.NormalizeTextRange(r)
	start := min(r.Start, total)
	end := min(r.End, total)
	sb := platform.UTF16ByteOffset(c.text, start)
	eb := platform.UTF16ByteOffset(c.text, end)
	c.text = c.text[:sb] + s + c.text[eb:]
	caret := start + platform.UTF16Len(s)
	c.sel = platform.TextSelection{Range: platform.TextRange{Start: caret, End: caret}}
}

func (c *docTextInputClient) ReplaceText(r *platform.TextRange, s string) {
	target := c.sel.Range
	if r != nil {
		target = *r
	} else if c.hasMarked {
		target = c.marked
	}
	c.replaceUTF16Range(target, s)
	c.hasMarked = false
	c.marked = platform.TextRange{}
}

func (c *docTextInputClient) SetMarkedText(r *platform.TextRange, s string, sel platform.TextRange) {
	c.setMarkLog = append(c.setMarkLog, s)
	target := c.sel.Range
	if r != nil {
		target = *r
	} else if c.hasMarked {
		target = c.marked
	}
	start := min(platform.NormalizeTextRange(target).Start, platform.UTF16Len(c.text))
	c.replaceUTF16Range(target, s)
	if s == "" {
		c.hasMarked = false
		c.marked = platform.TextRange{}
		return
	}
	c.hasMarked = true
	c.marked = platform.TextRange{Start: start, End: start + platform.UTF16Len(s)}
	c.sel = platform.TextSelection{
		Range: platform.TextRange{
			Start: start + sel.Start,
			End:   start + sel.End,
		},
	}
}

func (c *docTextInputClient) UnmarkText() {
	c.unmarkCount++
	c.hasMarked = false
	c.marked = platform.TextRange{}
}

func (c *docTextInputClient) BoundsForRange(platform.TextRange) (platform.RectF, platform.TextRange, bool) {
	return platform.RectF{}, platform.TextRange{}, false
}

func (c *docTextInputClient) IndexForPoint(float64, float64) (int, bool) { return 0, false }

var (
	crMockOnce               sync.Once
	crMockSetTextInputFn     uintptr
	crMockWindowHideFn       uintptr
	crMockClipboardFormatsFn uintptr
	crMockClipboardReadFail  uintptr
	crMockSetTokenFn         uintptr

	crMockMu                 sync.Mutex
	crMockTextInputActiveLog []bool
	crMockWindowHideHook     func()
	crMockClipboardMask      uint32
	crMockClipboardReadCalls int
	crMockTokenLog           []string
)

func ensureCRMockFns() {
	crMockOnce.Do(func() {
		crMockSetTextInputFn = purego.NewCallback(func(_ uintptr, _ uint64, cfg *TextInputConfig) int32 {
			crMockMu.Lock()
			if cfg != nil {
				crMockTextInputActiveLog = append(crMockTextInputActiveLog, cfg.Flags&TextInputActive != 0)
			}
			crMockMu.Unlock()
			return int32(StatusOK)
		})
		crMockWindowHideFn = purego.NewCallback(func(_ uintptr, _ uint64) int32 {
			crMockMu.Lock()
			hook := crMockWindowHideHook
			crMockMu.Unlock()
			if hook != nil {
				hook()
			}
			return int32(StatusOK)
		})
		crMockClipboardFormatsFn = purego.NewCallback(func(_ uintptr, outMask *uint32) int32 {
			crMockMu.Lock()
			mask := crMockClipboardMask
			crMockMu.Unlock()
			if outMask != nil {
				*outMask = mask
			}
			return int32(StatusOK)
		})
		crMockClipboardReadFail = purego.NewCallback(func(_ uintptr, _ *OwnedBytes) int32 {
			crMockMu.Lock()
			crMockClipboardReadCalls++
			crMockMu.Unlock()
			return int32(StatusBackend)
		})
		crMockSetTokenFn = purego.NewCallback(func(_ uintptr, tok *Str) int32 {
			val := ""
			if tok != nil {
				val = tok.String()
			}
			crMockMu.Lock()
			crMockTokenLog = append(crMockTokenLog, val)
			crMockMu.Unlock()
			return int32(StatusOK)
		})
	})
}

func TestCRIMECancelSwitchClientAndConsecutiveDone(t *testing.T) {
	ensureCRMockFns()

	lib := &Lib{
		syms: symbols{
			surfaceSetTextInput: crMockSetTextInputFn,
		},
	}
	app := &App{lib: lib}
	app.handle.Store(1)

	b := New()
	b.app.Store(app)
	w := &backendWindow{
		b:      b,
		id:     101,
		native: app.Window(101),
	}
	w.surf = &backendSurface{w: w}
	b.windows[w.id] = w

	// 1. Escape/empty preedit (without SurfFlagCanceled) must Cancel (delete marked text),
	//    never End (which would leave pinyin committed in the document).
	clientA := &docTextInputClient{
		text: "前",
		sel:  platform.TextSelection{Range: platform.TextRange{Start: 1, End: 1}},
	}
	crMockMu.Lock()
	crMockTextInputActiveLog = nil
	crMockMu.Unlock()

	w.surf.SetTextInput(platform.TextInputState{Active: true, Client: clientA})
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:           SurfEventTextComposition,
		Flags:          SurfFlagHasCaret,
		Text:           "nihao",
		CaretBeginByte: 5,
		CaretEndByte:   5,
	})
	if clientA.text != "前nihao" || !clientA.hasMarked {
		t.Fatalf("after preedit: text=%q hasMarked=%v, want \"前nihao\" true", clientA.text, clientA.hasMarked)
	}
	// Empty composition text (Escape / backspace clearing preedit).
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind: SurfEventTextComposition,
		Text: "",
	})
	if clientA.text != "前" || clientA.hasMarked {
		t.Fatalf("empty preedit committed marked text! text=%q hasMarked=%v, want \"前\" false", clientA.text, clientA.hasMarked)
	}

	// 2. Switching from active clientA (with active preedit) to active clientB must:
	//    - Cancel clientA's preedit before switching s.input
	//    - Send an Active:false disable pulse before Active:true to reset Fcitx5.
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:           SurfEventTextComposition,
		Flags:          SurfFlagHasCaret,
		Text:           "banpai",
		CaretBeginByte: 6,
		CaretEndByte:   6,
	})
	if clientA.text != "前banpai" || !clientA.hasMarked {
		t.Fatalf("before switch: clientA text=%q hasMarked=%v", clientA.text, clientA.hasMarked)
	}

	clientB := &docTextInputClient{
		text: "你好世界",
		sel:  platform.TextSelection{Range: platform.TextRange{Start: 2, End: 2}},
	}
	crMockMu.Lock()
	crMockTextInputActiveLog = nil
	crMockMu.Unlock()

	w.surf.SetTextInput(platform.TextInputState{Active: true, Client: clientB})
	if clientA.text != "前" || clientA.hasMarked {
		t.Fatalf("switching client did not cancel old clientA preedit: text=%q hasMarked=%v", clientA.text, clientA.hasMarked)
	}
	crMockMu.Lock()
	activeLog := append([]bool(nil), crMockTextInputActiveLog...)
	crMockMu.Unlock()
	if len(activeLog) != 2 || activeLog[0] != false || activeLog[1] != true {
		t.Fatalf("active client switch SetTextInput sequence = %v, want [false true]", activeLog)
	}

	// 3. Consecutive SurfEventTextInput (Done transactions) without intermediate
	//    SetTextInput must refresh lastSurrounding/lastContext immediately.
	//    clientB starts as "你好世界" (UTF-8 bytes: 你[0..3] 好[3..6] 世[6..9] 界[9..12]).
	//    First Done: replace [3..6) ("好") with "半拍" -> "你半拍世界" (bytes: 你[0..3] 半[3..6] 拍[6..9] 世[9..12] 界[12..15]).
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:         SurfEventTextInput,
		Flags:        SurfFlagHasReplace,
		Text:         "半拍",
		ReplaceStart: 3,
		ReplaceEnd:   6,
	})
	if clientB.text != "你半拍世界" || w.surf.lastSurrounding != "你半拍世界" {
		t.Fatalf("after 1st Done: doc=%q lastSurrounding=%q, want 你半拍世界", clientB.text, w.surf.lastSurrounding)
	}
	// Second consecutive Done: replace [9..12) ("世") with "铁" -> "你半拍铁界".
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind:         SurfEventTextInput,
		Flags:        SurfFlagHasReplace,
		Text:         "铁",
		ReplaceStart: 9,
		ReplaceEnd:   12,
	})
	if clientB.text != "你半拍铁界" || w.surf.lastSurrounding != "你半拍铁界" {
		t.Fatalf("after 2nd Done: doc=%q lastSurrounding=%q, want 你半拍铁界", clientB.text, w.surf.lastSurrounding)
	}

	// 4. Deactivating IME (Active: false) cancels active preedit on clientB.
	b.onSurfaceEvent(w.id, SurfaceEventData{
		Kind: SurfEventTextComposition,
		Text: "wip",
	})
	if !clientB.hasMarked || !strings.Contains(clientB.text, "wip") {
		t.Fatalf("clientB preedit not applied: text=%q hasMarked=%v", clientB.text, clientB.hasMarked)
	}
	w.surf.SetTextInput(platform.TextInputState{Active: false})
	if clientB.hasMarked || clientB.text != "你半拍铁界" {
		t.Fatalf("deactivating SetTextInput did not cancel clientB preedit: text=%q hasMarked=%v", clientB.text, clientB.hasMarked)
	}
}

func TestCRHideEmitsBlurredAndClearsWindowStates(t *testing.T) {
	ensureCRMockFns()

	lib := &Lib{
		syms: symbols{
			windowHide: crMockWindowHideFn,
		},
	}
	app := &App{lib: lib}
	app.handle.Store(1)

	b := New()
	b.app.Store(app)
	h := &recordingWindowHandler{}
	w := &backendWindow{
		b:          b,
		id:         201,
		native:     app.Window(201),
		h:          h,
		visible:    true,
		focused:    true,
		maximized:  true,
		fullscreen: true,
	}
	w.surf = &backendSurface{w: w, configured: true, hasPresented: true}
	b.windows[w.id] = w

	// Case A: native Hide synchronously emits WinEventBlurred.
	crMockMu.Lock()
	crMockWindowHideHook = func() {
		b.onWindowEvent(w.id, WindowEventData{Kind: WinEventBlurred})
	}
	crMockMu.Unlock()

	w.Hide()
	if w.visible || w.focused || w.IsMaximized() || w.IsFullScreen() {
		t.Fatalf("Hide did not clear states: vis=%v foc=%v max=%v fs=%v", w.visible, w.focused, w.IsMaximized(), w.IsFullScreen())
	}
	if len(h.events) != 1 || h.events[0] != "blurred" {
		t.Fatalf("sync Hide events = %v, want [blurred]", h.events)
	}

	// Case B: native Hide queues WinEventBlurred asynchronously (delivered after Hide returns).
	h.events = nil
	w.visible = true
	w.focused = true
	w.maximized = true
	w.fullscreen = true
	crMockMu.Lock()
	crMockWindowHideHook = nil
	crMockMu.Unlock()

	w.Hide()
	// Queued WinEventBlurred arrives on the next event loop tick — must be deduplicated!
	b.onWindowEvent(w.id, WindowEventData{Kind: WinEventBlurred})
	if w.visible || w.focused || w.IsMaximized() || w.IsFullScreen() {
		t.Fatalf("async Hide did not clear states: vis=%v foc=%v max=%v fs=%v", w.visible, w.focused, w.IsMaximized(), w.IsFullScreen())
	}
	if len(h.events) != 1 || h.events[0] != "blurred" {
		t.Fatalf("async Hide + queued WinEventBlurred events = %v, want single [blurred]", h.events)
	}
}

func TestCRClipboardFormatsLightweightProbe(t *testing.T) {
	ensureCRMockFns()

	lib := &Lib{
		syms: symbols{
			clipboardFormats:  crMockClipboardFormatsFn,
			clipboardReadText: crMockClipboardReadFail,
			clipboardReadPNG:  crMockClipboardReadFail,
		},
	}
	app := &App{lib: lib}
	app.handle.Store(1)
	b := New()
	b.app.Store(app)

	crMockMu.Lock()
	crMockClipboardReadCalls = 0
	crMockClipboardMask = ClipboardFormatText | ClipboardFormatPNG
	crMockMu.Unlock()

	fmts := b.Clipboard().Formats()
	if len(fmts) != 2 || fmts[0] != transfer.Text || fmts[1] != transfer.PNG {
		t.Fatalf("Clipboard.Formats() = %v, want [text png]", fmts)
	}
	crMockMu.Lock()
	reads := crMockClipboardReadCalls
	crMockClipboardMask = 0
	crMockMu.Unlock()
	if reads != 0 {
		t.Fatalf("Clipboard.Formats() triggered %d heavy ReadText/ReadPNG calls, want 0", reads)
	}
	if empty := b.Clipboard().Formats(); len(empty) != 0 {
		t.Fatalf("Clipboard.Formats() with mask=0 = %v, want empty", empty)
	}
}

func TestCRPortalPathFiltersAndNestedActivationToken(t *testing.T) {
	ensureCRMockFns()

	// 1. splitDialogDefaultPath relative path & trailing slash edge cases.
	tmpDir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	if d, n := splitDialogDefaultPath(".", false); d != cwd || n != "" {
		t.Fatalf("splitDialogDefaultPath(\".\") = (%q, %q), want (%q, \"\")", d, n, cwd)
	}
	if d, n := splitDialogDefaultPath("./report.png", true); d != cwd || n != "report.png" {
		t.Fatalf("splitDialogDefaultPath(\"./report.png\") = (%q, %q), want (%q, report.png)", d, n, cwd)
	}
	if d, n := splitDialogDefaultPath("/nonexistent-zakochan-dir/subdir/", true); d != "" || n != "" {
		t.Fatalf("splitDialogDefaultPath(nonexistent trailing slash) = (%q, %q), want (\"\", \"\")", d, n)
	}
	if d, n := splitDialogDefaultPath(filepath.Join(tmpDir, "missing-subdir")+string(filepath.Separator), true); d != tmpDir || n != "" {
		t.Fatalf("splitDialogDefaultPath(existing parent + missing trailing slash) = (%q, %q), want (%q, \"\")", d, n, tmpDir)
	}

	// 2. formatPortalFiltersSpec: "*.png" must not become "*.*.png", and control chars are sanitized.
	spec := formatPortalFiltersSpec([]platform.FileFilter{
		{
			Name:       "Pic;1|2\n3\r4",
			Extensions: []string{"*.png", "*.JPG", "webp;gif\n|bad"},
			MIMETypes:  []string{"image/png;extra\n|x"},
		},
		{
			Name:       "All",
			Extensions: []string{"*.*"},
		},
	})
	wantSpec := "Pic 1 2 3 4|*.png;*.PNG;*.JPG;*.webpgifbad;*.WEBPGIFBAD;image/pngextrax\nAll|*"
	if spec != wantSpec {
		t.Fatalf("formatPortalFiltersSpec = %q, want %q", spec, wantSpec)
	}
	if strings.Contains(spec, "*.*.") {
		t.Fatalf("formatPortalFiltersSpec produced malformed *.*. pattern: %q", spec)
	}

	// 3. Nested withActivationToken restores outer token instead of prematurely clearing it.
	lib := &Lib{
		syms: symbols{
			appSetActivationToken: crMockSetTokenFn,
		},
	}
	app := &App{lib: lib}
	app.handle.Store(1)
	b := New()
	b.app.Store(app)

	crMockMu.Lock()
	crMockTokenLog = nil
	crMockMu.Unlock()

	b.withActivationToken("tok-outer", func() {
		b.withActivationToken("tok-inner", func() {
			b.withActivationToken("", func() {})
		})
	})

	crMockMu.Lock()
	gotTokens := append([]string(nil), crMockTokenLog...)
	crMockMu.Unlock()
	wantTokens := []string{"tok-outer", "tok-inner", "tok-outer", ""}
	if strings.Join(gotTokens, ",") != strings.Join(wantTokens, ",") {
		t.Fatalf("nested withActivationToken calls = %q, want %q", gotTokens, wantTokens)
	}
}
