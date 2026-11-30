// Package pixfmt converts RGBA frames to the pixel layouts native windows
// accept, with nearest-neighbor scaling.
package pixfmt

import (
	"errors"
	"image"
)

// Visual describes an X11 TrueColor ZPixmap layout.
type Visual struct {
	Depth          uint8 // significant bits per pixel
	BitsPerPixel   uint8 // 8, 16, 24 or 32
	ScanlinePad    uint8 // row alignment in bits: 8, 16 or 32
	MSBFirst       bool  // image byte order
	Red, Green, Bl uint32
}

// ErrFormat reports a layout this package cannot produce.
var ErrFormat = errors.New("pixfmt: unsupported pixel format")

// Channel scales an 8-bit value into a color mask, rounding to nearest. It
// is the formula the C editors used, so converted frames stay bit-identical.
func Channel(mask uint32, value uint8) uint32 {
	if mask == 0 {
		return 0
	}
	unit := mask & (^mask + 1)
	return ((mask/unit*uint32(value) + 127) / 255) * unit
}

// Level returns the smallest 8-bit value that Channel scales to the bits
// pixel has in mask, so that a color read back from a pixel converts to the
// same pixel. Masks wider than 8 bits get the nearest value.
func Level(mask, pixel uint32) uint8 {
	if mask == 0 {
		return 0
	}
	want := pixel & mask
	for v := range 256 {
		if Channel(mask, uint8(v)) == want {
			return uint8(v)
		}
	}
	unit := mask & (^mask + 1)
	return uint8((want/unit*255 + mask/unit/2) / (mask / unit))
}

// Opaque returns the bits a depth-32 visual needs set so that the pixel is
// opaque: everything outside the color masks.
func (v Visual) Opaque() uint32 {
	if v.Depth != 32 {
		return 0
	}
	return ^(v.Red | v.Green | v.Bl)
}

// Fast reports whether the visual is the common 24-bit BGRX layout.
func (v Visual) Fast() bool {
	return v.BitsPerPixel == 32 && !v.MSBFirst && v.Red == 0xff0000 && v.Green == 0xff00 && v.Bl == 0xff
}

// Stride returns the bytes per row for width pixels.
func (v Visual) Stride(width int) int {
	pad := int(v.ScanlinePad)
	if pad == 0 {
		pad = 32
	}
	bits := width * int(v.BitsPerPixel)
	return (bits + pad - 1) / pad * pad / 8
}

// Pixel encodes one color.
func (v Visual) Pixel(r, g, b uint8) uint32 {
	return v.Opaque() | Channel(v.Red, r) | Channel(v.Green, g) | Channel(v.Bl, b)
}

// Convert writes src, scaled to width × height, as ZPixmap data into dst,
// which must hold height*Stride(width) bytes. Only rows [y0, y1) are written.
func (v Visual) Convert(dst []byte, src *image.RGBA, width, height, y0, y1 int) error {
	bpp := int(v.BitsPerPixel)
	if bpp != 8 && bpp != 16 && bpp != 24 && bpp != 32 {
		return ErrFormat
	}
	stride := v.Stride(width)
	if len(dst) < stride*height || y0 < 0 || y1 > height || y0 > y1 {
		return errors.New("pixfmt: destination too small")
	}
	xs := sampleMap(src.Rect.Dx(), width)
	fast := v.Fast()
	opaque := v.Opaque()
	for y := y0; y < y1; y++ {
		row := sourceRow(src, height, y)
		out := dst[y*stride : y*stride+stride]
		if fast {
			for x, sx := range xs {
				p := row[4*sx : 4*sx+3]
				o := out[4*x : 4*x+4]
				o[0], o[1], o[2], o[3] = p[2], p[1], p[0], byte(opaque>>24)
			}
			continue
		}
		bytes := bpp / 8
		for x, sx := range xs {
			p := row[4*sx : 4*sx+3]
			pixel := v.Pixel(p[0], p[1], p[2])
			o := out[x*bytes : x*bytes+bytes]
			for i := range bytes {
				shift := 8 * i
				if v.MSBFirst {
					shift = 8 * (bytes - 1 - i)
				}
				o[i] = byte(pixel >> shift)
			}
		}
	}
	return nil
}

// BGRA writes src, scaled to width × height, as top-down 32-bit BGRX rows,
// the layout of a Windows DIB section, into dst (4*width*height bytes).
func BGRA(dst []byte, src *image.RGBA, width, height int) error {
	if len(dst) < 4*width*height {
		return errors.New("pixfmt: destination too small")
	}
	xs := sampleMap(src.Rect.Dx(), width)
	for y := range height {
		row := sourceRow(src, height, y)
		out := dst[4*width*y : 4*width*(y+1)]
		for x, sx := range xs {
			p := row[4*sx : 4*sx+3]
			o := out[4*x : 4*x+4]
			o[0], o[1], o[2], o[3] = p[2], p[1], p[0], 0
		}
	}
	return nil
}

// RGBX writes src, scaled to width × height, as packed RGBX rows with
// opaque alpha, the layout CoreGraphics reads as byte order 32 big with
// alpha none-skip-last.
func RGBX(dst []byte, src *image.RGBA, width, height int) error {
	if len(dst) < 4*width*height {
		return errors.New("pixfmt: destination too small")
	}
	xs := sampleMap(src.Rect.Dx(), width)
	for y := range height {
		row := sourceRow(src, height, y)
		out := dst[4*width*y : 4*width*(y+1)]
		if len(xs) == src.Rect.Dx() && identity(xs) {
			copy(out, row[:4*width])
			for x := range width {
				out[4*x+3] = 255
			}
			continue
		}
		for x, sx := range xs {
			copy(out[4*x:4*x+3], row[4*sx:4*sx+3])
			out[4*x+3] = 255
		}
	}
	return nil
}

func identity(xs []int) bool {
	for i, x := range xs {
		if i != x {
			return false
		}
	}
	return true
}

// sampleMap maps each destination column to a source column.
func sampleMap(srcWidth, width int) []int {
	xs := make([]int, width)
	for x := range xs {
		if srcWidth == width {
			xs[x] = x
		} else {
			xs[x] = x * srcWidth / width
		}
	}
	return xs
}

func sourceRow(src *image.RGBA, height, y int) []byte {
	sh := src.Rect.Dy()
	sy := y
	if sh != height {
		sy = y * sh / height
	}
	start := src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+sy)
	return src.Pix[start : start+4*src.Rect.Dx()]
}
