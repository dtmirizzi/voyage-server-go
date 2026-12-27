package wz

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
)

// MapleStory WZ canvas pixel formats (combined fmt1 + fmt2).
// Matches decodePixels and BPP in wz-extract.mjs lines 109-140.
const (
	FormatBGRA4444    int32 = 1    // 16-bit BGRA4444 (2 bytes/px)
	FormatBGRA8888    int32 = 2    // 32-bit BGRA8888 (4 bytes/px)
	FormatDXT3Gray    int32 = 3    // DXT3 grayscale variant (1 byte/px, decoded as DXT3)
	FormatRGB565      int32 = 513  // 16-bit RGB565 (2 bytes/px)
	FormatRGB565Block int32 = 517  // 16-bit RGB565, 1 value per 16x16 block
	FormatDXT3        int32 = 1026 // DXT3 compressed RGBA (16 bytes per 4x4 block)
	FormatDXT5        int32 = 2050 // DXT5 compressed RGBA (16 bytes per 4x4 block)
)

// expectedPixelBytes returns the minimum decompressed byte count for a canvas,
// matching Math.ceil(w * h * (BPP[fmt] ?? 4)) in wz-extract.mjs lines 140, 321.
func expectedPixelBytes(width, height, format int32) int {
	if width <= 0 || height <= 0 {
		return 0
	}
	n := int(width) * int(height)
	switch format {
	case FormatBGRA4444, FormatRGB565:
		return n * 2
	case FormatBGRA8888:
		return n * 4
	case FormatDXT3Gray, FormatDXT3, FormatDXT5:
		return n
	case FormatRGB565Block:
		return int(math.Ceil(float64(n) * (2.0 / 256.0)))
	default:
		return n * 4
	}
}

// InflateCanvas decompresses raw WZ canvas data into raw pixel bytes.
// Supports both standard zlib streams and listWz-style key-encrypted block streams.
// Ports inflateCanvas in wz-extract.mjs lines 371-386.
func InflateCanvas(data []byte, width, height, format int32) ([]byte, error) {
	if len(data) < 2 {
		return nil, fmt.Errorf("wz: canvas data too short (%d bytes)", len(data))
	}
	zData := data
	hdr := binary.BigEndian.Uint16(data[:2])
	// Standard zlib headers (CMF=0x78 with FCHECK-valid FLG).
	// Matches wz-extract.mjs line 374.
	if hdr != 0x789c && hdr != 0x78da && hdr != 0x7801 && hdr != 0x785e {
		// listWz-style encrypted blocks: [i32 len][len bytes XOR keyGMS]...
		// Matches wz-extract.mjs lines 375-383.
		var parts bytes.Buffer
		p := 0
		for p+4 <= len(data) {
			n := int(int32(binary.LittleEndian.Uint32(data[p : p+4])))
			p += 4
			if n <= 0 || p+n > len(data) {
				break
			}
			if n > len(keyGMS) {
				return nil, fmt.Errorf("wz: encrypted canvas block length %d exceeds key length %d", n, len(keyGMS))
			}
			blk := make([]byte, n)
			for i := 0; i < n; i++ {
				blk[i] = data[p+i] ^ keyGMS[i]
			}
			parts.Write(blk)
			p += n
		}
		zData = parts.Bytes()
	}

	zr, err := zlib.NewReader(bytes.NewReader(zData))
	if err != nil {
		return nil, fmt.Errorf("wz: zlib header: %w", err)
	}
	defer func() { _ = zr.Close() }()

	// Some WZ streams omit the trailing Adler-32 checksum; read all available bytes
	// cleanly just like zlib.inflateSync with Z_SYNC_FLUSH in wz-extract.mjs line 384.
	px, err := io.ReadAll(zr)
	expected := expectedPixelBytes(width, height, format)
	if err != nil && len(px) < expected {
		return nil, fmt.Errorf("wz: zlib inflate: %w", err)
	}
	if len(px) < expected {
		return nil, fmt.Errorf("wz: inflated canvas too short: got %d bytes, expected at least %d (fmt=%d, %dx%d)",
			len(px), expected, format, width, height)
	}
	return px, nil
}

// DeflateCanvas compresses raw pixel bytes into a standard zlib stream for WZ storage.
func DeflateCanvas(px []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.DefaultCompression)
	if err != nil {
		return nil, fmt.Errorf("wz: zlib writer: %w", err)
	}
	if _, err := zw.Write(px); err != nil {
		_ = zw.Close()
		return nil, fmt.Errorf("wz: zlib write: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("wz: zlib close: %w", err)
	}
	return buf.Bytes(), nil
}

// c5 expands a 5-bit color channel to 8 bits (wz-extract.mjs line 71).
func c5(v uint16) byte {
	return byte((v << 3) | (v >> 2))
}

// c6 expands a 6-bit color channel to 8 bits (wz-extract.mjs line 72).
func c6(v uint16) byte {
	return byte((v << 2) | (v >> 4))
}

// decodeRGB565 writes one RGB565 pixel as RGBA into out[o:o+4].
// Ports rgb565 in wz-extract.mjs lines 74-76.
func decodeRGB565(v uint16, out []byte, o int) {
	out[o] = c5((v >> 11) & 31)
	out[o+1] = c6((v >> 5) & 63)
	out[o+2] = c5(v & 31)
	out[o+3] = 255
}

// encodeRGB565 packs an 8-bit RGB triple into 16-bit RGB565.
func encodeRGB565(r, g, b byte) uint16 {
	return (uint16(r>>3) << 11) | (uint16(g>>2) << 5) | uint16(b>>3)
}

// decodeDXT decodes DXT3 (dxt5=false) or DXT5 (dxt5=true) block-compressed pixel data
// to straight-alpha RGBA (image.NRGBA). Ports decodeDXT in wz-extract.mjs lines 78-107.
func decodeDXT(w, h int, src []byte, dxt5 bool) (*image.NRGBA, error) {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	out := img.Pix
	var col [16]uint8
	var alpha [16]uint8
	var pal [16]byte
	p := 0

	for by := 0; by < h; by += 4 {
		for bx := 0; bx < w; bx += 4 {
			if p+16 > len(src) {
				return nil, fmt.Errorf("wz: truncated DXT block at offset %d (len %d)", p, len(src))
			}
			if dxt5 {
				a0, a1 := int(src[p]), int(src[p+1])
				var tbl [8]uint8
				tbl[0] = uint8(a0)
				tbl[1] = uint8(a1)
				if a0 > a1 {
					for i := 1; i < 7; i++ {
						tbl[i+1] = uint8(((7-i)*a0 + i*a1) / 7)
					}
				} else {
					for i := 1; i < 5; i++ {
						tbl[i+1] = uint8(((5-i)*a0 + i*a1) / 5)
					}
					tbl[6] = 0
					tbl[7] = 255
				}
				var bits uint64
				for i := 0; i < 6; i++ {
					bits |= uint64(src[p+2+i]) << uint(8*i)
				}
				for i := 0; i < 16; i++ {
					alpha[i] = tbl[(bits>>uint(3*i))&7]
				}
			} else {
				for i := 0; i < 8; i++ {
					b := src[p+i]
					alpha[i*2] = (b & 0x0f) * 17
					alpha[i*2+1] = (b >> 4) * 17
				}
			}
			p += 8

			v0 := binary.LittleEndian.Uint16(src[p : p+2])
			v1 := binary.LittleEndian.Uint16(src[p+2 : p+4])
			decodeRGB565(v0, pal[:], 0)
			decodeRGB565(v1, pal[:], 4)
			for c := 0; c < 3; c++ {
				pal[8+c] = byte((2*int(pal[c]) + int(pal[4+c])) / 3)
				pal[12+c] = byte((int(pal[c]) + 2*int(pal[4+c])) / 3)
			}
			idx := binary.LittleEndian.Uint32(src[p+4 : p+8])
			p += 8

			for i := 0; i < 16; i++ {
				col[i] = uint8((idx >> uint(2*i)) & 3)
			}
			for py := 0; py < 4; py++ {
				for px := 0; px < 4; px++ {
					x, y := bx+px, by+py
					if x >= w || y >= h {
						continue
					}
					o := (y*w + x) * 4
					i := py*4 + px
					c := int(col[i]) * 4
					out[o] = pal[c]
					out[o+1] = pal[c+1]
					out[o+2] = pal[c+2]
					out[o+3] = alpha[i]
				}
			}
		}
	}
	return img, nil
}

// DecodePixels decodes decompressed WZ canvas pixel data into a straight-alpha
// RGBA image (*image.NRGBA), matching PNG color type 6 and wz-extract.mjs lines 110-139.
func DecodePixels(width, height, format int32, px []byte) (*image.NRGBA, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("wz: invalid canvas dimensions %dx%d", width, height)
	}
	w, h := int(width), int(height)
	n := w * h

	switch format {
	case FormatBGRA4444: // 1: BGRA4444 (wz-extract.mjs lines 114-119)
		if len(px) < n*2 {
			return nil, fmt.Errorf("wz: BGRA4444 buffer too short (%d < %d)", len(px), n*2)
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		out := img.Pix
		for i := 0; i < n; i++ {
			lo, hi := px[i*2], px[i*2+1]
			out[i*4] = (hi & 15) * 17
			out[i*4+1] = (lo >> 4) * 17
			out[i*4+2] = (lo & 15) * 17
			out[i*4+3] = (hi >> 4) * 17
		}
		return img, nil

	case FormatBGRA8888: // 2: BGRA8888 (wz-extract.mjs lines 120-124)
		if len(px) < n*4 {
			return nil, fmt.Errorf("wz: BGRA8888 buffer too short (%d < %d)", len(px), n*4)
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		out := img.Pix
		for i := 0; i < n; i++ {
			out[i*4] = px[i*4+2]
			out[i*4+1] = px[i*4+1]
			out[i*4+2] = px[i*4]
			out[i*4+3] = px[i*4+3]
		}
		return img, nil

	case FormatDXT3Gray, FormatDXT3: // 3, 1026: DXT3 (wz-extract.mjs lines 125-126)
		return decodeDXT(w, h, px, false)

	case FormatDXT5: // 2050: DXT5 (wz-extract.mjs line 127)
		return decodeDXT(w, h, px, true)

	case FormatRGB565: // 513: RGB565 (wz-extract.mjs lines 128-130)
		if len(px) < n*2 {
			return nil, fmt.Errorf("wz: RGB565 buffer too short (%d < %d)", len(px), n*2)
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		out := img.Pix
		for i := 0; i < n; i++ {
			v := binary.LittleEndian.Uint16(px[i*2 : i*2+2])
			decodeRGB565(v, out, i*4)
		}
		return img, nil

	case FormatRGB565Block: // 517: RGB565, one value per 16x16 block (wz-extract.mjs lines 131-137)
		bw := (w + 15) / 16
		bh := (h + 15) / 16
		if len(px) < bw*bh*2 {
			return nil, fmt.Errorf("wz: RGB565Block buffer too short (%d < %d)", len(px), bw*bh*2)
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		out := img.Pix
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				b := ((y>>4)*bw + (x >> 4)) * 2
				v := binary.LittleEndian.Uint16(px[b : b+2])
				decodeRGB565(v, out, (y*w+x)*4)
			}
		}
		return img, nil

	default:
		return nil, fmt.Errorf("wz: unsupported canvas pixel format %d", format)
	}
}

// EncodePixels encodes a straight-alpha RGBA image (*image.NRGBA) into raw WZ
// pixel bytes for the requested format.
// Supports FormatBGRA4444 (1), FormatBGRA8888 (2), FormatRGB565 (513), and
// FormatRGB565Block (517).
func EncodePixels(img *image.NRGBA, format int32) ([]byte, error) {
	if img == nil {
		return nil, fmt.Errorf("wz: nil image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("wz: invalid image dimensions %dx%d", w, h)
	}

	switch format {
	case FormatBGRA4444: // 1
		out := make([]byte, w*h*2)
		i := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				o := img.PixOffset(x, y)
				r, g, bl, a := img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3]
				out[i*2] = ((g >> 4) << 4) | (bl >> 4)
				out[i*2+1] = ((a >> 4) << 4) | (r >> 4)
				i++
			}
		}
		return out, nil

	case FormatBGRA8888: // 2
		out := make([]byte, w*h*4)
		i := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				o := img.PixOffset(x, y)
				out[i*4] = img.Pix[o+2]   // B
				out[i*4+1] = img.Pix[o+1] // G
				out[i*4+2] = img.Pix[o]   // R
				out[i*4+3] = img.Pix[o+3] // A
				i++
			}
		}
		return out, nil

	case FormatRGB565: // 513
		out := make([]byte, w*h*2)
		i := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				o := img.PixOffset(x, y)
				v := encodeRGB565(img.Pix[o], img.Pix[o+1], img.Pix[o+2])
				binary.LittleEndian.PutUint16(out[i*2:i*2+2], v)
				i++
			}
		}
		return out, nil

	case FormatRGB565Block: // 517
		bw := (w + 15) / 16
		bh := (h + 15) / 16
		out := make([]byte, bw*bh*2)
		for by := 0; by < bh; by++ {
			for bx := 0; bx < bw; bx++ {
				sx := b.Min.X + bx*16
				sy := b.Min.Y + by*16
				o := img.PixOffset(sx, sy)
				v := encodeRGB565(img.Pix[o], img.Pix[o+1], img.Pix[o+2])
				idx := (by*bw + bx) * 2
				binary.LittleEndian.PutUint16(out[idx:idx+2], v)
			}
		}
		return out, nil

	default:
		return nil, fmt.Errorf("wz: unsupported canvas encode format %d", format)
	}
}

// ToNRGBA converts any image.Image into a tight *image.NRGBA with bounds (0,0)-(w,h).
func ToNRGBA(src image.Image) *image.NRGBA {
	if nrgba, ok := src.(*image.NRGBA); ok && nrgba.Bounds().Min == (image.Point{}) {
		return nrgba
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// EncodePNG encodes an image as a standard PNG byte slice using stdlib image/png.
// Equivalent to encodePNG in wz-extract.mjs lines 58-69.
func EncodePNG(img image.Image) ([]byte, error) {
	if img == nil {
		return nil, fmt.Errorf("wz: nil image")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("wz: encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}
