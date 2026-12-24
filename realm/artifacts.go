package realm

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"

	"ritual/host"
)

// Artifacts in messages: a body can be a file, and a form can have files in it.

func isArtifact(t host.Type) bool { return t.String() == "artifact" }

// mediaTypes does not ask the system as package mime does, because every system
// has another answer.
var mediaTypes = map[string]string{
	".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8", ".rit": "text/plain; charset=utf-8",
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8", ".css": "text/css; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".wasm": "application/wasm",
	".json": "application/json", ".toml": "application/toml", ".csv": "text/csv; charset=utf-8", ".xml": "application/xml",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".svg": "image/svg+xml", ".ico": "image/x-icon", ".bmp": "image/bmp",
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg", ".mp4": "video/mp4", ".webm": "video/webm",
	".pdf": "application/pdf", ".zip": "application/zip", ".gz": "application/gzip",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf",
}

// mediaType returns the media type for the name of a file.
func mediaType(name string) string {
	if t := mediaTypes[strings.ToLower(path.Ext(name))]; t != "" {
		return t
	}
	return "application/octet-stream"
}

// fileName returns the last part of a path from somebody else, without anything
// that is not a name.
func fileName(p string) string {
	p = strings.Map(func(r rune) rune {
		if r < ' ' || r == 127 {
			return -1
		}
		return r
	}, strings.ReplaceAll(p, "\\", "/"))
	if name := path.Base(p); name != "." && name != ".." && name != "/" {
		return name
	}
	return ""
}

// nameIn returns the name that a Content-Disposition header gives to a file.
func nameIn(header string) string {
	_, params, err := mime.ParseMediaType(header)
	if err != nil {
		return ""
	}
	return fileName(params["filename"])
}

func disposition(name string) string {
	return mime.FormatMediaType("inline", map[string]string{"filename": name})
}

// parseForm makes an archetype from a form that may have files in it.
func parseForm(t host.Type, body, boundary string) (any, error) {
	values, files := url.Values{}, map[string][]host.Artifact{}
	r := multipart.NewReader(strings.NewReader(body), boundary)
	for {
		part, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("this form is damaged")
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, errors.New("this form is damaged")
		}
		_, params, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name, isFile := params["filename"]
		if !isFile {
			values.Add(part.FormName(), string(data))
		} else if name != "" || len(data) > 0 { // otherwise nothing was chosen
			files[part.FormName()] = append(files[part.FormName()], host.Artifact{Name: fileName(name), Type: part.Header.Get("Content-Type"), Bytes: data})
		}
	}
	return t.ParseForm(values, files)
}

// parseArtifact makes a file of a whole body.
func parseArtifact(body, media, name string) (any, error) {
	if media != "" {
		if _, _, err := mime.ParseMediaType(media); err != nil {
			return nil, &refusal{http.StatusBadRequest, "body: this type is not valid"}
		}
	}
	return host.Artifact{Name: name, Type: media, Bytes: []byte(body)}, nil
}
