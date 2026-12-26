// Package web serves the private web app: the exported Next.js pages plus a
// small JSON API over the service, behind a single-user sign-in.
package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/noahnghg/WiseXpense/server/internal/service"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

type Store = *store.Store

type Config struct {
	Password string
	// Insecure allows plain http, for use on localhost only.
	Insecure bool
	// ClientIPHeader is set by a trusted proxy (Fly.io: "Fly-Client-IP").
	// Leave it empty without one, or callers could pick their own address.
	ClientIPHeader string
	Files          fs.FS // the exported web app
}

type Server struct {
	svc    *service.Service
	store  Store
	auth   *auth
	assets map[string]*asset
}

func New(svc *service.Service, st Store, cfg Config) (*Server, error) {
	if len(cfg.Password) < MinPasswordLength {
		return nil, fmt.Errorf("WISEXPENSE_PASSWORD must be at least %d characters", MinPasswordLength)
	}
	assets, err := loadAssets(cfg.Files)
	if err != nil {
		return nil, fmt.Errorf("load web app: %w", err)
	}
	return &Server{
		svc: svc, store: st, assets: assets,
		auth: &auth{
			store: st, passHash: sha256.Sum256([]byte(cfg.Password)), secure: !cfg.Insecure,
			ipHeader: cfg.ClientIPHeader, now: time.Now, failures: map[string][]time.Time{},
		},
	}, nil
}

type handler func(http.ResponseWriter, *http.Request) error

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	open := func(pattern string, h handler) { mux.Handle(pattern, api(h)) }
	private := func(pattern string, h handler) { mux.Handle(pattern, api(s.requireSession(h))) }

	mux.HandleFunc("GET /healthz", s.health)
	open("GET /api/session", s.session)
	open("POST /api/login", s.login)

	private("POST /api/logout", s.logout)
	private("POST /api/logout-all", s.logoutAll)
	private("POST /api/two-factor/setup", s.twoFactorSetup)
	private("POST /api/two-factor/enable", s.twoFactorEnable)
	private("POST /api/two-factor/disable", s.twoFactorDisable)
	private("GET /api/overview", s.overview)
	private("GET /api/transactions", s.transactions)
	private("GET /api/insights", s.insights)
	private("GET /api/recurring", s.recurring)
	private("GET /api/export.csv", s.export)
	private("POST /api/ask", s.ask)
	private("POST /api/sync", s.sync)
	private("POST /api/connect", s.connect)
	private("POST /api/category", s.setCategory)
	private("PUT /api/budgets", s.setBudget)
	private("POST /api/goals", s.saveGoal)
	private("PUT /api/goals/{id}", s.saveGoal)
	private("DELETE /api/goals/{id}", s.deleteGoal)
	open("/api/", func(http.ResponseWriter, *http.Request) error {
		return &apiError{http.StatusNotFound, "not_found", "No such endpoint."}
	})
	mux.HandleFunc("/", s.static)

	return s.headers(http.NewCrossOriginProtection().Handler(mux))
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'") // pages replace this
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		if s.auth.secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireSession(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		ok, err := s.auth.signedIn(r)
		if err != nil {
			return err
		}
		if !ok {
			return &apiError{http.StatusUnauthorized, "signed_out", "Please sign in."}
		}
		return h(w, r)
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if _, _, err := s.store.Counts(ctx); err != nil {
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok\n"))
}

type apiError struct {
	status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func badRequest(msg string) error {
	return &apiError{http.StatusBadRequest, "invalid", msg}
}

// api runs a handler and turns its error into a JSON response. Unexpected
// errors are logged, never shown.
func api(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		err := h(w, r)
		if err == nil {
			return
		}
		var ae *apiError
		if !errors.As(err, &ae) {
			ae = fromStatus(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(ae.status)
		json.NewEncoder(w).Encode(ae)
	})
}

// fromStatus maps the service's gRPC errors, which are written for the user.
func fromStatus(err error) *apiError {
	st, ok := status.FromError(err)
	if ok {
		switch st.Code() {
		case codes.InvalidArgument:
			return &apiError{http.StatusBadRequest, "invalid", st.Message()}
		case codes.NotFound:
			return &apiError{http.StatusNotFound, "not_found", st.Message()}
		case codes.FailedPrecondition:
			return &apiError{http.StatusConflict, "unavailable", st.Message()}
		case codes.Unavailable:
			return &apiError{http.StatusBadGateway, "upstream", st.Message()}
		}
	}
	slog.Error("web request failed", "err", err)
	return &apiError{http.StatusInternalServerError, "internal", "Something went wrong. Check the server log."}
}

func reply(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		return &apiError{http.StatusUnsupportedMediaType, "invalid", "Send JSON."}
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return badRequest("That request couldn't be read.")
	}
	return nil
}
