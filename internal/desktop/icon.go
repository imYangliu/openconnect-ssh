package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// A broken ring and a separate signal dot remain recognizable at 16 pixels.
func IconPNG(state string, size int) []byte {
	ink := color.NRGBA{123, 139, 158, 255}
	switch state {
	case "ready":
		ink = color.NRGBA{13, 178, 126, 255}
	case "failed", "login_required":
		ink = color.NRGBA{233, 68, 82, 255}
	case "offline", "connecting", "reconnecting", "disconnecting":
		ink = color.NRGBA{242, 158, 22, 255}
	}
	out := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var hits int
			for i := 0; i < 4; i++ {
				for j := 0; j < 4; j++ {
					a := (float64(x)+(float64(i)+0.5)/4)/float64(size) - 0.5
					b := (float64(y)+(float64(j)+0.5)/4)/float64(size) - 0.5
					r := math.Hypot(a, b)
					angle := math.Atan2(b, a)
					ring := r > 0.25 && r < 0.46 && math.Abs(angle+math.Pi/4) > 0.52
					dot := math.Hypot(a-0.265, b+0.265) < 0.125
					if ring || dot {
						hits++
					}
				}
			}
			pixel := ink
			pixel.A = uint8(hits * 255 / 16)
			out.SetNRGBA(x, y, pixel)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, out)
	return b.Bytes()
}
