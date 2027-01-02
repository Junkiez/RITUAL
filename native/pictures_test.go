//go:build llvm22 || packed

package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/color/palette"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ritual/compiler"
	"ritual/host"
	"ritual/realm"
)

// samples puts many pictures into a folder, and a few that are damaged.
func samples(t *testing.T, dir string) {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	save := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	box := image.Rect(0, 0, 61, 43)
	from := image.NewNRGBA(box)
	for y := range 43 {
		for x := range 61 {
			from.Set(x, y, color.NRGBA{uint8(4 * x), uint8(6 * y), uint8(r.IntN(40) + x*y/20), uint8(255 - 3*(x%50))})
		}
	}
	solid := image.NewRGBA(box)
	draw.Draw(solid, box, image.White, image.Point{}, draw.Src)
	draw.Draw(solid, box, from, image.Point{}, draw.Over)
	wide := image.NewNRGBA64(box)
	for i := range wide.Pix {
		wide.Pix[i] = uint8(r.IntN(256))
	}
	kinds := map[string]draw.Image{"gray": image.NewGray(box), "gray16": image.NewGray16(box), "rgba64": image.NewRGBA64(box),
		"two": image.NewPaletted(box, palette.WebSafe[:2]), "four": image.NewPaletted(box, palette.WebSafe[50:54]),
		"sixteen": image.NewPaletted(box, append(color.Palette{color.NRGBA{1, 2, 3, 77}}, palette.WebSafe[100:115]...)), "many": image.NewPaletted(box, palette.Plan9)}
	for _, p := range kinds {
		draw.Draw(p, box, from, image.Point{}, draw.Src)
	}
	all := map[string]image.Image{"alpha": from, "solid": solid, "wide": wide, "one": image.NewGray(image.Rect(0, 0, 1, 1))}
	for name, p := range kinds {
		all[name] = p
	}
	for name, p := range all {
		var b bytes.Buffer
		if err := png.Encode(&b, p); err != nil {
			t.Fatal(err)
		}
		save(name+".png", b.Bytes())
	}
	for name, p := range map[string]image.Image{"gray": kinds["gray"], "color": solid, "one": all["one"]} {
		for _, quality := range []int{30, 95} {
			var b bytes.Buffer
			if err := jpeg.Encode(&b, p, &jpeg.Options{Quality: quality}); err != nil {
				t.Fatal(err)
			}
			save(fmt.Sprint(name, quality, ".jpg"), b.Bytes())
		}
	}
	var b bytes.Buffer
	if err := gif.Encode(&b, solid, nil); err != nil {
		t.Fatal(err)
	}
	save("color.gif", b.Bytes())
	good, _ := os.ReadFile(filepath.Join(dir, "alpha.png"))
	save("cut.png", good[:len(good)/2])
	save("words.png", []byte("no picture"))
	save("empty.png", nil)
	huge := bytes.Clone(good[:33])
	copy(huge[16:], "\x00\x01\x00\x00\x00\x01\x00\x00")
	binary.BigEndian.PutUint32(huge[29:], crcOf(huge[12:29]))
	save("huge.png", huge)
	flipped := bytes.Clone(good)
	flipped[len(flipped)/2] ^= 4
	save("flipped.png", flipped)

	// Those that come with Go have been made by other programs.
	for _, pattern := range []string{"image/testdata/*", "image/png/testdata/*.png", "image/png/testdata/pngsuite/*.png"} {
		files, _ := filepath.Glob(filepath.Join(runtime.GOROOT(), "src", pattern))
		for _, file := range files {
			if data, err := os.ReadFile(file); err == nil && strings.Contains(".png.jpeg.gif", filepath.Ext(file)) {
				save("go-"+filepath.Base(file), data)
			}
		}
	}
}

func crcOf(b []byte) uint32 {
	c := ^uint32(0)
	for _, x := range b {
		c ^= uint32(x)
		for range 8 {
			c = c>>1 ^ 0xedb88320&-(c&1)
		}
	}
	return ^c
}

const copying = `
summon distant ritual list(folder: words): words[] falters words;
summon distant ritual read(path: words): vision falters words;
summon distant ritual write(path: words, v: vision) falters words;
ritual copy(name: words): words {
  immortal v = read("in/" + name) salvage (why) { give why; };
  write("png/" + name + ".png", v) salvage (why) { give why; };
  write("jpg/" + name + ".jpg", v) salvage (why) { give why; };
  write("txt/" + name + ".txt", v) salvage (why) { give name + ": " + v.wide + " by " + v.high + "; " + why; };
  give "never";
}
immortal names = list("in") salvage (why) { doom why; };
chant (immortal name := names) tell(copy(name));
immortal none: float4[] = [];
write("none.png", evoke vision { wide: 0, high: 3, pixels: none }) salvage (why) { tell(why); };
write("few.png", evoke vision { wide: 2, high: 3, pixels: none }) salvage (why) { tell(why); };
`

// What is read is what Go reads, and what is written can be read by Go.
func TestPictures(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	samples(t, filepath.Join(dir, "in"))
	wasm, err := compiler.Compile(copying)
	if err != nil {
		t.Fatal(err)
	}
	got, gotErr := natively(t, wasm, Options{}, "-files", dir)
	if gotErr != "" {
		t.Fatal(gotErr)
	}
	said := map[string]string{}
	for _, line := range strings.Split(got, "\n") {
		name, _, _ := strings.Cut(strings.TrimPrefix(line, "in/"), ": ")
		said[name] = line
	}
	open := func(path string) *image.NRGBA {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Error(err)
			return nil
		}
		p, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil
		}
		out := image.NewNRGBA(image.Rectangle{Max: p.Bounds().Size()})
		for y := range out.Rect.Max.Y {
			for x := range out.Rect.Max.X {
				out.Set(x, y, p.At(p.Bounds().Min.X+x, p.Bounds().Min.Y+y))
			}
		}
		return out
	}
	// far says how different two pictures are at most, and on average.
	far := func(a, b *image.NRGBA) (most int, mean float64) {
		for i := range a.Pix {
			d := max(a.Pix[i], b.Pix[i]) - min(a.Pix[i], b.Pix[i])
			most, mean = max(most, int(d)), mean+float64(d)
		}
		return most, mean / float64(len(a.Pix))
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "in"))
	compared := 0
	for _, e := range entries {
		name := e.Name()
		line := said[name]
		if name == "huge.png" { // the host is asked below
			continue
		}
		want := open(filepath.Join(dir, "in", name))
		if want == nil {
			if !strings.Contains(line, "is not a PNG, JPEG or GIF") && !strings.Contains(line, "damaged") {
				t.Errorf("Go cannot read %s, but this says %q", name, line)
			}
			continue
		}
		if strings.Contains(line, "CMYK") && strings.Contains(name, "cmyk") {
			continue
		}
		if !strings.Contains(line, fmt.Sprintf("%d by %d; txt/%s.txt: a vision can be written to a .png or .jpg", want.Rect.Max.X, want.Rect.Max.Y, name)) {
			t.Errorf("%s: %q", name, line)
			continue
		}
		made := open(filepath.Join(dir, "png", name+".png"))
		if made == nil || made.Rect != want.Rect {
			t.Errorf("%s: the copy is no picture of that size", name)
			continue
		}
		allowed := 0
		if strings.HasSuffix(name, ".jpg") || strings.HasSuffix(name, ".jpeg") { // rounding is not the same everywhere
			allowed = 4
		}
		if most, mean := far(made, want); most > allowed || mean > 0.5 {
			t.Errorf("%s: pixels differ by up to %d, %.3f on average", name, most, mean)
		}
		// The JPEG of Go is as good as it can be expected to be.
		mine := open(filepath.Join(dir, "jpg", name+".jpg"))
		var b bytes.Buffer
		if err := jpeg.Encode(&b, made, &jpeg.Options{Quality: 92}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.jpg"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		if mine == nil {
			t.Errorf("%s: the JPEG cannot be read", name)
		} else if _, mean := far(mine, open(filepath.Join(dir, "go.jpg"))); mean > 2.5 {
			t.Errorf("%s: the JPEG differs by %.3f on average from that of Go", name, mean)
		}
		compared++
	}
	t.Log(compared, "pictures of", len(entries))
	if compared < 20 {
		t.Error("too few pictures")
	}
	for _, want := range []string{"none.png: png: invalid format: invalid image size: 0x3", "few.png: this vision has another number of pixels than its size says"} {
		if !strings.Contains(got, want) {
			t.Errorf("it does not say %q", want)
		}
	}

	// Where nothing is a matter of rounding, the host says the same.
	files, err := realm.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	hosted, hostErr := inHost(t, wasm, realm.FileRituals(files))
	for _, name := range []string{"words.png", "empty.png", "huge.png", "alpha.png"} {
		if hostErr != "" || !strings.Contains(hosted, said[name]) {
			t.Errorf("the host does not say %q", said[name])
		}
	}
}

// The last picture that a program shows goes to a file.
func TestBehold(t *testing.T) {
	t.Parallel()
	wasm, err := compiler.Compile(`
immortal sky = vision(50, 30);
behold(vision(3, 3));
sky.clear(float4(0.2, 0.5, 2, 0.3));
chant (immortal i := range(40)) sky.dot(float2(i, i / 2), 5, float4(i / 40, 1, 0, 0.7));
sky[2, 4] = float4(1, -1, 0 / 0, 0);
behold(sky);
tell("shown");`)
	if err != nil {
		t.Fatal(err)
	}
	var want *image.RGBA
	p, err := host.Load(context.Background(), wasm, host.Options{Stdout: &bytes.Buffer{}, Behold: func(p *image.RGBA) { want = p }})
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	path := filepath.Join(t.TempDir(), "ö.png")
	if out, bad := natively(t, wasm, Options{}, "-picture", path); out != "shown\n" || bad != "" {
		t.Errorf("%q %q", out, bad)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != want.Bounds() {
		t.Fatal(got.Bounds())
	}
	for i := range 50 * 30 {
		if a, b := color.RGBAModel.Convert(got.At(i%50, i/50)), want.At(i%50, i/50); a != b {
			t.Fatalf("pixel %d is %v instead of %v", i, a, b)
		}
	}
}
