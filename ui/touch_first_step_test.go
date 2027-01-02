package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

// Content a finger lifts from goes as far in its first frame whether the
// clock the lift is heard at agrees with the one that times the frames or
// not: a phone's display runs them some milliseconds apart.
func TestTouchLiftBetweenClocks(t *testing.T) {
	for _, c := range []struct {
		name     string
		kind     overscroll
		from, by float32
	}{
		{"fling on iOS", overscrollBounce, 700, -12},
		{"fling on Android", overscrollStretch, 700, -12},
		{"bounce on iOS", overscrollBounce, 100, 12},
	} {
		// first is how far the content goes in the frame after the lift.
		first := func(t *testing.T, apart time.Duration) float32 {
			sc := NewScrollState()
			var view Element
			tt := NewTester(func() {
				ScrollView().TrackScroll(sc).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					Box().Ref(&view).Style(style.Height(100000), style.NoShrink(true))
				})
			}, 400, 800)
			defer tt.Close()
			at := Point{200, c.from}
			tt.FingerDown(at)
			for range 12 {
				at.Y += c.by
				tt.FingerMove(at)
				tt.Frame()
			}
			was := view.Bounds().Y
			tt.h.clock = tt.h.clock.Add(-apart)
			tt.FingerUp(at)
			return view.Bounds().Y - was
		}
		t.Run(c.name, func(t *testing.T) {
			withOverscroll(t, c.kind)
			want := first(t, 0)
			if abs32(want) < 1 {
				t.Fatalf("the first frame moves %v, want some", want)
			}
			for _, apart := range []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, -20 * time.Millisecond} {
				t.Run(fmt.Sprint(apart), func(t *testing.T) {
					if got := first(t, apart); abs32(got-want) > 0.01 {
						t.Errorf("the first frame moves %v, want %v", got, want)
					}
				})
			}
		})
	}
}
