// Package icon draws Upfront's tray icons in code: a rounded square with an
// up arrow, or with the pause sign while Upfront is paused. Pure Go, so the
// drawing can be checked off Windows.
package icon

import "math"

// Render returns a size×size icon as non-premultiplied BGRA pixels, rows from
// the top, which is what CreateIconIndirect takes.
func Render(size int, paused bool) []byte {
	// blue-600 while enabled, slate-500 while paused, so the state reads
	// at a glance.
	r, g, b := 0x25, 0x63, 0xEB
	if paused {
		r, g, b = 0x64, 0x74, 0x8B
	}
	glyph := arrow
	if paused {
		glyph = pause
	}

	px := make([]byte, size*size*4)
	const samples = 4 // per pixel edge; the fraction inside is the coverage
	for y := range size {
		for x := range size {
			var square, glyphHits float64
			for sy := range samples {
				for sx := range samples {
					u := (float64(x) + (float64(sx)+0.5)/samples) / float64(size)
					v := (float64(y) + (float64(sy)+0.5)/samples) / float64(size)
					if !inSquare(u, v) {
						continue
					}
					square++
					if glyph(u, v) {
						glyphHits++
					}
				}
			}
			square /= samples * samples
			glyphHits /= samples * samples

			i := (y*size + x) * 4
			px[i] = mix(b, glyphHits)
			px[i+1] = mix(g, glyphHits)
			px[i+2] = mix(r, glyphHits)
			px[i+3] = byte(math.Round(255 * square))
		}
	}
	return px
}

// mix blends a background channel toward white, the glyph's color.
func mix(bg int, glyph float64) byte {
	return byte(math.Round(float64(bg) + (255-float64(bg))*glyph))
}

// inSquare tests a rounded square filling the icon.
func inSquare(u, v float64) bool {
	const radius = 0.22
	dx, dy := math.Abs(u-0.5), math.Abs(v-0.5)
	if dx > 0.5 || dy > 0.5 {
		return false
	}
	if dx > 0.5-radius && dy > 0.5-radius {
		return math.Hypot(dx-(0.5-radius), dy-(0.5-radius)) <= radius
	}
	return true
}

// arrow is an up arrow: the window brought to the front.
func arrow(u, v float64) bool {
	switch {
	case v >= 0.50 && v <= 0.82:
		return u >= 0.39 && u <= 0.61 // shaft
	case v >= 0.18 && v < 0.50:
		return math.Abs(u-0.5) <= 0.32*(v-0.18)/0.32 // head, widening to 0.32 below the apex
	}
	return false
}

// pause is the pause sign.
func pause(u, v float64) bool {
	if v < 0.26 || v > 0.74 {
		return false
	}
	return u >= 0.29 && u <= 0.43 || u >= 0.57 && u <= 0.71
}
