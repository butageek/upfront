package icon

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func pixel(px []byte, size int, u, v float64) (b, g, r, a byte) {
	i := (int(v*float64(size))*size + int(u*float64(size))) * 4
	return px[i], px[i+1], px[i+2], px[i+3]
}

func TestRender(t *testing.T) {
	for _, size := range []int{16, 24, 32, 48} {
		for _, paused := range []bool{false, true} {
			px := Render(size, paused)
			if len(px) != size*size*4 {
				t.Fatalf("size %d: got %d bytes", size, len(px))
			}
			if _, _, _, a := pixel(px, size, 0.02, 0.02); a != 0 {
				t.Errorf("size %d paused=%v: corner is not transparent", size, paused)
			}
			if _, _, _, a := pixel(px, size, 0.5, 0.9); a != 255 {
				t.Errorf("size %d paused=%v: bottom center is not opaque", size, paused)
			}
		}
	}

	enabled, paused := Render(32, false), Render(32, true)
	b, g, r, a := pixel(enabled, 32, 0.5, 0.6) // the arrow's shaft
	if !(r == 255 && g == 255 && b == 255 && a == 255) {
		t.Errorf("shaft pixel = (%d,%d,%d,%d), want opaque white", r, g, b, a)
	}
	b, g, r, _ = pixel(enabled, 32, 0.5, 0.06) // above the arrow's apex
	if !(r == 0x25 && g == 0x63 && b == 0xEB) {
		t.Errorf("background pixel = (%02x,%02x,%02x), want the enabled blue", r, g, b)
	}
	b, g, r, _ = pixel(paused, 32, 0.36, 0.5) // inside the pause sign's left bar
	if !(r == 255 && g == 255 && b == 255) {
		t.Errorf("pause bar pixel = (%d,%d,%d), want white", r, g, b)
	}
	b, g, r, _ = pixel(paused, 32, 0.5, 0.06)
	if !(r == 0x64 && g == 0x74 && b == 0x8B) {
		t.Errorf("paused background pixel = (%02x,%02x,%02x), want the paused slate", r, g, b)
	}
	if bytes.Equal(enabled, paused) {
		t.Error("the enabled and paused icons are identical")
	}
}

// TestRenderPNG is for looking at the icons: with ICON_PNG_DIR set it writes
// each size and state there, 8× enlarged with nearest-neighbor, over white
// and over dark, which are the taskbars it sits on.
func TestRenderPNG(t *testing.T) {
	dir := os.Getenv("ICON_PNG_DIR")
	if dir == "" {
		t.Skip("ICON_PNG_DIR not set")
	}
	for _, size := range []int{16, 24, 32} {
		for _, paused := range []bool{false, true} {
			px := Render(size, paused)
			const scale = 8
			for name, bg := range map[string][3]byte{"white": {255, 255, 255}, "dark": {32, 32, 32}} {
				img := image.NewNRGBA(image.Rect(0, 0, size*scale, size*scale))
				for y := range size * scale {
					for x := range size * scale {
						i := ((y/scale)*size + x/scale) * 4
						a := float64(px[i+3]) / 255
						o := (y*size*scale + x) * 4
						img.Pix[o] = blend(px[i+2], bg[0], a)
						img.Pix[o+1] = blend(px[i+1], bg[1], a)
						img.Pix[o+2] = blend(px[i], bg[2], a)
						img.Pix[o+3] = 255
					}
				}
				state := "icon"
				if paused {
					state = "icon-paused"
				}
				f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%s-%d-%s.png", state, size, name)))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, img); err != nil {
					t.Fatal(err)
				}
				f.Close()
			}
		}
	}
}

func blend(fg, bg byte, a float64) byte {
	return byte(float64(bg) + (float64(fg)-float64(bg))*a + 0.5)
}
