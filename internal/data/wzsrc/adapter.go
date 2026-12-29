package wzsrc

import (
	"bytes"
	"fmt"
	"math"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/wz"
)

// ConvertImage converts a parsed *wz.Image into a *data.Node tree with exact
// structural, type, ordering, and value parity with the JSON provider
// (data.Provider + Voyage-Wz-Extractor/wz-extract.mjs).
//
// relPath is the image's slash-separated path relative to the WZ archive root
// (e.g. "EmotionEffect.img" or "Map/Map1/100000000.img") used to populate
// Canvas.Path and Sound.Path metadata identically to wz-extract.mjs.
// If relPath is empty, img.Name is used.
func ConvertImage(img *wz.Image, relPath string) (*data.Node, error) {
	if img == nil {
		return nil, fmt.Errorf("wzsrc: nil wz.Image")
	}
	if relPath == "" {
		relPath = img.Name
	}
	var buf bytes.Buffer
	buf.Grow(256)
	encodePropertyChildren(&buf, img.Children, relPath, "", nil)
	return data.Parse(buf.Bytes(), img.Name)
}

// encodePropertyChildren writes a JSON object for a WZ Property or Canvas
// child list while preserving WZ child order and matching wz-extract.mjs
// duplicate-key semantics (last value wins, kept at first occurrence order).
func encodePropertyChildren(buf *bytes.Buffer, children []*wz.Node, relBase, prefix string, canvas *wz.Canvas) {
	buf.WriteByte('{')
	first := true

	writeSep := func() {
		if !first {
			buf.WriteByte(',')
		}
		first = false
	}

	if len(children) > 0 {
		// Detect duplicate child names (rare in WZ, but JS object assignment
		// overwrites earlier duplicates while keeping first-seen order).
		lastIdx := findLastIndices(children)
		var emitted map[string]struct{}
		if lastIdx != nil {
			emitted = make(map[string]struct{}, len(lastIdx))
		}
		for i, c := range children {
			if lastIdx != nil {
				if _, done := emitted[c.Name]; done {
					continue
				}
				emitted[c.Name] = struct{}{}
				c = children[lastIdx[c.Name]]
			} else if i < 0 {
				continue
			}
			// If this is a Canvas node, wz-extract.mjs overwrites _w/_h/_canvas
			// after parsing children.
			if canvas != nil && (c.Name == "_w" || c.Name == "_h" || c.Name == "_canvas") {
				continue
			}
			writeSep()
			writeJSONString(buf, c.Name)
			buf.WriteByte(':')
			sub := c.Name
			if prefix != "" {
				sub = prefix + "/" + c.Name
			}
			encodeNode(buf, c, relBase, sub)
		}
	}

	if canvas != nil {
		writeSep()
		buf.WriteString(`"_w":`)
		var numBuf [32]byte
		buf.Write(strconv.AppendInt(numBuf[:0], int64(canvas.Width), 10))
		buf.WriteString(`,"_h":`)
		buf.Write(strconv.AppendInt(numBuf[:0], int64(canvas.Height), 10))
		buf.WriteString(`,"_canvas":`)
		writeJSONString(buf, relBase+"/"+prefix+".png")
	}

	buf.WriteByte('}')
}

// findLastIndices returns a map of child name -> last index if children
// contains any duplicate names, or nil if all names are unique.
func findLastIndices(children []*wz.Node) map[string]int {
	if len(children) <= 1 {
		return nil
	}
	if len(children) <= 12 {
		hasDup := false
		for i := 0; i < len(children) && !hasDup; i++ {
			for j := i + 1; j < len(children); j++ {
				if children[i].Name == children[j].Name {
					hasDup = true
					break
				}
			}
		}
		if !hasDup {
			return nil
		}
	}
	m := make(map[string]int, len(children))
	hasDup := false
	for i, c := range children {
		if _, exists := m[c.Name]; exists {
			hasDup = true
		}
		m[c.Name] = i
	}
	if !hasDup {
		return nil
	}
	return m
}

func encodeNode(buf *bytes.Buffer, n *wz.Node, relBase, subPath string) {
	var numBuf [64]byte
	switch n.Kind {
	case wz.KindNull:
		buf.WriteString("null")
	case wz.KindInt16:
		buf.Write(strconv.AppendInt(numBuf[:0], int64(n.Int16), 10))
	case wz.KindInt32:
		buf.Write(strconv.AppendInt(numBuf[:0], int64(n.Int32), 10))
	case wz.KindInt64:
		buf.Write(strconv.AppendInt(numBuf[:0], n.Int64, 10))
	case wz.KindFloat32:
		writeJSONFloat(buf, float64(n.Float32))
	case wz.KindFloat64:
		writeJSONFloat(buf, n.Float64)
	case wz.KindString:
		writeJSONString(buf, n.Str)
	case wz.KindProperty:
		encodePropertyChildren(buf, n.Children, relBase, subPath, nil)
	case wz.KindVector:
		buf.WriteByte('[')
		buf.Write(strconv.AppendInt(numBuf[:0], int64(n.Vec.X), 10))
		buf.WriteByte(',')
		buf.Write(strconv.AppendInt(numBuf[:0], int64(n.Vec.Y), 10))
		buf.WriteByte(']')
	case wz.KindConvex:
		buf.WriteByte('[')
		for i, ch := range n.Children {
			if i > 0 {
				buf.WriteByte(',')
			}
			childPath := subPath + "/" + strconv.Itoa(i)
			encodeNode(buf, ch, relBase, childPath)
		}
		buf.WriteByte(']')
	case wz.KindUOL:
		buf.WriteString(`{"_uol":`)
		writeJSONString(buf, n.Str)
		buf.WriteByte('}')
	case wz.KindCanvas:
		encodePropertyChildren(buf, n.Children, relBase, subPath, n.Canvas)
	case wz.KindSound:
		ext := ".mp3"
		if n.Sound != nil && !n.Sound.IsMP3() {
			ext = ".wav"
		}
		var ms int32
		if n.Sound != nil {
			ms = n.Sound.DurationMs
		}
		buf.WriteString(`{"_sound":`)
		writeJSONString(buf, relBase+"/"+subPath+ext)
		buf.WriteString(`,"_ms":`)
		buf.Write(strconv.AppendInt(numBuf[:0], int64(ms), 10))
		buf.WriteByte('}')
	default:
		buf.WriteString("null")
	}
}

// writeJSONFloat formats f identically to ECMAScript JSON.stringify:
//   - NaN / ±Inf -> null
//   - -0 / +0 -> 0
//   - 1e-6 <= |f| < 1e21 -> decimal without trailing ".0"
//   - otherwise -> scientific notation
func writeJSONFloat(buf *bytes.Buffer, f float64) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		buf.WriteString("null")
		return
	}
	if f == 0 {
		buf.WriteByte('0')
		return
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs < 1e-6 || abs >= 1e21 {
		fmtByte = 'e'
	}
	var numBuf [64]byte
	buf.Write(strconv.AppendFloat(numBuf[:0], f, fmtByte, -1, 64))
}

func writeJSONString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x20 && b != '"' && b != '\\' {
			continue
		}
		if start < i {
			buf.WriteString(s[start:i])
		}
		switch b {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			const hexDigits = "0123456789abcdef"
			buf.WriteString(`\u00`)
			buf.WriteByte(hexDigits[b>>4])
			buf.WriteByte(hexDigits[b&0x0f])
		}
		start = i + 1
	}
	if start < len(s) {
		buf.WriteString(s[start:])
	}
	buf.WriteByte('"')
}
