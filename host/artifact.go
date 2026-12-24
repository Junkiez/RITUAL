package host

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
)

// Artifact is a file as a value: what programs call artifact. Give it to Call, and
// use Convert to get one from a result.
type Artifact struct {
	Name  string
	Type  string // media type, such as "image/png", or ""
	Bytes []byte
}

const artifact = "artifact"

// ParseForm makes an archetype of this type from a form that was sent as
// multipart/form-data. An artifact is there exactly once; an artifact[] takes all
// files of that name, also none. For the other fields see "query" at Fits.
func (t Type) ParseForm(values url.Values, files map[string][]Artifact) (any, error) {
	simple := func(f Field) bool {
		return f.Type.isPlain() || isArray(f.Type.name) && f.Type.elem().isPlain() || f.Type.name == artifact || f.Type.name == artifact+"[]"
	}
	if t.Fields() == nil || slices.ContainsFunc(t.Fields(), func(f Field) bool { return !simple(f) }) {
		return nil, ErrFormat
	}
	var plain [][2]string
	archetype := map[string]any{}
	for _, f := range t.p.types.Archetypes[t.name] {
		name, got := f[0], files[f[0]]
		switch f[1] {
		case artifact + "[]":
			archetype[name] = slices.Clone(got)
		case artifact:
			if len(got) == 0 {
				return nil, fmt.Errorf("the file '%s' is missing", name)
			}
			if len(got) > 1 {
				return nil, fmt.Errorf("'%s' is there twice", name)
			}
			archetype[name] = got[0]
		default:
			if len(got) > 0 {
				return nil, fmt.Errorf("%s: expected %s, got a file", name, ritualType(f[1]))
			}
			plain = append(plain, f)
		}
	}
	if err := t.p.fromQuery(archetype, values, plain); err != nil {
		return nil, err
	}
	return archetype, nil
}

var errQuery = errors.New("this is not a query")
