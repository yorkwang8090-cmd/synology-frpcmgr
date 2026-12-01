package web

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

const dsmAuthenticateCGI = "/usr/syno/synoman/webman/modules/authenticate.cgi"

// VerifyDSMAuth verifies that the current CGI request belongs to a logged-in
// Synology DSM administrator via Synology's official authenticate.cgi.
func VerifyDSMAuth() (string, error) {
	if os.Getenv("FRPCMGR_SKIP_DSM_AUTH") == "1" {
		return "test-admin", nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, dsmAuthenticateCGI)
	// Inherit full CGI environment (HTTP_COOKIE, REMOTE_ADDR, SERVER_ADDR, HTTP_X_SYNO_TOKEN, etc.)
	cmd.Env = os.Environ()
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("DSM 身份校验失败")
	}
	user := strings.TrimSpace(string(out))
	if user == "" {
		return "", fmt.Errorf("未登录 Synology DSM")
	}

	if !isAdminUser(user) {
		return "", fmt.Errorf("仅限 DSM 管理员 (administrators) 访问")
	}
	return user, nil
}

func isAdminUser(user string) bool {
	if user == "root" {
		return true
	}
	// Check via `id -Gn <user>` first
	if out, err := exec.Command("id", "-Gn", user).Output(); err == nil {
		for _, g := range strings.Fields(string(out)) {
			if g == "administrators" {
				return true
			}
		}
		return false
	}
	// Fallback: parse /etc/group
	data, err := os.ReadFile("/etc/group")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "administrators:") {
			parts := strings.Split(line, ":")
			if len(parts) >= 4 {
				for _, m := range strings.Split(parts[3], ",") {
					if strings.TrimSpace(m) == user {
						return true
					}
				}
			}
		}
	}
	return false
}

// NewCGIHandler returns an http.Handler designed to run behind Synology DSM's
// /webman/3rdparty/frpcmgr/index.cgi. Every request is authenticated via DSM's
// authenticate.cgi; static assets are served from the embedded FS, and /api/*
// requests are proxied to the local-only Unix socket daemon.
func NewCGIHandler(socketPath string) http.Handler {
	sub, _ := fs.Sub(staticFS, "static")
	fileServer := http.FileServer(http.FS(sub))

	targetURL, _ := url.Parse("http://unix")
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	proxy.Transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		writeErr(w, http.StatusBadGateway, "后台守护进程未运行，请在套件中心启动「FRP 管理器」")
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent clickjacking outside DSM itself
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		user, err := VerifyDSMAuth()
		if err != nil {
			writeErr(w, http.StatusUnauthorized, err.Error()+"，请通过群晖 DSM 管理员账号登录后从桌面打开本应用")
			return
		}

		// Determine logical path from ?_path=... (works reliably regardless of nginx PATH_INFO config)
		q := r.URL.Query()
		logicalPath := q.Get("_path")
		if logicalPath == "" {
			p := r.URL.Path
			for _, cgiName := range []string{"api.cgi", "index.cgi"} {
				if idx := strings.Index(p, cgiName); idx >= 0 {
					p = p[idx+len(cgiName):]
					break
				}
			}
			logicalPath = p
		}
		if logicalPath == "" {
			logicalPath = "/"
		}
		if !strings.HasPrefix(logicalPath, "/") {
			logicalPath = "/" + logicalPath
		}

		q.Del("_path")
		q.Del("SynoToken")
		r.URL.Path = logicalPath
		r.URL.RawQuery = q.Encode()

		if strings.HasPrefix(logicalPath, "/api/") {
			r.Header.Set("X-DSM-User", user)
			proxy.ServeHTTP(w, r)
			return
		}

		// Serve embedded static UI assets (fallback)
		w.Header().Set("Cache-Control", "no-store")
		fileServer.ServeHTTP(w, r)
	})
}
