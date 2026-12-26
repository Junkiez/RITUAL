package host

import (
	"encoding/binary"
	"image"
	"math"
)

// present gives the pixels of a vision to Options.Behold. The program keeps them as floats,
// row by row, four for each pixel.
func (p *Program) present(list uint32, wide int) error {
	if p.behold == nil || wide <= 0 {
		return nil
	}
	if err := p.look("float4[]"); err != nil {
		return err
	}
	n, from := int(p.u32(list)), p.memory()[p.u32(list+8):]
	picture := image.NewRGBA(image.Rect(0, 0, wide, n/wide))
	for i := range picture.Pix {
		if i%4 == 3 {
			picture.Pix[i] = 255
			continue
		}
		x := math.Float32frombits(binary.LittleEndian.Uint32(from[4*i:]))
		if x > 0 { // not NaN either
			picture.Pix[i] = uint8(math.RoundToEven(float64(min(x, 1)) * 255))
		}
	}
	p.behold(picture)
	return nil
}
