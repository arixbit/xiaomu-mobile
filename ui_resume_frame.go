package main

import (
	"bytes"
	"context"
	"image/jpeg"
	"runtime"
	"time"

	"github.com/egoist/mygo"
)

func prepareResumeFrame() {
	if runtime.GOOS != "ios" || !mygo.Native("playbackcontrols").Available() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	_ = mygo.Native("playbackcontrols").Call(ctx, "prepareResumeFrame", nil, nil)
}

func captureResumeFrame(width, height int) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	var frame []byte
	if err := mygo.Native("playbackcontrols").Call(ctx, "resumeFrame", map[string]int{
		"width": width, "height": height,
	}, &frame); err != nil || len(frame) == 0 || len(frame) > 128<<10 {
		return nil
	}
	image, err := jpeg.Decode(bytes.NewReader(frame))
	if err != nil {
		return nil
	}
	// Keep the previous image when the player returned a blank frame.
	bounds := image.Bounds()
	for row := 1; row < 8; row++ {
		for col := 1; col < 8; col++ {
			r, g, b, _ := image.At(bounds.Min.X+col*bounds.Dx()/8, bounds.Min.Y+row*bounds.Dy()/8).RGBA()
			if max(r, g, b) > 24*257 {
				return frame
			}
		}
	}
	return nil
}
