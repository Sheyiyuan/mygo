package zakochan

import (
	"image"
	"math"
	"unicode/utf8"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/transfer"
)

var (
	_ platform.Surface           = (*backendSurface)(nil)
	_ platform.DamageSurface     = (*backendSurface)(nil)
	_ platform.OccludableSurface = (*backendSurface)(nil)
	_ platform.FirstFrameSurface = (*backendSurface)(nil)
)

// cpuSurfacePixelFormat is the pixel layout produced by mygo/internal/raster:
// premultiplied [B, G, R, A] in little-endian memory (matches wl_shm ARGB8888
// with zero channel swizzling).
const cpuSurfacePixelFormat = PixelPremulBGRA8

type backendSurface struct {
	w *backendWindow

	width     float64
	height    float64
	scale     float64
	refreshHz float64

	configured   bool
	drawn        bool
	hasPresented bool
	frameWanted  bool
	inFrame      bool

	// IME / text input state synchronized with zwp_text_input_v3.
	input             platform.TextInputState
	lastSurrounding   string
	lastContext       platform.TextContext
	hasLastContext    bool
	clientComposition platform.InputComposition
}

func newBackendSurface(w *backendWindow) *backendSurface {
	s := &backendSurface{
		w:         w,
		width:     float64(max(w.bounds.Width, 1)),
		height:    float64(max(w.bounds.Height, 1)),
		scale:     1.0,
		refreshHz: 60.0,
	}
	s.refreshMetrics()
	return s
}

func (s *backendSurface) refreshMetrics() {
	if s.w == nil || s.w.closed || s.w.native == nil {
		return
	}
	m, err := s.w.native.SurfaceMetrics()
	if err != nil {
		return
	}
	if m.LogicalWidth > 0 {
		s.width = m.LogicalWidth
	}
	if m.LogicalHeight > 0 {
		s.height = m.LogicalHeight
	}
	if m.Scale > 0 {
		s.scale = m.Scale
	}
	if m.RefreshHz > 0 {
		s.refreshHz = m.RefreshHz
	}
}

func (s *backendSurface) Native() platform.SurfaceNative {
	if s.w == nil || s.w.closed || s.w.native == nil {
		return platform.SurfaceNative{}
	}
	h, err := s.w.native.NativeHandles()
	if err != nil {
		return platform.SurfaceNative{}
	}
	return platform.SurfaceNative{
		WaylandDisplay: h.Display,
		WaylandSurface: h.Surface,
		DMABUF:         nil,
	}
}

func (s *backendSurface) Size() (width, height, scale float64) {
	s.refreshMetrics()
	if s.scale <= 0 {
		s.scale = 1.0
	}
	return s.width, s.height, s.scale
}

func (s *backendSurface) RefreshRate() float64 {
	s.refreshMetrics()
	return s.refreshHz
}

func (s *backendSurface) RequestFrame() {
	if s.w == nil || s.w.closed {
		return
	}
	s.frameWanted = true
	if !s.drawn && !s.w.visible {
		// Hidden first frame: draw asynchronously on the main loop so
		// ui.View mounts, stages its first frame, and triggers FirstFrame /
		// OnReadyToShow before the window maps.
		s.w.b.scheduleFrame(s.w)
		return
	}
	if s.w.visible {
		if s.configured && !s.hasPresented {
			// A Wayland compositor will not emit wl_surface.frame callbacks
			// until a buffer has been attached at least once.
			s.w.b.scheduleFrame(s.w)
			return
		}
		if s.w.native != nil {
			_ = s.w.native.RequestFrame()
		}
	}
}

func (s *backendSurface) PresentPixels(pix []byte, stride, width, height int) {
	s.PresentDamage(pix, stride, width, height, nil)
}

func (s *backendSurface) PresentDamage(pix []byte, stride, width, height int, damage []image.Rectangle) {
	if s.w == nil || s.w.closed || s.w.native == nil {
		return
	}
	if width <= 0 || height <= 0 || stride <= 0 || len(pix) < stride*height {
		return
	}
	rects := damageRectsToZako(damage)
	if err := s.w.native.PresentDamage(
		pix,
		uint32(stride),
		uint32(width),
		uint32(height),
		cpuSurfacePixelFormat,
		rects,
	); err == nil {
		s.hasPresented = true
		s.w.b.presentOK.Add(1)
	} else {
		s.w.b.presentErr.Add(1)
	}
}

func damageRectsToZako(damage []image.Rectangle) []Rect {
	if len(damage) == 0 {
		return nil
	}
	rects := make([]Rect, 0, len(damage))
	for _, r := range damage {
		if r.Empty() {
			continue
		}
		rects = append(rects, Rect{
			X:      int32(r.Min.X),
			Y:      int32(r.Min.Y),
			Width:  int32(r.Dx()),
			Height: int32(r.Dy()),
		})
	}
	return rects
}

func (s *backendSurface) SetCursor(c platform.Cursor) {
	if s.w != nil && !s.w.closed && s.w.native != nil {
		_ = s.w.native.SetCursor(uint8(c))
	}
}

func (s *backendSurface) SetTextInput(t platform.TextInputState) {
	prev := s.input
	if prev.Client != nil && (prev.Client != t.Client || !t.Active || t.NoInputMethod) {
		s.clientComposition.Cancel(prev.Client)
	} else if prev.Active && (!t.Active || prev.Client != t.Client || t.NoInputMethod) {
		s.clientComposition.Reset()
	}
	switchedActiveClient := prev.Active && !prev.NoInputMethod &&
		t.Active && !t.NoInputMethod &&
		prev.Client != t.Client

	s.input = t
	opts, ctx, hasCtx := buildPlatformTextInputOptionsWithContext(t)
	s.lastSurrounding = opts.SurroundingText
	s.lastContext = ctx
	s.hasLastContext = hasCtx
	if s.w == nil || s.w.closed || s.w.native == nil {
		return
	}
	if switchedActiveClient {
		_ = s.w.native.SetTextInput(TextInputOptions{Active: false})
	}
	_ = s.w.native.SetTextInput(opts)
}

func buildPlatformTextInputOptions(t platform.TextInputState) TextInputOptions {
	opts, _, _ := buildPlatformTextInputOptionsWithContext(t)
	return opts
}

func buildPlatformTextInputOptionsWithContext(t platform.TextInputState) (TextInputOptions, platform.TextContext, bool) {
	text := t.Text
	cursorByte := runeOffsetToUTF8Byte(text, t.End)
	anchorByte := runeOffsetToUTF8Byte(text, t.Start)
	var ctx platform.TextContext
	var hasCtx bool
	if t.Client != nil {
		ctx = platform.ClientTextContext(t.Client)
		hasCtx = true
		text = ctx.Text
		anchorU16 := ctx.Start
		if ctx.Caret == ctx.Start {
			anchorU16 = ctx.End
		}
		cursorByte = platform.UTF16ByteOffset(ctx.Text, ctx.Caret)
		anchorByte = platform.UTF16ByteOffset(ctx.Text, anchorU16)
	}
	caret := RectF{
		X:      sanitizeFinite(t.Caret.X),
		Y:      sanitizeFinite(t.Caret.Y),
		Width:  max(0, sanitizeFinite(t.Caret.W)),
		Height: max(0, sanitizeFinite(t.Caret.H)),
	}
	return TextInputOptions{
		Active:          t.Active,
		NoInputMethod:   t.NoInputMethod,
		Multiline:       t.Traits.Multiline,
		Secure:          t.Traits.Secure,
		Caret:           caret,
		SurroundingText: text,
		CursorByte:      int32(cursorByte),
		AnchorByte:      int32(anchorByte),
		KeyboardKind:    uint8(t.Traits.Keyboard),
		ReturnKeyKind:   uint8(t.Traits.ReturnKey),
		CapitalizeKind:  uint8(t.Traits.Capitalize),
		AutocorrectKind: uint8(t.Traits.Autocorrect),
	}, ctx, hasCtx
}

func sanitizeFinite(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func (s *backendSurface) UpdateAccessibility(*platform.AccessTree) {}
func (s *backendSurface) StartDataDrag(platform.DragRequest)       {}
func (s *backendSurface) CancelDataDrag()                          {}
func (s *backendSurface) SetDropFormats([]transfer.Format)         {}

func (s *backendSurface) NewWebView(*platform.WindowOptions, platform.WindowHandler) (platform.WebView, error) {
	return nil, platform.Unsupported("embedded WebView is not supported on the zakochan backend; set MYGO_LINUX_BACKEND=gtk")
}

func (s *backendSurface) PlaceWebViews([]platform.WebViewPlacement) {}

func (s *backendSurface) Occluded() bool {
	if s.w == nil || s.w.closed || s.w.native == nil {
		return true
	}
	if occ, err := s.w.native.IsOccluded(); err == nil {
		return occ
	}
	return !s.w.visible
}

func (s *backendSurface) FirstFrame() {
	s.drawn = true
}

func (s *backendSurface) deliverFrame(frameTimeSec float64) {
	if s.w == nil || s.w.closed || s.w.h == nil || s.inFrame {
		return
	}
	s.inFrame = true
	s.frameWanted = false
	defer func() { s.inFrame = false }()
	s.w.h.SurfaceEvent(platform.SurfaceEvent{
		Kind:      platform.SurfaceFrame,
		FrameTime: frameTimeSec,
	})
}

func (b *Backend) onSurfaceEvent(windowID uint64, ev SurfaceEventData) uint8 {
	w := b.windows[windowID]
	if w == nil || w.closed || w.surf == nil {
		return EventIgnored
	}
	s := w.surf

	switch ev.Kind {
	case SurfEventResize:
		s.configured = true
		if ev.X > 0 {
			s.width = ev.X
		}
		if ev.Y > 0 {
			s.height = ev.Y
		}
		if ev.Scale > 0 {
			s.scale = ev.Scale
		}
		if ev.RefreshHz > 0 {
			s.refreshHz = ev.RefreshHz
		}
		if w.h != nil {
			w.h.SurfaceEvent(platform.SurfaceEvent{Kind: platform.SurfaceResize})
		}
		if !w.closed && (s.frameWanted || !s.hasPresented) {
			s.deliverFrame(0)
		}
		return EventIgnored

	case SurfEventFrame:
		s.deliverFrame(ev.TimeSeconds)
		return EventIgnored

	case SurfEventRenew:
		s.hasPresented = false
		if w.h != nil {
			w.h.SurfaceEvent(platform.SurfaceEvent{Kind: platform.SurfaceRenew})
		}
		return EventIgnored

	case SurfEventPointerMove, SurfEventPointerDown, SurfEventPointerUp:
		b.updateCursorPoint(w, ev.X, ev.Y)
		if ev.Kind == SurfEventPointerDown {
			s.clientComposition.Reset()
		}

	case SurfEventBlur:
		s.clientComposition.Reset()

	case SurfEventTextInput:
		if c := s.input.Client; c != nil {
			var replaceRange *platform.TextRange
			if ev.HasReplace() && s.hasLastContext {
				fromU16, toU16 := utf8ReplaceRangeToUTF16(s.lastSurrounding, int(ev.ReplaceStart), int(ev.ReplaceEnd))
				r := s.lastContext.Range(platform.TextRange{Start: fromU16, End: toU16})
				replaceRange = &r
			}
			s.clientComposition.Replace(c, replaceRange, ev.Text)
			if s.input.Client == c {
				ctx := platform.ClientTextContext(c)
				s.lastContext = ctx
				s.lastSurrounding = ctx.Text
				s.hasLastContext = true
			}
			return EventConsumed
		}

	case SurfEventTextComposition:
		if c := s.input.Client; c != nil {
			if ev.Canceled() || ev.Text == "" {
				s.clientComposition.Cancel(c)
				return EventConsumed
			}
			s.clientComposition.Reset()
			sel := preeditSelectionUTF16(ev)
			var replaceRange *platform.TextRange
			if ev.HasReplace() && s.hasLastContext {
				fromU16, toU16 := utf8ReplaceRangeToUTF16(s.lastSurrounding, int(ev.ReplaceStart), int(ev.ReplaceEnd))
				r := s.lastContext.Range(platform.TextRange{Start: fromU16, End: toU16})
				replaceRange = &r
			}
			c.SetMarkedText(replaceRange, ev.Text, sel)
			return EventConsumed
		}
	}

	pev, handledPtr, ok := translateSurfaceEventWithSurrounding(ev, s.lastSurrounding)
	if !ok || w.h == nil {
		return EventIgnored
	}

	consumed := w.h.SurfaceEvent(pev)
	var mask uint8
	if consumed {
		mask |= EventConsumed
	}
	if handledPtr != nil && *handledPtr {
		mask |= EventHandled
	}
	return mask
}

func (b *Backend) updateCursorPoint(w *backendWindow, localX, localY float64) {
	gx := w.bounds.X + int(math.Round(localX))
	gy := w.bounds.Y + int(math.Round(localY))
	b.cursorMu.Lock()
	b.cursorPos = platform.Point{X: gx, Y: gy}
	b.cursorMu.Unlock()
}

// translateSurfaceEvent converts a zakochan SurfaceEventData into a
// platform.SurfaceEvent without surrounding-text context. For KeyPressed,
// handledPtr is attached to ev.Handled so callers can encode EventHandled in
// the callback return bitmask.
func translateSurfaceEvent(ev SurfaceEventData) (pev platform.SurfaceEvent, handledPtr *bool, ok bool) {
	return translateSurfaceEventWithSurrounding(ev, "")
}

// translateSurfaceEventWithSurrounding converts a zakochan SurfaceEventData
// into a platform.SurfaceEvent, mapping UTF-8 byte replace ranges against
// surroundingText into rune indices safely.
func translateSurfaceEventWithSurrounding(ev SurfaceEventData, surroundingText string) (pev platform.SurfaceEvent, handledPtr *bool, ok bool) {
	switch ev.Kind {
	case SurfEventFrame:
		return platform.SurfaceEvent{
			Kind:      platform.SurfaceFrame,
			FrameTime: ev.TimeSeconds,
		}, nil, true

	case SurfEventResize:
		return platform.SurfaceEvent{Kind: platform.SurfaceResize}, nil, true

	case SurfEventPointerMove:
		return platform.SurfaceEvent{
			Kind:    platform.PointerMove,
			X:       ev.X,
			Y:       ev.Y,
			Mods:    platform.Modifiers(ev.Mods),
			Pointer: platform.PointerKind(ev.PointerKind),
			Touch:   ev.PointerKind == PointerTouch,
			Time:    ev.TimeSeconds * 1000.0,
		}, nil, true

	case SurfEventPointerDown:
		return platform.SurfaceEvent{
			Kind:    platform.PointerDown,
			X:       ev.X,
			Y:       ev.Y,
			Button:  int(ev.Button),
			Clicks:  int(ev.Clicks),
			Mods:    platform.Modifiers(ev.Mods),
			Pointer: platform.PointerKind(ev.PointerKind),
			Touch:   ev.PointerKind == PointerTouch,
			Time:    ev.TimeSeconds * 1000.0,
		}, nil, true

	case SurfEventPointerUp:
		return platform.SurfaceEvent{
			Kind:     platform.PointerUp,
			X:        ev.X,
			Y:        ev.Y,
			Button:   int(ev.Button),
			Clicks:   int(ev.Clicks),
			Mods:     platform.Modifiers(ev.Mods),
			Pointer:  platform.PointerKind(ev.PointerKind),
			Touch:    ev.PointerKind == PointerTouch,
			Canceled: ev.Canceled(),
			Time:     ev.TimeSeconds * 1000.0,
		}, nil, true

	case SurfEventPointerCancel:
		return platform.SurfaceEvent{
			Kind:    platform.PointerCancel,
			X:       ev.X,
			Y:       ev.Y,
			Mods:    platform.Modifiers(ev.Mods),
			Pointer: platform.PointerKind(ev.PointerKind),
			Touch:   ev.PointerKind == PointerTouch,
			Time:    ev.TimeSeconds * 1000.0,
		}, nil, true

	case SurfEventPointerLeave:
		return platform.SurfaceEvent{Kind: platform.PointerLeave}, nil, true

	case SurfEventPointerScroll:
		return platform.SurfaceEvent{
			Kind:     platform.PointerScroll,
			X:        ev.X,
			Y:        ev.Y,
			DX:       ev.DX,
			DY:       ev.DY,
			Precise:  ev.Precise(),
			Momentum: ev.Momentum(),
			Phase:    platform.ScrollPhase(ev.ScrollPhase),
			Mods:     platform.Modifiers(ev.Mods),
		}, nil, true

	case SurfEventPointerZoom:
		return platform.SurfaceEvent{
			Kind:  platform.PointerZoom,
			X:     ev.X,
			Y:     ev.Y,
			Scale: ev.Scale,
			Mods:  platform.Modifiers(ev.Mods),
		}, nil, true

	case SurfEventKeyPressed:
		handled := false
		return platform.SurfaceEvent{
			Kind:        platform.KeyPressed,
			Key:         platform.Key(ev.Key),
			PhysicalKey: platform.Key(ev.PhysicalKey),
			Code:        platform.KeyCode(ev.KeyCode),
			Mods:        platform.Modifiers(ev.Mods),
			Repeat:      ev.Repeat(),
			Handled:     &handled,
		}, &handled, true

	case SurfEventKeyReleased:
		return platform.SurfaceEvent{
			Kind:        platform.KeyReleased,
			Key:         platform.Key(ev.Key),
			PhysicalKey: platform.Key(ev.PhysicalKey),
			Code:        platform.KeyCode(ev.KeyCode),
			Mods:        platform.Modifiers(ev.Mods),
		}, nil, true

	case SurfEventModifiersChanged:
		return platform.SurfaceEvent{
			Kind: platform.ModifiersChanged,
			Mods: platform.Modifiers(ev.Mods),
		}, nil, true

	case SurfEventRawKeyPressed:
		return platform.SurfaceEvent{
			Kind:        platform.RawKeyPressed,
			PhysicalKey: platform.Key(ev.PhysicalKey),
			Code:        platform.KeyCode(ev.KeyCode),
			Mods:        platform.Modifiers(ev.Mods),
			Repeat:      ev.Repeat(),
		}, nil, true

	case SurfEventRawKeyReleased:
		return platform.SurfaceEvent{
			Kind:        platform.RawKeyReleased,
			PhysicalKey: platform.Key(ev.PhysicalKey),
			Code:        platform.KeyCode(ev.KeyCode),
			Mods:        platform.Modifiers(ev.Mods),
		}, nil, true

	case SurfEventTextInput:
		var from, to int
		if ev.HasReplace() {
			from, to = utf8ReplaceRangeToRunes(surroundingText, int(ev.ReplaceStart), int(ev.ReplaceEnd))
		}
		return platform.SurfaceEvent{
			Kind:    platform.TextInput,
			Text:    ev.Text,
			Replace: ev.HasReplace(),
			From:    from,
			To:      to,
		}, nil, true

	case SurfEventTextComposition:
		if ev.Canceled() || ev.Text == "" {
			return platform.SurfaceEvent{Kind: platform.TextComposition}, nil, true
		}
		caret := utf8.RuneCountInString(ev.Text)
		if ev.HasCaret() && ev.CaretBeginByte >= 0 {
			caret = utf8ByteOffsetToRune(ev.Text, int(ev.CaretBeginByte))
		}
		var from, to int
		if ev.HasReplace() {
			from, to = utf8ReplaceRangeToRunes(surroundingText, int(ev.ReplaceStart), int(ev.ReplaceEnd))
		}
		return platform.SurfaceEvent{
			Kind:    platform.TextComposition,
			Text:    ev.Text,
			Caret:   caret,
			Replace: ev.HasReplace(),
			From:    from,
			To:      to,
		}, nil, true

	case SurfEventFocus:
		return platform.SurfaceEvent{Kind: platform.SurfaceFocus}, nil, true

	case SurfEventBlur:
		return platform.SurfaceEvent{Kind: platform.SurfaceBlur}, nil, true

	case SurfEventShown:
		return platform.SurfaceEvent{Kind: platform.SurfaceShown}, nil, true

	case SurfEventHidden:
		return platform.SurfaceEvent{Kind: platform.SurfaceHidden}, nil, true

	case SurfEventRenew:
		return platform.SurfaceEvent{Kind: platform.SurfaceRenew}, nil, true

	default:
		return platform.SurfaceEvent{}, nil, false
	}
}

// clampUTF8Floor rounds byteOff down to the nearest valid UTF-8 rune start
// boundary in s, clamped to [0, len(s)].
func clampUTF8Floor(s string, byteOff int) int {
	if byteOff <= 0 {
		return 0
	}
	if byteOff >= len(s) {
		return len(s)
	}
	for byteOff > 0 && !utf8.RuneStart(s[byteOff]) {
		byteOff--
	}
	return byteOff
}

// clampUTF8Ceil rounds byteOff up to the nearest valid UTF-8 rune boundary
// in s, clamped to [0, len(s)].
func clampUTF8Ceil(s string, byteOff int) int {
	if byteOff <= 0 {
		return 0
	}
	if byteOff >= len(s) {
		return len(s)
	}
	for byteOff < len(s) && !utf8.RuneStart(s[byteOff]) {
		byteOff++
	}
	return byteOff
}

// utf8ByteOffsetToRune converts a UTF-8 byte offset in s to a rune index,
// flooring mid-character byte offsets safely to the start of their rune.
func utf8ByteOffsetToRune(s string, byteOff int) int {
	return utf8.RuneCountInString(s[:clampUTF8Floor(s, byteOff)])
}

// utf8ByteOffsetToUTF16 converts a UTF-8 byte offset in s to a UTF-16 code
// unit offset, flooring mid-character byte offsets safely.
func utf8ByteOffsetToUTF16(s string, byteOff int) int {
	return platform.UTF16Len(s[:clampUTF8Floor(s, byteOff)])
}

func utf8ReplaceRangeToRunes(surrounding string, startByte, endByte int) (from, to int) {
	if surrounding == "" {
		s := max(0, startByte)
		e := max(s, endByte)
		return s, e
	}
	s := clampUTF8Floor(surrounding, startByte)
	e := clampUTF8Ceil(surrounding, endByte)
	if e < s {
		e = s
	}
	return utf8.RuneCountInString(surrounding[:s]), utf8.RuneCountInString(surrounding[:e])
}

func utf8ReplaceRangeToUTF16(surrounding string, startByte, endByte int) (from, to int) {
	s := clampUTF8Floor(surrounding, startByte)
	e := clampUTF8Ceil(surrounding, endByte)
	if e < s {
		e = s
	}
	return platform.UTF16Len(surrounding[:s]), platform.UTF16Len(surrounding[:e])
}

func preeditSelectionUTF16(ev SurfaceEventData) platform.TextRange {
	if !ev.HasCaret() || ev.CaretBeginByte < 0 {
		end := platform.UTF16Len(ev.Text)
		return platform.TextRange{Start: end, End: end}
	}
	start := utf8ByteOffsetToUTF16(ev.Text, int(ev.CaretBeginByte))
	end := start
	if ev.CaretEndByte >= 0 {
		end = utf8ByteOffsetToUTF16(ev.Text, int(ev.CaretEndByte))
	}
	return platform.NormalizeTextRange(platform.TextRange{Start: start, End: end})
}

func runeOffsetToUTF8Byte(s string, runeOff int) int {
	if runeOff <= 0 {
		return 0
	}
	count := 0
	for i := range s {
		if count == runeOff {
			return i
		}
		count++
	}
	return len(s)
}
