package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed schema.sql
var schemaSQL string

//go:embed docs/agent-hub/index.txt
var agentHubIndex string

//go:embed docs/agent-hub/archive.txt
var agentHubArchive string

//go:embed static/*
var staticFS embed.FS

const (
	appName   = "aoc"
	appDomain = "aoc.sondoha.com"

	// appDBPath is the regular SQLite database. Tests must never open it; they
	// resolve a separate database under .tmp through GBASE_TEST_DB.
	appDBPath = "data.db"
)

func main() {
	log.SetFlags(0)

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agent-hub":
			if len(os.Args) != 3 {
				printAgentHubUsage()
				os.Exit(2)
			}
			switch os.Args[2] {
			case "token":
				runAgentHubToken()
			case "rotate":
				runAgentHubRotate()
			default:
				printAgentHubUsage()
				os.Exit(2)
			}
			return
		default:
			printAgentHubUsage()
			os.Exit(2)
		}
	}

	sockPath := os.Getenv("SOCK_PATH")
	if sockPath == "" {
		sockPath = "./app.sock"
	}
	if err := os.RemoveAll(sockPath); err != nil {
		log.Fatalf("remove socket: %v", err)
	}

	listener, err := net.Listen("unix", sockPath)
	if err != nil {
		log.Fatalf("listen unix %s: %v", sockPath, err)
	}
	if err := os.Chmod(sockPath, 0660); err != nil {
		_ = listener.Close()
		log.Fatalf("chmod socket 0660: %v", err)
	}
	group, err := user.LookupGroup("www-data")
	if err != nil {
		_ = listener.Close()
		log.Fatalf("socket group lookup failed: www-data group is missing (install it or run as a user in that group): %v", err)
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil {
		_ = listener.Close()
		log.Fatalf("socket group www-data has invalid gid %q: %v", group.Gid, err)
	}
	if err := os.Chown(sockPath, -1, gid); err != nil {
		log.Printf("cannot set socket group www-data (gid %d): %v; falling back to mode 0666", gid, err)
		if err := os.Chmod(sockPath, 0666); err != nil {
			_ = listener.Close()
			log.Fatalf("chmod socket 0666 fallback: %v", err)
		}
	}

	server := &http.Server{
		Handler:           newHandler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		signal.Stop(sigCh)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			log.Printf("server shutdown: %v", err)
		}
	}()

	log.Printf("listening on unix socket %s", sockPath)
	err = server.Serve(listener)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
	<-shutdownDone
	if err := os.RemoveAll(sockPath); err != nil {
		log.Printf("remove socket on shutdown: %v", err)
	}
}


func printAgentHubUsage() {
	fmt.Println("usage: agent-hub token")
	fmt.Println("       agent-hub rotate")
}

func appBaseDir() string {
	exe, err := os.Executable()
	if err == nil {
		if p, err := filepath.EvalSymlinks(exe); err == nil {
			exe = p
		}
		return filepath.Dir(exe)
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

func agentHubTokenPath() string {
	return filepath.Join(appBaseDir(), ".tmp", "agent-hub", "token")
}

func runAgentHubToken() {
	data, err := os.ReadFile(agentHubTokenPath())
	token := strings.TrimSpace(string(data))
	if err != nil || token == "" {
		fmt.Println("agent hub is not set up; run ./install/install.sh")
		os.Exit(1)
	}
	fmt.Printf("https://%s/agent-hub/%s/index.txt\n", appDomain, token)
	os.Exit(0)
}

func runAgentHubRotate() {
	dir := filepath.Join(appBaseDir(), ".tmp", "agent-hub")
	if err := os.MkdirAll(dir, 0755); err != nil {
		fmt.Fprintln(os.Stderr, "could not set up agent hub")
		os.Exit(1)
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		fmt.Fprintln(os.Stderr, "could not generate token")
		os.Exit(1)
	}
	token := hex.EncodeToString(buf)
	path := filepath.Join(dir, "token")
	tmp, err := os.CreateTemp(dir, ".token-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not write token")
		os.Exit(1)
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(token + "\n"); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "could not write token")
		os.Exit(1)
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "could not write token")
		os.Exit(1)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "could not write token")
		os.Exit(1)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "could not write token")
		os.Exit(1)
	}
	fmt.Printf("https://%s/agent-hub/%s/index.txt\n", appDomain, token)
	os.Exit(0)
}

// noDirFS wraps an fs.FS so directory opens fail, which disables directory
// listings while still serving individual files from the embedded static tree.
type noDirFS struct{ fs fs.FS }

func (n noDirFS) Open(name string) (fs.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.IsDir() {
		f.Close()
		return nil, fs.ErrNotExist
	}
	for _, seg := range strings.Split(name, "/") {
		if seg != "" && strings.HasPrefix(seg, ".") {
			f.Close()
			return nil, fs.ErrNotExist
		}
	}
	return f, nil
}

func newHandler() http.Handler {
	staticContent, err := fs.Sub(staticFS, "static")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}
	indexHTML, err := fs.ReadFile(staticContent, "index.html")
	if err != nil {
		log.Fatalf("read index.html: %v", err)
	}
	fileServer := http.FileServer(http.FS(noDirFS{staticContent}))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.HandleFunc("GET /agent-hub/", handleAgentHubStatus)
	mux.HandleFunc("GET /agent-hub/index.txt", handleAgentHubIndex)
	mux.HandleFunc("GET /agent-hub/archive.txt", handleAgentHubArchive)
	mux.HandleFunc("GET /agent-hub/{token}", handleAgentHubToken)
	mux.HandleFunc("GET /agent-hub/{token}/", handleAgentHubToken)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(indexHTML)
			return
		}
		raw := r.URL.Path
		rel := strings.TrimPrefix(path.Clean(raw), "/")
		if rel == "" || rel == "." {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(indexHTML)
			return
		}
		for _, seg := range strings.Split(rel, "/") {
			if seg == "" {
				continue
			}
			if strings.HasPrefix(seg, ".") {
				http.NotFound(w, r)
				return
			}
		}
		fileServer.ServeHTTP(w, r)
	})
	// Wrap the mux so traversal attempts are answered with 404 before
	// ServeMux can redirect them.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "..") || strings.Contains(r.URL.RawPath, "..") {
			http.NotFound(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

// domainHost reports whether the request appears to come through the app's own
// domain, so the unlisted hub can be gated on the token path there.
func domainHost(r *http.Request) bool {
	host := r.Host
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	return host != "" && strings.EqualFold(host, appDomain)
}

// agentHubToken reads the unlisted hub token from its git-ignored, owner-only
// file. It returns an empty string when the file is missing or unreadable.
func agentHubToken() string {
	data, err := os.ReadFile(".tmp/agent-hub/token")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// handleAgentHubStatus reports this app's read-only local agent-hub state.
// It never dispatches work or exposes private paths. Through the app's domain
// the unlisted hub is only reachable under the token path, so the plain status
// path is hidden there.
func handleAgentHubStatus(w http.ResponseWriter, r *http.Request) {
	if domainHost(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = fmt.Fprintf(w, "app: %s\ndomain: %s\nstatus: ok\nloop: docs/loop-state.md\nreview: scripts/review.sh\n",
		appName, appDomain)
}

func handleAgentHubIndex(w http.ResponseWriter, r *http.Request) {
	if domainHost(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if data, err := os.ReadFile("docs/agent-hub/index.txt"); err == nil && len(data) > 0 {
		_, _ = w.Write(data)
		return
	}
	_, _ = w.Write([]byte(agentHubIndex))
}

func handleAgentHubArchive(w http.ResponseWriter, r *http.Request) {
	if domainHost(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if data, err := os.ReadFile("docs/agent-hub/archive.txt"); err == nil && len(data) > 0 {
		_, _ = w.Write(data)
		return
	}
	_, _ = w.Write([]byte(agentHubArchive))
}

// handleAgentHubToken serves the unlisted hub content under the token path.
// The token must match the stored value byte-for-byte; any mismatch or unknown
// suffix is answered with 404 so the hub stays unlisted.
func handleAgentHubToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")

	token := r.PathValue("token")
	stored := agentHubToken()
	if stored == "" || token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(stored)) != 1 {
		http.NotFound(w, r)
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, "/agent-hub/"+token)
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		rest = "index.txt"
	}

	var relPath string
	switch {
	case rest == "index.txt":
		relPath = "docs/agent-hub/index.txt"
		if data, err := os.ReadFile(relPath); err == nil && len(data) > 0 {
			_, _ = w.Write(data)
			return
		}
		_, _ = w.Write([]byte(agentHubIndex))
		return
	case rest == "archive.txt":
		relPath = "docs/agent-hub/archive.txt"
		if data, err := os.ReadFile(relPath); err == nil && len(data) > 0 {
			_, _ = w.Write(data)
			return
		}
		_, _ = w.Write([]byte(agentHubArchive))
		return
	case rest == "docs/loop-state.md" || rest == "loop-state.md":
		if data, err := os.ReadFile("docs/loop-state.md"); err == nil && len(data) > 0 {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
		return
	case rest == "scripts/review.sh" || rest == "review.sh":
		if data, err := os.ReadFile("scripts/review.sh"); err == nil && len(data) > 0 {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
		return
	case strings.HasPrefix(rest, "review/") || strings.HasPrefix(rest, "reviews/"):
		name := strings.TrimPrefix(rest, "review/")
		name = strings.TrimPrefix(name, "reviews/")
		if strings.Contains(name, "/") || !strings.HasSuffix(name, ".txt") {
			http.NotFound(w, r)
			return
		}
		n := strings.TrimSuffix(name, ".txt")
		if n == "" || strings.Trim(n, "0123456789") != "" {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join("docs", "agent-hub", "reviews", name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
		return
	default:
		http.NotFound(w, r)
		return
	}
}

