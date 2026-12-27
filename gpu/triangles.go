//go:build windows || !cgo

package gpu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/go-webgpu/webgpu/wgpu"
	"github.com/gogpu/gputypes"
)

// drawing is for a chant that looks at triangles, which are drawn first. The start of its
// code says which words have the size of the picture, and which list has the corners. See
// $hit in compiler/shaders.go.
type drawing struct {
	pipeline *wgpu.RenderPipeline
	layout   *wgpu.BindGroupLayout
	words    [2]int
	corners  int
	size     [2]uint32
	textures [2]*wgpu.Texture // what the pixels get, and how far away that is
	views    [2]*wgpu.TextureView
}

const (
	hitFormat   = gputypes.TextureFormatRGBA32Float
	depthFormat = gputypes.TextureFormatDepth32Float
)

// newDrawing gives nil if there is nothing to draw.
func (c *Card) newDrawing(module *wgpu.ShaderModule, code string) (*drawing, error) {
	if !strings.HasPrefix(code, "// draw ") {
		return nil, nil
	}
	d := &drawing{}
	if _, err := fmt.Sscanf(code, "// draw %d %d %d\n", &d.words[0], &d.words[1], &d.corners); err != nil {
		return nil, err
	}
	d.pipeline = c.device.CreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Vertex:       wgpu.VertexState{Module: module, EntryPoint: "corner"},
		Primitive:    wgpu.PrimitiveState{Topology: gputypes.PrimitiveTopologyTriangleList, FrontFace: gputypes.FrontFaceCCW, CullMode: gputypes.CullModeNone},
		DepthStencil: &wgpu.DepthStencilState{Format: depthFormat, DepthWriteEnabled: true, DepthCompare: gputypes.CompareFunctionLess},
		Multisample:  wgpu.MultisampleState{Count: 1, Mask: 0xffffffff},
		Fragment:     &wgpu.FragmentState{Module: module, EntryPoint: "pixel", Targets: []wgpu.ColorTargetState{{Format: hitFormat, WriteMask: gputypes.ColorWriteMaskAll}}},
	})
	if d.pipeline == nil {
		return nil, errors.New("the card cannot draw triangles like that")
	}
	d.layout = d.pipeline.GetBindGroupLayout(0)
	return d, nil
}

// fit makes the textures as large as the picture.
func (c *Card) fit(d *drawing, inputs []byte) error {
	var size [2]uint32
	for i, w := range d.words {
		size[i] = binary.LittleEndian.Uint32(inputs[4*w:])
	}
	if d.views[0] != nil && d.size == size {
		return nil
	}
	d.free()
	if max(size[0], size[1]) > 8192 || min(size[0], size[1]) == 0 { // what every card can do
		return errors.New("the picture is too large")
	}
	for i, format := range []gputypes.TextureFormat{hitFormat, depthFormat} {
		usage := gputypes.TextureUsageRenderAttachment
		if i == 0 {
			usage |= gputypes.TextureUsageTextureBinding
		}
		d.textures[i] = c.device.CreateTexture(&wgpu.TextureDescriptor{Usage: usage, Dimension: gputypes.TextureDimension2D,
			Size: gputypes.Extent3D{Width: size[0], Height: size[1], DepthOrArrayLayers: 1}, Format: format, MipLevelCount: 1, SampleCount: 1})
		if d.textures[i] == nil {
			return errors.New("no memory")
		}
		d.views[i] = d.textures[i].CreateView(nil)
		if d.views[i] == nil {
			return errors.New("no memory")
		}
	}
	d.size = size
	return nil
}

func (d *drawing) free() {
	for i, t := range d.textures {
		if d.views[i] != nil {
			d.views[i].Release()
		}
		if t != nil {
			t.Destroy()
			t.Release()
		}
	}
	d.textures, d.views = [2]*wgpu.Texture{}, [2]*wgpu.TextureView{}
}

// draw returns what has to stay until the commands are finished.
func (d *drawing) draw(c *Card, encoder *wgpu.CommandEncoder, corners *wgpu.Buffer, size int) (*wgpu.BindGroup, error) {
	group := c.device.CreateBindGroupSimple(d.layout, []wgpu.BindGroupEntry{wgpu.BufferBindingEntry(uint32(2+d.corners), corners, 0, roundUp(size))})
	if group == nil {
		return nil, errors.New("the corners do not fit")
	}
	pass := encoder.BeginRenderPass(&wgpu.RenderPassDescriptor{
		ColorAttachments:       []wgpu.RenderPassColorAttachment{{View: d.views[0], LoadOp: gputypes.LoadOpClear, StoreOp: gputypes.StoreOpStore, ClearValue: wgpu.Color{R: -1, A: 1}}},
		DepthStencilAttachment: &wgpu.RenderPassDepthStencilAttachment{View: d.views[1], DepthLoadOp: gputypes.LoadOpClear, DepthStoreOp: gputypes.StoreOpDiscard, DepthClearValue: 1},
	})
	if pass == nil {
		group.Release()
		return nil, errors.New("the card cannot draw into this")
	}
	pass.SetPipeline(d.pipeline)
	pass.SetBindGroup(0, group, nil)
	pass.Draw(uint32(size/48*3), 1, 0, 0)
	pass.End()
	pass.Release()
	return group, nil
}
