// Package server exposes the memory store over HTTP.
//
// The surface deliberately mirrors the OpenCode Desktop sidecar conventions:
// loopback-only binding, HTTP Basic auth (username "opencode", password), CORS
// for the oc://renderer origin, and a /healthz endpoint the host can poll.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"opencode-memory/internal/store"
)

const Version = "1.0.0"

// Options configures the HTTP listener.
type Options struct {
	Host     string
	Port     int
	Password string // if empty, loopback requests are allowed without auth
	DB       *store.Store
	Logger   *log.Logger
}

// Server is the HTTP API for the memory store.
type Server struct {
	opts Options
	mux  *http.ServeMux
	srv  *http.Server
}

// New creates a Server but does not start listening yet.
func New(opts Options) *Server {
	s := &Server{opts: opts, mux: http.NewServeMux()}
	s.routes()
	return s
}

// Listen binds the listener. Returns the effective address (useful when Port==0).
func (s *Server) Listen() (net.Addr, error) {
	addr := net.JoinHostPort(s.opts.Host, strconv.Itoa(s.opts.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	s.srv = &http.Server{Handler: s.mux}
	go func() {
		if err := s.srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.opts.Logger.Printf("server error: %v", err)
		}
	}()
	return ln.Addr(), nil
}

// Stop gracefully shuts the server down.
func (s *Server) Stop() error {
	if s.srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return s.srv.Shutdown(ctx)
}

func (s *Server) routes() {
	reg := func(pattern string, h http.HandlerFunc) {
		s.mux.HandleFunc(pattern, s.wrap(h))
	}
	// Preflight: method-specific pattern "OPTIONS /" matches any path.
	s.mux.HandleFunc("OPTIONS /", s.handlePreflight)
	reg("GET /healthz", s.handleHealth)
	reg("GET /api/memories", s.handleList)
	reg("POST /api/memories", s.handleCreate)
	reg("GET /api/memories/{id}", s.handleGet)
	reg("PATCH /api/memories/{id}", s.handleUpdate)
	reg("DELETE /api/memories/{id}", s.handleDelete)
	reg("GET /api/recall", s.handleRecall)
	reg("GET /api/projects", s.handleProjects)
	reg("GET /api/stats", s.handleStats)
	reg("POST /api/prune", s.handlePrune)
	reg("GET /api/export", s.handleExport)
	reg("POST /api/import", s.handleImport)
	reg("GET /api/kv/{key}", s.handleKVGet)
	reg("PUT /api/kv/{key}", s.handleKVSet)
	reg("DELETE /api/kv/{key}", s.handleKVDelete)
}

// wrap applies auth + CORS to every route.
func (s *Server) wrap(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.cors(w, r)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !s.authorized(r) {
			w.Header().Set("WWW-Authenticate", `Basic realm="opencode-memory"`)
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		h(w, r)
	}
}

func (s *Server) cors(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "oc://renderer")
	h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	h.Set("Access-Control-Max-Age", "86400")
}

func (s *Server) authorized(r *http.Request) bool {
	if s.opts.Password == "" {
		return true
	}
	user, pass, ok := r.BasicAuth()
	if !ok || user != "opencode" {
		return false
	}
	return constantTimeEqual(pass, s.opts.Password)
}

// constantTimeEqual avoids leaking password comparison timing.
func constantTimeEqual(a, b string) bool {
	// Length check first is fine: both sides are local inputs.
	if len(a) != len(b) {
		return false
	}
	ba, bb := []byte(a), []byte(b)
	var v byte
	for i := range ba {
		v |= ba[i] ^ bb[i]
	}
	return v == 0
}

func (s *Server) handlePreflight(w http.ResponseWriter, r *http.Request) {
	s.cors(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"service": "opencode-memory",
		"version": Version,
	})
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	var n store.NewMemory
	if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	m, err := s.opts.DB.Create(n)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	m, err := s.opts.DB.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	var u store.UpdateMemory
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	m, err := s.opts.DB.Update(r.PathValue("id"), u)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.DB.Delete(r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	mems, err := s.opts.DB.List(store.ListOptions{
		Project: q.Get("project"),
		Session: q.Get("session"),
		Kind:    q.Get("kind"),
		Query:   q.Get("q"),
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, mems)
}

func (s *Server) handleRecall(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	minImp, _ := strconv.Atoi(q.Get("min_importance"))
	mems, err := s.opts.DB.Recall(q.Get("q"), q.Get("project"), limit, minImp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, mems)
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.opts.DB.Projects()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, projects)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.opts.DB.Stats()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	st.DBPath = s.opts.DB.Path()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePrune(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OlderThanDays *int `json:"older_than_days"`
		MinImportance int  `json:"min_importance"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	days := 90
	if body.OlderThanDays != nil && *body.OlderThanDays >= 0 {
		days = *body.OlderThanDays
	}
	cutoff := time.Now().AddDate(0, 0, -days)
	n, err := s.opts.DB.Prune(cutoff, body.MinImportance)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	lines, err := s.opts.DB.ExportLines()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	n, err := s.opts.DB.ImportReader(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": n})
}

func (s *Server) handleKVGet(w http.ResponseWriter, r *http.Request) {
	val, ok, err := s.opts.DB.KVGet(r.PathValue("key"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "key not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": r.PathValue("key"), "value": val})
}

func (s *Server) handleKVSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if err := s.opts.DB.KVSet(r.PathValue("key"), body.Value); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleKVDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.DB.KVDelete(r.PathValue("key")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

// PasswordFromEnv resolves the password from env or falls back to a generated
// one persisted in the store via the kv table (so restarts stay stable).
func PasswordFromEnv(db *store.Store, envName, generated string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		return v, nil
	}
	if existing, ok, err := db.KVGet("auth.password"); err == nil && ok && existing != "" {
		return existing, nil
	}
	_ = db.KVSet("auth.password", generated)
	return generated, nil
}