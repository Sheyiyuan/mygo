package text

import (
	"testing"

	"github.com/egoist/mygo/internal/scene"
)

type subpixelStubEngine struct {
	stubEngine
	params   scene.TextParams
	subpixel bool
}

func (e *subpixelStubEngine) setFontRendering(r *fontRendering) {
	e.subpixel = r != nil && r.antialias == "subpixel"
}

func (e *subpixelStubEngine) textParams() (scene.TextParams, bool) {
	return e.params, e.subpixel
}

func (e *subpixelStubEngine) positions(_ *Font, _ float32, subpixel bool) (int, bool) {
	if subpixel {
		return 6, true
	}
	return 1, true
}

func TestTextParamsLazyAndStartSyncsSubpixel(t *testing.T) {
	t.Run("TextParams stays lazy while eng is nil", func(t *testing.T) {
		s := New()
		defer s.CloseEngine()
		if got := s.TextParams(); got != (scene.TextParams{}) {
			t.Fatalf("TextParams before engine start = %+v, want zero", got)
		}
		if s.eng != nil {
			t.Fatal("TextParams eagerly initialized text engine")
		}
	})

	t.Run("start syncs subpixel and returns non-zero TextParams once started", func(t *testing.T) {
		s := New()
		defer s.CloseEngine()
		s.SetFontRendering("subpixel", "slight", "rgb", false)
		if s.eng != nil {
			t.Fatal("SetFontRendering eagerly initialized text engine")
		}
		want := scene.TextParams{GammaRatios: scene.GammaRatios(1.8), Contrast: 0.5, SubpixelContrast: 1}
		eng := &subpixelStubEngine{params: want}
		s.mu.Lock()
		s.start(eng)
		s.mu.Unlock()

		if !s.subpixel {
			t.Fatal("s.subpixel was not synchronized when start initialized the engine")
		}
		// Origin must use the synced s.subpixel without any prior TextParams call.
		f := eng.font(Style{Size: 14})
		if got := s.Origin(f, 1, 0.2, true); got != 1.0/6.0 {
			t.Fatalf("Origin with synced subpixel = %v, want %v", got, float32(1.0/6.0))
		}
		if got := s.TextParams(); got != want {
			t.Fatalf("TextParams after engine start = %+v, want %+v", got, want)
		}
	})

	t.Run("Glyph and Origin initialize engine when eng is nil", func(t *testing.T) {
		for _, name := range []string{"Glyph", "Origin"} {
			t.Run(name, func(t *testing.T) {
				s := New()
				defer s.CloseEngine()
				f := &Font{Size: 14}
				switch name {
				case "Glyph":
					_ = s.Glyph(f, 0, 1, 0, 0, true, true)
				case "Origin":
					_ = s.Origin(f, 1, 0.25, true)
				}
				if s.eng == nil {
					t.Fatalf("%s did not initialize text engine", name)
				}
			})
		}
	})
}
