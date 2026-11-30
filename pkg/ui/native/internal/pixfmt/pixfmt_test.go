package pixfmt

import (
	"image"
	"image/color"
	"testing"
)

// cChannel is the C editors' channel() helper, kept here as the reference.
func cChannel(mask, value uint64) uint64 {
	unit := mask & (^mask + 1)
	return ((mask/unit*value + 127) / 255) * unit
}

func TestChannelMatchesC(t *testing.T) {
	for _, mask := range []uint32{0xff0000, 0xff00, 0xff, 0xf800, 0x07e0, 0x001f, 0x3ff00000, 0x000ffc00, 0x000003ff, 0x7c00} {
		for v := range 256 {
			want := uint32(cChannel(uint64(mask), uint64(v)) & 0xffffffff)
			if got := Channel(mask, uint8(v)); got != want {
				t.Fatalf("Channel(%#x, %d) = %#x, want %#x", mask, v, got, want)
			}
		}
	}
}

func pattern() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	img.Set(1, 0, color.RGBA{0, 255, 0, 255})
	img.Set(2, 0, color.RGBA{0, 0, 255, 255})
	img.Set(0, 1, color.RGBA{10, 20, 30, 255})
	img.Set(1, 1, color.RGBA{128, 129, 130, 255})
	img.Set(2, 1, color.RGBA{255, 255, 255, 255})
	return img
}

func TestConvertMatchesGenericPath(t *testing.T) {
	src := pattern()
	visuals := []Visual{
		{Depth: 24, BitsPerPixel: 32, ScanlinePad: 32, Red: 0xff0000, Green: 0xff00, Bl: 0xff},
		{Depth: 32, BitsPerPixel: 32, ScanlinePad: 32, Red: 0xff0000, Green: 0xff00, Bl: 0xff},
		{Depth: 24, BitsPerPixel: 32, ScanlinePad: 32, MSBFirst: true, Red: 0xff0000, Green: 0xff00, Bl: 0xff},
		{Depth: 16, BitsPerPixel: 16, ScanlinePad: 32, Red: 0xf800, Green: 0x07e0, Bl: 0x001f},
		{Depth: 8, BitsPerPixel: 8, ScanlinePad: 32, Red: 0x07, Green: 0x38, Bl: 0xc0},
		{Depth: 16, BitsPerPixel: 16, ScanlinePad: 32, MSBFirst: true, Red: 0xf800, Green: 0x07e0, Bl: 0x001f},
		{Depth: 24, BitsPerPixel: 24, ScanlinePad: 32, Red: 0xff, Green: 0xff00, Bl: 0xff0000},
		{Depth: 30, BitsPerPixel: 32, ScanlinePad: 32, Red: 0x3ff00000, Green: 0x000ffc00, Bl: 0x000003ff},
	}
	for _, v := range visuals {
		stride := v.Stride(3)
		dst := make([]byte, stride*2)
		if err := v.Convert(dst, src, 3, 2, 0, 2); err != nil {
			t.Fatal(err)
		}
		bytes := int(v.BitsPerPixel) / 8
		for y := range 2 {
			for x := range 3 {
				c := src.RGBAAt(x, y)
				want := v.Pixel(c.R, c.G, c.B)
				var got uint32
				for i := range bytes {
					b := uint32(dst[y*stride+x*bytes+i])
					if v.MSBFirst {
						got |= b << (8 * (bytes - 1 - i))
					} else {
						got |= b << (8 * i)
					}
				}
				if mask := uint32(1<<(8*bytes) - 1); bytes < 4 {
					want &= mask
				}
				if got != want {
					t.Fatalf("%+v pixel (%d,%d) = %#x, want %#x", v, x, y, got, want)
				}
			}
		}
	}
}

func TestStridePadding(t *testing.T) {
	v := Visual{BitsPerPixel: 24, ScanlinePad: 32}
	if got := v.Stride(3); got != 12 {
		t.Fatalf("Stride(3) = %d, want 12", got)
	}
	v = Visual{BitsPerPixel: 16, ScanlinePad: 32}
	if got := v.Stride(3); got != 8 {
		t.Fatalf("Stride(3) = %d, want 8", got)
	}
}

func TestNearestScaling(t *testing.T) {
	src := pattern()
	dst := make([]byte, 4*6*4)
	if err := BGRA(dst, src, 6, 4); err != nil {
		t.Fatal(err)
	}
	// Pixel (3,2) of the 2x frame samples source (1,1).
	o := dst[4*(2*6+3):]
	if o[0] != 130 || o[1] != 129 || o[2] != 128 {
		t.Fatalf("scaled BGRA = %v", o[:3])
	}
	rgbx := make([]byte, 4*3*2)
	if err := RGBX(rgbx, src, 3, 2); err != nil {
		t.Fatal(err)
	}
	if rgbx[4*4] != 128 || rgbx[4*4+3] != 255 {
		t.Fatalf("RGBX = %v", rgbx[16:20])
	}
}

func TestSubImageRows(t *testing.T) {
	src := pattern().SubImage(image.Rect(1, 1, 3, 2)).(*image.RGBA)
	dst := make([]byte, 4*2)
	if err := BGRA(dst, src, 2, 1); err != nil {
		t.Fatal(err)
	}
	if dst[2] != 128 || dst[6] != 255 {
		t.Fatalf("sub-image BGRA = %v", dst)
	}
}

func TestLevelInvertsChannel(t *testing.T) {
	for _, mask := range []uint32{0xf800, 0x07e0, 0x001f, 0x7c00, 0x03e0, 0xff0000, 0xff00, 0xff} {
		unit := mask & (^mask + 1)
		for level := uint32(0); level <= mask/unit; level++ {
			pixel := level * unit
			if got := Channel(mask, Level(mask, pixel|^mask)); got != pixel {
				t.Fatalf("mask %#x level %d: Channel(Level) = %#x", mask, level, got)
			}
		}
	}
	for v := range 256 {
		if got := Level(0xff00, uint32(v)<<8); got != uint8(v) {
			t.Fatalf("8-bit Level(%d) = %d", v, got)
		}
	}
	if got := Level(0x3ff00000, 0x3ff00000); got != 255 {
		t.Fatalf("10-bit maximum = %d", got)
	}
}
