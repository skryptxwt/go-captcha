package slide

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"golang.org/x/image/draw"
)

// DecodeBackgrounds accepts raw base64 or data URLs for PNG and JPEG images.
// Decode once at startup. No network fetches or filesystem access.
func DecodeBackgrounds(data []string) ([]image.Image, error) {
	if len(data) == 0 {
		return nil, EmptyBackgroundImageErr
	}
	images := make([]image.Image, 0, len(data))
	for i, s := range data {
		if strings.HasPrefix(s, "data:") {
			header, payload, ok := strings.Cut(s, ",")
			if !ok || !strings.HasSuffix(header, ";base64") {
				return nil, fmt.Errorf("slide: invalid data URL at %d", i)
			}
			s = payload
		}
		if len(s) > 16<<20 {
			return nil, fmt.Errorf("slide: background %d too large", i)
		}
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("slide: background %d: %w", i, err)
		}
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || (kind != "jpeg" && kind != "png") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16_000_000/cfg.Height {
			return nil, fmt.Errorf("slide: invalid or oversized background %d", i)
		}
		img, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("slide: background %d: %w", i, err)
		}
		images = append(images, img)
	}
	return images, nil
}

// fitBackground keeps the original texture-selection area for large images.
// If one side is short, crop to the canvas aspect ratio and scale only once.
func fitBackground(src image.Image, w, h int) image.Image {
	if src == nil || src.Bounds().Empty() || w <= 0 || h <= 0 {
		return nil
	}
	b := src.Bounds()
	if b.Dx() >= w && b.Dy() >= h {
		return src
	}
	if b.Dx()*h > b.Dy()*w {
		dx := (b.Dy()*w + h - 1) / h
		b.Min.X += (b.Dx() - dx) / 2
		b.Max.X = b.Min.X + dx
	} else {
		dy := (b.Dx()*h + w - 1) / w
		b.Min.Y += (b.Dy() - dy) / 2
		b.Max.Y = b.Min.Y + dy
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

// Pre-render an original jigsaw silhouette at 3x resolution for smooth edges.
// All slots share the same mask. Callers can still supply WithGraphImages.
var builtinGraph = makeGraph()

func makeGraph() *GraphImage {
	const side = 192
	bounds := image.Rect(0, 0, side, side)
	mask := image.NewAlpha(bounds)
	shadow, edge := image.NewNRGBA(bounds), image.NewNRGBA(bounds)
	inside := func(x, y int) bool {
		circle := func(cx, cy int) bool { return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= 25*25 }
		body := x >= 10 && x < 150 && y >= 42 && y < 182
		return (body || circle(80, 30) || circle(162, 112)) && !circle(22, 112) && !circle(80, 170)
	}
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			if !inside(x, y) {
				continue
			}
			mask.SetAlpha(x, y, color.Alpha{A: 255})
			shadow.SetNRGBA(x, y, color.NRGBA{A: 120})
			if !inside(x-4, y) || !inside(x+4, y) || !inside(x, y-4) || !inside(x, y+4) {
				edge.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 235})
				shadow.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 174})
			}
		}
	}
	return &GraphImage{MaskImage: mask, ShadowImage: shadow, OverlayImage: edge}
}
