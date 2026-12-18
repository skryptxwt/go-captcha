package antibot

import (
	"context"
	"encoding/json"
	"fmt"
	"image"

	"github.com/feerichnii/go-captcha/v2/slide"
)

// SlideService combines image generation and Layer verification. Construct once
// per configuration, then share it among handlers. The caller owns the store.
type SlideService struct {
	*Layer
	puzzle slide.Captcha
}

// NewSlideService requires explicit storage. Pass NewMemoryStore only for a
// single-process deployment. Keep the background images immutable after startup.
func NewSlideService(store GeometryStore, cfg Config, backgrounds []image.Image, opts ...slide.Option) (*SlideService, error) {
	if missingClient(store) {
		return nil, fmt.Errorf("%w: slide service requires explicit storage", ErrStore)
	}
	layer, err := New(store, cfg)
	if err != nil {
		return nil, err
	}
	puzzle, err := slide.NewWithBackgrounds(backgrounds, opts...)
	if err != nil {
		return nil, err
	}
	return &SlideService{Layer: layer, puzzle: puzzle}, nil
}

// SlideChallenge contains only public data. Master and Tile are data URLs.
type SlideChallenge struct {
	*IssueResponse
	Master string             `json:"master"`
	Tile   string             `json:"tile"`
	Public *slide.PublicBlock `json:"public"`
	Width  int                `json:"width"`
	Height int                `json:"height"`
}

// Issue generates the answer internally. Only pass trusted session and IP data
// in req.ClientKey and req.Signals. Do not bind an HTTP body directly to req.
func (s *SlideService) Issue(ctx context.Context, req IssueRequest) (*SlideChallenge, error) {
	if err := s.PreflightIssue(ctx, req.ClientKey, req.Signals); err != nil {
		return nil, err
	}
	data, err := s.puzzle.Generate()
	if err != nil {
		return nil, err
	}
	master, err := data.GetMasterImage().ToBase64()
	if err != nil {
		return nil, err
	}
	tile, err := data.GetTileImage().ToBase64()
	if err != nil {
		return nil, err
	}
	req.Kind, req.PreferInvisible = KindSlide, false
	req.Answer, err = json.Marshal(data.GetData())
	if err != nil {
		return nil, err
	}
	issued, err := s.Layer.Issue(ctx, req)
	if err != nil {
		return nil, err
	}
	size := s.puzzle.GetOptions().GetImageSize()
	return &SlideChallenge{IssueResponse: issued, Master: master, Tile: tile, Public: data.GetPublicData(), Width: size.Width, Height: size.Height}, nil
}

// completedDrag excludes cancelled or out-of-order interactions in strict mode.
func completedDrag(events []string) bool {
	down, moved := false, false
	for i, e := range events {
		switch e {
		case "pointerdown", "mousedown", "touchstart":
			down = true
		case "pointermove", "mousemove", "touchmove":
			moved = down
		case "pointercancel", "touchcancel":
			return false
		case "pointerup", "mouseup", "touchend":
			return moved && i == len(events)-1
		}
	}
	return false
}
