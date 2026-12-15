// Package icon draws Upfront's glyph in code — "Raise": a window with an up
// arrow, or with the pause sign while Upfront is paused. One source for every
// place it appears: the tray (tray_windows.go), the exe's icon group
// (tools/winres) and the README (SVG). Pure Go, so it can be checked off
// Windows.
//
// Geometry is in the unit square, u right and v down:
//
//	window  a rounded square from 8 % to 92 % across and 16 % to 92 % down,
//	        its corner radius 20 %
//	arrow   the apex at 28 %, the head 50 % wide at 54 %, the shaft 20 % wide
//	        down to 82 %
//	pause   two bars 14 % wide, from 40 % to 70 %
//
// The window is the tile: blue-600 while enabled, slate-500 while paused, and
// the glyph on it is white.
package icon

import (
	"fmt"
	"math"
)

const (
	winX0, winY0, winX1, winY1, winR = 0.08, 0.16, 0.92, 0.92, 0.20
	arrowTop, arrowBase              = 0.28, 0.54
	arrowHalf, shaftHalf             = 0.25, 0.10
	shaftBottom                      = 0.82
	barY0, barY1                     = 0.40, 0.70
)

var (
	blue  = [3]int{0x25, 0x63, 0xEB}
	slate = [3]int{0x64, 0x74, 0x8B}
)

// Render returns a size×size icon as non-premultiplied BGRA pixels, rows from
// the top: what CreateIconIndirect takes, and what tools/winres encodes.
func Render(size int, paused bool) []byte {
	window := blue
	if paused {
		window = slate
	}
	px := make([]byte, size*size*4)
	const samples = 4 // per pixel edge; the fraction inside is the coverage
	for y := range size {
		for x := range size {
			var windowHits, glyphHits float64
			for sy := range samples {
				for sx := range samples {
					u := (float64(x) + (float64(sx)+0.5)/samples) / float64(size)
					v := (float64(y) + (float64(sy)+0.5)/samples) / float64(size)
					if !inWindow(u, v) {
						continue
					}
					// The glyph is interior, so a pixel is either on the
					// window's edge (window only) or fully inside the window.
					if paused && inBars(u, v) || !paused && inArrow(u, v) {
						glyphHits++
					} else {
						windowHits++
					}
				}
			}
			total := windowHits + glyphHits
			i := (y*size + x) * 4
			px[i+3] = byte(math.Round(255 * total / (samples * samples)))
			// window is RGB; the pixel is B, G, R.
			for c := range 3 {
				channel := float64(window[2-c])
				px[i+c] = byte(math.Round((channel*windowHits + 255*glyphHits) / total))
			}
		}
	}
	return px
}

func inWindow(u, v float64) bool {
	if u < winX0 || u > winX1 || v < winY0 || v > winY1 {
		return false
	}
	dx := math.Max(winX0+winR-u, u-(winX1-winR))
	dy := math.Max(winY0+winR-v, v-(winY1-winR))
	return math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) <= winR
}

// inArrow is the shaft rectangle plus the head triangle, tested by its edges.
func inArrow(u, v float64) bool {
	if v >= arrowBase && v <= shaftBottom {
		return math.Abs(u-0.5) <= shaftHalf
	}
	if v >= arrowTop && v < arrowBase {
		return math.Abs(u-0.5) <= arrowHalf*(v-arrowTop)/(arrowBase-arrowTop)
	}
	return false
}

func inBars(u, v float64) bool {
	if v < barY0 || v > barY1 {
		return false
	}
	return u >= 0.29 && u <= 0.43 || u >= 0.57 && u <= 0.71
}

// SVG is the enabled glyph as a 256-unit SVG: the README's logo, in the
// same geometry as the pixels.
func SVG() string {
	const s = 256
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256" width="256" height="256">
  <rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="%.2f" fill="#2563EB"/>
  <path d="M%.2f %.2f L%.2f %.2f H%.2f V%.2f H%.2f V%.2f H%.2f Z" fill="#fff"/>
</svg>
`,
		winX0*s, winY0*s, (winX1-winX0)*s, (winY1-winY0)*s, winR*s,
		0.5*s, arrowTop*s, (0.5+arrowHalf)*s, arrowBase*s, (0.5+shaftHalf)*s, shaftBottom*s,
		(0.5-shaftHalf)*s, arrowBase*s, (0.5-arrowHalf)*s)
}
