package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path"
	"path/filepath"
	"sort"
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

	// leaderboard area: the CLI reads the session cookie from the environment or
	// an owner-only file, never from arguments or printed output.
	aocSessionEnv         = "AOC_SESSION"
	aocSessionFileEnv     = "AOC_SESSION_FILE"
	aocLeaderboardYear    = 2026
	aocLeaderboardID      = "1696953"
	aocLeaderboardBaseURL = "https://adventofcode.com"
	aocLeaderboardTTL     = 15 * time.Minute
	aocLeaderboardAgent   = "aoc.sondoha.com leaderboard CLI (+https://aoc.sondoha.com)"
	aocLeaderboardMaxBody = 2 << 20
)

func main() {
	log.SetFlags(0)

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agent-hub":
			if len(os.Args) != 3 {
				printUsage()
				os.Exit(2)
			}
			switch os.Args[2] {
			case "token":
				runAgentHubToken()
			case "rotate":
				runAgentHubRotate()
			default:
				printUsage()
				os.Exit(2)
			}
			return
		case "leaderboard":
			runLeaderboard(os.Args[2:])
			return
		default:
			printUsage()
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

func printUsage() {
	fmt.Println("usage: aoc agent-hub token|rotate")
	fmt.Println("       aoc leaderboard [--refresh]")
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

// leaderboard area: fetch, cache and summarize the configured private board.
// Errors are deliberately generic so a cookie, response body or filesystem
// path never reaches the terminal.

type leaderboardMember struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Stars       int    `json:"stars"`
	LocalScore  int    `json:"local_score"`
	GlobalScore int    `json:"global_score"`
	LastStarTS  int64  `json:"last_star_ts"`
}

type leaderboardData struct {
	Event   string                       `json:"event"`
	OwnerID int                          `json:"owner_id"`
	Members map[string]leaderboardMember `json:"members"`
}

type leaderboardCacheEntry struct {
	FetchedAt time.Time       `json:"fetched_at"`
	Body      json.RawMessage `json:"body"`
}

type leaderboardOptions struct {
	Cookie    string
	CachePath string
	Refresh   bool
	Now       time.Time
	Client    *http.Client
	BaseURL   string
	Year      int
	BoardID   string
}

func leaderboardCachePath() string {
	return filepath.Join(appBaseDir(), ".tmp", "aoc", "leaderboard-2026-1696953.json")
}

func printLeaderboardUsage() {
	fmt.Println("usage: aoc leaderboard [--refresh]")
	fmt.Println("Fetches and caches the AoC 2026 private leaderboard for 15 minutes.")
	fmt.Println("Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file (mode 0600).")
}

func runLeaderboard(args []string) {
	refresh := false
	for _, arg := range args {
		switch arg {
		case "--refresh":
			refresh = true
		case "-h", "--help":
			printLeaderboardUsage()
			return
		default:
			printLeaderboardUsage()
			os.Exit(2)
		}
	}

	cookie, err := readSessionCookieFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	lb, _, err := loadLeaderboard(ctx, leaderboardOptions{
		Cookie:    cookie,
		CachePath: leaderboardCachePath(),
		Refresh:   refresh,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(leaderboardSummary(lb, aocLeaderboardID))
}

// validSessionCookie trims surrounding whitespace and rejects values that
// could inject extra headers. It never includes the value in an error.
func validSessionCookie(raw string) (string, error) {
	cookie := strings.TrimSpace(raw)
	if cookie == "" {
		return "", errors.New("AoC session cookie is missing")
	}
	if strings.ContainsAny(cookie, "\r\n\t ;") {
		return "", errors.New("AoC session cookie contains invalid characters")
	}
	return cookie, nil
}

// readSessionCookieFrom prefers AOC_SESSION and falls back to an owner-only
// file. The file must be a regular 0600-style file; the path is never printed.
func readSessionCookieFrom(lookupEnv func(string) string) (string, error) {
	if raw := lookupEnv(aocSessionEnv); strings.TrimSpace(raw) != "" {
		return validSessionCookie(raw)
	}
	sessionPath := strings.TrimSpace(lookupEnv(aocSessionFileEnv))
	if sessionPath == "" {
		sessionPath = filepath.Join(appBaseDir(), ".tmp", "aoc", "session")
	}
	file, err := os.Open(sessionPath)
	if err != nil {
		return "", errors.New("AoC session cookie is missing")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", errors.New("AoC session file could not be read")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("AoC session file must be a regular owner-only file")
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return "", errors.New("AoC session file could not be read")
	}
	if len(data) > 4096 {
		return "", errors.New("AoC session file is too large")
	}
	return validSessionCookie(string(data))
}

func readLeaderboardCache(cachePath string, now time.Time, ttl time.Duration) ([]byte, bool) {
	if cachePath == "" {
		return nil, false
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return nil, false
	}
	var entry leaderboardCacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, false
	}
	if len(entry.Body) == 0 || entry.FetchedAt.IsZero() {
		return nil, false
	}
	age := now.Sub(entry.FetchedAt)
	if age < 0 || age >= ttl {
		return nil, false
	}
	return entry.Body, true
}

func writeLeaderboardCache(cachePath string, now time.Time, body []byte) error {
	if cachePath == "" {
		return nil
	}
	data, err := json.Marshal(leaderboardCacheEntry{
		FetchedAt: now,
		Body:      json.RawMessage(body),
	})
	if err != nil {
		return err
	}
	dir := filepath.Dir(cachePath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".leaderboard-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, cachePath); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func (o leaderboardOptions) endpoint() string {
	base := strings.TrimRight(o.BaseURL, "/")
	if base == "" {
		base = aocLeaderboardBaseURL
	}
	year := o.Year
	if year == 0 {
		year = aocLeaderboardYear
	}
	board := strings.TrimSpace(o.BoardID)
	if board == "" {
		board = aocLeaderboardID
	}
	return fmt.Sprintf("%s/%d/leaderboard/private/view/%s.json", base, year, board)
}

func fetchLeaderboard(ctx context.Context, client *http.Client, endpoint, cookie string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("could not build leaderboard request")
	}
	req.Header.Set("User-Agent", aocLeaderboardAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", "session="+cookie)

	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("could not reach Advent of Code")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("leaderboard request failed: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, aocLeaderboardMaxBody+1))
	if err != nil {
		return nil, errors.New("could not read leaderboard response")
	}
	if len(body) == 0 {
		return nil, errors.New("empty leaderboard response")
	}
	if len(body) > aocLeaderboardMaxBody {
		return nil, errors.New("leaderboard response is too large")
	}
	return body, nil
}

func parseLeaderboard(body []byte) (leaderboardData, error) {
	var lb leaderboardData
	if err := json.Unmarshal(body, &lb); err != nil || lb.Members == nil {
		return lb, errors.New("invalid leaderboard response; check that the AoC session cookie is valid")
	}
	return lb, nil
}

func loadLeaderboard(ctx context.Context, opts leaderboardOptions) (leaderboardData, bool, error) {
	cookie, err := validSessionCookie(opts.Cookie)
	if err != nil {
		return leaderboardData{}, false, err
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if !opts.Refresh {
		if body, ok := readLeaderboardCache(opts.CachePath, now, aocLeaderboardTTL); ok {
			if lb, err := parseLeaderboard(body); err == nil {
				return lb, true, nil
			}
		}
	}

	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	body, err := fetchLeaderboard(ctx, client, opts.endpoint(), cookie)
	if err != nil {
		return leaderboardData{}, false, err
	}
	lb, err := parseLeaderboard(body)
	if err != nil {
		return leaderboardData{}, false, err
	}
	_ = writeLeaderboardCache(opts.CachePath, now, body)
	return lb, false, nil
}

func leaderboardSummary(lb leaderboardData, boardID string) string {
	members := make([]leaderboardMember, 0, len(lb.Members))
	for _, m := range lb.Members {
		members = append(members, m)
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].LocalScore != members[j].LocalScore {
			return members[i].LocalScore > members[j].LocalScore
		}
		if members[i].Stars != members[j].Stars {
			return members[i].Stars > members[j].Stars
		}
		if members[i].Name != members[j].Name {
			return members[i].Name < members[j].Name
		}
		return members[i].ID < members[j].ID
	})

	event := strings.TrimSpace(lb.Event)
	if event == "" {
		event = strconv.Itoa(aocLeaderboardYear)
	}
	if strings.TrimSpace(boardID) == "" {
		boardID = aocLeaderboardID
	}

	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %s private leaderboard %s\n", event, boardID)
	fmt.Fprintf(&out, "%d member(s)\n", len(members))
	for i, m := range members {
		name := strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return ' '
			}
			return r
		}, strings.TrimSpace(m.Name))
		if name == "" {
			name = "(anonymous)"
		}
		fmt.Fprintf(&out, "%2d. %-24s %5d pts %2d stars\n", i+1, name, m.LocalScore, m.Stars)
	}
	return out.String()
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
