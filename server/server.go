// SPDX-License-Identifier: MIT

// Package server exposes the blockchain Registry over HTTP using Gin.
package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pat3icki/glint/pkg/blockchain"
)

// Caller is the slice of *blockchain.Registry the server needs. Depending on
// an interface lets handler tests use a fake instead of an RPC node.
type Caller interface {
	Call(ctx context.Context, flavourName, method string, params any) ([]byte, error)
	Lookup(flavourName string) (blockchain.Plugin, error)
	All() []blockchain.Plugin
}

// Config controls the HTTP server. Zero values are replaced by defaults in New.
type Config struct {
	Addr            string        // default ":8080"
	ReadTimeout     time.Duration // default 10s
	WriteTimeout    time.Duration // default 30s; keep above CallTimeout
	CallTimeout     time.Duration // default 15s, per Registry.Call
	MaxBodyBytes    int64         // default 1 MiB
	ShutdownTimeout time.Duration // default 10s
	Debug           bool          // false selects gin.ReleaseMode
}

// Server is the HTTP API.
type Server struct {
	cfg    Config
	caller Caller
	log    *slog.Logger
	engine *gin.Engine
	http   *http.Server
}

// New builds a Server. It does not listen until Run is called.
func New(cfg Config, c Caller, log *slog.Logger) *Server {
	if cfg.Addr == "" {
		cfg.Addr = ":8080"
	}
	if cfg.ReadTimeout == 0 {
		cfg.ReadTimeout = 10 * time.Second
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	if cfg.CallTimeout == 0 {
		cfg.CallTimeout = 15 * time.Second
	}
	if cfg.MaxBodyBytes == 0 {
		cfg.MaxBodyBytes = 1 << 20
	}
	if cfg.ShutdownTimeout == 0 {
		cfg.ShutdownTimeout = 10 * time.Second
	}
	if log == nil {
		log = slog.Default()
	}

	if cfg.Debug {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	// gin.New rather than gin.Default: Default installs gin's own stdout
	// logger, and this repo logs with slog.
	engine := gin.New()
	_ = engine.SetTrustedProxies(nil) // ignore X-Forwarded-For unless configured

	s := &Server{cfg: cfg, caller: c, log: log, engine: engine}
	engine.Use(gin.Recovery(), s.accessLog())
	s.routes()

	s.http = &http.Server{
		Addr:              cfg.Addr,
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
	}
	return s
}

// Handler exposes the router for httptest.
func (s *Server) Handler() http.Handler { return s.engine }

// Run blocks until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	errc := make(chan error, 1)
	go func() { errc <- s.http.ListenAndServe() }()

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
		defer cancel()
		return s.http.Shutdown(sctx)
	}
}

func (s *Server) accessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		s.log.Info("http",
			"method", c.Request.Method,
			"path", c.FullPath(), // route template: avoids high-cardinality logs
			"status", c.Writer.Status(),
			"dur", time.Since(start),
		)
	}
}
