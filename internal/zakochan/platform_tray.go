package zakochan

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"strconv"

	"github.com/egoist/mygo/internal/platform"
)

var _ platform.Tray = (*backendTray)(nil)

type backendTray struct {
	b         *Backend
	id        uint64
	native    *Tray
	h         platform.TrayHandler
	name      string
	visible   bool
	destroyed bool

	title       string
	tooltip     string
	activatable bool
	menuSpec    *platform.Menu

	// Cached PNG bytes and template metadata for dark-mode re-tinting.
	image     []byte
	template  bool
	imageDark bool
}

func (b *Backend) NewTray(id string, h platform.TrayHandler) (platform.Tray, error) {
	app := b.app.Load()
	if app == nil {
		return nil, fmt.Errorf("mygo: zakochan backend not initialized: %w", platform.ErrUnsupported)
	}
	b.trayCount++
	name := b.trayName(id, b.trayCount)
	nt, err := app.CreateTray(TrayOptions{
		Visible:     true,
		Activatable: false,
		ID:          name,
		MenuJSON:    "[]",
	})
	if err != nil {
		return nil, fmt.Errorf("mygo: zakochan CreateTray failed: %w", err)
	}
	t := &backendTray{
		b:       b,
		id:      nt.ID(),
		native:  nt,
		h:       h,
		name:    name,
		visible: true,
	}
	b.trays[t.id] = t
	return t, nil
}

func (b *Backend) trayName(id string, n int) string {
	if id == "" {
		id = strconv.Itoa(n)
	}
	prog := b.appID
	if prog == "" {
		prog = "mygo"
	}
	return prog + "-" + id
}

func (b *Backend) onTrayEvent(trayID uint64, ev TrayEventData) uint8 {
	t := b.trays[trayID]
	if t == nil || t.destroyed {
		return EventIgnored
	}
	switch ev.Kind {
	case TrayEventClicked:
		if t.h != nil {
			b.withActivationToken(ev.ActivationToken, t.h.Clicked)
		}
	case TrayEventRightClicked:
		if t.h != nil {
			b.withActivationToken(ev.ActivationToken, t.h.RightClicked)
		}
	case TrayEventMenuWillOpen:
		if t.h != nil {
			t.h.MenuWillOpen()
		}
	case TrayEventMenuItemClicked:
		if b.h != nil {
			itemID := int(ev.MenuItemID)
			b.withActivationToken(ev.ActivationToken, func() {
				b.h.MenuItemClicked(itemID)
			})
		}
	case TrayEventAppearanceChanged:
		dark := b.systemDark()
		t.onSystemThemeChanged(dark)
	}
	return EventIgnored
}

func (t *backendTray) onSystemThemeChanged(dark bool) {
	if t.destroyed {
		return
	}
	if t.template && len(t.image) > 0 && t.imageDark != dark {
		_ = t.SetImage(t.image, true)
	}
	if t.h != nil {
		t.h.AppearanceChanged()
	}
}

func (t *backendTray) SetID(string)        {}
func (t *backendTray) SetRemovable(bool)   {}
func (t *backendTray) Visible() bool       { return !t.destroyed && t.visible }
func (t *backendTray) Dark() bool          { return t.b.systemDark() }
func (t *backendTray) PopUpMenu(*platform.Menu) {}
func (t *backendTray) Bounds() platform.Rect    { return platform.Rect{} }

func (t *backendTray) SetVisible(visible bool) {
	if t.destroyed || t.native == nil || t.visible == visible {
		return
	}
	if err := t.native.SetVisible(visible); err != nil {
		return
	}
	t.visible = visible
	if t.h != nil {
		t.h.VisibleChanged(visible)
	}
}

func (t *backendTray) SetImage(pngBytes []byte, template bool) error {
	if t.destroyed || t.native == nil {
		return nil
	}
	if len(pngBytes) == 0 {
		t.image, t.template = nil, false
		return t.native.ClearIcon()
	}
	dark := t.Dark()
	rgba, w, h, err := decodePNGToStraightRGBA(pngBytes, template && dark)
	if err != nil {
		return err
	}
	if err := t.native.SetIconRGBA(rgba, uint32(w), uint32(h), PixelStraightRGBA8); err != nil {
		return err
	}
	t.image = bytes.Clone(pngBytes)
	t.template = template
	t.imageDark = dark
	return nil
}

func (t *backendTray) SetImageSize(pngBytes []byte, template bool, _, _ int) error {
	return t.SetImage(pngBytes, template)
}

func (t *backendTray) SetAccessibilityLabel(string) {}
func (t *backendTray) SetFileDropEnabled(bool)      {}
func (t *backendTray) SetTitleMonospaced(bool)      {}

func (t *backendTray) SetTitle(title string) {
	if t.destroyed || t.native == nil || t.title == title {
		return
	}
	t.title = title
	_ = t.native.SetTitle(title)
}

func (t *backendTray) SetToolTip(tip string) {
	if t.destroyed || t.native == nil || t.tooltip == tip {
		return
	}
	t.tooltip = tip
	_ = t.native.SetTooltip(tip)
}

func (t *backendTray) SetMenu(m *platform.Menu) {
	if t.destroyed || t.native == nil {
		return
	}
	t.menuSpec = m
	items := convertMenuToTrayItems(m)
	_ = t.native.SetMenu(items)
}

func (t *backendTray) updateMenuItem(it *platform.MenuItem) {
	if t.destroyed || t.native == nil || t.menuSpec == nil {
		return
	}
	t.menuSpec.Apply(it)
	_ = t.native.SetMenu(convertMenuToTrayItems(t.menuSpec))
}

func (t *backendTray) SetActivatable(on bool) {
	if t.destroyed || t.native == nil || t.activatable == on {
		return
	}
	t.activatable = on
	_ = t.native.SetActivatable(on)
}

func (t *backendTray) Destroy() {
	t.destroyInternal()
	delete(t.b.trays, t.id)
}

func (t *backendTray) destroyInternal() {
	if t.destroyed {
		return
	}
	t.destroyed = true
	t.visible = false
	if t.native != nil {
		_ = t.native.Destroy()
		t.native = nil
	}
}

// convertMenuToTrayItems recursively converts a platform.Menu snapshot into
// zakochan TrayMenuItem slices preserving Enabled=false and Visible=false.
func convertMenuToTrayItems(m *platform.Menu) []TrayMenuItem {
	if m == nil || len(m.Items) == 0 {
		return nil
	}
	out := make([]TrayMenuItem, 0, len(m.Items))
	for _, it := range m.Items {
		if it == nil {
			continue
		}
		node := TrayMenuItem{
			ID:      int32(it.ID),
			Enabled: it.Enabled,
			Visible: it.Visible,
			Checked: it.Checked,
		}
		switch {
		case it.Type == platform.MenuItemSeparator:
			node.Kind = TrayMenuItemSeparator
		case it.Type == platform.MenuItemSubmenu || it.Submenu != nil:
			node.Kind = TrayMenuItemSubmenu
			node.Label = it.LabelWithSubtitleAndBadge()
			node.Submenu = convertMenuToTrayItems(it.Submenu)
		case it.Type == platform.MenuItemCheckbox:
			node.Kind = TrayMenuItemCheckbox
			node.Label = it.LabelWithSubtitleAndBadge()
		case it.Type == platform.MenuItemRadio:
			node.Kind = TrayMenuItemRadio
			node.Label = it.LabelWithSubtitleAndBadge()
		default:
			node.Kind = TrayMenuItemNormal
			node.Label = it.LabelWithSubtitleAndBadge()
		}
		out = append(out, node)
	}
	return out
}

// decodePNGToStraightRGBA decodes PNG bytes into a tight straight-alpha RGBA8
// buffer. When tintWhite is true (template icon on dark theme), RGB channels
// are set to 255 while preserving alpha.
func decodePNGToStraightRGBA(data []byte, tintWhite bool) (pixels []byte, width, height int, err error) {
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("mygo: empty tray image")
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	if tintWhite {
		pix := dst.Pix
		for i := 0; i < len(pix); i += 4 {
			pix[i] = 255
			pix[i+1] = 255
			pix[i+2] = 255
		}
	}
	return dst.Pix, w, h, nil
}
