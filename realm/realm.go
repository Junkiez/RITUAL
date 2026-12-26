// Package realm runs small services written in ritual, isolated from each other
// and from the machine. Each one has its own memory. It gets files and may talk
// to others only as far as it was allowed to; a service that was not given
// something cannot even start if it summons it.
//
// A service reveals a ritual which answers requests:
//
//	archetype Request { method: words, path: words, body: words }
//	archetype Response { status, body: words }
//	reveal ritual serve(r: Request): Response { ... }
//
// or one for each method: get, post, put, patch, delete. The query and the body
// may be of other types, and are then made from the text in the request, which is
// refused if it does not fit; see messages.go.
//
// It may summon these, all of which may falter with words:
//
//	summon ritual read(path: words): words falters words
//	summon ritual write(path: words, text: words) falters words
//	summon ritual erase(path: words) falters words
//	summon ritual list(folder: words): words[] falters words
//	summon distant ritual send(to: words, r: Request): Response falters words
package realm

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ritual/host"
)

// Request and Response are the messages of the virtual network. The archetypes of a
// program need not have all of these fields, and may have more precise types.
type Request struct {
	Method string // GET if empty
	Path   string // "/" if empty
	Query  string // what follows "?" in a URL, still encoded
	Body   string
	Type   string // media type of the body
	Name   string // of the file in the body, if it is one and has a name
	From   string // the service that sent it, or "" from outside; the realm fills this in
}

type Response struct {
	Status int // 200 if zero
	Body   string
	Type   string // media type of the body; plain text if empty
	Name   string // of the file in the body, if it is one

	allow string // for status 405: the methods that would work
}

// Service describes a program and everything it is allowed to use.
type Service struct {
	Name string // lower-case letters, digits and dashes
	Wasm []byte // from compiler.Compile

	// Files is its file system. Without it, there is none. Services share files
	// if they are given the same ones.
	Files Files

	// Calls lists what it may send requests to: names of other services, and
	// real servers such as "https://example.com".
	Calls []string

	Timeout   time.Duration // for a request or the start; 5 seconds if zero
	MaxMemory int           // in bytes; 64 MB if zero
	MaxCalls  int           // requests at the same time; 100 if zero
	Cores     int           // for big multiplications of matrices; one if zero. Each may take MaxMemory

	// Accelerator is a graphics card for those multiplications; see host.Options.
	Accelerator      host.Accelerator
	AlwaysAccelerate bool

	Stdout io.Writer // gets console.log; os.Stdout with the name in front if nil
}

const (
	maxBody = 10 << 20 // of requests and responses, in bytes
	maxHops = 16       // services that call each other because of one request
)

// Realm is a virtual network of services.
type Realm struct {
	mu       sync.RWMutex
	services map[string]*service
	client   *http.Client // for real servers
	closed   bool
}

type service struct {
	Service
	realm *Realm
	calls map[string]bool
	slots chan struct{}

	mu      sync.Mutex
	program *host.Program // nil if it is not running
}

func New() *Realm { return &Realm{services: map[string]*service{}, client: http.DefaultClient} }

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Add starts a service. Others that it calls may be added later.
func (r *Realm) Add(ctx context.Context, s Service) error {
	if !validName.MatchString(s.Name) {
		return fmt.Errorf("'%s' is not a name for a service; use lower-case letters, digits and dashes", s.Name)
	}
	if s.Timeout == 0 {
		s.Timeout = 5 * time.Second
	}
	if s.MaxMemory == 0 {
		s.MaxMemory = 64 << 20
	}
	if s.MaxCalls == 0 {
		s.MaxCalls = 100
	}
	if s.Stdout == nil {
		s.Stdout = &prefixed{"[" + s.Name + "] ", os.Stdout}
	}
	n := &service{Service: s, realm: r, calls: map[string]bool{}, slots: make(chan struct{}, s.MaxCalls)}
	for _, to := range s.Calls {
		if strings.Contains(to, "://") {
			u, err := url.Parse(to)
			if err != nil || origin(u) == "" || strings.Trim(u.Path, "/") != "" {
				return fmt.Errorf("%s: '%s' is not a server; write it like https://example.com", s.Name, to)
			}
			to = origin(u)
		}
		n.calls[to] = true
	}
	r.mu.Lock()
	if r.closed || r.services[s.Name] != nil {
		r.mu.Unlock()
		return fmt.Errorf("cannot add '%s': the realm is closed or has one already", s.Name)
	}
	r.services[s.Name] = n
	r.mu.Unlock()
	if _, err := n.running(ctx); err != nil {
		r.mu.Lock()
		delete(r.services, s.Name)
		r.mu.Unlock()
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	return nil
}

// Close stops all services.
func (r *Realm) Close() {
	r.mu.Lock()
	r.closed = true
	services := r.services
	r.services = map[string]*service{}
	r.mu.Unlock()
	for _, s := range services {
		s.mu.Lock()
		if s.program != nil {
			s.program.Close()
			s.program = nil
		}
		s.mu.Unlock()
	}
}

// Send passes a request from outside to a service.
func (r *Realm) Send(ctx context.Context, to string, req Request) (Response, error) {
	req.From = ""
	return r.deliver(ctx, to, req)
}

type hops struct{} // context key: how many services a request has passed

func (r *Realm) deliver(ctx context.Context, to string, req Request) (Response, error) {
	var res Response
	r.mu.RLock()
	s := r.services[to]
	r.mu.RUnlock()
	if s == nil {
		return res, fmt.Errorf("there is no service '%s'", to)
	}
	n, _ := ctx.Value(hops{}).(int)
	if n >= maxHops {
		return res, fmt.Errorf("this request went through %d services already", n)
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return res, fmt.Errorf("'%s' is busy", to)
	}
	if req.Method == "" {
		req.Method = "GET"
	}
	if !strings.HasPrefix(req.Path, "/") {
		req.Path = "/" + req.Path
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, hops{}, n+1), s.Timeout)
	defer cancel()
	program, err := s.running(ctx)
	if err != nil {
		return res, fmt.Errorf("'%s' cannot start: %w", to, err)
	}
	ritual := strings.ToLower(req.Method)
	if ritual == "head" {
		ritual = "get"
	}
	sig, ok := program.Revealed(ritual)
	if !ok || !slices.Contains(methods, ritual) {
		ritual = "serve"
		if sig, ok = program.Revealed(ritual); !ok {
			var allow []string
			for _, m := range methods {
				if _, ok := program.Revealed(m); ok {
					allow = append(allow, strings.ToUpper(m))
				}
			}
			return Response{Status: http.StatusMethodNotAllowed, Body: "this method is not supported", allow: strings.Join(allow, ", ")}, nil
		}
	}
	archetype, err := req.forProgram(sig.Params[0])
	var no *refusal
	if errors.As(err, &no) {
		return Response{Status: no.status, Body: no.why}, nil
	}
	if err != nil {
		return res, fmt.Errorf("'%s' failed: %w", to, err)
	}
	v, err := program.Call(ctx, ritual, archetype)
	result := sig.Result
	var falter *host.Falter
	if errors.As(err, &falter) && isAnswer(sig.Falters) {
		v, result, err = falter.Reason, sig.Falters, nil
	}
	if err != nil {
		return res, fmt.Errorf("'%s' failed: %w", to, err)
	}
	if err := res.fromProgram(result, v); err != nil {
		return Response{}, fmt.Errorf("'%s' gave a bad response: %w", to, err)
	}
	if res.Status == 0 {
		res.Status = 200
	}
	if res.Status < 200 || res.Status > 599 || len(res.Body) > maxBody {
		return Response{}, fmt.Errorf("'%s' gave a bad response: status %d, %d bytes", to, res.Status, len(res.Body))
	}
	return res, nil
}

// running returns the program of a service, and starts it again if it was
// killed. What it had in memory is lost then; its files are not.
func (s *service) running(ctx context.Context) (*host.Program, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.program != nil {
		select {
		case <-s.program.Done():
			go s.program.Close() // frees its memory
			s.program = nil
		default:
			return s.program, nil
		}
	}
	s.realm.mu.RLock()
	closed := s.realm.closed
	s.realm.mu.RUnlock()
	if closed {
		return nil, errors.New("the realm is closed")
	}
	funcs := map[string]any{}
	if s.Files != nil {
		funcs = FileRituals(s.Files)
	}
	if len(s.calls) > 0 {
		funcs["send"] = host.Distant(s.send)
	}
	ctx, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	p, err := host.Load(ctx, s.Wasm, host.Options{Funcs: funcs, Stdout: s.Stdout, MaxMemory: s.MaxMemory, Cores: s.Cores, Accelerator: s.Accelerator, AlwaysAccelerate: s.AlwaysAccelerate,
		Warn: func(message string) { fmt.Fprintln(s.Stdout, "warning:", message) }})
	if err != nil {
		return nil, err
	}
	if err := checkProgram(p); err != nil {
		p.Close()
		return nil, err
	}
	s.program = p
	return p, nil
}

// send is what a program can summon, with its own archetypes.
func (s *service) send(ctx context.Context, to string, v any) (any, error) {
	sig := host.SummonedAs(ctx)
	var req Request
	if err := req.fromProgram(sig.Params[1], v); err != nil {
		return nil, errors.New(err.Error())
	}
	res, err := s.sendText(ctx, to, req)
	if err != nil {
		return nil, err
	}
	return res.forProgram(sig.Result, to)
}

func (s *service) sendText(ctx context.Context, to string, req Request) (Response, error) {
	if strings.Contains(to, "://") {
		return s.sendOutside(ctx, to, req)
	}
	if !s.calls[to] {
		return Response{}, fmt.Errorf("'%s' may not call '%s'", s.Name, to)
	}
	req.From = s.Name
	res, err := s.realm.deliver(ctx, to, req)
	if err != nil {
		log.Printf("%s -> %s: %v", s.Name, to, err)
		// Only the words: a doom or falter over there is not one of this service.
		return res, errors.New(err.Error())
	}
	return res, nil
}

// ---- To and from the real network ----

// origin returns the scheme, host and port, or "" if it is not an address on the web.
func origin(u *url.URL) string {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func (s *service) sendOutside(ctx context.Context, to string, req Request) (Response, error) {
	allowed := func(u *url.URL) error {
		if o := origin(u); o == "" || !s.calls[o] {
			return fmt.Errorf("'%s' may not call '%s'", s.Name, u.Redacted())
		}
		return nil
	}
	u, err := url.Parse(to)
	if err != nil {
		return Response{}, errors.New("this is not a valid address")
	}
	if err := allowed(u); err != nil {
		return Response{}, err
	}
	if req.Path != "" {
		u.Path, u.RawPath = "/"+strings.TrimPrefix(req.Path, "/"), ""
	}
	if req.Query != "" {
		u.RawQuery = req.Query
	}
	hr, err := http.NewRequestWithContext(ctx, req.Method, u.String(), strings.NewReader(req.Body))
	if err != nil {
		return Response{}, err
	}
	if req.Type != "" {
		hr.Header.Set("Content-Type", req.Type)
	}
	if req.Name != "" {
		hr.Header.Set("Content-Disposition", disposition(req.Name))
	}
	client := *s.realm.client
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return allowed(next.URL)
	}
	res, err := client.Do(hr)
	if err != nil {
		return Response{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err == nil && len(body) > maxBody {
		err = errors.New("the response is too large")
	}
	return Response{Status: res.StatusCode, Body: string(body), Type: res.Header.Get("Content-Type"),
		Name: cmp.Or(nameIn(res.Header.Get("Content-Disposition")), fileName(res.Request.URL.Path))}, err
}

// Handler lets the real network send requests to a service.
func (r *Realm) Handler(to string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, hr.Body, maxBody))
		if err != nil {
			http.Error(w, "the request is too large or broke off", http.StatusRequestEntityTooLarge)
			return
		}
		res, err := r.Send(hr.Context(), to, Request{
			Method: hr.Method, Path: hr.URL.Path, Query: hr.URL.RawQuery, Body: string(body), Type: hr.Header.Get("Content-Type"),
			Name: nameIn(hr.Header.Get("Content-Disposition")),
		})
		if err != nil {
			log.Printf("%s %s: %v", hr.Method, hr.URL.Path, err) // details stay here
			status := http.StatusBadGateway
			if errors.Is(err, context.DeadlineExceeded) {
				status = http.StatusGatewayTimeout
			}
			http.Error(w, http.StatusText(status), status)
			return
		}
		if res.Type == "" {
			res.Type = "text/plain; charset=utf-8"
		}
		w.Header().Set("Content-Type", res.Type)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if res.Name != "" {
			w.Header().Set("Content-Disposition", disposition(res.Name))
		}
		if res.allow != "" {
			w.Header().Set("Allow", res.allow)
		}
		w.WriteHeader(res.Status)
		io.WriteString(w, res.Body)
	})
}

// prefixed puts a text in front of every line.
type prefixed struct {
	prefix string
	w      io.Writer
}

func (p *prefixed) Write(data []byte) (int, error) {
	text := strings.ReplaceAll(strings.TrimSuffix(string(data), "\n"), "\n", "\n"+p.prefix)
	var b bytes.Buffer
	b.WriteString(p.prefix + text + "\n")
	if _, err := p.w.Write(b.Bytes()); err != nil {
		return 0, err
	}
	return len(data), nil
}
