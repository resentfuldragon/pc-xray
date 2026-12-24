package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"strings"
	"sync"

	"github.com/gen2brain/h265/heic"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	maxPixels  = 210_000_000 // phones go up to 200 megapixels
	hugePixels = 60_000_000
)

var hugeGate sync.Mutex

var viewable = map[string]bool{"jpg": true, "jpeg": true, "jpe": true, "jfif": true, "png": true, "gif": true,
	"bmp": true, "webp": true, "tif": true, "tiff": true, "heic": true, "heif": true}

func isHEIC(ext string) bool { return ext == "heic" || ext == "heif" }

// loadImage decodes a picture and reports its EXIF orientation (1-8). minLong
// rejects pictures that are too small to be photos before decoding them.
func loadImage(path string, minLong int) (img image.Image, orient int, err error) {
	defer func() { // a damaged file must never take the app down
		if r := recover(); r != nil {
			img, err = nil, errors.New("damaged picture")
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	orient = 1
	var cfg image.Config
	if isHEIC(extOf(path)) {
		cfg, err = heic.DecodeConfig(f)
	} else {
		cfg, _, err = image.DecodeConfig(bufio.NewReader(f))
	}
	if err != nil {
		return nil, 0, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return nil, 0, errors.New("picture too large")
	}
	if max(cfg.Width, cfg.Height) < minLong {
		return nil, 0, errTooSmall
	}
	if cfg.Width*cfg.Height > hugePixels { // one at a time, or a folder of panoramas fills the memory
		hugeGate.Lock()
		defer hugeGate.Unlock()
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	if isHEIC(extOf(path)) {
		img, err = heic.Decode(f, heic.Options{AutoRotate: true})
		return img, 1, err // the decoder already turns it upright
	}
	head := make([]byte, 128<<10)
	n, _ := io.ReadFull(f, head)
	orient = exifOrientation(head[:n])
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	img, _, err = image.Decode(bufio.NewReaderSize(f, 256<<10))
	return img, orient, err
}

var errTooSmall = errors.New("too small")

// exifOrientation reads tag 0x0112 from a JPEG header.
func exifOrientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		marker, size := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
		if marker == 0xDA || size < 2 {
			return 1
		}
		end := min(i+2+size, len(b))
		seg := b[i+4 : max(i+4, end)]
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			t := seg[6:]
			var bo binary.ByteOrder = binary.LittleEndian
			if len(t) < 8 {
				return 1
			}
			if t[0] == 'M' {
				bo = binary.BigEndian
			}
			off := int(bo.Uint32(t[4:]))
			if off < 8 || off+2 > len(t) {
				return 1
			}
			for k, cnt := 0, int(bo.Uint16(t[off:])); k < cnt; k++ {
				e := off + 2 + 12*k
				if e+12 > len(t) {
					return 1
				}
				if bo.Uint16(t[e:]) == 0x0112 {
					if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
						return v
					}
					return 1
				}
			}
			return 1
		}
		i += 2 + size
	}
	return 1
}

// planes are 0-255 float rasters, one per channel.
type planes struct {
	w, h int
	p    [][]float32
}

// shrink area-averages a picture so its long side is at most long. With luma it
// returns brightness only; otherwise RGB.
func shrink(img image.Image, long int, luma bool) planes {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	scale := math.Min(1, float64(long)/float64(max(sw, sh)))
	dw, dh := max(1, int(float64(sw)*scale+0.5)), max(1, int(float64(sh)*scale+0.5))
	if luma {
		if y, ok := img.(*image.YCbCr); ok {
			return planes{dw, dh, [][]float32{areaAverage(sw, sh, dw, dh, func(row int, out []float32) {
				o := y.YOffset(b.Min.X, b.Min.Y+row)
				for x, v := range y.Y[o : o+sw] {
					out[x] = float32(v)
				}
			})}}
		}
		if g, ok := img.(*image.Gray); ok {
			return planes{dw, dh, [][]float32{areaAverage(sw, sh, dw, dh, func(row int, out []float32) {
				o := g.PixOffset(b.Min.X, b.Min.Y+row)
				for x, v := range g.Pix[o : o+sw] {
					out[x] = float32(v)
				}
			})}}
		}
	}
	// One pass per channel keeps this simple; rows are converted once and cached.
	rgb := make([][3]float32, sw)
	cached := -1
	at := pixelReader(img)
	channel := func(c int) func(int, []float32) {
		return func(row int, out []float32) {
			if cached != row {
				for x := 0; x < sw; x++ {
					rgb[x] = at(b.Min.X+x, b.Min.Y+row)
				}
				cached = row
			}
			if c < 0 {
				for x := range out {
					out[x] = 0.299*rgb[x][0] + 0.587*rgb[x][1] + 0.114*rgb[x][2]
				}
				return
			}
			for x := range out {
				out[x] = rgb[x][c]
			}
		}
	}
	if luma {
		return planes{dw, dh, [][]float32{areaAverage(sw, sh, dw, dh, channel(-1))}}
	}
	return planes{dw, dh, [][]float32{
		areaAverage(sw, sh, dw, dh, channel(0)),
		areaAverage(sw, sh, dw, dh, channel(1)),
		areaAverage(sw, sh, dw, dh, channel(2)),
	}}
}

func pixelReader(img image.Image) func(x, y int) [3]float32 {
	switch m := img.(type) {
	case *image.YCbCr:
		return func(x, y int) [3]float32 {
			c := m.YCbCrAt(x, y)
			r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
			return [3]float32{float32(r), float32(g), float32(b)}
		}
	case *image.RGBA:
		return func(x, y int) [3]float32 {
			i := m.PixOffset(x, y)
			return over(m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3], true)
		}
	case *image.NRGBA:
		return func(x, y int) [3]float32 {
			i := m.PixOffset(x, y)
			return over(m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3], false)
		}
	}
	return func(x, y int) [3]float32 {
		r, g, b, a := img.At(x, y).RGBA()
		return over(uint8(r>>8), uint8(g>>8), uint8(b>>8), uint8(a>>8), true)
	}
}

// over places a pixel on white, so see-through pictures read as they would on a page.
func over(r, g, b, a uint8, premultiplied bool) [3]float32 {
	if a == 255 {
		return [3]float32{float32(r), float32(g), float32(b)}
	}
	k := float32(a) / 255
	bg := 255 * (1 - k)
	if premultiplied {
		k = 1
	}
	return [3]float32{float32(r)*k + bg, float32(g)*k + bg, float32(b)*k + bg}
}

func areaAverage(sw, sh, dw, dh int, row func(int, []float32)) []float32 {
	out := make([]float32, dw*dh)
	src := make([]float32, sw)
	if sw == dw && sh == dh {
		for y := 0; y < sh; y++ {
			row(y, src)
			copy(out[y*dw:], src)
		}
		return out
	}
	type span struct {
		a, b   int32
		wa, wb float32 // weights of the first and last source pixel; the rest count fully
	}
	spans := make([]span, dw)
	fx := float64(sw) / float64(dw)
	for x := range spans {
		lo, hi := float64(x)*fx, math.Min(float64(x+1)*fx, float64(sw))
		a, b := int(lo), int(math.Ceil(hi))-1
		b = min(max(b, a), sw-1)
		sp := span{int32(a), int32(b), float32(float64(a+1) - lo), float32(hi - float64(b))}
		if a == b {
			sp.wa, sp.wb = float32(hi-lo), 0
		}
		spans[x] = sp
	}
	line := make([]float32, dw)
	fy := float64(sh) / float64(dh)
	norm := float32(1 / (fx * fy))
	for y := 0; y < sh; y++ {
		row(y, src)
		for x, sp := range spans {
			v := src[sp.a] * sp.wa
			if sp.b > sp.a {
				for _, s := range src[sp.a+1 : sp.b] {
					v += s
				}
				v += src[sp.b] * sp.wb
			}
			line[x] = v
		}
		lo, hi := float64(y), float64(y+1)
		for d := int(lo / fy); d < dh && float64(d)*fy < hi; d++ {
			w := float32(math.Min(hi, float64(d+1)*fy)-math.Max(lo, float64(d)*fy)) * norm
			if w <= 0 {
				continue
			}
			o := out[d*dw : (d+1)*dw]
			for x, v := range line {
				o[x] += v * w
			}
		}
	}
	return out
}

func clamp8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// renderJPEG shrinks a picture, turns it upright and encodes it for the page.
func renderJPEG(img image.Image, orient, long, quality int) ([]byte, error) {
	p := shrink(img, long, false)
	w, h := p.w, p.h
	ow, oh := w, h
	if orient >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			var sx, sy int
			switch orient {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			i, o := sy*w+sx, out.PixOffset(x, y)
			out.Pix[o] = clamp8(p.p[0][i])
			out.Pix[o+1] = clamp8(p.p[1][i])
			out.Pix[o+2] = clamp8(p.p[2][i])
			out.Pix[o+3] = 255
		}
	}
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: quality})
	return buf.Bytes(), err
}

func canView(name string) bool { return viewable[strings.ToLower(extOf(name))] }
