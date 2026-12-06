package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/sec"
)

// whoisTTL is how long a caller lookup is reused for the same address.
const whoisTTL = time.Minute

// Server answers POST /read for callers Tailscale says are the same user as
// this machine, on untagged nodes. It logs time, caller, ref names and the
// outcome; never values.
type Server struct {
	SelfLogin string
	Whois     func(ctx context.Context, addr string) (Caller, error)
	Read      func(ctx context.Context, refs []string) (map[string]string, error)
	Log       *log.Logger
	Now       func() time.Time

	mu    sync.Mutex
	cache map[string]cachedCaller

	readMu sync.Mutex // one op read at a time, so the laptop asks once
}

type cachedCaller struct {
	c       Caller
	expires time.Time
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handler returns the relay's HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.health)
	mux.HandleFunc("/read", s.read)
	return mux
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	io.WriteString(w, "ok\n")
}

// caller looks up who is calling from remoteAddr, caching per IP.
func (s *Server) caller(ctx context.Context, remoteAddr string) (Caller, error) {
	ip, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		ip = remoteAddr
	}
	s.mu.Lock()
	if e, ok := s.cache[ip]; ok && s.now().Before(e.expires) {
		s.mu.Unlock()
		return e.c, nil
	}
	s.mu.Unlock()

	c, err := s.Whois(ctx, ip)
	if err != nil {
		return Caller{}, err
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]cachedCaller{}
	}
	now := s.now()
	for k, e := range s.cache { // drop stale entries
		if !now.Before(e.expires) {
			delete(s.cache, k)
		}
	}
	s.cache[ip] = cachedCaller{c: c, expires: now.Add(whoisTTL)}
	s.mu.Unlock()
	return c, nil
}

// allowed decides whether c may read: same login as this machine, untagged.
func (s *Server) allowed(c Caller) (bool, string) {
	switch {
	case len(c.Tags) > 0:
		return false, "tagged node (" + strings.Join(c.Tags, ",") + ")"
	case s.SelfLogin == "" || c.Login != s.SelfLogin:
		return false, "not this machine's user"
	}
	return true, ""
}

func (s *Server) logf(format string, args ...any) {
	if s.Log != nil {
		s.Log.Printf(format, args...)
	}
}

func writeJSON(w http.ResponseWriter, code int, v sec.ReadResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func quoteRefs(refs []string) string {
	q := make([]string, len(refs))
	for i, r := range refs {
		q[i] = strconv.Quote(r)
	}
	return "[" + strings.Join(q, " ") + "]"
}

func (s *Server) read(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, sec.ReadResponse{Error: "POST only"})
		return
	}
	c, err := s.caller(r.Context(), r.RemoteAddr)
	if err != nil {
		s.logf("read denied remote=%s reason=%q", r.RemoteAddr, "whois failed: "+err.Error())
		writeJSON(w, http.StatusForbidden, sec.ReadResponse{Error: "unknown caller"})
		return
	}
	who := fmt.Sprintf("caller=%s host=%s", c.Login, c.Host)
	if ok, why := s.allowed(c); !ok {
		s.logf("read denied %s reason=%q", who, why)
		writeJSON(w, http.StatusForbidden, sec.ReadResponse{Error: "not allowed: " + why})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, sec.MaxRelayBody)
	var req sec.ReadRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			s.logf("read rejected %s reason=%q", who, "body too large")
			writeJSON(w, http.StatusRequestEntityTooLarge, sec.ReadResponse{Error: fmt.Sprintf("body over %d bytes", sec.MaxRelayBody)})
			return
		}
		s.logf("read rejected %s reason=%q", who, "bad json")
		writeJSON(w, http.StatusBadRequest, sec.ReadResponse{Error: "body must be {\"refs\": [\"op://...\"]}"})
		return
	}
	switch {
	case len(req.Refs) == 0:
		s.logf("read rejected %s reason=%q", who, "no refs")
		writeJSON(w, http.StatusBadRequest, sec.ReadResponse{Error: "no refs"})
		return
	case len(req.Refs) > sec.MaxRelayRefs:
		s.logf("read rejected %s reason=%q", who, fmt.Sprintf("%d refs", len(req.Refs)))
		writeJSON(w, http.StatusBadRequest, sec.ReadResponse{Error: fmt.Sprintf("at most %d refs", sec.MaxRelayRefs)})
		return
	}
	for _, ref := range req.Refs {
		if err := sec.ValidateRef(ref); err != nil {
			s.logf("read rejected %s reason=%q", who, "bad ref")
			writeJSON(w, http.StatusBadRequest, sec.ReadResponse{Error: err.Error()})
			return
		}
	}

	s.readMu.Lock()
	vals, err := s.Read(r.Context(), req.Refs)
	s.readMu.Unlock()
	if err != nil {
		s.logf("read failed %s refs=%s error=%q", who, quoteRefs(req.Refs), err.Error())
		writeJSON(w, http.StatusBadGateway, sec.ReadResponse{Error: err.Error()})
		return
	}
	s.logf("read ok %s refs=%s", who, quoteRefs(req.Refs))
	writeJSON(w, http.StatusOK, sec.ReadResponse{Values: vals})
}
