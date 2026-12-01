package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"synology-frpcmgr/internal/config"
	"synology-frpcmgr/internal/manager"
	"synology-frpcmgr/internal/web"
)

var appVersion = "1.1.0"

func main() {
	cgiMode := flag.Bool("cgi", false, "Run as CGI handler behind Synology DSM web server")
	socketPath := flag.String("socket", "/var/packages/frpcmgr/var/frpcmgr.sock", "Unix domain socket path for daemon/CGI IPC")
	listenAddr := flag.String("listen", "", "Optional TCP listen address (empty = Unix socket only, recommended)")
	dataDir := flag.String("data-dir", "./data", "Directory for TOML configs, state, and logs")
	frpcBin := flag.String("frpc-bin", "/usr/local/bin/frpc", "Path to bundled frpc binary")
	flag.Parse()

	if *cgiMode || os.Getenv("GATEWAY_INTERFACE") != "" {
		handler := web.NewCGIHandler(*socketPath)
		if err := cgi.Serve(handler); err != nil {
			log.Fatalf("cgi serve error: %v", err)
		}
		return
	}

	store, err := config.NewStore(*dataDir)
	if err != nil {
		log.Fatalf("init store failed: %v", err)
	}

	mgr := manager.New(store, *frpcBin)
	mgr.StartAutoEnabled()

	srv := web.NewServer(store, mgr, appVersion)
	httpSrv := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	var ln net.Listener
	if *listenAddr != "" {
		ln, err = net.Listen("tcp", *listenAddr)
		if err != nil {
			log.Fatalf("listen tcp %s failed: %v", *listenAddr, err)
		}
		log.Printf("frpcmgr v%s listening on tcp %s (data=%s, frpc=%s)", appVersion, *listenAddr, *dataDir, *frpcBin)
	} else {
		if err := os.MkdirAll(filepath.Dir(*socketPath), 0o755); err != nil {
			log.Fatalf("create socket dir failed: %v", err)
		}
		_ = os.Remove(*socketPath)
		ln, err = net.Listen("unix", *socketPath)
		if err != nil {
			log.Fatalf("listen unix %s failed: %v", *socketPath, err)
		}
		// Restrict socket exclusively to the package user (no other local users or network access)
		if err := os.Chmod(*socketPath, 0o600); err != nil {
			log.Fatalf("chmod socket failed: %v", err)
		}
		log.Printf("frpcmgr v%s listening on unix %s (0600, zero TCP ports; data=%s, frpc=%s)", appVersion, *socketPath, *dataDir, *frpcBin)
	}

	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("received signal %v, shutting down...", sig)

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	mgr.Shutdown()
	if *listenAddr == "" {
		_ = os.Remove(*socketPath)
	}
	log.Printf("frpcmgr exited cleanly")
}
