package host

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"

	"github.com/tetratelabs/wazero/api"
)

// picture makes a vision of an image.
func (l *lowerer) picture(from image.Image, fields [][2]string) (uint64, error) {
	size := from.Bounds().Size()
	list, err := l.alloc(12)
	if err != nil {
		return 0, err
	}
	data, err := l.alloc(16 * size.X * size.Y)
	if err != nil {
		return 0, err
	}
	ptr, err := l.alloc(8 * len(fields))
	if err != nil {
		return 0, err
	}
	for i, x := range []uint32{uint32(size.X * size.Y), uint32(size.X * size.Y), data} {
		l.p.setU32(list+4*uint32(i), x)
	}
	for i, x := range []uint64{api.EncodeF64(float64(size.X)), api.EncodeF64(float64(size.Y)), uint64(list)} {
		l.p.write(ptr+8*uint32(i), x, fields[i][1])
	}
	to := l.p.memory()[data:]
	for y := range size.Y {
		for x := range size.X {
			c := color.NRGBAModel.Convert(from.At(from.Bounds().Min.X+x, from.Bounds().Min.Y+y)).(color.NRGBA)
			for i, v := range [4]uint8{c.R, c.G, c.B, c.A} {
				binary.LittleEndian.PutUint32(to[16*(y*size.X+x)+4*i:], math.Float32bits(float32(v)/255))
			}
		}
	}
	return uint64(ptr), nil
}

// Picture makes an image of a vision that a program gave.
func Picture(vision any) (*image.NRGBA, error) {
	var v struct {
		Wide, High int
		Pixels     [][]float32
	}
	if err := Convert(vision, &v); err != nil {
		return nil, err
	}
	if v.Wide < 0 || v.High < 0 || len(v.Pixels) != v.Wide*v.High {
		return nil, errors.New("this vision has another number of pixels than its size says")
	}
	out := image.NewNRGBA(image.Rect(0, 0, v.Wide, v.High))
	for i, p := range v.Pixels {
		for j, x := range p {
			if x > 0 { // not NaN either
				out.Pix[4*i+j] = uint8(math.RoundToEven(float64(min(x, 1)) * 255))
			}
		}
	}
	return out, nil
}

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
