package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/pprof"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

const defaultPProfAddr = "127.0.0.1:6060"

func startPProfServer(ctx context.Context, cfg config.EnvPProf) {
	if !cfg.Enabled {
		return
	}
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = defaultPProfAddr
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logx.Warn(ctx, "pprof server shutdown error", "error", err)
		}
	}()

	go func() {
		if host, _, err := net.SplitHostPort(addr); err == nil && host != "127.0.0.1" && host != "localhost" && host != "::1" {
			logx.Warn(ctx, "pprof server listening on non-loopback address; restrict network access", "addr", addr)
		}
		logx.Info(ctx, "pprof server starting", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logx.Error(ctx, "pprof server error", "error", err)
		}
	}()
}
