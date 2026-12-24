package realm

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"ritual/compiler"
	"ritual/gpu"
	"ritual/host"
)

// config is the content of a realm file, such as examples/realm/realm.json.
type config struct {
	Listen   string // address; localhost:8090 if empty
	Services map[string]struct {
		Source    string   // .rit file, relative to the realm file
		Public    bool     // answers at http://<listen>/<name>/
		Files     string   // folder, or "memory"
		ReadOnly  bool     // for the files
		Calls     []string // names of services, and servers such as https://example.com
		TimeoutMs int
		MemoryMB  int

		Cores       int    // for big multiplications of matrices; one if left out
		Accelerator string // "off", "auto" or "webgpu"; see accelerator
	}
}

// Open starts all services in a realm file. It returns the address to listen
// on and what answers there.
func Open(ctx context.Context, file string) (_ *Realm, listen string, _ http.Handler, err error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, "", nil, err
	}
	var c config
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields() // a misspelled limit should not go unnoticed
	if err := dec.Decode(&c); err != nil {
		return nil, "", nil, fmt.Errorf("%s: %w", file, err)
	}
	if c.Listen == "" {
		c.Listen = "localhost:8090"
	}
	r := New()
	defer func() {
		if err != nil {
			r.Close()
		}
	}()
	beside := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(filepath.Dir(file), p)
	}
	var names []string
	for name := range c.Services {
		names = append(names, name)
	}
	slices.Sort(names)
	mux := http.NewServeMux()
	for _, name := range names {
		s := c.Services[name]
		for _, to := range s.Calls {
			if _, ok := c.Services[to]; !ok && !strings.Contains(to, "://") {
				return nil, "", nil, fmt.Errorf("%s: it may call '%s', but there is no such service", name, to)
			}
		}
		if s.Cores < 0 {
			return nil, "", nil, fmt.Errorf("%s: 'cores' cannot be %d", name, s.Cores)
		}
		card, err := accelerator(s.Accelerator)
		if err != nil {
			return nil, "", nil, fmt.Errorf("%s: %w", name, err)
		}
		wasm, warnings, err := compiler.CompileFile(beside(s.Source))
		if err != nil {
			return nil, "", nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, w := range warnings {
			log.Printf("%s: warning: %s", name, w)
		}
		var files Files
		if s.Files == "memory" {
			files, err = Memory(nil, 64<<20)
		} else if s.Files != "" {
			files, err = Dir(beside(s.Files))
		}
		if err != nil {
			return nil, "", nil, fmt.Errorf("%s: %w", name, err)
		}
		if s.ReadOnly && files != nil {
			files = ReadOnly(files)
		}
		err = r.Add(ctx, Service{Name: name, Wasm: wasm, Files: files, Calls: s.Calls,
			Timeout: time.Duration(s.TimeoutMs) * time.Millisecond, MaxMemory: s.MemoryMB << 20,
			Cores: min(s.Cores, runtime.NumCPU()), Accelerator: card, AlwaysAccelerate: s.Accelerator == "webgpu"})
		if err != nil {
			return nil, "", nil, err
		}
		if s.Public {
			mux.Handle("/"+name+"/", http.StripPrefix("/"+name, r.Handler(name)))
		}
	}
	return r, c.Listen, mux, nil
}

// accelerator returns what a service may multiply big matrices with, besides the
// processor. "auto" uses it where it is faster, and does without if there is none.
// Asking for something particular is an error then, rather than a disappointment.
func accelerator(name string) (host.Accelerator, error) {
	switch name {
	case "", "off":
		return nil, nil
	case "auto":
		return gpu.Default, nil
	case "webgpu":
		return gpu.Default, gpu.Default.Open()
	case "metal", "cuda":
		return nil, fmt.Errorf("the accelerator '%s' is not supported yet; use \"webgpu\", which works on all cards", name)
	}
	return nil, fmt.Errorf("there is no accelerator '%s'; use \"off\", \"auto\" or \"webgpu\"", name)
}
