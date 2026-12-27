package realm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ritual/compiler"
)

func TestBytesAndMatrices(t *testing.T) {
	src := `
	archetype Raw { path: words, body: byte[] }
	archetype Blob { status: number, body: byte[] }
	archetype Points { x: matrix, scale: float }
	archetype In { body: Points }
	archetype Out { status: number, body: matrix }
	summon ritual read(p: words): byte[] falters words;
	summon ritual write(p: words, data: byte[]) falters words;
	reveal ritual post(r: Raw): Blob {
		write("raw", r.body) salvage (why) { doom why; };
		immortal back = read("raw") salvage (why) { doom why; };
		back.push(0xFF);
		give evoke Blob { status: 200, body: back };
	}
	reveal ritual put(r: In): Out { give evoke Out { status: 200, body: r.body.x @ transpose(r.body.x) * r.body.scale }; }`
	wasm, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := Memory(nil, 1<<20)
	r := open(t, Service{Name: "ml", Wasm: wasm, Files: files, Cores: 2})
	res, err := r.Send(context.Background(), "ml", Request{Method: "POST", Body: "\x00\xfe\x01"})
	if err != nil || res.Body != "\x00\xfe\x01\xff" || res.Type != "application/octet-stream" {
		t.Errorf("%q %v", res, err)
	}
	res, err = r.Send(context.Background(), "ml", Request{Method: "PUT", Body: `{"x":[[1,2],[3,4.5]],"scale":0.1}`})
	if err != nil || res.Body != `[[0.5,1.2],[1.2,2.925]]` {
		t.Errorf("%q %v", res, err)
	}
	res, _ = r.Send(context.Background(), "ml", Request{Method: "PUT", Body: `{"x":[[1,2],[3]],"scale":0.1}`})
	if res.Status != 400 || !strings.Contains(res.Body, "x: all rows must be as long as the first") {
		t.Errorf("%q", res)
	}

	wasm, _ = compiler.Compile(common + `summon ritual read(p: words): number falters words; reveal ritual serve(r: Request): Response { give ok("" + (read("a") salvage 1)); }`)
	r2 := New()
	defer r2.Close()
	if err := r2.Add(context.Background(), Service{Name: "bad", Wasm: wasm, Files: files}); err == nil || !strings.Contains(err.Error(), "it gives words, byte[], an artifact or a vision, not number") {
		t.Error(err)
	}
}

// Files with pictures are decoded, and visions become such files.
func TestPictureFiles(t *testing.T) {
	wasm, err := compiler.Compile(common + `
	summon ritual read(p: words): vision falters words;
	summon ritual write(p: words, sky: vision) falters words;
	reveal ritual serve(r: Request): Response {
		immortal sky = vision(3, 2);
		sky[1, 2] = float4(1, 0.2, 0, 1);
		write("sky.png", sky) salvage (why) { doom why; };
		write("sky.jpg", sky) salvage (why) { doom why; };
		immortal back = read("sky.png") salvage (why) { doom why; };
		immortal soft = read("sky.jpg") salvage (why) { doom why; };
		mortal said = back.wide + " " + back[1, 2] + " " + soft.high;
		write("sky.txt", sky) salvage (why) { said += "; " + why; };
		read("words") salvage (why) { said += "; " + why; give ok(said); };
		give ok("read words");
	}`)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := Memory(map[string]string{"words": "no picture"}, 1<<20)
	r := open(t, Service{Name: "sky", Wasm: wasm, Files: files})
	res, err := r.Send(context.Background(), "sky", Request{Method: "GET"})
	if err != nil || res.Body != "3 1,0.2,0,1 2; sky.txt: a vision can be written to a .png or .jpg; words: is not a PNG, JPEG or GIF" {
		t.Errorf("%q %v", res, err)
	}
}

func TestAccelerators(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.rit"), []byte(common+`reveal ritual serve(r: Request): Response { give ok("hi"); }`), 0o644)
	for settings, want := range map[string]string{
		`"cores": 2, "accelerator": "auto"`: "", `"accelerator": "off"`: "",
		`"accelerator": "webgpu"`: "maybe", `"accelerator": "metal"`: "not supported yet", `"accelerator": "magic"`: "there is no accelerator", `"cores": -1`: "cannot be -1",
	} {
		file := filepath.Join(dir, "realm.json")
		os.WriteFile(file, []byte(`{"services": {"a": {"source": "a.rit", `+settings+`}}}`), 0o644)
		r, _, _, err := Open(context.Background(), file)
		if want == "maybe" { // depends on this computer
			if err == nil {
				r.Close()
			} else if !strings.Contains(err.Error(), "no graphics card: ") {
				t.Errorf("%s: %v", settings, err)
			}
			continue
		}
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", settings, err)
		}
		if err == nil {
			r.Close()
		}
	}
}
