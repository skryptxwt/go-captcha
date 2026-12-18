package tests

import (
	"image"
	"os"

	"github.com/feerichnii/go-captcha/v2/base/codec"
)

// Optional custom tile resources override the built-in graph.
func fixturesAvailable() bool {
	_, err := os.Stat("../.cache/tile-1.png")
	return err == nil
}

func loadPng(p string) (image.Image, error) {
	imgBytes, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return codec.DecodeByteToPng(imgBytes)
}
