package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strconv"

	"f2f"
)

// handleIcon serves the f2f mark for the page title, the favicon, and the
// pictures in the introductions. The bytes are docs/f2f_alt.png compiled into
// the client. A theme stylesheet can recolor the page, not this file.
func (c *Client) handleIcon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	body := guides.IconPNG()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}

// scaleIcon averages source pixels into an edge-by-edge square.
// The notification icon is much smaller than docs/f2f_alt.png, and a box
// filter keeps the mark readable at 16 px.
func scaleIcon(src image.Image, edge int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, edge, edge))
	if sw < 1 || sh < 1 || edge < 1 {
		return dst
	}
	for y := 0; y < edge; y++ {
		y0 := y * sh / edge
		y1 := (y + 1) * sh / edge
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < edge; x++ {
			x0 := x * sw / edge
			x1 := (x + 1) * sw / edge
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for yy := y0; yy < y1 && yy < sh; yy++ {
				for xx := x0; xx < x1 && xx < sw; xx++ {
					cr, cg, cb, ca := src.At(b.Min.X+xx, b.Min.Y+yy).RGBA()
					r += uint64(cr)
					g += uint64(cg)
					bl += uint64(cb)
					a += uint64(ca)
					n++
				}
			}
			if n == 0 {
				continue
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8((r / n) >> 8),
				G: uint8((g / n) >> 8),
				B: uint8((bl / n) >> 8),
				A: uint8((a / n) >> 8),
			})
		}
	}
	return dst
}

// iconPNGSize returns a square PNG of the mark at edge pixels.
// A decode or encode failure keeps the original bytes so the icon is still set.
func iconPNGSize(pngBytes []byte, edge int) []byte {
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return pngBytes
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, scaleIcon(src, edge)); err != nil {
		return pngBytes
	}
	return buf.Bytes()
}

// iconICO packs 16, 32, 48, and 256 pixel copies of the mark into one icon.
// Windows LoadImage asks for an icon file. A bare PNG is refused there,
// while macOS accepts the PNG directly.
func iconICO(pngBytes []byte) []byte {
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil
	}
	edges := []int{16, 32, 48, 256}
	images := make([][]byte, 0, len(edges))
	for _, edge := range edges {
		var buf bytes.Buffer
		if err := png.Encode(&buf, scaleIcon(src, edge)); err != nil {
			return nil
		}
		images = append(images, buf.Bytes())
	}
	return packICO(edges, images)
}

// packICO writes a Vista-style icon whose images are PNG payloads.
// A width or height of 0 means 256, which is the largest size the directory stores.
func packICO(edges []int, images [][]byte) []byte {
	count := len(images)
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))
	_ = binary.Write(&out, binary.LittleEndian, uint16(count))
	offset := 6 + 16*count
	for i, img := range images {
		edge := edges[i]
		side := byte(edge)
		if edge >= 256 {
			side = 0
		}
		out.WriteByte(side)
		out.WriteByte(side)
		out.WriteByte(0)
		out.WriteByte(0)
		_ = binary.Write(&out, binary.LittleEndian, uint16(1))
		_ = binary.Write(&out, binary.LittleEndian, uint16(32))
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(img)))
		_ = binary.Write(&out, binary.LittleEndian, uint32(offset))
		offset += len(img)
	}
	for _, img := range images {
		out.Write(img)
	}
	return out.Bytes()
}
