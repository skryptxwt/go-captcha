package tests

import (
	"image"
	"path/filepath"
	"testing"

	"github.com/feerichnii/go-captcha/v2/base/option"
	"github.com/feerichnii/go-captcha/v2/slide"
)

func TestSlideTileCaptcha(t *testing.T) {
	bg, err := loadPng("../resources/backgrounds/bg_picnic.png")
	if err != nil {
		t.Fatal(err)
	}
	builder := slide.NewBuilder()
	builder.SetResources(slide.WithBackgrounds([]image.Image{bg}))
	if fixturesAvailable() {
		builder.SetResources(slide.WithGraphImages(getSlideTileGraphArr(t)))
	}
	data, err := builder.Make().Generate()
	if err != nil {
		t.Fatal(err)
	}
	if data.GetData() == nil || data.GetPublicData() == nil {
		t.Fatal("missing slide metadata")
	}
	dir := t.TempDir()
	if err := data.GetMasterImage().SaveToFile(filepath.Join(dir, "master.jpg"), option.QualityNone); err != nil {
		t.Fatal(err)
	}
	if err := data.GetTileImage().SaveToFile(filepath.Join(dir, "thumb.png")); err != nil {
		t.Fatal(err)
	}
}

func getSlideTileGraphArr(t *testing.T) []*slide.GraphImage {
	tileImage1, err := loadPng("../.cache/tile-1.png")
	if err != nil {
		t.Fatal(err)
	}

	tileShadowImage1, err := loadPng("../.cache/tile-shadow-1.png")
	if err != nil {
		t.Fatal(err)
	}
	tileMaskImage1, err := loadPng("../.cache/tile-mask-1.png")
	if err != nil {
		t.Fatal(err)
	}

	tileImage2, err := loadPng("../.cache/tile-2.png")
	if err != nil {
		t.Fatal(err)
	}

	tileShadowImage2, err := loadPng("../.cache/tile-shadow-2.png")
	if err != nil {
		t.Fatal(err)
	}

	tileMaskImage2, err := loadPng("../.cache/tile-mask-2.png")
	if err != nil {
		t.Fatal(err)
	}

	return []*slide.GraphImage{
		{
			OverlayImage: tileImage1,
			ShadowImage:  tileShadowImage1,
			MaskImage:    tileMaskImage1,
		},
		{
			OverlayImage: tileImage2,
			ShadowImage:  tileShadowImage2,
			MaskImage:    tileMaskImage2,
		},
	}
}
