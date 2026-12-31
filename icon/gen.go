//go:build ignore

// Gen draws the app's icon, a key with the USB trident on it: the key for
// the keyboard and the machine, the trident for the drives.
//
//	go run icon/gen.go
//
// It writes icon.png, one large image, and icon.ico for Windows, whose
// small sizes are drawn on their own so that the trident stays sharp.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/image/vector"
)

var (
	navy  = color.NRGBA{0x1d, 0x2c, 0x40, 0xff}
	skirt = color.NRGBA{0xa9, 0xbc, 0xcb, 0xff}
	white = color.NRGBA{0xff, 0xff, 0xff, 0xff}
)

// path is drawn in units of the icon's width.
type path func(r *vector.Rasterizer, k float32)

// box has corners of radius q.
func box(x0, y0, x1, y1, q float32) path {
	return func(r *vector.Rasterizer, k float32) {
		x0, y0, x1, y1, q := x0*k, y0*k, x1*k, y1*k, q*k
		c := q * (1 - 0.5523)
		r.MoveTo(x0+q, y0)
		r.LineTo(x1-q, y0)
		r.CubeTo(x1-c, y0, x1, y0+c, x1, y0+q)
		r.LineTo(x1, y1-q)
		r.CubeTo(x1, y1-c, x1-c, y1, x1-q, y1)
		r.LineTo(x0+q, y1)
		r.CubeTo(x0+c, y1, x0, y1-c, x0, y1-q)
		r.LineTo(x0, y0+q)
		r.CubeTo(x0, y0+c, x0+c, y0, x0+q, y0)
		r.ClosePath()
	}
}

func shape(pts ...[2]float32) path {
	return func(r *vector.Rasterizer, k float32) {
		r.MoveTo(pts[0][0]*k, pts[0][1]*k)
		for _, p := range pts[1:] {
			r.LineTo(p[0]*k, p[1]*k)
		}
		r.ClosePath()
	}
}

func dot(x, y, rad float32) path { return box(x-rad, y-rad, x+rad, y+rad, rad) }

// line is w wide and has round ends.
func line(x0, y0, x1, y1, w float32) []path {
	l := float32(math.Hypot(float64(x1-x0), float64(y1-y0)))
	nx, ny := (y0-y1)/l*w/2, (x1-x0)/l*w/2
	return []path{shape([2]float32{x0 + nx, y0 + ny}, [2]float32{x1 + nx, y1 + ny}, [2]float32{x1 - nx, y1 - ny}, [2]float32{x0 - nx, y0 - ny}),
		dot(x0, y0, w/2), dot(x1, y1, w/2)}
}

// trident is the USB sign, upright, h high from y down, around x.
func trident(x, y, h, w float32) (ps []path) {
	px := func(v float32) float32 { return x + v*h }
	py := func(v float32) float32 { return y + v*h }
	const out, low = 0.29, 0.13 // of the branches, and of the round end
	ps = append(ps, shape([2]float32{px(0), py(0)}, [2]float32{px(0.13), py(0.21)}, [2]float32{px(-0.13), py(0.21)}))
	ps = append(ps, line(px(0), py(0.18), px(0), py(0.85), w)...)
	ps = append(ps, dot(px(0), py(1-low), low*h))
	ps = append(ps, line(px(-out), py(0.40), px(-out), py(0.54), w)...)
	ps = append(ps, line(px(-out), py(0.54), px(0), py(0.75), w)...)
	ps = append(ps, dot(px(-out), py(0.39), 0.095*h))
	ps = append(ps, line(px(out), py(0.32), px(out), py(0.45), w)...)
	ps = append(ps, line(px(out), py(0.45), px(0), py(0.66), w)...)
	ps = append(ps, box(px(out-0.09), py(0.19), px(out+0.09), py(0.37), 0.015*h))
	return ps
}

func draw(n int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	fill := func(c color.Color, ps ...path) {
		for _, p := range ps {
			r := vector.NewRasterizer(n, n)
			p(r, float32(n))
			r.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{})
		}
	}
	if n > 40 {
		fill(navy, box(0.03, 0.03, 0.97, 0.97, 0.21))
		fill(skirt, box(0.17, 0.17, 0.83, 0.85, 0.12))
		fill(white, box(0.215, 0.17, 0.785, 0.745, 0.10))
		fill(navy, trident(0.5, 0.225, 0.465, 0.036)...)
		return img
	}
	// Little is left of the tile, and the lines end between pixels.
	px := 1 / float32(n)
	mid, edge, foot, stem := float32(0.5), px, 2*px, 2*px
	switch {
	case n >= 32:
		edge, foot = 2*px, 3*px
	case n <= 20:
		mid, stem = 0.5-px/2, 1.15*px // one column of pixels
	}
	top := edge + px
	fill(navy, box(0, 0, 1, 1, 0.2))
	fill(skirt, box(edge, edge, 1-edge, 1-edge, 0.14))
	fill(white, box(edge, edge, 1-edge, 1-edge-foot, 0.13))
	fill(navy, trident(mid, top, 1-edge-foot-px-top, stem)...)
	return img
}

func main() {
	dir := "icon"
	encode := func(img image.Image) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			log.Fatal(err)
		}
		return b.Bytes()
	}
	if err := os.WriteFile(filepath.Join(dir, "icon.png"), encode(draw(1024)), 0o644); err != nil {
		log.Fatal(err)
	}
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	var head, body bytes.Buffer
	binary.Write(&head, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
	for _, n := range sizes {
		p := encode(draw(n))
		head.Write([]byte{byte(n), byte(n), 0, 0}) // 256 is 0
		binary.Write(&head, binary.LittleEndian, []uint16{1, 32})
		binary.Write(&head, binary.LittleEndian, []uint32{uint32(len(p)), uint32(6 + 16*len(sizes) + body.Len())})
		body.Write(p)
	}
	if err := os.WriteFile(filepath.Join(dir, "icon.ico"), append(head.Bytes(), body.Bytes()...), 0o644); err != nil {
		log.Fatal(err)
	}
}
