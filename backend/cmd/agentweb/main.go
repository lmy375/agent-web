// Command agentweb serves the chat API and the built frontend from one process.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lmy375/agent-web/agent-one"
	"github.com/lmy375/agent-web/backend/internal/config"
	"github.com/lmy375/agent-web/backend/internal/server"
)

func main() {
	cfg := config.Load()
	if err := os.MkdirAll(cfg.RootDir, 0o755); err != nil {
		log.Fatalf("cannot create root dir %s: %v", cfg.RootDir, err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		log.Fatalf("cannot create data dir %s: %v", cfg.DataDir, err)
	}
	// Every thread runs with this user's full shell and filesystem access, so
	// an address anyone else can reach has to be behind a password.
	if cfg.Password == "" && !cfg.IsLoopback() && !cfg.AllowNoAuth {
		log.Fatalf("refusing to bind %s with no AGENT_WEB_PASSWORD set; use a loopback host or AGENT_WEB_ALLOW_NO_AUTH=true", cfg.Host)
	}

	svc, err := agentone.New(cfg.Config)
	if err != nil {
		log.Fatalf("cannot open agent service: %v", err)
	}
	defer svc.Close()

	address := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	httpServer := &http.Server{
		Addr:              address,
		Handler:           server.New(cfg, svc),
		ReadHeaderTimeout: 10 * time.Second,
		// Streams are open for as long as a browser tab is, so no write deadline.
	}

	go func() {
		agents := "all"
		if len(cfg.Agents) > 0 {
			names := make([]string, len(cfg.Agents))
			for i, kind := range cfg.Agents {
				names[i] = string(kind)
			}
			agents = strings.Join(names, ",")
		}
		log.Printf("agent-web listening on http://%s (agents: %s)", address, agents)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server failed: %v", err)
		}
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	<-signals

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
