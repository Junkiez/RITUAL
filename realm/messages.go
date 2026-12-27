package realm

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"mime"
	"net/http"
	"slices"
	"strings"

	"ritual/host"
)

// Messages travel as text, as on the real network. What a program sees of them
// is up to the types in its archetypes: Go turns the query and the body into those,
// and refuses what does not fit before the program runs.

// methods are the rituals that answer a single method. "serve" answers the rest.
var methods = []string{"get", "post", "put", "patch", "delete"}

// formatOf returns the format for a media type, or "" if it is none of them.
func formatOf(media string) string {
	if media == "" {
		return "json"
	}
	media, _, _ = mime.ParseMediaType(media)
	switch media {
	case "application/json", "text/json":
		return "json"
	case "application/toml", "text/toml":
		return "toml"
	case "text/csv":
		return "csv"
	case "application/x-www-form-urlencoded":
		return "query"
	}
	if strings.HasSuffix(media, "+json") {
		return "json"
	}
	return ""
}

func isWords(t host.Type) bool { return t.String() == "words" }
func isBytes(t host.Type) bool { return t.String() == "byte[]" }

// isVision reports whether t is a picture; files with one are decoded.
func isVision(t host.Type) bool { return t.String() == "vision" }

// decoded reads a PNG, JPEG or GIF. A small file can say that it is a huge picture.
func decoded(file string) (image.Image, error) {
	size, _, err := image.DecodeConfig(strings.NewReader(file))
	if err != nil {
		return nil, errors.New("is not a PNG, JPEG or GIF")
	}
	if size.Width <= 0 || size.Height <= 0 || size.Width > 1<<25/size.Height {
		return nil, fmt.Errorf("a picture of %d × %d pixels is too large", size.Width, size.Height)
	}
	picture, _, err := image.Decode(strings.NewReader(file))
	return picture, err
}

// checkMessage rejects archetypes that cannot be a request or response.
func checkMessage(t host.Type, what string) error {
	want := map[string]string{"method": "words", "path": "words", "query": "", "body": "", "type": "words", "from": "words"}
	if what == "response" {
		want = map[string]string{"status": "number", "body": "", "type": "words"}
	}
	if t.Fields() == nil {
		return fmt.Errorf("a %s has to be an archetype, not %s", what, t)
	}
	for _, f := range t.Fields() {
		name := strings.ToLower(f.Name)
		kind, ok := want[name]
		if !ok {
			return fmt.Errorf("a %s has no '%s'", what, f.Name)
		}
		if kind != "" && f.Type.String() != kind {
			return fmt.Errorf("'%s' of a %s has to be %s, not %s", f.Name, what, kind, f.Type)
		}
		if name == "query" && !isWords(f.Type) && !f.Type.Fits("query") {
			return fmt.Errorf("the query cannot be %s: it has to be words, or an archetype of number, words, thuth, glyphs and arrays of them", f.Type)
		}
	}
	return nil
}

// checkProgram checks all rituals that deal with messages.
func checkProgram(p *host.Program) error {
	answers := false
	for _, name := range append([]string{"serve"}, methods...) {
		sig, ok := p.Revealed(name)
		if !ok {
			continue
		}
		answers = true
		if len(sig.Params) != 1 {
			return fmt.Errorf("'%s' has to take one request: reveal ritual %s(r: Request): Response", name, name)
		}
		if err := errors.Join(checkMessage(sig.Params[0], "request"), checkMessage(sig.Result, "response")); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if isAnswer(sig.Falters) {
			if err := checkMessage(sig.Falters, "response"); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	if !answers {
		return errors.New("it has to answer requests: reveal ritual serve(r: Request): Response")
	}
	if sig, ok := p.Summoned("read"); ok && !isWords(sig.Result) && !isBytes(sig.Result) && !isArtifact(sig.Result) && !isVision(sig.Result) {
		return fmt.Errorf("read: it gives words, byte[], an artifact or a vision, not %s", sig.Result)
	}
	if sig, ok := p.Summoned("write"); ok && len(sig.Params) == 2 && !isWords(sig.Params[1]) && !isBytes(sig.Params[1]) && !isArtifact(sig.Params[1]) && !isVision(sig.Params[1]) {
		return fmt.Errorf("write: it takes words, byte[], an artifact or a vision, not %s", sig.Params[1])
	}
	if sig, ok := p.Summoned("send"); ok {
		if err := errors.Join(checkMessage(sig.Params[1], "request"), checkMessage(sig.Result, "response")); err != nil {
			return fmt.Errorf("send: %w", err)
		}
	}
	return nil
}

// isAnswer reports whether a ritual that falters with a t answers the request
// that way: with an archetype that has a status.
func isAnswer(t host.Type) bool {
	return slices.ContainsFunc(t.Fields(), func(f host.Field) bool { return strings.ToLower(f.Name) == "status" })
}

// refusal is an error that the sender has to see, because it is their mistake.
type refusal struct {
	status int
	why    string
}

func (r *refusal) Error() string { return r.why }

// parseBody makes a value of type t from a body. If that is a file, it gets the name.
func parseBody(t host.Type, body, media, name string) (any, error) {
	if isWords(t) {
		return body, nil
	}
	if isBytes(t) { // just what was sent, whatever it is
		return []byte(body), nil
	}
	if isArtifact(t) {
		return parseArtifact(body, media, name)
	}
	var v any
	var err error
	if kind, params, _ := mime.ParseMediaType(media); kind == "multipart/form-data" {
		v, err = parseForm(t, body, params["boundary"])
	} else {
		v, err = t.Parse(formatOf(media), body)
	}
	var tooLarge *host.Error
	switch {
	case errors.Is(err, host.ErrFormat):
		return nil, &refusal{http.StatusUnsupportedMediaType, "body: this cannot be read from " + media}
	case errors.As(err, &tooLarge):
		return nil, &refusal{http.StatusRequestEntityTooLarge, "body: this is too large"}
	case err != nil:
		return nil, &refusal{http.StatusBadRequest, "body: " + err.Error()}
	}
	return v, nil
}

// writeBody makes a body from a value of type t, and returns its media type and, for
// a file, its name.
func writeBody(t host.Type, v any, media string) (body, mediaOf, name string, err error) {
	if text, ok := v.(string); ok && isWords(t) {
		return text, media, "", nil
	}
	if isArtifact(t) {
		var a host.Artifact
		if err := host.Convert(v, &a); err != nil {
			return "", "", "", err
		}
		if media == "" {
			media = a.Type
		}
		if media == "" {
			media = mediaType(a.Name)
		}
		if _, _, err := mime.ParseMediaType(media); err != nil {
			return "", "", "", fmt.Errorf("'%s' is not a media type", media)
		}
		return string(a.Bytes), media, fileName(a.Name), nil
	}
	if b, ok := v.([]byte); ok && isBytes(t) {
		if media == "" {
			media = "application/octet-stream"
		}
		return string(b), media, "", nil
	}
	if media == "" {
		media = "application/json"
	}
	text, err := t.Write(formatOf(media), v)
	if errors.Is(err, host.ErrFormat) {
		err = fmt.Errorf("%s cannot be written as %s", t, media)
	}
	return text, media, "", err
}

// forProgram makes the archetype that a ritual takes.
func (r Request) forProgram(t host.Type) (any, error) {
	archetype := map[string]any{}
	for _, f := range t.Fields() {
		var v any
		var err error
		switch strings.ToLower(f.Name) {
		case "method":
			v = r.Method
		case "path":
			v = r.Path
		case "type":
			v = r.Type
		case "from":
			v = r.From
		case "query":
			if v = r.Query; !isWords(f.Type) {
				if v, err = f.Type.Parse("query", r.Query); err != nil {
					err = &refusal{http.StatusBadRequest, "query: " + err.Error()}
				}
			}
		case "body":
			v, err = parseBody(f.Type, r.Body, r.Type, cmp.Or(r.Name, fileName(r.Path)))
		}
		if err != nil {
			return nil, err
		}
		archetype[f.Name] = v
	}
	return archetype, nil
}

// fromProgram reads an archetype that a program sends.
func (r *Request) fromProgram(t host.Type, v any) error {
	archetype, _ := v.(map[string]any)
	words := func(name string) string {
		for _, f := range t.Fields() {
			if strings.ToLower(f.Name) == name {
				s, _ := archetype[f.Name].(string)
				return s
			}
		}
		return ""
	}
	r.Method, r.Path, r.Type = words("method"), words("path"), words("type")
	for _, f := range t.Fields() {
		var err error
		switch strings.ToLower(f.Name) {
		case "query":
			if r.Query = words("query"); !isWords(f.Type) {
				r.Query, err = f.Type.Write("query", archetype[f.Name])
			}
		case "body":
			r.Body, r.Type, r.Name, err = writeBody(f.Type, archetype[f.Name], r.Type)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// fromProgram reads the archetype that a ritual gave.
func (r *Response) fromProgram(t host.Type, v any) error {
	archetype, _ := v.(map[string]any)
	for _, f := range t.Fields() {
		switch strings.ToLower(f.Name) {
		case "status":
			if err := host.Convert(archetype[f.Name], &r.Status); err != nil {
				return err
			}
		case "type":
			r.Type, _ = archetype[f.Name].(string)
		}
	}
	for _, f := range t.Fields() {
		if strings.ToLower(f.Name) == "body" {
			var err error
			if r.Body, r.Type, r.Name, err = writeBody(f.Type, archetype[f.Name], r.Type); err != nil {
				return err
			}
		}
	}
	return nil
}

// forProgram makes the archetype that a program gets for a request that it sent.
func (r Response) forProgram(t host.Type, from string) (any, error) {
	archetype := map[string]any{}
	for _, f := range t.Fields() {
		switch strings.ToLower(f.Name) {
		case "status":
			archetype[f.Name] = r.Status
		case "type":
			archetype[f.Name] = r.Type
		case "body":
			if !isWords(f.Type) && r.Status >= 400 { // an error seldom looks like the answer
				return nil, fmt.Errorf("'%s' answered with status %d: %.200s", from, r.Status, r.Body)
			}
			media := r.Type
			if formatOf(media) == "" && !isArtifact(f.Type) {
				media = "" // servers often have no better name for JSON
			}
			v, err := parseBody(f.Type, r.Body, media, r.Name)
			if err != nil {
				return nil, fmt.Errorf("the answer of '%s' does not fit: %w", from, err)
			}
			archetype[f.Name] = v
		}
	}
	return archetype, nil
}
