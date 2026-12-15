package icon

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pixel(px []byte, size int, u, v float64) (b, g, r, a byte) {
	i := (int(v*float64(size))*size + int(u*float64(size))) * 4
	return px[i], px[i+1], px[i+2], px[i+3]
}

func TestRender(t *testing.T) {
	for _, size := range []int{16, 24, 32, 48, 256} {
		for _, paused := range []bool{false, true} {
			px := Render(size, paused)
			if len(px) != size*size*4 {
				t.Fatalf("size %d: got %d bytes", size, len(px))
			}
			if _, _, _, a := pixel(px, size, 0.02, 0.02); a != 0 {
				t.Errorf("size %d paused=%v: the corner is not transparent", size, paused)
			}
			if _, _, _, a := pixel(px, size, 0.5, 0.06); a != 0 {
				t.Errorf("size %d paused=%v: above the window is not transparent", size, paused)
			}
			if _, _, _, a := pixel(px, size, 0.5, 0.86); a != 255 {
				t.Errorf("size %d paused=%v: the bottom of the window is not opaque", size, paused)
			}
		}
	}

	enabled, paused := Render(32, false), Render(32, true)
	check := func(name string, px []byte, u, v float64, want [3]byte) {
		t.Helper()
		b, g, r, a := pixel(px, 32, u, v)
		if got := [3]byte{r, g, b}; got != want || a != 255 {
			t.Errorf("%s pixel = (%02x,%02x,%02x,%02x), want %#x opaque", name, r, g, b, a, want)
		}
	}
	blue, slate, white := [3]byte{0x25, 0x63, 0xEB}, [3]byte{0x64, 0x74, 0x8B}, [3]byte{255, 255, 255}
	check("enabled window", enabled, 0.2, 0.25, blue)
	check("enabled arrow shaft", enabled, 0.5, 0.6, white)
	check("paused window", paused, 0.2, 0.25, slate)
	check("paused bar", paused, 0.36, 0.5, white)
	check("paused between the bars", paused, 0.5, 0.5, slate)
	if bytes.Equal(enabled, paused) {
		t.Error("the enabled and paused icons are identical")
	}
}

func TestSVG(t *testing.T) {
	svg := SVG()
	for _, want := range []string{
		`viewBox="0 0 256 256"`,
		`<rect x="20.48" y="40.96" width="215.04" height="194.56" rx="51.20" fill="#2563EB"/>`,
		`<path d="M128.00 71.68 L192.00 138.24 H153.60 V209.92 H102.40 V138.24 H64.00 Z" fill="#fff"/>`,
		"</svg>",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("SVG lacks %s:\n%s", want, svg)
		}
	}
}

// TestRenderPNG is for looking at the icons: with ICON_PNG_DIR set it writes
// each size and state there, 8x enlarged with nearest-neighbor, over white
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
