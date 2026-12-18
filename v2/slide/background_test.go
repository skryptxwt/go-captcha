package slide

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/feerichnii/go-captcha/v2/base/option"
)

func TestPreparedBackgrounds(t *testing.T) {
	for _, sz := range []image.Point{{360, 210}, {100, 200}, {31, 12}, {300, 220}, {720, 480}} {
		src := solid(sz.X, sz.Y, color.NRGBA{R: 230, G: 220, B: 210, A: 255})
		gen, err := NewWithBackgrounds([]image.Image{src}, WithGenGraphNumber(2))
		if err != nil {
			t.Fatal(err)
		}
		data, err := gen.Generate()
		if err != nil {
			t.Fatal(err)
		}
		master := data.GetMasterImage().Get()
		if master.Bounds() != image.Rect(0, 0, 300, 220) {
			t.Fatal(master.Bounds())
		}
		for x := 0; x < 300; x++ {
			r, _, _, alpha := master.At(x, 219).RGBA()
			if r == 0 || alpha != 65535 {
				t.Fatalf("unfilled bottom at %d for %v", x, sz)
			}
		}
		tile := data.GetTileImage().Get()
		_, _, _, edge := tile.At(0, 0).RGBA()
		_, _, _, center := tile.At(tile.Bounds().Dx()/2, tile.Bounds().Dy()/2).RGBA()
		if edge != 0 || center == 0 {
			t.Fatal("invalid built-in mask")
		}
	}
}

func TestDecodeBackgrounds(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, texturedBG(360, 210)); err != nil {
		t.Fatal(err)
	}
	raw := base64.StdEncoding.EncodeToString(buf.Bytes())
	imgs, err := DecodeBackgrounds([]string{raw, "data:image/png;base64," + raw})
	if err != nil || len(imgs) != 2 {
		t.Fatal(err)
	}
	for _, bad := range [][]string{nil, {""}, {raw, "corrupt"}, {"data:text/plain,abc"}} {
		if _, err = DecodeBackgrounds(bad); err == nil {
			t.Fatal("accepted invalid data")
		}
	}
	if _, err = NewWithBackgrounds([]image.Image{nil}); err == nil {
		t.Fatal("nil image accepted")
	}
	if _, err = NewWithBackgrounds(imgs, WithImageSize(option.Size{Width: 3, Height: 4})); err == nil {
		t.Fatal("invalid canvas")
	}
}
