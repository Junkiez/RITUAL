package realm

import (
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"ritual/host"
)

// Files is what a service sees as its file system. Names are clean relative
// paths with slashes, such as "notes/today.txt", and never lead out of it.
type Files interface {
	Read(name string) (string, error)
	Write(name, text string) error // creates folders as needed
	Delete(name string) error
	List(folder string) ([]string, error) // sorted; folders end with a slash; "." is the top
}

// MaxFile is the size limit of a single file, in bytes.
const MaxFile = 16 << 20

var (
	errNotFound = errors.New("not found")
	errTooLarge = errors.New("too large")
	errFolder   = errors.New("is a folder")
)

// cleanName turns the path that a program uses into a name for Files.
func cleanName(p string) (string, error) {
	if !utf8.ValidString(p) || strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || strings.ContainsRune(`\:*?"<>|`, r) }) {
		return "", errors.New("this path has characters that are not allowed")
	}
	// As a path from "/", it cannot climb any higher than that.
	name := strings.TrimPrefix(path.Clean("/"+p), "/")
	if name == "" {
		return ".", nil
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") { // Windows would drop these
			return "", errors.New("a name cannot end with a dot or space")
		}
	}
	return name, nil
}

// ---- In memory ----

type memoryFiles struct {
	mu    sync.RWMutex
	limit int
	used  int
	files map[string]string
}

// Memory returns files that only exist as long as the Go program runs. They
// start out as a copy of the given ones, and may hold limit bytes together.
func Memory(files map[string]string, limit int) (Files, error) {
	m := &memoryFiles{limit: limit, files: map[string]string{}}
	for p, text := range files {
		name, err := cleanName(p)
		if err == nil {
			err = m.Write(name, text)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	return m, nil
}

func (m *memoryFiles) isFolder(name string) bool {
	if name == "." {
		return true
	}
	for other := range m.files {
		if strings.HasPrefix(other, name+"/") {
			return true
		}
	}
	return false
}

func (m *memoryFiles) Read(name string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if text, ok := m.files[name]; ok {
		return text, nil
	}
	if m.isFolder(name) {
		return "", errFolder
	}
	return "", errNotFound
}

func (m *memoryFiles) Write(name, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isFolder(name) {
		return errFolder
	}
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		if _, ok := m.files[dir]; ok {
			return fmt.Errorf("%s is not a folder", dir)
		}
	}
	old, exists := m.files[name]
	used := m.used - len(old) + len(text)
	if !exists {
		used += len(name) + 64 // so that empty files are not free
	}
	if len(text) > MaxFile {
		return errTooLarge
	}
	if used > m.limit {
		return errors.New("the disk is full")
	}
	m.files[name], m.used = text, used
	return nil
}

func (m *memoryFiles) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	text, ok := m.files[name]
	if !ok {
		if m.isFolder(name) {
			return errFolder
		}
		return errNotFound
	}
	m.used -= len(text) + len(name) + 64
	delete(m.files, name)
	return nil
}

func (m *memoryFiles) List(folder string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	prefix := folder + "/"
	if folder == "." {
		prefix = ""
	}
	names := map[string]bool{}
	for name := range m.files {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			first, _, deeper := strings.Cut(rest, "/")
			if deeper {
				first += "/"
			}
			names[first] = true
		}
	}
	if len(names) == 0 && folder != "." {
		if _, ok := m.files[folder]; ok {
			return nil, errors.New("is not a folder")
		}
		return nil, errNotFound
	}
	list := []string{}
	for name := range names {
		list = append(list, name)
	}
	slices.Sort(list)
	return list, nil
}

// ---- A real folder ----

type dirFiles struct {
	mu   sync.RWMutex
	root string
}

// Dir returns the files in a real folder. Links in it are not followed, so
// nothing outside of it can be reached. Its total size is not limited.
func Dir(root string) (Files, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(root); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	return &dirFiles{root: root}, nil
}

// locate returns the real path of a name. Its info is nil if it does not exist.
func (d *dirFiles) locate(name string) (string, fs.FileInfo, error) {
	real, info := d.root, fs.FileInfo(nil)
	if name == "." {
		info, err := os.Stat(real)
		return real, info, plain(err)
	}
	if !filepath.IsLocal(filepath.FromSlash(name)) { // on Windows also names of devices, such as NUL
		return "", nil, errors.New("this name is not allowed")
	}
	parts := strings.Split(name, "/")
	for i, part := range parts {
		real = filepath.Join(real, part)
		var err error
		info, err = os.Lstat(real)
		if errors.Is(err, fs.ErrNotExist) {
			return filepath.Join(d.root, filepath.FromSlash(name)), nil, nil
		}
		if err != nil {
			return "", nil, plain(err)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return "", nil, fmt.Errorf("%s is a link", strings.Join(parts[:i+1], "/"))
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", nil, fmt.Errorf("%s is not a folder", strings.Join(parts[:i+1], "/"))
		}
	}
	return real, info, nil
}

// plain removes the real path from an error; programs should not see it.
func plain(err error) error {
	var p *fs.PathError
	var l *os.LinkError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errNotFound
	case errors.As(err, &p):
		return p.Err
	case errors.As(err, &l):
		return l.Err
	}
	return err
}

func (d *dirFiles) Read(name string) (string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	real, info, err := d.locate(name)
	switch {
	case err != nil:
		return "", err
	case info == nil:
		return "", errNotFound
	case info.IsDir():
		return "", errFolder
	case info.Size() > MaxFile:
		return "", errTooLarge
	}
	data, err := os.ReadFile(real)
	return string(data), plain(err)
}

func (d *dirFiles) Write(name, text string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	real, info, err := d.locate(name)
	switch {
	case err != nil:
		return err
	case info != nil && info.IsDir():
		return errFolder
	case len(text) > MaxFile:
		return errTooLarge
	}
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		return plain(err)
	}
	// Write a new file and put it in place, so that a crash leaves the old one intact.
	tmp, err := os.CreateTemp(filepath.Dir(real), tempPrefix+"*")
	if err != nil {
		return plain(err)
	}
	_, err = tmp.WriteString(text)
	err = errors.Join(err, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), real)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return plain(err)
}

const tempPrefix = ".ritual-"

func (d *dirFiles) Delete(name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	real, info, err := d.locate(name)
	switch {
	case err != nil:
		return err
	case info == nil:
		return errNotFound
	case info.IsDir():
		return errFolder
	}
	return plain(os.Remove(real))
}

func (d *dirFiles) List(folder string) ([]string, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	real, info, err := d.locate(folder)
	switch {
	case err != nil:
		return nil, err
	case info == nil:
		return nil, errNotFound
	case !info.IsDir():
		return nil, errors.New("is not a folder")
	}
	entries, err := os.ReadDir(real)
	list := []string{}
	for _, e := range entries {
		if e.IsDir() {
			list = append(list, e.Name()+"/")
		} else if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), tempPrefix) {
			list = append(list, e.Name())
		}
	}
	slices.Sort(list)
	return list, plain(err)
}

// ---- Read only ----

type readOnly struct{ Files }

// ReadOnly returns the same files without the right to change them.
func ReadOnly(f Files) Files { return readOnly{f} }

var errReadOnly = errors.New("these files are read-only")

func (readOnly) Write(string, string) error { return errReadOnly }
func (readOnly) Delete(string) error        { return errReadOnly }

// ---- For programs ----

// FileRituals are the functions that a program with files may summon.
func FileRituals(f Files) map[string]any {
	named := func(p string, use func(name string) error) error {
		name, err := cleanName(p)
		if err == nil {
			err = use(name)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		return nil
	}
	return map[string]any{
		// What a file holds is words, bytes or an artifact, whatever the program asks for.
		"read": func(ctx context.Context, p string) (_ any, err error) {
			var text string
			result := host.SummonedAs(ctx).Result
			asBytes := isBytes(result) || isArtifact(result) || isVision(result)
			whole := ""
			err = named(p, func(name string) error {
				whole = name
				text, err = f.Read(name)
				if err == nil && !asBytes && !utf8.ValidString(text) {
					err = errors.New("is not text")
				}
				return err
			})
			if isArtifact(result) {
				return host.Artifact{Name: path.Base(whole), Type: mediaType(whole), Bytes: []byte(text)}, err
			}
			if isVision(result) && err == nil {
				picture, err := decoded(text)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", p, err)
				}
				return picture, nil
			}
			if asBytes {
				return []byte(text), err
			}
			return text, err
		},
		"write": func(p string, data any) error {
			text, ok := data.(string)
			if b, isBytes := data.([]byte); isBytes {
				text, ok = string(b), true
			}
			if from, isArchetype := data.(map[string]any); isArchetype && from["pixels"] != nil {
				picture, err := host.Picture(data)
				if err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
				var b strings.Builder
				switch strings.ToLower(path.Ext(p)) {
				case ".png":
					err = png.Encode(&b, picture)
				case ".jpg", ".jpeg":
					err = jpeg.Encode(&b, picture, &jpeg.Options{Quality: 92})
				default:
					err = errors.New("a vision can be written to a .png or .jpg")
				}
				if err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
				text, ok = b.String(), true
			} else if isArchetype {
				var a host.Artifact
				ok = host.Convert(data, &a) == nil
				text = string(a.Bytes)
			}
			if !ok {
				return fmt.Errorf("%s: only words, byte[], artifacts and visions can be written", p)
			}
			return named(p, func(name string) error { return f.Write(name, text) })
		},
		"erase": func(p string) error { return named(p, f.Delete) },
		"list": func(p string) (list []string, err error) {
			err = named(p, func(name string) error {
				list, err = f.List(name)
				return err
			})
			return list, err
		},
	}
}
