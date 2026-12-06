// Package server serves the account web UI and both ApiaryPost APIs.
package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/C01-JNU/apiarypost/config"
	"github.com/C01-JNU/apiarypost/internal/ap"
	"github.com/C01-JNU/apiarypost/internal/connlimit"
	"github.com/C01-JNU/apiarypost/internal/logger"
)

// Listen serves one HTTP listener until its context is canceled.
func Listen(ctx context.Context, store *ap.Store) error {
	setCORSOrigins()
	setAllowedHosts()

	ln, err := net.Listen("tcp", config.HTTPListen)
	if err != nil {
		return err
	}
	defer ln.Close()

	srv := &http.Server{
		Handler:           newHandler(store),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	stopped := make(chan struct{})
	cancelShutdown := context.AfterFunc(ctx, func() {
		defer close(stopped)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(shutdownCtx) != nil {
			_ = srv.Close()
		}
	})
	defer cancelShutdown()

	listener := connlimit.Listener("http", ln, connlimit.Max)
	logger.Log().Infof("[http] listening on %s", ln.Addr())
	if config.UITLSCert != "" {
		err = srv.ServeTLS(listener, config.UITLSCert, config.UITLSKey)
	} else {
		err = srv.Serve(listener)
	}
	if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
		<-stopped
		return nil
	}
	return err
}

func newHandler(store *ap.Store) http.Handler {
	mux := http.NewServeMux()
	store.Register(mux)

	root := config.Webroot
	ui := root + "ap/"
	redirectToUI := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, ui, http.StatusTemporaryRedirect)
	}
	mux.HandleFunc("GET "+root+"{$}", redirectToUI)
	mux.HandleFunc("GET "+root+"ap", redirectToUI)
	if root != "/" {
		mux.HandleFunc("GET "+strings.TrimSuffix(root, "/"), redirectToUI)
	}
	mux.HandleFunc("GET "+root+"livez", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET "+root+"readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := store.Ping(r.Context()); err != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	return middleWareFunc(mux.ServeHTTP)
}

func middleWareFunc(next http.HandlerFunc) http.HandlerFunc {
	apiPrefix := config.Webroot + "ap/api/"
	return func(w http.ResponseWriter, r *http.Request) {
		if !hostAccessControl(r) {
			http.Error(w, "Blocked due to disallowed Host header", http.StatusForbidden)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-src 'self' about:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, apiPrefix) {
			w.Header().Add("Vary", "Origin")
			if !corsOriginAccessControl(r) {
				http.Error(w, "Blocked due to CORS violation", http.StatusForbidden)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE")
					w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-CSRF-Token")
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
		}
		next(w, r)
	}
}
