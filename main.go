package main

import (
	"bufio"
	"container/heap"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"math"
	"math/bits"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unsafe"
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
	aocSessionMaxLen      = 4096

	// day area: the CLI fetches one AoC puzzle page, extracts its readable text
	// and caches the page in an owner-only file.
	aocDayYear    = 2026
	aocDayCount   = 25
	aocDayBaseURL = "https://adventofcode.com"
	aocDayTTL     = time.Hour
	aocDayAgent   = "aoc.sondoha.com day CLI (+https://aoc.sondoha.com)"
	aocDayMaxBody = 2 << 20

	// input area: the CLI fetches one AoC puzzle input and caches it in an
	// owner-only file. The day solvers read that input.
	aocInputYear    = 2026
	aocInputCount   = 25
	aocInputBaseURL = "https://adventofcode.com"
	aocInputTTL     = 24 * time.Hour
	aocInputAgent   = "aoc.sondoha.com input CLI (+https://aoc.sondoha.com)"
	aocInputMaxBody = 4 << 20

	// submit area: the CLI solves a day from the cached puzzle and input and
	// posts each part once to AoC. It only runs inside OpenCode, stops on a
	// wrong or rate-limited answer, and keeps response bodies out of output.
	aocSubmitYear    = 2026
	aocSubmitBaseURL = "https://adventofcode.com"
	aocSubmitAgent   = "aoc.sondoha.com submit CLI (+https://aoc.sondoha.com)"
	aocSubmitMaxBody = 2 << 20
	aocOpenCodeEnv   = "OPENCODE"
	aocOpenCodeIDEnv = "OPENCODE_SESSION_ID"

	// daily area: a timer-friendly check that starts at day 8, keeps a small
	// owner-only state file and runs `opencode run "./aoc submit <day>"` once
	// per available day. It never fetches or prints cookies or response bodies.
	aocDailyFirstDay  = 8
	aocDailyHour      = 12
	aocDailyMinute    = 0
	aocDailyTimeout   = 15 * time.Minute
	aocDailyStateName = "daily-2026.json"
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
		case "day":
			runDay(os.Args[2:])
			return
		case "input":
			runInput(os.Args[2:])
			return
		case "solve":
			runSolve(os.Args[2:])
			return
		case "submit":
			runSubmit(os.Args[2:])
			return
		case "race":
			runRace(os.Args[2:])
			return
		case "daily":
			runDaily(os.Args[2:])
			return
		case "explain":
			runExplain(os.Args[2:])
			return
		case "wizard":
			runWizardCommand(os.Args[2:])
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
	fmt.Println("       aoc day <n> [--refresh]")
	fmt.Println("       aoc input <n> [--solve] [--refresh]")
	fmt.Println("       aoc solve 1|2|3|4|5|6|7|8|9|10|11|12 [--refresh]")
	fmt.Println("       aoc submit <n> [--refresh]")
	fmt.Println("       aoc race <n> [--refresh]")
	fmt.Println("       aoc daily [--run] [--wait]")
	fmt.Println("       aoc explain <n> [--refresh]")
	fmt.Println("       aoc wizard")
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

// session wizard area: guide the owner through saving the session cookie in an
// owner-only file. The cookie is never echoed, and errors stay generic so no
// cookie or filesystem path reaches the terminal.

func sessionFilePathFrom(lookupEnv func(string) string) string {
	if path := strings.TrimSpace(lookupEnv(aocSessionFileEnv)); path != "" {
		return path
	}
	return filepath.Join(appBaseDir(), ".tmp", "aoc", "session")
}

func printWizardUsage() {
	fmt.Println("usage: aoc wizard")
	fmt.Println("Guides you through saving an Advent of Code session cookie in an owner-only file.")
}

func runWizardCommand(args []string) {
	if len(args) > 0 {
		if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
			printWizardUsage()
			return
		}
		printWizardUsage()
		os.Exit(2)
	}
	if err := runSessionWizard(os.Stdin, os.Stdout, sessionFilePathFrom(os.Getenv)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "No session cookie was saved.")
		os.Exit(1)
	}
}

func runSessionWizard(in io.Reader, out io.Writer, sessionPath string) error {
	fmt.Fprintln(out, "Advent of Code session cookie wizard")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "1. Sign in at https://adventofcode.com/")
	fmt.Fprintln(out, "2. Open your browser developer tools and find the 'session' cookie for adventofcode.com.")
	fmt.Fprintln(out, "3. Copy only the cookie value. Do not share it or paste it into chat or logs.")
	fmt.Fprintln(out)

	raw, err := readSecretLine(in, out, "Paste the session cookie (input is hidden): ")
	if err != nil {
		return errors.New("could not read the session cookie")
	}
	cookie, err := validSessionCookie(raw)
	if err != nil {
		return err
	}
	if err := writeOwnerOnlyFile(sessionPath, []byte(cookie+"\n")); err != nil {
		return errors.New("could not save the session cookie")
	}
	fmt.Fprintln(out, "Saved the session cookie in the owner-only session file (mode 0600).")
	fmt.Fprintln(out, "Run 'aoc leaderboard' to check it.")
	return nil
}

// disableEcho turns off terminal echo for f and returns a restore function. It
// reports false when f is not a terminal, so piped input still works.
func disableEcho(f *os.File) (func(), bool) {
	fd := f.Fd()
	var old syscall.Termios
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&old)), 0, 0, 0); errno != 0 {
		return nil, false
	}
	next := old
	next.Lflag &^= syscall.ECHO
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&next)), 0, 0, 0); errno != 0 {
		return nil, false
	}
	return func() {
		_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, fd, uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&old)), 0, 0, 0)
	}, true
}

func readSecretLine(in io.Reader, out io.Writer, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	restore := func() {}
	if f, ok := in.(*os.File); ok {
		if r, ok := disableEcho(f); ok {
			restore = r
		}
	}
	defer func() {
		restore()
		fmt.Fprintln(out)
	}()

	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// writeOwnerOnlyFile replaces path with data using a same-directory temporary
// file that is owner-only before the rename.
func writeOwnerOnlyFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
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
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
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
	if len(cookie) > aocSessionMaxLen {
		return "", errors.New("AoC session cookie is too long")
	}
	return cookie, nil
}

// readSessionCookieFrom prefers AOC_SESSION and falls back to an owner-only
// file. The file must be a regular 0600-style file; the path is never printed.
func readSessionCookieFrom(lookupEnv func(string) string) (string, error) {
	if raw := lookupEnv(aocSessionEnv); strings.TrimSpace(raw) != "" {
		return validSessionCookie(raw)
	}
	sessionPath := sessionFilePathFrom(lookupEnv)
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
	return writeOwnerOnlyFile(cachePath, data)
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

// day area: fetch, cache and summarize one Advent of Code puzzle page. The
// page is cached in an owner-only file, and errors stay generic so a cookie,
// response body or filesystem path never reaches the terminal.

type dayCacheEntry struct {
	FetchedAt time.Time `json:"fetched_at"`
	Body      string    `json:"body"`
}

type dayOptions struct {
	Cookie    string
	CachePath string
	Refresh   bool
	Now       time.Time
	Client    *http.Client
	BaseURL   string
	Year      int
	Day       int
}

var (
	dayArticleStart = regexp.MustCompile(`(?i)<article\b[^>]*>`)
	dayArticleEnd   = regexp.MustCompile(`(?i)</article\s*>`)
	dayMainStart    = regexp.MustCompile(`(?i)<main\b[^>]*>`)
	dayMainEnd      = regexp.MustCompile(`(?i)</main\s*>`)
)

// dayBlockTags end a readable line when their element opens or closes.
var dayBlockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true,
	"br": true, "dd": true, "div": true, "dl": true, "dt": true,
	"fieldset": true, "figcaption": true, "figure": true, "footer": true,
	"form": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true,
	"h6": true, "header": true, "hr": true, "li": true, "main": true,
	"nav": true, "ol": true, "p": true, "pre": true, "section": true,
	"table": true, "td": true, "th": true, "tr": true, "ul": true,
}

func dayCachePath(day int) string {
	return filepath.Join(appBaseDir(), ".tmp", "aoc", fmt.Sprintf("day-%d-%02d.html", aocDayYear, day))
}

// parseDayArg accepts a whole day number in the calendar range 1..25. The
// error never echoes the rejected value.
func parseDayArg(raw string) (int, error) {
	value := strings.TrimSpace(raw)
	invalid := fmt.Errorf("day must be a whole number from 1 to %d", aocDayCount)
	if value == "" || strings.Trim(value, "0123456789") != "" {
		return 0, invalid
	}
	day, err := strconv.Atoi(value)
	if err != nil || day < 1 || day > aocDayCount {
		return 0, invalid
	}
	return day, nil
}

func printDayUsage() {
	fmt.Println("usage: aoc day <n> [--refresh]")
	fmt.Println("Fetches and caches Advent of Code 2026 day <n> (1-25) and prints its puzzle text.")
	fmt.Println("With --refresh, bypass the one-hour cache and fetch the page again.")
	fmt.Println("Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file (mode 0600).")
}

// parseDayFlags accepts an optional --refresh flag plus exactly one day
// number. Validation errors never echo a rejected value.
func parseDayFlags(args []string) (int, bool, bool, error) {
	refresh := false
	var dayArgs []string
	for _, arg := range args {
		switch arg {
		case "--refresh":
			refresh = true
		case "-h", "--help":
			return 0, false, true, nil
		default:
			if strings.HasPrefix(arg, "-") {
				return 0, false, false, fmt.Errorf("invalid day arguments")
			}
			dayArgs = append(dayArgs, arg)
		}
	}
	if len(dayArgs) != 1 {
		return 0, false, false, fmt.Errorf("day must be a whole number from 1 to %d", aocDayCount)
	}
	day, err := parseDayArg(dayArgs[0])
	if err != nil {
		return 0, false, false, err
	}
	return day, refresh, false, nil
}

func runDay(args []string) {
	day, refresh, help, err := parseDayFlags(args)
	if help {
		printDayUsage()
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		printDayUsage()
		os.Exit(2)
	}

	cookie, err := readSessionCookieFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	text, cached, err := loadDay(ctx, dayOptions{
		Cookie:    cookie,
		CachePath: dayCachePath(day),
		Refresh:   refresh,
		Day:       day,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(daySummary(day, text, cached))
}

func daySummary(day int, text string, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day %d\n", aocDayYear, day)
	if cached {
		out.WriteString("(cached)\n")
	}
	out.WriteString("\n")
	out.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		out.WriteString("\n")
	}
	return out.String()
}

func readDayCache(cachePath string, now time.Time, ttl time.Duration) (string, bool) {
	if cachePath == "" {
		return "", false
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return "", false
	}
	var entry dayCacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return "", false
	}
	if strings.TrimSpace(entry.Body) == "" || entry.FetchedAt.IsZero() {
		return "", false
	}
	age := now.Sub(entry.FetchedAt)
	if age < 0 || age >= ttl {
		return "", false
	}
	return entry.Body, true
}

func writeDayCache(cachePath string, now time.Time, body string) error {
	if cachePath == "" {
		return nil
	}
	data, err := json.Marshal(dayCacheEntry{FetchedAt: now, Body: body})
	if err != nil {
		return err
	}
	return writeOwnerOnlyFile(cachePath, data)
}

func (o dayOptions) endpoint() string {
	base := strings.TrimRight(o.BaseURL, "/")
	if base == "" {
		base = aocDayBaseURL
	}
	year := o.Year
	if year == 0 {
		year = aocDayYear
	}
	return fmt.Sprintf("%s/%d/day/%d", base, year, o.Day)
}

func fetchDay(ctx context.Context, client *http.Client, endpoint, cookie string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("could not build day request")
	}
	req.Header.Set("User-Agent", aocDayAgent)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Cookie", "session="+cookie)

	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("could not reach Advent of Code")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("day request failed: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, aocDayMaxBody+1))
	if err != nil {
		return nil, errors.New("could not read day response")
	}
	if len(body) == 0 {
		return nil, errors.New("empty day response")
	}
	if len(body) > aocDayMaxBody {
		return nil, errors.New("day response is too large")
	}
	return body, nil
}

func loadDay(ctx context.Context, opts dayOptions) (string, bool, error) {
	if _, err := validSessionCookie(opts.Cookie); err != nil {
		return "", false, err
	}
	if opts.Day < 1 || opts.Day > aocDayCount {
		return "", false, fmt.Errorf("day must be a whole number from 1 to %d", aocDayCount)
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if !opts.Refresh {
		if page, ok := readDayCache(opts.CachePath, now, aocDayTTL); ok {
			if text := extractPuzzleText(page); text != "" {
				return text, true, nil
			}
		}
	}

	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	page, err := fetchDay(ctx, client, opts.endpoint(), opts.Cookie)
	if err != nil {
		return "", false, err
	}
	text := extractPuzzleText(string(page))
	if text == "" {
		return "", false, errors.New("could not read the puzzle text; check that the AoC session cookie is valid")
	}
	_ = writeDayCache(opts.CachePath, now, string(page))
	return text, false, nil
}

// extractPuzzleText keeps the article.day-desc sections of an AoC day page
// (or its main element when the markup differs), drops scripts and styles,
// decodes entities and folds the result into readable lines.
func extractPuzzleText(page string) string {
	blocks := dayDescBlocks(page)
	if len(blocks) == 0 {
		return ""
	}
	var out strings.Builder
	for _, block := range blocks {
		text := htmlText(block)
		if text == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
		out.WriteString(text)
	}
	return out.String()
}

func dayDescBlocks(page string) []string {
	var blocks []string
	for _, idx := range dayArticleStart.FindAllStringIndex(page, -1) {
		tag := page[idx[0]:idx[1]]
		if !strings.Contains(strings.ToLower(tag), "day-desc") {
			continue
		}
		rest := page[idx[1]:]
		end := dayArticleEnd.FindStringIndex(rest)
		if end == nil {
			break
		}
		if block := rest[:end[0]]; strings.TrimSpace(block) != "" {
			blocks = append(blocks, block)
		}
	}
	if len(blocks) > 0 {
		return blocks
	}
	// Fall back to the main element for pages without day-desc articles.
	start := dayMainStart.FindStringIndex(page)
	if start == nil {
		return nil
	}
	rest := page[start[1]:]
	end := dayMainEnd.FindStringIndex(rest)
	if end == nil {
		return nil
	}
	if block := rest[:end[0]]; strings.TrimSpace(block) != "" {
		return []string{block}
	}
	return nil
}

func htmlText(fragment string) string {
	var out strings.Builder
	for i := 0; i < len(fragment); {
		lt := strings.IndexByte(fragment[i:], '<')
		if lt < 0 {
			out.WriteString(fragment[i:])
			break
		}
		out.WriteString(fragment[i : i+lt])
		i += lt

		if strings.HasPrefix(fragment[i:], "<!--") {
			if end := strings.Index(fragment[i+4:], "-->"); end >= 0 {
				i += 4 + end + 3
			} else {
				i = len(fragment)
			}
			continue
		}

		gt := strings.IndexByte(fragment[i:], '>')
		if gt < 0 {
			out.WriteString(fragment[i:])
			break
		}
		tag := fragment[i+1 : i+gt]
		i += gt + 1

		name := strings.TrimLeft(strings.TrimSpace(tag), "/")
		if cut := strings.IndexAny(name, " \t\r\n/"); cut >= 0 {
			name = name[:cut]
		}
		name = strings.ToLower(name)

		if name == "script" || name == "style" {
			closeTag := "</" + name
			if end := strings.Index(strings.ToLower(fragment[i:]), closeTag); end >= 0 {
				rest := fragment[i+end:]
				if endGT := strings.IndexByte(rest, '>'); endGT >= 0 {
					i += end + endGT + 1
				} else {
					i = len(fragment)
				}
			} else {
				i = len(fragment)
			}
			continue
		}
		if dayBlockTags[name] {
			out.WriteString("\n")
		}
	}

	return normalizeText(html.UnescapeString(out.String()))
}

func normalizeText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var lines []string
	blank := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			blank++
			continue
		}
		if blank > 0 && len(lines) > 0 {
			lines = append(lines, "")
		}
		blank = 0
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// input area: fetch, cache and solve one Advent of Code day input. The input
// is cached in an owner-only file, and errors stay generic so a cookie,
// response body or filesystem path never reaches the terminal.

type inputCacheEntry struct {
	FetchedAt time.Time `json:"fetched_at"`
	Body      string    `json:"body"`
}

type inputOptions struct {
	Cookie    string
	CachePath string
	Refresh   bool
	Now       time.Time
	Client    *http.Client
	BaseURL   string
	Year      int
	Day       int
}

type day1Part struct {
	IDs     []int64
	Counts  []int
	Product int64
}

type day1Solution struct {
	PartOne day1Part
	PartTwo day1Part
}

// day2Colors is the repeating waypoint order. The robot starts on index 0 (r).
const day2Colors = "roygbv"

type day2Solution struct {
	PartOne int64
	PartTwo int64
}

type day3Solution struct {
	PartOne int64
	PartTwo int64
}

type day4Solution struct {
	PartOne int64
	PartTwo int64
}

type day5Solution struct {
	PartOne int64
	PartTwo int64
}

type day6Solution struct {
	PartOne int64
	PartTwo string
}

type day7Solution struct {
	PartOne string
	PartTwo string
}

type day8Solution struct {
	PartOne string
	PartTwo string
}

type day9Solution struct {
	PartOne int64
	PartTwo int64
}

// day7Point is a location scaled by two, so offset and halfway instructions
// stay exact integers even when a midpoint lands on a half coordinate.
type day7Point struct {
	X int64
	Y int64
}

// day7Rule is one location instruction. Kind 'a' is an absolute position,
// 'r' is an offset from From, and 'b' places Name halfway between From and To.
type day7Rule struct {
	Kind byte
	Name string
	From string
	To   string
	X    int64
	Y    int64
}

// day6Point is one light position. X grows right and Y grows down.
type day6Point struct {
	X int
	Y int
}

// day6Grid is a reconstructed square grid. ByID maps a light ID to its position
// and At maps a position back to its light ID.
type day6Grid struct {
	N    int
	ByID map[int64]day6Point
	At   map[day6Point]int64
}

// day6OrientationTarget pins three light IDs to absolute coordinates. The
// three points select exactly one rotation or reflection plus a translation.
type day6OrientationTarget struct {
	ID int64
	X  int
	Y  int
}

// day5Button is one fancy microwave button. The kind selects the operation and
// a and b hold its numeric arguments.
type day5Button struct {
	kind byte
	a    int64
	b    int64
}

type idCount struct {
	ID    int64
	Count int
}

func inputCachePath(day int) string {
	return filepath.Join(appBaseDir(), ".tmp", "aoc", fmt.Sprintf("input-%d-%02d.txt", aocInputYear, day))
}

func printInputUsage() {
	fmt.Println("usage: aoc input <n> [--solve] [--refresh]")
	fmt.Println("       aoc solve 1|2|3|4|5|6|7|8|9|10|11|12 [--refresh]")
	fmt.Println("Fetches and caches Advent of Code 2026 day <n> (1-25) input.")
	fmt.Println("With --solve, solves day 1 (most and least frequent integer IDs), day 2 (original and rearranged waypoint distance), day 3 (axis-aligned and rotated tree-corner squares), day 4 (shortest barcode printer instructions per line and for the whole document), day 5 (sum of every microwave value reachable within the press limit), day 6 (middle light and oriented coordinates), day 7 (SHOVEL coordinates), day 8 (generated password) day 9 (repaired trace shapes), day 10 (robot shelter assignments), day 11 (logistics software location) and day 12 (fewest steps through the expanded workshop).")
	fmt.Println("Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file (mode 0600).")
}

func runInput(args []string) {
	runInputCommand(args, false)
}

func runSolve(args []string) {
	runInputCommand(args, true)
}

// runInputCommand handles `aoc input <n> [--solve]` and `aoc solve <n>`. The
// solve-only form still validates the day before reading the cookie or cache.
func runInputCommand(args []string, solveOnly bool) {
	solve := solveOnly
	refresh := false
	var dayArgs []string
	for _, arg := range args {
		switch arg {
		case "--solve":
			solve = true
		case "--refresh":
			refresh = true
		case "-h", "--help":
			printInputUsage()
			return
		default:
			if strings.HasPrefix(arg, "-") {
				printInputUsage()
				os.Exit(2)
			}
			dayArgs = append(dayArgs, arg)
		}
	}
	if len(dayArgs) != 1 {
		printInputUsage()
		os.Exit(2)
	}
	day, err := parseDayArg(dayArgs[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		printInputUsage()
		os.Exit(2)
	}
	if solve && !dayHasSolver(day) {
		fmt.Fprintln(os.Stderr, "only days 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 and 12 have solvers")
		os.Exit(2)
	}

	cookie, err := readSessionCookieFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	body, cached, err := loadInput(ctx, inputOptions{
		Cookie:    cookie,
		CachePath: inputCachePath(day),
		Refresh:   refresh,
		Day:       day,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !solve {
		fmt.Print(inputSummary(day, body, cached))
		return
	}
	switch day {
	case 1:
		solution, err := solveDay1(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day1Summary(solution, cached))
	case 2:
		solution, err := solveDay2(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day2Summary(solution, cached))
	case 3:
		solution, err := solveDay3(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day3Summary(solution, cached))
	case 4:
		solution, err := solveDay4(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day4Summary(solution, cached))
	case 5:
		solution, err := solveDay5(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day5Summary(solution, cached))
	case 6:
		solution, err := solveDay6(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day6Summary(solution, cached))
	case 7:
		solution, err := solveDay7(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day7Summary(solution, cached))
	case 8:
		solution, err := solveDay8(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day8Summary(solution, cached))
	case 9:
		solution, err := solveDay9(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day9Summary(solution, cached))
	case 10:
		solution, err := solveDay10(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day10Summary(solution, cached))
	case 11:
		solution, err := solveDay11(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day11Summary(solution, cached))
	case 12:
		solution, err := solveDay12(body)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(day12Summary(solution, cached))
	}
}

func inputSummary(day int, body string, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day %d input\n", aocInputYear, day)
	if cached {
		out.WriteString("(cached)\n")
	}
	out.WriteString("\n")
	out.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		out.WriteString("\n")
	}
	return out.String()
}

func day1Summary(solution day1Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 1 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	writeDay1Part(&out, "part one", "most frequent", solution.PartOne)
	writeDay1Part(&out, "part two", "least frequent", solution.PartTwo)
	return out.String()
}

func writeDay1Part(out *strings.Builder, part, ranking string, result day1Part) {
	fmt.Fprintf(out, "%s %s IDs: %d, %d, %d\n",
		part, ranking, result.IDs[0], result.IDs[1], result.IDs[2])
	fmt.Fprintf(out, "%s product: %d\n", part, result.Product)
}

func day2Summary(solution day2Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 2 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one distance: %d\n", solution.PartOne)
	fmt.Fprintf(&out, "part two distance: %d\n", solution.PartTwo)
	return out.String()
}

func day3Summary(solution day3Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 3 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one squares: %d\n", solution.PartOne)
	fmt.Fprintf(&out, "part two squares: %d\n", solution.PartTwo)
	return out.String()
}

func day4Summary(solution day4Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 4 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one instructions: %d\n", solution.PartOne)
	fmt.Fprintf(&out, "part two instructions: %d\n", solution.PartTwo)
	return out.String()
}

func day5Summary(solution day5Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 5 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one sum: %d\n", solution.PartOne)
	fmt.Fprintf(&out, "part two sum: %d\n", solution.PartTwo)
	return out.String()
}

func day6Summary(solution day6Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 6 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one middle light: %d\n", solution.PartOne)
	fmt.Fprintf(&out, "part two coordinates: %s\n", solution.PartTwo)
	return out.String()
}

func day7Summary(solution day7Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 7 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one coordinates: %s\n", solution.PartOne)
	fmt.Fprintf(&out, "part two coordinates: %s\n", solution.PartTwo)
	return out.String()
}

func day8Summary(solution day8Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 8 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one password: %s\n", solution.PartOne)
	if solution.PartTwo != "" {
		fmt.Fprintf(&out, "part two password: %s\n", solution.PartTwo)
	}
	return out.String()
}

func day9Summary(solution day9Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 9 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one microseconds: %d\n", solution.PartOne)
	if solution.PartTwo != 0 {
		fmt.Fprintf(&out, "part two microseconds: %d\n", solution.PartTwo)
	}
	return out.String()
}

func day10Summary(solution day10Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 10 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one instructions: %d\n", solution.PartOne)
	if solution.PartTwo != 0 {
		fmt.Fprintf(&out, "part two instructions: %d\n", solution.PartTwo)
	}
	return out.String()
}

func day11Summary(solution day11Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 11 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one location: %d\n", solution.PartOne)
	if solution.PartTwo != 0 {
		fmt.Fprintf(&out, "part two location: %d\n", solution.PartTwo)
	}
	return out.String()
}

func day12Summary(solution day12Solution, cached bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day 12 solution\n", aocInputYear)
	if cached {
		out.WriteString("(cached)\n")
	}
	fmt.Fprintf(&out, "part one steps: %d\n", solution.PartOne)
	if solution.PartTwo != "" {
		fmt.Fprintf(&out, "part two delivery: %s\n", solution.PartTwo)
	}
	return out.String()
}

// solveDay1 counts the integer IDs in the input. Part One multiplies the three
// most frequent IDs and Part Two the three least frequent IDs, both breaking
// ties by smaller ID. Non-integer and negative tokens are ignored, and fewer
// than three distinct IDs is an error.
func solveDay1(text string) (day1Solution, error) {
	counts := make(map[int64]int)
	for _, field := range strings.Fields(text) {
		id, err := strconv.ParseInt(field, 10, 64)
		if err != nil || id < 0 {
			continue
		}
		counts[id]++
	}
	if len(counts) < 3 {
		return day1Solution{}, errors.New("day 1 input needs at least three distinct integer IDs")
	}

	ranked := make([]idCount, 0, len(counts))
	for id, count := range counts {
		ranked = append(ranked, idCount{ID: id, Count: count})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Count != ranked[j].Count {
			return ranked[i].Count > ranked[j].Count
		}
		return ranked[i].ID < ranked[j].ID
	})
	least := append([]idCount(nil), ranked...)
	sort.Slice(least, func(i, j int) bool {
		if least[i].Count != least[j].Count {
			return least[i].Count < least[j].Count
		}
		return least[i].ID < least[j].ID
	})

	partOne, err := day1PartFromRanked(ranked[:3])
	if err != nil {
		return day1Solution{}, err
	}
	partTwo, err := day1PartFromRanked(least[:3])
	if err != nil {
		return day1Solution{}, err
	}
	return day1Solution{PartOne: partOne, PartTwo: partTwo}, nil
}

func day1PartFromRanked(items []idCount) (day1Part, error) {
	part := day1Part{
		IDs:    make([]int64, 0, len(items)),
		Counts: make([]int, 0, len(items)),
	}
	hasZero := false
	for _, item := range items {
		if item.ID == 0 {
			hasZero = true
		}
		part.IDs = append(part.IDs, item.ID)
		part.Counts = append(part.Counts, item.Count)
	}
	if hasZero {
		return part, nil
	}
	product := int64(1)
	for _, id := range part.IDs {
		if product > math.MaxInt64/id {
			return day1Part{}, errors.New("day 1 product is too large")
		}
		product *= id
	}
	part.Product = product
	return part, nil
}

// solveDay2 follows the waypoint program starting on red. Part One keeps the
// original instruction order. Part Two greedily uses the remaining color that
// moves furthest from the current waypoint. A step of 0 mod 6 is a full lap.
// Whitespace is ignored; any other character outside roygbv fails.
func solveDay2(text string) (day2Solution, error) {
	program := strings.Join(strings.Fields(text), "")
	if program == "" {
		return day2Solution{}, errors.New("day 2 input is empty")
	}

	var counts [len(day2Colors)]int
	position := 0
	var partOne int64
	for _, color := range program {
		target := strings.IndexRune(day2Colors, color)
		if target < 0 {
			return day2Solution{}, errors.New("day 2 input must contain only r, o, y, g, b and v")
		}
		step := day2Step(target, position)
		partOne += int64(step)
		position = target
		counts[target]++
	}

	position = 0
	remaining := len(program)
	var partTwo int64
	for remaining > 0 {
		bestTarget := -1
		bestStep := 0
		for target := range counts {
			if counts[target] == 0 {
				continue
			}
			if step := day2Step(target, position); step > bestStep {
				bestTarget = target
				bestStep = step
			}
		}
		partTwo += int64(bestStep)
		position = bestTarget
		counts[bestTarget]--
		remaining--
	}
	return day2Solution{PartOne: partOne, PartTwo: partTwo}, nil
}

// day2Step returns the distance from position to the next target waypoint,
// where a same-color instruction means a full lap.
func day2Step(target, position int) int {
	step := target - position
	if step <= 0 {
		step += len(day2Colors)
	}
	return step
}

// solveDay3 counts squares whose four corners are all trees. Part One counts
// grid-aligned squares, while Part Two also allows rotated squares. The grid
// must be rectangular and contain only # and ., and every row is read exactly
// as given.
func solveDay3(text string) (day3Solution, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return day3Solution{}, errors.New("day 3 input is empty")
	}
	lines := strings.Split(text, "\n")
	grid := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			return day3Solution{}, errors.New("day 3 input has an empty row")
		}
		if len(grid) > 0 && len(line) != len(grid[0]) {
			return day3Solution{}, errors.New("day 3 input rows must have the same width")
		}
		for i := 0; i < len(line); i++ {
			if line[i] != '#' && line[i] != '.' {
				return day3Solution{}, errors.New("day 3 input must contain only # and .")
			}
		}
		grid = append(grid, line)
	}

	rows, cols := len(grid), len(grid[0])
	var partOne int64
	for top := 0; top < rows; top++ {
		for size := 1; top+size < rows; size++ {
			bottom := top + size
			for left := 0; left+size < cols; left++ {
				if grid[top][left] == '#' && grid[top][left+size] == '#' &&
					grid[bottom][left] == '#' && grid[bottom][left+size] == '#' {
					partOne++
				}
			}
		}
	}

	trees := make([][]bool, rows)
	points := make([][2]int, 0)
	for r := 0; r < rows; r++ {
		trees[r] = make([]bool, cols)
		for c := 0; c < cols; c++ {
			if grid[r][c] == '#' {
				trees[r][c] = true
				points = append(points, [2]int{r, c})
			}
		}
	}

	// Treat every pair of trees as a diagonal. The other two corners are fixed
	// by the midpoint and half-turn of that diagonal, so each square is found
	// once for each of its two diagonals.
	var diagonals int64
	for i := 0; i < len(points); i++ {
		r1, c1 := points[i][0], points[i][1]
		for j := i + 1; j < len(points); j++ {
			r2, c2 := points[j][0], points[j][1]
			sumR, sumC := r1+r2, c1+c2
			dR, dC := r2-r1, c2-c1
			br, bc := sumR-dC, sumC+dR
			dr, dc := sumR+dC, sumC-dR
			if br%2 != 0 || bc%2 != 0 || dr%2 != 0 || dc%2 != 0 {
				continue
			}
			br, bc, dr, dc = br/2, bc/2, dr/2, dc/2
			if br < 0 || br >= rows || bc < 0 || bc >= cols ||
				dr < 0 || dr >= rows || dc < 0 || dc >= cols {
				continue
			}
			if trees[br][bc] && trees[dr][dc] {
				diagonals++
			}
		}
	}
	return day3Solution{PartOne: partOne, PartTwo: diagonals / 2}, nil
}

// day4Colors is the set of barcode colors; '?' marks an illegible position.
const day4Colors = "roygbv"

// solveDay4 finds the shortest printer instruction sequence for every barcode.
// An instruction sequence of length k reproduces a known color at position i
// only when every known position sharing the residue i mod k agrees, so Part
// One tries the shortest period that satisfies all known positions per line.
// Part Two removes the line breaks first, treating the whole document as one
// very long barcode.
func solveDay4(text string) (day4Solution, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return day4Solution{}, errors.New("day 4 input is empty")
	}
	lines := strings.Split(text, "\n")
	var partOne int64
	var combined strings.Builder
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			return day4Solution{}, errors.New("day 4 input has an empty barcode")
		}
		instructions, err := day4Instructions(line)
		if err != nil {
			return day4Solution{}, err
		}
		partOne += int64(instructions)
		combined.WriteString(line)
	}
	partTwo, err := day4Instructions(combined.String())
	if err != nil {
		return day4Solution{}, err
	}
	return day4Solution{PartOne: partOne, PartTwo: int64(partTwo)}, nil
}

// day4Instructions returns the smallest period whose known positions never
// disagree and rejects any character outside the six colors and '?'.
func day4Instructions(barcode string) (int, error) {
	for i := 0; i < len(barcode); i++ {
		if barcode[i] != '?' && strings.IndexByte(day4Colors, barcode[i]) < 0 {
			return 0, errors.New("day 4 input must contain only r, o, y, g, b, v and ?")
		}
	}
	seen := make([]byte, len(barcode))
	generation := make([]int, len(barcode))
	for period := 1; period <= len(barcode); period++ {
		ok := true
		for i := 0; i < len(barcode); i++ {
			color := barcode[i]
			if color == '?' {
				continue
			}
			slot := i % period
			if generation[slot] != period {
				generation[slot] = period
				seen[slot] = color
				continue
			}
			if seen[slot] != color {
				ok = false
				break
			}
		}
		if ok {
			return period, nil
		}
	}
	return 0, errors.New("day 4 barcode has no valid instruction sequence")
}

// solveDay5 parses the fancy microwave buttons and sums every distinct value
// reachable from 0. Part One allows three presses; Part Two allows any number
// of presses on the four-digit screen.
func solveDay5(text string) (day5Solution, error) {
	buttons, err := parseDay5Buttons(text)
	if err != nil {
		return day5Solution{}, err
	}
	return day5Solution{
		PartOne: day5ReachableSum(buttons, 3),
		PartTwo: day5ClosureSum(buttons),
	}, nil
}

// parseDay5Buttons reads one bracketed button per token and validates its
// operation. Unknown or malformed buttons are rejected instead of ignored.
func parseDay5Buttons(text string) ([]day5Button, error) {
	tokens := strings.Fields(text)
	if len(tokens) == 0 {
		return nil, errors.New("day 5 input has no buttons")
	}
	buttons := make([]day5Button, 0, len(tokens))
	for _, token := range tokens {
		if len(token) < 3 || token[0] != '[' || token[len(token)-1] != ']' {
			return nil, errors.New("day 5 buttons must be bracketed")
		}
		inner := token[1 : len(token)-1]
		button, err := parseDay5Button(inner)
		if err != nil {
			return nil, err
		}
		buttons = append(buttons, button)
	}
	return buttons, nil
}

func parseDay5Button(inner string) (day5Button, error) {
	switch inner {
	case "oct":
		return day5Button{kind: 'o'}, nil
	case "bksp":
		return day5Button{kind: 'b'}, nil
	}
	if strings.HasPrefix(inner, "*") {
		a, err := parseDay5Number(inner[1:])
		if err != nil {
			return day5Button{}, err
		}
		return day5Button{kind: 'm', a: a}, nil
	}
	if strings.HasPrefix(inner, "/") {
		a, err := parseDay5Number(inner[1:])
		if err != nil {
			return day5Button{}, err
		}
		if a == 0 {
			return day5Button{}, errors.New("day 5 divide button cannot divide by zero")
		}
		return day5Button{kind: 'q', a: a}, nil
	}
	if idx := strings.Index(inner, "->"); idx >= 0 {
		a, err := parseDay5Number(inner[:idx])
		if err != nil {
			return day5Button{}, err
		}
		b, err := parseDay5Number(inner[idx+2:])
		if err != nil {
			return day5Button{}, err
		}
		return day5Button{kind: 'r', a: a, b: b}, nil
	}
	a, err := parseDay5Number(inner)
	if err != nil {
		return day5Button{}, err
	}
	return day5Button{kind: 'd', a: a}, nil
}

func parseDay5Number(text string) (int64, error) {
	if text == "" {
		return 0, errors.New("day 5 button is missing a number")
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, errors.New("day 5 button numbers must be digits")
		}
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, errors.New("day 5 button number is too large")
	}
	return value, nil
}

// day5ReachableSum sums each distinct value reachable in at most limit presses.
// It expands one press layer at a time and never revisits a value, because the
// first layer that reaches a value leaves the most presses for its descendants.
func day5ReachableSum(buttons []day5Button, limit int) int64 {
	seen := map[int64]struct{}{0: {}}
	frontier := []int64{0}
	var sum int64
	for press := 0; press < limit; press++ {
		next := make([]int64, 0, len(frontier)*len(buttons))
		for _, value := range frontier {
			for _, button := range buttons {
				result, ok := button.apply(value)
				if !ok {
					continue
				}
				if _, ok := seen[result]; ok {
					continue
				}
				seen[result] = struct{}{}
				sum += result
				next = append(next, result)
			}
		}
		frontier = next
	}
	return sum
}

// day5MaxDisplay is the largest value the four-digit screen can show. A button
// whose result would exceed it does nothing, so only values up to the limit
// enter the closure.
const day5MaxDisplay = 9999

// day5ClosureSum sums every distinct value reachable with any number of presses
// while the screen stays within four digits.
func day5ClosureSum(buttons []day5Button) int64 {
	seen := map[int64]struct{}{0: {}}
	frontier := []int64{0}
	var sum int64
	for len(frontier) > 0 {
		next := make([]int64, 0, len(frontier)*len(buttons))
		for _, value := range frontier {
			for _, button := range buttons {
				result, ok := button.apply(value)
				if !ok || result > day5MaxDisplay {
					continue
				}
				if _, ok := seen[result]; ok {
					continue
				}
				seen[result] = struct{}{}
				sum += result
				next = append(next, result)
			}
		}
		frontier = next
	}
	return sum
}

// apply returns the displayed value after one press. A false result means the
// press would overflow, so that transition is skipped.
func (b day5Button) apply(value int64) (int64, bool) {
	switch b.kind {
	case 'd':
		digits := strconv.FormatInt(value, 10) + strconv.FormatInt(b.a, 10)
		if value == 0 {
			digits = strconv.FormatInt(b.a, 10)
		}
		result, err := strconv.ParseInt(digits, 10, 64)
		if err != nil {
			return 0, false
		}
		return result, true
	case 'm':
		return day5Mul(value, b.a)
	case 'q':
		return value / b.a, true
	case 'r':
		return day5Replace(value, b.a, b.b)
	case 'o':
		return day5Octal(value)
	case 'b':
		return value / 10, true
	}
	return 0, false
}

func day5Mul(value, factor int64) (int64, bool) {
	if value == 0 || factor == 0 {
		return 0, true
	}
	result := value * factor
	if result/factor != value {
		return 0, false
	}
	return result, true
}

func day5Replace(value, from, to int64) (int64, bool) {
	replaced := strings.ReplaceAll(strconv.FormatInt(value, 10), strconv.FormatInt(from, 10), strconv.FormatInt(to, 10))
	result, err := strconv.ParseInt(replaced, 10, 64)
	if err != nil {
		return 0, false
	}
	return result, true
}

func day5Octal(value int64) (int64, bool) {
	digits := strconv.FormatInt(value, 8)
	result, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, false
	}
	return result, true
}

// solveDay6 rebuilds the square light grid from the wire list. Part One finds
// the light at the exact center. Part Two rotates and flips the reconstructed
// grid until lights 1, 2 and 3 match their required absolute coordinates.
func solveDay6(text string) (day6Solution, error) {
	return solveDay6WithTargets(text, day6OrientationTargets, day6CoordinateTargetID)
}

// day6CoordinateTargetID is the light whose absolute coordinates Part Two asks
// for.
const day6CoordinateTargetID int64 = 2026

// day6OrientationTargets are the three fixed positions from the Part Two page.
var day6OrientationTargets = []day6OrientationTarget{
	{ID: 1, X: 47, Y: 30},
	{ID: 2, X: 29, Y: 59},
	{ID: 3, X: 56, Y: 35},
}

func solveDay6WithTargets(text string, targets []day6OrientationTarget, targetID int64) (day6Solution, error) {
	grid, err := parseDay6Grid(text)
	if err != nil {
		return day6Solution{}, err
	}
	if grid.N%2 == 0 {
		return day6Solution{}, errors.New("day 6 grid has no single middle light")
	}
	middle, ok := grid.At[day6Point{X: (grid.N - 1) / 2, Y: (grid.N - 1) / 2}]
	if !ok {
		return day6Solution{}, errors.New("day 6 grid is missing its middle light")
	}
	coordinates, err := day6OrientedCoordinates(grid.ByID, targets, targetID)
	if err != nil {
		return day6Solution{}, err
	}
	return day6Solution{PartOne: middle, PartTwo: coordinates}, nil
}

// parseDay6Grid reads the wire list, reconstructs positions from distances to
// two adjacent corners, and verifies that every edge is an orthogonal neighbor.
func parseDay6Grid(text string) (day6Grid, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return day6Grid{}, errors.New("day 6 input is empty")
	}

	adjacency := make(map[int64]map[int64]struct{})
	link := func(a, b int64) {
		if adjacency[a] == nil {
			adjacency[a] = make(map[int64]struct{})
		}
		adjacency[a][b] = struct{}{}
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" {
			return day6Grid{}, errors.New("day 6 input has an empty line")
		}
		left, right, ok := strings.Cut(line, "-")
		if !ok {
			return day6Grid{}, errors.New("day 6 wires must use ID-ID,...")
		}
		id, err := strconv.ParseInt(strings.TrimSpace(left), 10, 64)
		if err != nil || id < 0 {
			return day6Grid{}, errors.New("day 6 light IDs must be non-negative integers")
		}
		for _, field := range strings.Split(right, ",") {
			other, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
			if err != nil || other < 0 {
				return day6Grid{}, errors.New("day 6 light IDs must be non-negative integers")
			}
			if other == id {
				return day6Grid{}, errors.New("day 6 light cannot connect to itself")
			}
			link(id, other)
			link(other, id)
		}
	}
	if len(adjacency) == 0 {
		return day6Grid{}, errors.New("day 6 input has no lights")
	}

	ids := make([]int64, 0, len(adjacency))
	for id := range adjacency {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	if len(ids) == 1 {
		id := ids[0]
		if len(adjacency[id]) != 0 {
			return day6Grid{}, errors.New("day 6 grid is not a square")
		}
		return day6Grid{
			N:    1,
			ByID: map[int64]day6Point{id: {}},
			At:   map[day6Point]int64{{}: id},
		}, nil
	}

	corners := make([]int64, 0, 4)
	for _, id := range ids {
		if len(adjacency[id]) == 2 {
			corners = append(corners, id)
		}
	}
	if len(corners) != 4 {
		return day6Grid{}, errors.New("day 6 grid must have four corners")
	}

	corner := corners[0]
	firstDistances := day6Distances(corner, adjacency)
	if len(firstDistances) != len(adjacency) {
		return day6Grid{}, errors.New("day 6 grid is not connected")
	}
	maxDistance := 0
	for _, distance := range firstDistances {
		if distance > maxDistance {
			maxDistance = distance
		}
	}
	if maxDistance == 0 || maxDistance%2 != 0 {
		return day6Grid{}, errors.New("day 6 grid is not a square")
	}
	n := maxDistance/2 + 1
	if n*n != len(adjacency) {
		return day6Grid{}, errors.New("day 6 grid is not a square")
	}

	var adjacentCorner int64
	foundAdjacent := false
	for _, candidate := range corners {
		if candidate != corner && firstDistances[candidate] == n-1 {
			adjacentCorner = candidate
			foundAdjacent = true
			break
		}
	}
	if !foundAdjacent {
		return day6Grid{}, errors.New("day 6 grid is not a square")
	}
	secondDistances := day6Distances(adjacentCorner, adjacency)

	byID := make(map[int64]day6Point, len(ids))
	at := make(map[day6Point]int64, len(ids))
	for _, id := range ids {
		delta := firstDistances[id] - secondDistances[id] + n - 1
		if delta < 0 || delta%2 != 0 {
			return day6Grid{}, errors.New("day 6 grid is not a square")
		}
		x := delta / 2
		y := firstDistances[id] - x
		if x < 0 || x >= n || y < 0 || y >= n {
			return day6Grid{}, errors.New("day 6 grid is not a square")
		}
		point := day6Point{X: x, Y: y}
		if _, exists := at[point]; exists {
			return day6Grid{}, errors.New("day 6 grid has overlapping lights")
		}
		byID[id] = point
		at[point] = id
	}
	if len(at) != n*n {
		return day6Grid{}, errors.New("day 6 grid is not a square")
	}

	steps := []day6Point{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}}
	for id, point := range byID {
		expectedDegree := 0
		for _, step := range steps {
			if _, ok := at[day6Point{X: point.X + step.X, Y: point.Y + step.Y}]; ok {
				expectedDegree++
			}
		}
		if len(adjacency[id]) != expectedDegree {
			return day6Grid{}, errors.New("day 6 wires do not form a square grid")
		}
		for other := range adjacency[id] {
			otherPoint, ok := byID[other]
			if !ok || !day6Neighbors(point, otherPoint) {
				return day6Grid{}, errors.New("day 6 wires do not form a square grid")
			}
		}
	}
	return day6Grid{N: n, ByID: byID, At: at}, nil
}

func day6Neighbors(a, b day6Point) bool {
	dx := a.X - b.X
	if dx < 0 {
		dx = -dx
	}
	dy := a.Y - b.Y
	if dy < 0 {
		dy = -dy
	}
	return dx+dy == 1
}

func day6Distances(start int64, adjacency map[int64]map[int64]struct{}) map[int64]int {
	distances := map[int64]int{start: 0}
	queue := []int64{start}
	for head := 0; head < len(queue); head++ {
		id := queue[head]
		for other := range adjacency[id] {
			if _, seen := distances[other]; seen {
				continue
			}
			distances[other] = distances[id] + 1
			queue = append(queue, other)
		}
	}
	return distances
}

// day6Symmetries are the eight rotations and reflections of a square grid.
var day6Symmetries = [][4]int{
	{1, 0, 0, 1},
	{0, -1, 1, 0},
	{-1, 0, 0, -1},
	{0, 1, -1, 0},
	{-1, 0, 0, 1},
	{1, 0, 0, -1},
	{0, 1, 1, 0},
	{0, -1, -1, 0},
}

func day6TransformPoint(matrix [4]int, point day6Point) day6Point {
	return day6Point{
		X: matrix[0]*point.X + matrix[1]*point.Y,
		Y: matrix[2]*point.X + matrix[3]*point.Y,
	}
}

// day6OrientedCoordinates finds the one symmetry and translation that places
// all three target lights, then reports the requested light's coordinates.
func day6OrientedCoordinates(positions map[int64]day6Point, targets []day6OrientationTarget, targetID int64) (string, error) {
	if len(targets) != 3 {
		return "", errors.New("day 6 orientation needs three target lights")
	}
	first, ok := positions[targets[0].ID]
	if !ok {
		return "", errors.New("day 6 orientation target is missing from the grid")
	}
	target, ok := positions[targetID]
	if !ok {
		return "", errors.New("day 6 coordinate target is missing from the grid")
	}

	result := ""
	for _, matrix := range day6Symmetries {
		rotated := day6TransformPoint(matrix, first)
		dx := targets[0].X - rotated.X
		dy := targets[0].Y - rotated.Y
		matches := true
		for _, want := range targets[1:] {
			point, exists := positions[want.ID]
			if !exists {
				return "", errors.New("day 6 orientation target is missing from the grid")
			}
			placed := day6TransformPoint(matrix, point)
			if placed.X+dx != want.X || placed.Y+dy != want.Y {
				matches = false
				break
			}
		}
		if !matches {
			continue
		}
		placed := day6TransformPoint(matrix, target)
		candidate := fmt.Sprintf("%d,%d", placed.X+dx, placed.Y+dy)
		if result != "" && result != candidate {
			return "", errors.New("day 6 orientation is ambiguous")
		}
		result = candidate
	}
	if result == "" {
		return "", errors.New("day 6 orientation targets do not match the grid")
	}
	return result, nil
}

// solveDay7 follows the location instructions, resolves both requested
// locations and returns their coordinates. Unrelated components may stay
// unsolved.
func solveDay7(text string) (day7Solution, error) {
	rules, err := parseDay7Rules(text)
	if err != nil {
		return day7Solution{}, err
	}
	positions, err := resolveDay7(rules, day7ShovelTarget, day7XTarget)
	if err != nil {
		return day7Solution{}, err
	}
	return day7Solution{
		PartOne: formatDay7Point(positions[day7ShovelTarget]),
		PartTwo: formatDay7Point(positions[day7XTarget]),
	}, nil
}

// day7ShovelTarget and day7XTarget are the locations the two parts ask for.
const (
	day7ShovelTarget = "SHOVEL"
	day7XTarget      = "X"
)

func parseDay7Rules(text string) ([]day7Rule, error) {
	var rules []day7Rule
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		var rule day7Rule
		switch {
		case len(fields) == 4 && fields[1] == "is" && fields[2] == "at":
			x, y, err := parseDay7Pair(fields[3])
			if err != nil {
				return nil, err
			}
			rule = day7Rule{Kind: 'a', Name: fields[0], X: x, Y: y}
		case len(fields) == 6 && fields[1] == "is" && fields[2] == "between" && fields[4] == "and":
			rule = day7Rule{Kind: 'b', Name: fields[0], From: fields[3], To: fields[5]}
		case len(fields) == 5 && fields[1] == "is" && fields[3] == "from":
			x, y, err := parseDay7Pair(fields[2])
			if err != nil {
				return nil, err
			}
			rule = day7Rule{Kind: 'r', Name: fields[0], From: fields[4], X: x, Y: y}
		default:
			return nil, errors.New("day 7 input has an invalid location instruction")
		}
		rules = append(rules, rule)
	}
	if len(rules) == 0 {
		return nil, errors.New("day 7 input is empty")
	}
	return rules, nil
}

func parseDay7Pair(text string) (int64, int64, error) {
	left, right, ok := strings.Cut(text, ",")
	if !ok {
		return 0, 0, errors.New("day 7 coordinate must use x,y")
	}
	x, err := strconv.ParseInt(strings.TrimSpace(left), 10, 64)
	if err != nil {
		return 0, 0, errors.New("day 7 coordinate must use whole numbers")
	}
	y, err := strconv.ParseInt(strings.TrimSpace(right), 10, 64)
	if err != nil {
		return 0, 0, errors.New("day 7 coordinate must use whole numbers")
	}
	return x, y, nil
}

// resolveDay7 solves the instructions as a linear system, because some
// locations are only fixed by several halfway rules working together. A
// greedy pass would stall on those, so elimination runs over the whole system.
func resolveDay7(rules []day7Rule, targets ...string) (map[string]day7Point, error) {
	names := day7Names(rules)
	index := make(map[string]int, len(names))
	for i, name := range names {
		index[name] = i
	}
	n := len(names)
	rows := make([][]uint64, 0, len(rules))
	for _, rule := range rules {
		row := make([]uint64, n+2)
		switch rule.Kind {
		case 'a':
			row[index[rule.Name]] = 1
			row[n] = day7ModValue(2 * rule.X)
			row[n+1] = day7ModValue(2 * rule.Y)
		case 'r':
			row[index[rule.Name]] = 1
			row[index[rule.From]] = day7Mod - 1
			row[n] = day7ModValue(2 * rule.X)
			row[n+1] = day7ModValue(2 * rule.Y)
		case 'b':
			row[index[rule.Name]] = 2
			row[index[rule.From]] = day7Mod - 1
			row[index[rule.To]] = day7Mod - 1
		}
		rows = append(rows, row)
	}

	pivotForRow := make([]int, len(rows))
	for i := range pivotForRow {
		pivotForRow[i] = -1
	}
	pivoted := make([]bool, n)
	pivotRow := 0
	for col := 0; col < n && pivotRow < len(rows); col++ {
		selected := -1
		for r := pivotRow; r < len(rows); r++ {
			if rows[r][col] != 0 {
				selected = r
				break
			}
		}
		if selected < 0 {
			continue
		}
		rows[pivotRow], rows[selected] = rows[selected], rows[pivotRow]
		pivot := rows[pivotRow]
		inverse := day7ModPow(pivot[col], day7Mod-2)
		for c := col; c < n+2; c++ {
			pivot[c] = pivot[c] * inverse % day7Mod
		}
		for r := pivotRow + 1; r < len(rows); r++ {
			factor := rows[r][col]
			if factor == 0 {
				continue
			}
			row := rows[r]
			for c := col; c < n+2; c++ {
				row[c] = (row[c] + day7Mod - factor*pivot[c]%day7Mod) % day7Mod
			}
		}
		pivotForRow[pivotRow] = col
		pivoted[col] = true
		pivotRow++
	}

	for r := pivotRow; r < len(rows); r++ {
		if rows[r][n] != 0 || rows[r][n+1] != 0 {
			return nil, errors.New("day 7 instructions are inconsistent")
		}
	}

	// Free variables are set to zero, which gives a particular solution. A
	// location is only determined when its value does not depend on any free
	// variable.
	valuesX := make([]uint64, n)
	valuesY := make([]uint64, n)
	depends := make([]bool, n)
	for r := pivotRow - 1; r >= 0; r-- {
		col := pivotForRow[r]
		row := rows[r]
		x, y := row[n], row[n+1]
		free := false
		for c := 0; c < n; c++ {
			if c == col || row[c] == 0 {
				continue
			}
			if !pivoted[c] {
				free = true
				continue
			}
			x = (x + day7Mod - row[c]*valuesX[c]%day7Mod) % day7Mod
			y = (y + day7Mod - row[c]*valuesY[c]%day7Mod) % day7Mod
			if depends[c] {
				free = true
			}
		}
		valuesX[col], valuesY[col] = x, y
		depends[col] = free
	}

	resolved := make(map[string]day7Point, len(targets))
	for _, target := range targets {
		position, ok := index[target]
		if !ok || !pivoted[position] || depends[position] {
			return nil, fmt.Errorf("day 7 input does not determine location %s", target)
		}
		resolved[target] = day7Point{
			X: day7ModSigned(valuesX[position]),
			Y: day7ModSigned(valuesY[position]),
		}
	}
	return resolved, nil
}

// day7Mod is a prime larger than any doubled coordinate in a puzzle answer, so
// elimination is exact and the centered residue is the real value.
const day7Mod uint64 = 1<<31 - 1

func day7ModValue(value int64) uint64 {
	value %= int64(day7Mod)
	if value < 0 {
		value += int64(day7Mod)
	}
	return uint64(value)
}

func day7ModSigned(value uint64) int64 {
	if value > day7Mod/2 {
		return int64(value) - int64(day7Mod)
	}
	return int64(value)
}

func day7ModPow(base, exponent uint64) uint64 {
	result := uint64(1)
	for exponent > 0 {
		if exponent&1 == 1 {
			result = result * base % day7Mod
		}
		base = base * base % day7Mod
		exponent >>= 1
	}
	return result
}

func day7Names(rules []day7Rule) []string {
	seen := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		seen[rule.Name] = struct{}{}
		if rule.From != "" {
			seen[rule.From] = struct{}{}
		}
		if rule.To != "" {
			seen[rule.To] = struct{}{}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// formatDay7Point turns scaled coordinates back into the answer form, keeping a
// half coordinate as .5 instead of rounding.
func formatDay7Point(point day7Point) string {
	return formatDay7Scaled(point.X) + "," + formatDay7Scaled(point.Y)
}

func formatDay7Scaled(value int64) string {
	whole := strconv.FormatInt(value/2, 10)
	if value%2 == 0 {
		return whole
	}
	return whole + ".5"
}

// day8Params is the seed and the 1-based window that selects the password.
type day8Params struct {
	Seed   string
	Start  int64
	Length int64
}

// day8PartTwoOffset is added to the password start for Part Two.
const day8PartTwoOffset int64 = 100000000000000

// solveDay8 extends the seed one step at a time. Step N copies the N letters
// starting at the Nth letter, reversed, onto the end of the string. Part Two
// moves the start far past what can be built, so both parts read characters by
// walking the append steps backwards instead of materializing the string.
func solveDay8(text string) (day8Solution, error) {
	params, err := parseDay8Params(text)
	if err != nil {
		return day8Solution{}, err
	}
	partOne, err := day8Password(params, params.Start)
	if err != nil {
		return day8Solution{}, err
	}
	if params.Start > math.MaxInt64-day8PartTwoOffset {
		return day8Solution{}, errors.New("day 8 password start is too large")
	}
	partTwo, err := day8Password(params, params.Start+day8PartTwoOffset)
	if err != nil {
		return day8Solution{}, err
	}
	return day8Solution{PartOne: partOne, PartTwo: partTwo}, nil
}

func parseDay8Params(text string) (day8Params, error) {
	var params day8Params
	var haveSeed, haveStart, haveLength bool
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		switch key {
		case "seed":
			params.Seed = value
			haveSeed = true
		case "password start":
			start, err := strconv.ParseInt(value, 10, 64)
			if err != nil || start < 1 {
				return day8Params{}, errors.New("day 8 password start must be a positive whole number")
			}
			params.Start = start
			haveStart = true
		case "password length":
			length, err := strconv.ParseInt(value, 10, 64)
			if err != nil || length < 1 {
				return day8Params{}, errors.New("day 8 password length must be a positive whole number")
			}
			params.Length = length
			haveLength = true
		}
	}
	if !haveSeed || params.Seed == "" {
		return day8Params{}, errors.New("day 8 input needs a seed")
	}
	for _, letter := range params.Seed {
		if !unicode.IsLetter(letter) {
			return day8Params{}, errors.New("day 8 seed must be letters")
		}
	}
	if !haveStart || !haveLength {
		return day8Params{}, errors.New("day 8 input needs a password start and length")
	}
	if params.Start > math.MaxInt64-params.Length+1 {
		return day8Params{}, errors.New("day 8 password window is too large")
	}
	return params, nil
}

// day8Length is the length after n extension steps: the seed plus 1+2+...+n.
func day8Length(seedLength, n int64) (int64, bool) {
	if n < 0 {
		return 0, false
	}
	triangle := day8Triangle(n)
	if triangle > math.MaxInt64-seedLength {
		return 0, false
	}
	return seedLength + triangle, true
}

// day8Triangle returns n*(n+1)/2, or MaxInt64 when it would overflow.
func day8Triangle(n int64) int64 {
	if n <= 0 {
		return 0
	}
	if n > math.MaxInt64/(n+1) {
		return math.MaxInt64
	}
	return n * (n + 1) / 2
}

// day8Password reads Length letters starting at the 1-based start.
func day8Password(params day8Params, start int64) (string, error) {
	var out strings.Builder
	for i := int64(0); i < params.Length; i++ {
		letter, err := day8LetterAt(params, start-1+i)
		if err != nil {
			return "", err
		}
		out.WriteByte(letter)
	}
	return out.String(), nil
}

// day8LetterAt returns the letter at a 0-based position. It finds the smallest
// step whose string contains the position; inside the appended part of that
// step the letter came from the mirrored source index one step earlier, so the
// position shrinks quickly and the walk needs only a handful of steps.
func day8LetterAt(params day8Params, position int64) (byte, error) {
	seedLength := int64(len(params.Seed))
	if position < 0 {
		return 0, errors.New("day 8 password position must be positive")
	}
	for {
		if position < seedLength {
			return params.Seed[position], nil
		}
		step, err := day8StepFor(params.Seed, position)
		if err != nil {
			return 0, err
		}
		before, ok := day8Length(seedLength, step-1)
		if !ok || before < 2*step-1 {
			return 0, errors.New("day 8 password position is beyond the generated string")
		}
		copiedFrom := before + 2*step - 2 - position
		if copiedFrom < 0 || copiedFrom >= before {
			return 0, errors.New("day 8 password position is beyond the generated string")
		}
		position = copiedFrom
	}
}

// day8StepFor returns the smallest n >= 1 whose string length exceeds position.
func day8StepFor(seed string, position int64) (int64, error) {
	seedLength := int64(len(seed))
	need := position - seedLength
	if need < 0 {
		return 0, nil
	}
	if need > math.MaxInt64/2 {
		return 0, errors.New("day 8 password position is too large")
	}
	// Smallest n with n*(n+1)/2 > need.
	n := int64(math.Sqrt(float64(2 * need)))
	for n > 1 && day8Triangle(n-1) > need {
		n--
	}
	for day8Triangle(n) <= need {
		n++
	}
	if n < 1 {
		n = 1
	}
	length, ok := day8Length(seedLength, n)
	if !ok || position >= length {
		return 0, errors.New("day 8 password position is beyond the generated string")
	}
	return n, nil
}

// Day 9 direction bits, in clockwise order from up. Opposite directions are
// two steps apart, so (direction+2)%4 flips a direction.
const (
	day9Up byte = 1 << iota
	day9Right
	day9Down
	day9Left
)

var (
	day9Dr = [4]int{-1, 0, 1, 0}
	day9Dc = [4]int{0, 1, 0, -1}

	// day9PairMasks enumerates the six possible two-direction traces. The
	// order is L, |, J, F, -, 7 and matches the shape and time tables.
	day9PairMasks = [6]byte{
		day9Up | day9Right,
		day9Up | day9Down,
		day9Up | day9Left,
		day9Right | day9Down,
		day9Right | day9Left,
		day9Down | day9Left,
	}
	day9PairShapes = [6]byte{'L', '|', 'J', 'F', '-', '7'}
	day9PairBase   = [6]int64{11, 2, 13, 5, 3, 7}

	// day9DirPairs lists which candidate pairs use each direction.
	day9DirPairs = func() [4]uint8 {
		var table [4]uint8
		for pair, mask := range day9PairMasks {
			for direction := 0; direction < 4; direction++ {
				if mask&(1<<uint(direction)) != 0 {
					table[direction] |= 1 << uint(pair)
				}
			}
		}
		return table
	}()

	// day9ShapePair maps a printed trace to its candidate pair index.
	day9ShapePair = func() map[byte]int {
		shapes := make(map[byte]int, len(day9PairShapes))
		for pair, shape := range day9PairShapes {
			shapes[shape] = pair
		}
		return shapes
	}()
)

// day9Solver keeps one node's candidate pairs as a six-bit mask per cell.
// Bit i means day9PairMasks[i] is still possible.
type day9Solver struct {
	height   int
	width    int
	trace    []bool
	neighbor [][4]int
	cells    []int
	total    int
	parent   []int
	size     []int
	queue    []int
	inQueue  []bool
	nodes    int
}

func newDay9Solver(grid [][]byte) *day9Solver {
	height := len(grid)
	width := len(grid[0])
	solver := &day9Solver{
		height:   height,
		width:    width,
		trace:    make([]bool, height*width),
		neighbor: make([][4]int, height*width),
	}
	for row := 0; row < height; row++ {
		for col := 0; col < width; col++ {
			id := row*width + col
			if grid[row][col] == '#' {
				continue
			}
			solver.trace[id] = true
			solver.cells = append(solver.cells, id)
			for direction := 0; direction < 4; direction++ {
				neighborRow := row + day9Dr[direction]
				neighborCol := col + day9Dc[direction]
				neighbor := -1
				if neighborRow >= 0 && neighborRow < height && neighborCol >= 0 && neighborCol < width && grid[neighborRow][neighborCol] != '#' {
					neighbor = neighborRow*width + neighborCol
				}
				solver.neighbor[id][direction] = neighbor
			}
		}
	}
	solver.total = len(solver.cells)
	solver.parent = make([]int, height*width)
	solver.size = make([]int, height*width)
	solver.inQueue = make([]bool, height*width)
	return solver
}

// initialCandidates keeps only pairs whose two directions have a trace
// neighbor, and pins every already-printed trace to its known pair.
func (s *day9Solver) initialCandidates(grid [][]byte) ([]uint8, error) {
	candidates := make([]uint8, len(s.trace))
	for _, id := range s.cells {
		valid := 0
		for direction := 0; direction < 4; direction++ {
			if s.neighbor[id][direction] >= 0 {
				valid |= 1 << uint(direction)
			}
		}
		var allowed uint8
		for pair, mask := range day9PairMasks {
			if int(mask)&^valid == 0 {
				allowed |= 1 << uint(pair)
			}
		}
		row, col := id/s.width, id%s.width
		tile := grid[row][col]
		if tile == '.' {
			candidates[id] = allowed
			continue
		}
		pair, ok := day9ShapePair[tile]
		if !ok || allowed&(1<<uint(pair)) == 0 {
			return nil, errors.New("day 9 input has an invalid trace")
		}
		candidates[id] = 1 << uint(pair)
	}
	return candidates, nil
}

// solveDay9 repairs the traces by removing any shape whose edge a neighbor
// cannot share. Part One sums the print time of every forced trace. Part Two
// then searches the remaining choices for the single closed loop.
func solveDay9(text string) (day9Solution, error) {
	grid, err := parseDay9Grid(text)
	if err != nil {
		return day9Solution{}, err
	}
	solver := newDay9Solver(grid)
	if solver.total == 0 {
		return day9Solution{}, errors.New("day 9 input has no traces")
	}
	candidates, err := solver.initialCandidates(grid)
	if err != nil {
		return day9Solution{}, err
	}
	if !solver.propagate(candidates, false) {
		return day9Solution{}, errors.New("day 9 board cannot be repaired")
	}
	partOne := solver.printTime(candidates)

	loop := append([]uint8(nil), candidates...)
	if !solver.search(loop) {
		return day9Solution{}, errors.New("day 9 board cannot be repaired into a single loop")
	}
	return day9Solution{PartOne: partOne, PartTwo: solver.printTime(loop)}, nil
}

// parseDay9Grid reads the rectangular board and rejects unknown tiles.
func parseDay9Grid(text string) ([][]byte, error) {
	lines := strings.Split(text, "\n")
	grid := make([][]byte, 0, len(lines))
	width := 0
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		if width == 0 {
			width = len(line)
		}
		if len(line) != width {
			return nil, errors.New("day 9 input must be a rectangular board")
		}
		row := make([]byte, width)
		for col := 0; col < width; col++ {
			switch tile := line[col]; tile {
			case '#', '.':
				row[col] = tile
			default:
				if _, ok := day9ShapePair[tile]; !ok {
					return nil, errors.New("day 9 input has an unknown tile")
				}
				row[col] = tile
			}
		}
		grid = append(grid, row)
	}
	if len(grid) == 0 || width == 0 {
		return nil, errors.New("day 9 input must not be empty")
	}
	return grid, nil
}

// printTime adds the print time of every trace whose pair is already forced.
func (s *day9Solver) printTime(candidates []uint8) int64 {
	var total int64
	for _, id := range s.cells {
		value := candidates[id]
		if bits.OnesCount8(value) != 1 {
			continue
		}
		pair := bits.TrailingZeros8(value)
		row, col := id/s.width, id%s.width
		total += day9PairBase[pair] * int64(1+row+1000*col)
	}
	return total
}

// propagate runs arc consistency over the shared edges. When checkLoop is set,
// it also rejects any forced cycle that would not include every trace.
func (s *day9Solver) propagate(candidates []uint8, checkLoop bool) bool {
	s.queue = s.queue[:0]
	for id := range s.trace {
		if s.trace[id] {
			s.queue = append(s.queue, id)
			s.inQueue[id] = true
		} else {
			s.inQueue[id] = false
		}
	}
	for head := 0; head < len(s.queue); head++ {
		cell := s.queue[head]
		s.inQueue[cell] = false
		current := candidates[cell]
		for direction := 0; direction < 4; direction++ {
			neighbor := s.neighbor[cell][direction]
			if neighbor < 0 {
				continue
			}
			pairBits := day9DirPairs[direction]
			oppositeBits := day9DirPairs[(direction+2)%4]
			have := candidates[neighbor]
			selfTrue := current&pairBits != 0
			selfFalse := current&^pairBits != 0
			neighborTrue := have&oppositeBits != 0
			neighborFalse := have&^oppositeBits != 0
			canTrue := selfTrue && neighborTrue
			canFalse := selfFalse && neighborFalse
			if !canTrue && !canFalse {
				return false
			}
			if canTrue && canFalse {
				continue
			}
			var next uint8
			if canTrue {
				next = current & pairBits
			} else {
				next = current &^ pairBits
			}
			if next == 0 {
				return false
			}
			if next != current {
				candidates[cell] = next
				current = next
				for other := 0; other < 4; other++ {
					if friend := s.neighbor[cell][other]; friend >= 0 && !s.inQueue[friend] {
						s.inQueue[friend] = true
						s.queue = append(s.queue, friend)
					}
				}
				if !s.inQueue[cell] {
					s.inQueue[cell] = true
					s.queue = append(s.queue, cell)
				}
			}
		}
	}
	if checkLoop {
		return s.checkForcedLoop(candidates)
	}
	return true
}

// checkForcedLoop unions every edge that all remaining shapes still contain.
// A closed forced cycle is only allowed when it covers the whole board.
func (s *day9Solver) checkForcedLoop(candidates []uint8) bool {
	for id := range s.parent {
		s.parent[id] = id
		s.size[id] = 1
	}
	for _, id := range s.cells {
		common := uint8(15)
		for value := candidates[id]; value != 0; value &= value - 1 {
			common &= day9PairMasks[bits.TrailingZeros8(value)]
		}
		if common&day9Up != 0 && !s.unionForced(id, s.neighbor[id][0]) {
			return false
		}
		if common&day9Left != 0 && !s.unionForced(id, s.neighbor[id][3]) {
			return false
		}
	}
	return true
}

func (s *day9Solver) find(id int) int {
	for s.parent[id] != id {
		s.parent[id] = s.parent[s.parent[id]]
		id = s.parent[id]
	}
	return id
}

// unionForced adds one forced edge. A cycle is valid only when it already
// contains every trace cell.
func (s *day9Solver) unionForced(first, second int) bool {
	if second < 0 {
		return false
	}
	firstRoot := s.find(first)
	secondRoot := s.find(second)
	if firstRoot == secondRoot {
		return s.size[firstRoot] == s.total
	}
	if s.size[firstRoot] < s.size[secondRoot] {
		firstRoot, secondRoot = secondRoot, firstRoot
	}
	s.parent[secondRoot] = firstRoot
	s.size[firstRoot] += s.size[secondRoot]
	return true
}

// search branches on the cell with the fewest remaining pairs until every
// trace is forced and the forced edges form one closed loop.
func (s *day9Solver) search(candidates []uint8) bool {
	s.nodes++
	if !s.propagate(candidates, true) {
		return false
	}
	best := -1
	bestCount := 7
	for _, id := range s.cells {
		count := bits.OnesCount8(candidates[id])
		if count > 1 && count < bestCount {
			best = id
			bestCount = count
			if count == 2 {
				break
			}
		}
	}
	if best < 0 {
		return true
	}
	snapshot := append([]uint8(nil), candidates...)
	for value := candidates[best]; value != 0; value &= value - 1 {
		pair := value & -value
		copy(candidates, snapshot)
		candidates[best] = pair
		if s.search(candidates) {
			return true
		}
	}
	copy(candidates, snapshot)
	return false
}

// day10Solution holds the robot-harvesting answers. Both parts report the
// product of the instructions needed by each region.
type day10Solution struct {
	PartOne int64
	PartTwo int64
}

// day10Point is one map cell. Robot and shelter positions share it.
type day10Point struct {
	Row int
	Col int
}

// day10Region is one robot map with its robots and shelters.
type day10Region struct {
	Grid     [][]byte
	Robots   []day10Point
	Shelters []day10Point
}

// day10Unreachable stands in for a shelter a robot cannot walk to. Real
// distances stay far below it, so a finished assignment never uses it.
const day10Unreachable = 1 << 20

// parseDay10Regions splits the input into maps separated by blank lines and
// rejects tiles or robot counts the puzzle does not allow.
func parseDay10Regions(text string) ([]day10Region, error) {
	var regions []day10Region
	var block []string
	appendBlock := func() error {
		if len(block) == 0 {
			return nil
		}
		width := len(block[0])
		grid := make([][]byte, len(block))
		var robots, shelters []day10Point
		for row, line := range block {
			if len(line) != width {
				return errors.New("day 10 region is not rectangular")
			}
			grid[row] = []byte(line)
			for col := 0; col < width; col++ {
				switch line[col] {
				case '@':
					robots = append(robots, day10Point{Row: row, Col: col})
				case 'S':
					shelters = append(shelters, day10Point{Row: row, Col: col})
				case '.', '#':
				default:
					return errors.New("day 10 region has an unknown tile")
				}
			}
		}
		if len(robots) == 0 {
			return errors.New("day 10 region has no robots")
		}
		if len(robots) != len(shelters) {
			return errors.New("day 10 region has a different number of robots and shelters")
		}
		regions = append(regions, day10Region{Grid: grid, Robots: robots, Shelters: shelters})
		block = nil
		return nil
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			if err := appendBlock(); err != nil {
				return nil, err
			}
			continue
		}
		block = append(block, line)
	}
	if err := appendBlock(); err != nil {
		return nil, err
	}
	if len(regions) == 0 {
		return nil, errors.New("no day 10 regions")
	}
	return regions, nil
}

// day10Distances runs a breadth-first search from one position. Robots walk
// over paths and shelters but never onto crystals, and a shelter is a target,
// not a doorway, so it is treated like any other open tile.
func day10Distances(region day10Region, from day10Point) [][]int {
	height := len(region.Grid)
	width := len(region.Grid[0])
	dist := make([][]int, height)
	for row := range dist {
		dist[row] = make([]int, width)
		for col := range dist[row] {
			dist[row][col] = -1
		}
	}
	dist[from.Row][from.Col] = 0
	queue := []day10Point{from}
	for head := 0; head < len(queue); head++ {
		point := queue[head]
		for _, delta := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			row := point.Row + delta[0]
			col := point.Col + delta[1]
			if row < 0 || row >= height || col < 0 || col >= width {
				continue
			}
			if region.Grid[row][col] == '#' || dist[row][col] >= 0 {
				continue
			}
			dist[row][col] = dist[point.Row][point.Col] + 1
			queue = append(queue, day10Point{Row: row, Col: col})
		}
	}
	return dist
}

// day10MinimumInstructions picks one distinct shelter per robot and minimises
// the summed walking distance. The Hungarian algorithm runs in cubic time,
// which is tiny for these maps, and the unreachable marker keeps impossible
// pairs out of the winning assignment.
func day10MinimumInstructions(region day10Region) (int64, error) {
	count := len(region.Robots)
	cost := make([][]int, count)
	for robot, position := range region.Robots {
		dist := day10Distances(region, position)
		cost[robot] = make([]int, count)
		for shelter, target := range region.Shelters {
			distance := dist[target.Row][target.Col]
			if distance < 0 {
				distance = day10Unreachable
			}
			cost[robot][shelter] = distance
		}
	}
	total := day10Assign(cost)
	if total >= day10Unreachable {
		return 0, errors.New("day 10 region has no way to shelter every robot")
	}
	return int64(total), nil
}

// day10Assign returns the minimum total cost of a perfect matching in a square
// cost matrix, using the shortest augmenting path form of the Hungarian
// algorithm with potentials.
func day10Assign(cost [][]int) int {
	count := len(cost)
	if count == 0 {
		return 0
	}
	const inf = 1 << 30
	rowPotential := make([]int, count+1)
	colPotential := make([]int, count+1)
	match := make([]int, count+1)
	previous := make([]int, count+1)
	for row := 1; row <= count; row++ {
		match[0] = row
		column := 0
		minValue := make([]int, count+1)
		used := make([]bool, count+1)
		for index := range minValue {
			minValue[index] = inf
		}
		for {
			used[column] = true
			current := match[column]
			delta := inf
			next := 0
			for candidate := 1; candidate <= count; candidate++ {
				if used[candidate] {
					continue
				}
				reduced := cost[current-1][candidate-1] - rowPotential[current] - colPotential[candidate]
				if reduced < minValue[candidate] {
					minValue[candidate] = reduced
					previous[candidate] = column
				}
				if minValue[candidate] < delta {
					delta = minValue[candidate]
					next = candidate
				}
			}
			for candidate := 0; candidate <= count; candidate++ {
				if used[candidate] {
					rowPotential[match[candidate]] += delta
					colPotential[candidate] -= delta
				} else {
					minValue[candidate] -= delta
				}
			}
			column = next
			if match[column] == 0 {
				break
			}
		}
		for {
			next := previous[column]
			match[column] = match[next]
			column = next
			if column == 0 {
				break
			}
		}
	}
	return -colPotential[0]
}

// day10Automaton is one robot's reachable corridor. A broadcast instruction
// moves every robot at once, so each robot is a small deterministic automaton
// over the four directions.
type day10Automaton struct {
	transitions [4][]int
	goal        []bool
	toGoal      []int
	states      int
}

// day10Deltas lists the four broadcast instructions: up, down, left, right.
var day10Deltas = [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}}

// day10RobotAutomaton indexes every cell one robot can reach and records where
// a step in each direction leads. A blocked step leaves the robot in place.
func day10RobotAutomaton(grid [][]byte, start day10Point) (day10Automaton, []day10Point) {
	height := len(grid)
	width := len(grid[0])
	index := make([]int, height*width)
	for position := range index {
		index[position] = -1
	}
	cells := []day10Point{start}
	index[start.Row*width+start.Col] = 0
	for head := 0; head < len(cells); head++ {
		point := cells[head]
		for _, delta := range day10Deltas {
			row := point.Row + delta[0]
			col := point.Col + delta[1]
			if row < 0 || row >= height || col < 0 || col >= width || grid[row][col] == '#' {
				continue
			}
			id := row*width + col
			if index[id] >= 0 {
				continue
			}
			index[id] = len(cells)
			cells = append(cells, day10Point{Row: row, Col: col})
		}
	}
	automaton := day10Automaton{states: len(cells)}
	for direction := 0; direction < 4; direction++ {
		automaton.transitions[direction] = make([]int, len(cells))
	}
	for state, point := range cells {
		for direction, delta := range day10Deltas {
			row := point.Row + delta[0]
			col := point.Col + delta[1]
			next := state
			if row >= 0 && row < height && col >= 0 && col < width && grid[row][col] != '#' {
				next = index[row*width+col]
			}
			automaton.transitions[direction][state] = next
		}
	}
	return automaton, cells
}

// finish marks the shelter states and measures how many broadcast instructions
// each state still needs, walking the edges backwards from every shelter.
func (a *day10Automaton) finish(goals []int) error {
	a.goal = make([]bool, a.states)
	a.toGoal = make([]int, a.states)
	for state := range a.toGoal {
		a.toGoal[state] = -1
	}
	predecessors := make([][]int, a.states)
	for direction := 0; direction < 4; direction++ {
		for state := 0; state < a.states; state++ {
			next := a.transitions[direction][state]
			predecessors[next] = append(predecessors[next], state)
		}
	}
	queue := make([]int, 0, len(goals))
	for _, goal := range goals {
		if goal < 0 || goal >= a.states {
			return errors.New("day 10 shelter position is out of range")
		}
		if a.goal[goal] {
			continue
		}
		a.goal[goal] = true
		a.toGoal[goal] = 0
		queue = append(queue, goal)
	}
	if len(queue) == 0 {
		return errors.New("day 10 robot cannot reach a shelter")
	}
	for head := 0; head < len(queue); head++ {
		state := queue[head]
		for _, previous := range predecessors[state] {
			if a.toGoal[previous] < 0 {
				a.toGoal[previous] = a.toGoal[state] + 1
				queue = append(queue, previous)
			}
		}
	}
	for _, distance := range a.toGoal {
		if distance < 0 {
			return errors.New("day 10 robot cannot reach a shelter")
		}
	}
	return nil
}

// day10BroadcastInstructions finds the fewest broadcast instructions that put
// every robot of one region in a shelter at the same time. Robots in a group
// never share a corridor, so their automata run independently and the search
// only needs the joint position.
func day10BroadcastInstructions(region day10Region) (int64, error) {
	height := len(region.Grid)
	width := len(region.Grid[0])
	covered := make([]bool, height*width)
	automata := make([]day10Automaton, 0, len(region.Robots))
	for _, robot := range region.Robots {
		automaton, cells := day10RobotAutomaton(region.Grid, robot)
		var goals []int
		for state, cell := range cells {
			id := cell.Row*width + cell.Col
			if covered[id] {
				return 0, errors.New("day 10 robots share a corridor")
			}
			covered[id] = true
			if region.Grid[cell.Row][cell.Col] == 'S' {
				goals = append(goals, state)
			}
		}
		if err := automaton.finish(goals); err != nil {
			return 0, err
		}
		automata = append(automata, automaton)
	}
	return day10BroadcastSearch(automata)
}

// day10BroadcastNode is one joint position on the best-first search frontier.
type day10BroadcastNode struct {
	estimate int
	steps    int
	code     int64
}

type day10BroadcastQueue []day10BroadcastNode

func (q day10BroadcastQueue) Len() int { return len(q) }

func (q day10BroadcastQueue) Less(first, second int) bool {
	if q[first].estimate != q[second].estimate {
		return q[first].estimate < q[second].estimate
	}
	return q[first].steps > q[second].steps
}

func (q day10BroadcastQueue) Swap(first, second int) {
	q[first], q[second] = q[second], q[first]
}

func (q *day10BroadcastQueue) Push(item any) {
	*q = append(*q, item.(day10BroadcastNode))
}

func (q *day10BroadcastQueue) Pop() any {
	old := *q
	last := len(old) - 1
	item := old[last]
	*q = old[:last]
	return item
}

// day10BroadcastSearch runs A* over the joint position. The heuristic is the
// slowest robot's remaining distance, which never overshoots because one
// instruction shortens each robot's remaining walk by at most one.
func day10BroadcastSearch(automata []day10Automaton) (int64, error) {
	count := len(automata)
	if count == 0 {
		return 0, errors.New("day 10 region has no robots")
	}
	place := make([]int64, count)
	place[0] = 1
	for index := 1; index < count; index++ {
		place[index] = place[index-1] * int64(automata[index-1].states)
	}
	heuristic := func(code int64) int {
		slowest := 0
		for index := count - 1; index >= 0; index-- {
			state := int(code / place[index] % int64(automata[index].states))
			if distance := automata[index].toGoal[state]; distance > slowest {
				slowest = distance
			}
		}
		return slowest
	}
	atGoal := func(code int64) bool {
		for index := count - 1; index >= 0; index-- {
			state := int(code / place[index] % int64(automata[index].states))
			if !automata[index].goal[state] {
				return false
			}
		}
		return true
	}

	start := int64(0)
	best := map[int64]int{start: 0}
	queue := &day10BroadcastQueue{{estimate: heuristic(start), steps: 0, code: start}}
	states := make([]int, count)
	for queue.Len() > 0 {
		node := heap.Pop(queue).(day10BroadcastNode)
		if steps, seen := best[node.code]; !seen || steps != node.steps {
			continue
		}
		if atGoal(node.code) {
			return int64(node.steps), nil
		}
		for index := count - 1; index >= 0; index-- {
			states[index] = int(node.code / place[index] % int64(automata[index].states))
		}
		for direction := 0; direction < 4; direction++ {
			next := int64(0)
			for index := 0; index < count; index++ {
				state := automata[index].transitions[direction][states[index]]
				next += int64(state) * place[index]
			}
			steps := node.steps + 1
			if previous, seen := best[next]; seen && previous <= steps {
				continue
			}
			best[next] = steps
			heap.Push(queue, day10BroadcastNode{estimate: steps + heuristic(next), steps: steps, code: next})
		}
	}
	return 0, errors.New("day 10 region has no broadcast solution")
}

// solveDay10 shelters every robot in every region. Part One sends individual
// instructions and multiplies the per-region minimum totals; Part Two sends
// broadcast instructions and multiplies those per-region minimum totals.
func solveDay10(text string) (day10Solution, error) {
	regions, err := parseDay10Regions(text)
	if err != nil {
		return day10Solution{}, err
	}
	partOne := int64(1)
	partTwo := int64(1)
	for _, region := range regions {
		value, err := day10MinimumInstructions(region)
		if err != nil {
			return day10Solution{}, err
		}
		partOne *= value
		broadcast, err := day10BroadcastInstructions(region)
		if err != nil {
			return day10Solution{}, err
		}
		partTwo *= broadcast
	}
	return day10Solution{PartOne: partOne, PartTwo: partTwo}, nil
}

// day11Solution holds the logistics answers. Part One is the location ID that
// the software reports for the target item number.
type day11Solution struct {
	PartOne int64
	PartTwo int64
}

// day11Instruction is one accumulator instruction. A conditional instruction
// only runs when the accumulator compares as requested with its threshold.
type day11Instruction struct {
	add          bool
	value        int64
	hasCondition bool
	greater      bool
	condition    int64
}

// day11TargetItem is the item number of the official hard copy of pi.
const day11TargetItem = 2026

// parseDay11Program reads the two instruction forms, each optionally followed
// by "if acc < Y" or "if acc > Y".
func parseDay11Program(text string) ([]day11Instruction, error) {
	var program []day11Instruction
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 5 && len(fields) != 9 {
			return nil, errors.New("day 11 instruction is not understood")
		}
		if fields[0] != "acc" || fields[1] != "=" {
			return nil, errors.New("day 11 instruction is not understood")
		}
		var instruction day11Instruction
		switch {
		case fields[2] == "acc" && fields[3] == "+":
			value, err := strconv.ParseInt(fields[4], 10, 64)
			if err != nil {
				return nil, errors.New("day 11 instruction value is not a whole number")
			}
			instruction = day11Instruction{add: true, value: value}
		case fields[3] == "-" && fields[4] == "acc":
			value, err := strconv.ParseInt(fields[2], 10, 64)
			if err != nil {
				return nil, errors.New("day 11 instruction value is not a whole number")
			}
			instruction = day11Instruction{value: value}
		default:
			return nil, errors.New("day 11 instruction is not understood")
		}
		if len(fields) == 9 {
			if fields[5] != "if" || fields[6] != "acc" || (fields[7] != "<" && fields[7] != ">") {
				return nil, errors.New("day 11 condition is not understood")
			}
			condition, err := strconv.ParseInt(fields[8], 10, 64)
			if err != nil {
				return nil, errors.New("day 11 condition value is not a whole number")
			}
			instruction.hasCondition = true
			instruction.greater = fields[7] == ">"
			instruction.condition = condition
		}
		program = append(program, instruction)
	}
	if len(program) == 0 {
		return nil, errors.New("day 11 input is empty")
	}
	return program, nil
}

// day11Run executes the program once from the given accumulator value.
func day11Run(program []day11Instruction, acc int64) int64 {
	for _, instruction := range program {
		if instruction.hasCondition {
			if instruction.greater && acc <= instruction.condition {
				continue
			}
			if !instruction.greater && acc >= instruction.condition {
				continue
			}
		}
		if instruction.add {
			acc += instruction.value
		} else {
			acc = instruction.value - acc
		}
	}
	return acc
}

// solveDay11 runs the logistics software on the target item number for Part
// One. Part Two reverses the program: every location ID whose run ends at the
// target item. Working backwards keeps an exact union of integer intervals,
// because each instruction maps one value to one value and the conditional
// skip branch keeps its input unchanged.
func solveDay11(text string) (day11Solution, error) {
	program, err := parseDay11Program(text)
	if err != nil {
		return day11Solution{}, err
	}
	return day11Solution{
		PartOne: day11Run(program, day11TargetItem),
		PartTwo: day11PreimageCount(program, day11TargetItem),
	}, nil
}

// day11Interval is an inclusive range of integer accumulator or location IDs.
type day11Interval struct {
	lo int64
	hi int64
}

// day11Preimages returns every starting value whose run ends at target. Going
// backwards through one instruction, a value can come from the instruction
// being skipped (the value is unchanged) or applied (the value is inverted),
// and each branch only keeps the values that select it.
func day11Preimages(program []day11Instruction, target int64) []day11Interval {
	values := []day11Interval{{lo: target, hi: target}}
	for index := len(program) - 1; index >= 0; index-- {
		instruction := program[index]
		next := make([]day11Interval, 0, len(values)*2)
		for _, span := range values {
			if instruction.hasCondition {
				skipLo, skipHi := span.lo, span.hi
				if instruction.greater {
					if skipHi > instruction.condition {
						skipHi = instruction.condition
					}
				} else if skipLo < instruction.condition {
					skipLo = instruction.condition
				}
				if skipLo <= skipHi {
					next = append(next, day11Interval{lo: skipLo, hi: skipHi})
				}
			}
			lo, hi := span.lo, span.hi
			if instruction.add {
				lo -= instruction.value
				hi -= instruction.value
			} else {
				lo, hi = instruction.value-hi, instruction.value-lo
			}
			if instruction.hasCondition {
				if instruction.greater {
					if instruction.condition == math.MaxInt64 {
						continue
					}
					if lo < instruction.condition+1 {
						lo = instruction.condition + 1
					}
				} else {
					if instruction.condition == math.MinInt64 {
						continue
					}
					if hi > instruction.condition-1 {
						hi = instruction.condition - 1
					}
				}
			}
			if lo <= hi {
				next = append(next, day11Interval{lo: lo, hi: hi})
			}
		}
		values = day11MergeIntervals(next)
	}
	return values
}

// day11MergeIntervals sorts spans and joins overlapping or touching ones.
func day11MergeIntervals(spans []day11Interval) []day11Interval {
	if len(spans) == 0 {
		return nil
	}
	sort.Slice(spans, func(first, second int) bool { return spans[first].lo < spans[second].lo })
	merged := spans[:1]
	for _, span := range spans[1:] {
		last := &merged[len(merged)-1]
		touches := last.hi == math.MaxInt64 || span.lo <= last.hi+1
		if touches {
			if span.hi > last.hi {
				last.hi = span.hi
			}
			continue
		}
		merged = append(merged, span)
	}
	return merged
}

// day11PreimageCount counts the distinct location IDs that end at target.
func day11PreimageCount(program []day11Instruction, target int64) int64 {
	var total int64
	for _, span := range day11Preimages(program, target) {
		total += span.hi - span.lo + 1
	}
	return total
}

// day12Solution holds the workshop path answers. Part One counts the fewest
// steps across the fully expanded workshop. Part Two adds no new map question:
// the receiving department only asks the owner to deliver the supplies, and
// its form carries the fixed delivery answer "0".
type day12Solution struct {
	PartOne int64
	PartTwo string
}

// day12Levels is the number of recursive layers in the final map: the initial
// recursive deployment of room T plus eight expansions, then mundane
// deployment of every room.
const day12Levels = 10

const day12Inf = int64(1) << 62

// day12Room is one schematic room: its recursive template and its mundane
// maze, plus the shortest distances between the four center openings of the
// maze.
type day12Room struct {
	template []string
	maze     []string
	ports    [4][4]int64
}

// day12State is one opening of one block in a grid of macro blocks.
type day12State struct {
	row  int
	col  int
	port int
}

// day12Item is one priority-queue entry for the day 12 grid search.
type day12Item struct {
	dist  int64
	state day12State
}

type day12Heap []day12Item

func (h day12Heap) Len() int           { return len(h) }
func (h day12Heap) Less(i, j int) bool { return h[i].dist < h[j].dist }
func (h day12Heap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *day12Heap) Push(value any)    { *h = append(*h, value.(day12Item)) }
func (h *day12Heap) Pop() any {
	old := *h
	last := len(old) - 1
	item := old[last]
	*h = old[:last]
	return item
}

// day12CenterPorts returns the four openings at the middle of each side of a
// square block. Port order is north, east, south, west.
func day12CenterPorts(size int) [4]day12State {
	mid := size / 2
	return [4]day12State{
		{row: 0, col: mid, port: 0},
		{row: mid, col: size - 1, port: 1},
		{row: size - 1, col: mid, port: 2},
		{row: mid, col: 0, port: 3},
	}
}

// parseDay12Rooms reads every room schematic and validates that the rooms form
// square, equally sized grids with an opening in the middle of each outer wall.
func parseDay12Rooms(text string) (map[byte]*day12Room, int, error) {
	lines := strings.Split(text, "\n")
	rooms := make(map[byte]*day12Room)
	size := 0
	for index := 0; index < len(lines); {
		line := strings.TrimSpace(lines[index])
		if !strings.HasPrefix(line, `Room "`) || !strings.HasSuffix(line, `":`) {
			index++
			continue
		}
		name := line[len(`Room "`) : len(line)-2]
		if len(name) != 1 {
			return nil, 0, errors.New("day 12 room name is not a single character")
		}
		index++
		for index < len(lines) && strings.TrimSpace(lines[index]) == "" {
			index++
		}
		var template []string
		for index < len(lines) && strings.TrimSpace(lines[index]) != "" {
			template = append(template, strings.TrimSpace(lines[index]))
			index++
		}
		for index < len(lines) && strings.TrimSpace(lines[index]) == "" {
			index++
		}
		var maze []string
		for index < len(lines) && strings.TrimSpace(lines[index]) != "" {
			maze = append(maze, strings.TrimSpace(lines[index]))
			index++
		}
		if len(template) == 0 || len(template) != len(maze) || len(template)%2 == 0 {
			return nil, 0, errors.New("day 12 room diagram is not a square grid")
		}
		roomSize := len(template)
		if size == 0 {
			size = roomSize
		} else if roomSize != size {
			return nil, 0, errors.New("day 12 rooms are not all the same size")
		}
		for _, row := range template {
			if len(row) != roomSize {
				return nil, 0, errors.New("day 12 room template is not a square grid")
			}
		}
		for _, row := range maze {
			if len(row) != roomSize {
				return nil, 0, errors.New("day 12 room maze is not a square grid")
			}
			for _, cell := range row {
				if cell != '#' && cell != '.' {
					return nil, 0, errors.New("day 12 room maze has an unknown character")
				}
			}
		}
		room := &day12Room{template: template, maze: maze}
		ports, err := day12PortDistances(maze, roomSize)
		if err != nil {
			return nil, 0, err
		}
		room.ports = ports
		rooms[name[0]] = room
	}
	if size == 0 {
		return nil, 0, errors.New("day 12 input has no rooms")
	}
	if _, ok := rooms['T']; !ok {
		return nil, 0, errors.New("day 12 input has no room T")
	}
	for _, room := range rooms {
		for _, row := range room.template {
			for _, name := range row {
				if _, ok := rooms[byte(name)]; !ok {
					return nil, 0, errors.New("day 12 room template names an undefined room")
				}
			}
		}
	}
	return rooms, size, nil
}

// day12PortDistances measures the shortest path inside one mundane room
// between every pair of its four center openings. Unreachable pairs stay -1.
func day12PortDistances(maze []string, size int) ([4][4]int64, error) {
	ports := day12CenterPorts(size)
	var result [4][4]int64
	for first := range result {
		for second := range result[first] {
			result[first][second] = -1
		}
	}
	for first, start := range ports {
		if maze[start.row][start.col] != '.' {
			return result, errors.New("day 12 room is missing a center opening")
		}
		dist := make([][]int, size)
		for row := range dist {
			dist[row] = make([]int, size)
			for col := range dist[row] {
				dist[row][col] = -1
			}
		}
		dist[start.row][start.col] = 0
		queue := []day12State{{row: start.row, col: start.col}}
		for head := 0; head < len(queue); head++ {
			cell := queue[head]
			for _, step := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				row, col := cell.row+step[0], cell.col+step[1]
				if row < 0 || row >= size || col < 0 || col >= size {
					continue
				}
				if maze[row][col] != '.' || dist[row][col] >= 0 {
					continue
				}
				dist[row][col] = dist[cell.row][cell.col] + 1
				queue = append(queue, day12State{row: row, col: col})
			}
		}
		for second, target := range ports {
			if dist[target.row][target.col] >= 0 {
				result[first][second] = int64(dist[target.row][target.col])
			}
		}
	}
	return result, nil
}

// day12Neighbors follows one opening of one macro block: either an internal
// path through the block, or one step across a shared outer opening.
func day12Neighbors(template []string, children map[byte][4][4]int64, state day12State) ([]day12State, []int64, error) {
	size := len(template)
	matrix, ok := children[template[state.row][state.col]]
	if !ok {
		return nil, nil, errors.New("day 12 room template names an undefined room")
	}
	var next []day12State
	var costs []int64
	for port := 0; port < 4; port++ {
		if port == state.port || matrix[state.port][port] < 0 {
			continue
		}
		next = append(next, day12State{row: state.row, col: state.col, port: port})
		costs = append(costs, matrix[state.port][port])
	}
	switch state.port {
	case 0:
		if state.row > 0 {
			next = append(next, day12State{row: state.row - 1, col: state.col, port: 2})
			costs = append(costs, 1)
		}
	case 1:
		if state.col+1 < size {
			next = append(next, day12State{row: state.row, col: state.col + 1, port: 3})
			costs = append(costs, 1)
		}
	case 2:
		if state.row+1 < size {
			next = append(next, day12State{row: state.row + 1, col: state.col, port: 0})
			costs = append(costs, 1)
		}
	case 3:
		if state.col > 0 {
			next = append(next, day12State{row: state.row, col: state.col - 1, port: 1})
			costs = append(costs, 1)
		}
	}
	return next, costs, nil
}

// day12Search runs Dijkstra over one grid of macro blocks and stops at the
// first state accepted by done.
func day12Search(template []string, children map[byte][4][4]int64, sources []day12State, done func(day12State) bool) (int64, bool, error) {
	size := len(template)
	total := size * size * 4
	dist := make([]int64, total)
	for index := range dist {
		dist[index] = day12Inf
	}
	queue := &day12Heap{}
	heap.Init(queue)
	for _, source := range sources {
		id := (source.row*size+source.col)*4 + source.port
		if source.row < 0 || source.row >= size || source.col < 0 || source.col >= size || source.port < 0 || source.port > 3 {
			return 0, false, errors.New("day 12 search starts outside the workshop")
		}
		if dist[id] == 0 {
			continue
		}
		dist[id] = 0
		heap.Push(queue, day12Item{dist: 0, state: source})
	}
	for queue.Len() > 0 {
		item := heap.Pop(queue).(day12Item)
		id := (item.state.row*size+item.state.col)*4 + item.state.port
		if dist[id] != item.dist {
			continue
		}
		if done(item.state) {
			return item.dist, true, nil
		}
		next, costs, err := day12Neighbors(template, children, item.state)
		if err != nil {
			return 0, false, err
		}
		for index, state := range next {
			nextID := (state.row*size+state.col)*4 + state.port
			nextDist := item.dist + costs[index]
			if nextDist < dist[nextID] {
				dist[nextID] = nextDist
				heap.Push(queue, day12Item{dist: nextDist, state: state})
			}
		}
	}
	return 0, false, nil
}

// day12Compose summarizes one recursive room as a four-port block: the
// shortest distances between the center openings of its outer walls when every
// child room is replaced by its own four-port summary.
func day12Compose(template []string, children map[byte][4][4]int64) ([4][4]int64, error) {
	ports := day12CenterPorts(len(template))
	var result [4][4]int64
	for first := range result {
		for second := range result[first] {
			result[first][second] = -1
		}
	}
	for first, source := range ports {
		for second, target := range ports {
			distance, found, err := day12Search(template, children, []day12State{source}, func(state day12State) bool {
				return state == target
			})
			if err != nil {
				return result, err
			}
			if found {
				result[first][second] = distance
			}
		}
	}
	return result, nil
}

// solveDay12 expands the workshop eight times and deploys every room in
// mundane mode. Only the center opening on each outer wall stays useful: every
// other boundary opening is a dead end, so each macro block is a four-port
// network and the huge map never has to be built.
func solveDay12(text string) (day12Solution, error) {
	rooms, size, err := parseDay12Rooms(text)
	if err != nil {
		return day12Solution{}, err
	}
	current := make(map[byte][4][4]int64, len(rooms))
	for name, room := range rooms {
		current[name] = room.ports
	}
	// The initial deployment is layer one; eight expansions add layers two
	// through nine, and mundane deployment gives the final layer ten.
	for level := 2; level < day12Levels; level++ {
		next := make(map[byte][4][4]int64, len(rooms))
		for name, room := range rooms {
			summary, err := day12Compose(room.template, current)
			if err != nil {
				return day12Solution{}, err
			}
			next[name] = summary
		}
		current = next
	}
	template := rooms['T'].template
	sources := make([]day12State, 0, size)
	for row := 0; row < size; row++ {
		sources = append(sources, day12State{row: row, col: 0, port: 3})
	}
	distance, found, err := day12Search(template, current, sources, func(state day12State) bool {
		return state.port == 1 && state.col == size-1
	})
	if err != nil {
		return day12Solution{}, err
	}
	if !found {
		return day12Solution{}, errors.New("day 12 workshop has no left-to-right path")
	}
	return day12Solution{PartOne: distance, PartTwo: "0"}, nil
}

func readInputCache(cachePath string, now time.Time, ttl time.Duration) (string, bool) {
	if cachePath == "" {
		return "", false
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return "", false
	}
	var entry inputCacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return "", false
	}
	if strings.TrimSpace(entry.Body) == "" || entry.FetchedAt.IsZero() {
		return "", false
	}
	age := now.Sub(entry.FetchedAt)
	if age < 0 || age >= ttl {
		return "", false
	}
	return entry.Body, true
}

func writeInputCache(cachePath string, now time.Time, body string) error {
	if cachePath == "" {
		return nil
	}
	data, err := json.Marshal(inputCacheEntry{FetchedAt: now, Body: body})
	if err != nil {
		return err
	}
	return writeOwnerOnlyFile(cachePath, data)
}

func (o inputOptions) endpoint() string {
	base := strings.TrimRight(o.BaseURL, "/")
	if base == "" {
		base = aocInputBaseURL
	}
	year := o.Year
	if year == 0 {
		year = aocInputYear
	}
	return fmt.Sprintf("%s/%d/day/%d/input", base, year, o.Day)
}

func fetchInput(ctx context.Context, client *http.Client, endpoint, cookie string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("could not build input request")
	}
	req.Header.Set("User-Agent", aocInputAgent)
	req.Header.Set("Accept", "text/plain")
	req.Header.Set("Cookie", "session="+cookie)

	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("could not reach Advent of Code")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("input request failed: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, aocInputMaxBody+1))
	if err != nil {
		return nil, errors.New("could not read input response")
	}
	if len(body) == 0 {
		return nil, errors.New("empty input response; check that the AoC session cookie is valid")
	}
	if len(body) > aocInputMaxBody {
		return nil, errors.New("input response is too large")
	}
	return body, nil
}

func loadInput(ctx context.Context, opts inputOptions) (string, bool, error) {
	if _, err := validSessionCookie(opts.Cookie); err != nil {
		return "", false, err
	}
	if opts.Day < 1 || opts.Day > aocInputCount {
		return "", false, fmt.Errorf("day must be a whole number from 1 to %d", aocInputCount)
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if !opts.Refresh {
		if body, ok := readInputCache(opts.CachePath, now, aocInputTTL); ok {
			return body, true, nil
		}
	}

	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	raw, err := fetchInput(ctx, client, opts.endpoint(), opts.Cookie)
	if err != nil {
		return "", false, err
	}
	body := string(raw)
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return "", false, errors.New("empty input response; check that the AoC session cookie is valid")
	}
	if strings.HasPrefix(trimmed, "<") || strings.Contains(strings.ToLower(trimmed), "please log in") {
		return "", false, errors.New("invalid input response; check that the AoC session cookie is valid")
	}
	_ = writeInputCache(opts.CachePath, now, body)
	return body, false, nil
}

// submit area: solve one cached day and post each part to Advent of Code. The
// command is limited to OpenCode environments, submits at most once per part,
// stops on the first wrong or rate-limited answer, and never prints a cookie,
// a response body or a filesystem path.

type dayAnswer struct {
	Level int
	Value string
}

type submitStatus int

const (
	submitUnknown submitStatus = iota
	submitCorrect
	submitAlreadySolved
	submitWrong
	submitTooSoon
	submitNotLoggedIn
	submitLocked
	submitUnavailable
)

type submitOptions struct {
	Cookie  string
	Client  *http.Client
	BaseURL string
	Year    int
	Day     int
}

type submitOutcome struct {
	Level  int
	Status submitStatus
}

// openCodeEnvFrom reports whether the process is running inside OpenCode. The
// harness sets OPENCODE=1 and a session id; either signal is enough.
func openCodeEnvFrom(lookupEnv func(string) string) bool {
	if strings.TrimSpace(lookupEnv(aocOpenCodeEnv)) == "1" {
		return true
	}
	return strings.TrimSpace(lookupEnv(aocOpenCodeIDEnv)) != ""
}

func dayHasSolver(day int) bool {
	return day >= 1 && day <= 12
}

func printSubmitUsage() {
	fmt.Println("usage: aoc submit <n> [--refresh]")
	fmt.Println("Solves Advent of Code 2026 day <n> (1-25) from the cached puzzle and input and submits each part.")
	fmt.Println("Runs only inside an OpenCode environment; days 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 and 12 have solvers.")
	fmt.Println("Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file (mode 0600).")
}

func parseSubmitArgs(args []string) (int, bool, bool, error) {
	return parseDayFlags(args)
}

func runSubmit(args []string) {
	day, refresh, help, err := parseSubmitArgs(args)
	if help {
		printSubmitUsage()
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		printSubmitUsage()
		os.Exit(2)
	}
	if !openCodeEnvFrom(os.Getenv) {
		fmt.Fprintln(os.Stderr, "aoc submit only runs inside an OpenCode environment")
		os.Exit(1)
	}
	if !dayHasSolver(day) {
		fmt.Fprintln(os.Stderr, "only days 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 and 12 have solvers")
		os.Exit(2)
	}

	cookie, err := readSessionCookieFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if _, _, err := loadDay(ctx, dayOptions{
		Cookie:    cookie,
		CachePath: dayCachePath(day),
		Refresh:   refresh,
		Day:       day,
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	input, _, err := loadInput(ctx, inputOptions{
		Cookie:    cookie,
		CachePath: inputCachePath(day),
		Refresh:   refresh,
		Day:       day,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	answers, err := solveDayAnswers(day, input)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	outcomes, err := submitAnswers(ctx, submitOptions{Cookie: cookie, Day: day}, answers)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(submitSummary(day, outcomes))
	if !submitOutcomesSucceeded(outcomes) {
		os.Exit(1)
	}
}

// solveDayAnswers returns every part that the existing solver can answer, in
// submission order.
func solveDayAnswers(day int, input string) ([]dayAnswer, error) {
	switch day {
	case 1:
		solution, err := solveDay1(input)
		if err != nil {
			return nil, err
		}
		return []dayAnswer{
			{Level: 1, Value: strconv.FormatInt(solution.PartOne.Product, 10)},
			{Level: 2, Value: strconv.FormatInt(solution.PartTwo.Product, 10)},
		}, nil
	case 2:
		solution, err := solveDay2(input)
		if err != nil {
			return nil, err
		}
		return []dayAnswer{
			{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)},
			{Level: 2, Value: strconv.FormatInt(solution.PartTwo, 10)},
		}, nil
	case 3:
		solution, err := solveDay3(input)
		if err != nil {
			return nil, err
		}
		return []dayAnswer{
			{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)},
			{Level: 2, Value: strconv.FormatInt(solution.PartTwo, 10)},
		}, nil
	case 4:
		solution, err := solveDay4(input)
		if err != nil {
			return nil, err
		}
		return []dayAnswer{
			{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)},
			{Level: 2, Value: strconv.FormatInt(solution.PartTwo, 10)},
		}, nil
	case 5:
		solution, err := solveDay5(input)
		if err != nil {
			return nil, err
		}
		return []dayAnswer{
			{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)},
			{Level: 2, Value: strconv.FormatInt(solution.PartTwo, 10)},
		}, nil
	case 6:
		solution, err := solveDay6(input)
		if err != nil {
			return nil, err
		}
		return []dayAnswer{
			{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)},
			{Level: 2, Value: solution.PartTwo},
		}, nil
	case 7:
		solution, err := solveDay7(input)
		if err != nil {
			return nil, err
		}
		return []dayAnswer{
			{Level: 1, Value: solution.PartOne},
			{Level: 2, Value: solution.PartTwo},
		}, nil
	case 8:
		solution, err := solveDay8(input)
		if err != nil {
			return nil, err
		}
		answers := []dayAnswer{{Level: 1, Value: solution.PartOne}}
		if solution.PartTwo != "" {
			answers = append(answers, dayAnswer{Level: 2, Value: solution.PartTwo})
		}
		return answers, nil
	case 9:
		solution, err := solveDay9(input)
		if err != nil {
			return nil, err
		}
		answers := []dayAnswer{{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)}}
		if solution.PartTwo != 0 {
			answers = append(answers, dayAnswer{Level: 2, Value: strconv.FormatInt(solution.PartTwo, 10)})
		}
		return answers, nil
	case 10:
		solution, err := solveDay10(input)
		if err != nil {
			return nil, err
		}
		answers := []dayAnswer{{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)}}
		if solution.PartTwo != 0 {
			answers = append(answers, dayAnswer{Level: 2, Value: strconv.FormatInt(solution.PartTwo, 10)})
		}
		return answers, nil
	case 11:
		solution, err := solveDay11(input)
		if err != nil {
			return nil, err
		}
		answers := []dayAnswer{{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)}}
		if solution.PartTwo != 0 {
			answers = append(answers, dayAnswer{Level: 2, Value: strconv.FormatInt(solution.PartTwo, 10)})
		}
		return answers, nil
	case 12:
		solution, err := solveDay12(input)
		if err != nil {
			return nil, err
		}
		answers := []dayAnswer{{Level: 1, Value: strconv.FormatInt(solution.PartOne, 10)}}
		if solution.PartTwo != "" {
			answers = append(answers, dayAnswer{Level: 2, Value: solution.PartTwo})
		}
		return answers, nil
	default:
		return nil, errors.New("no solver for this day")
	}
}

func (o submitOptions) endpoint() string {
	base := strings.TrimRight(o.BaseURL, "/")
	if base == "" {
		base = aocSubmitBaseURL
	}
	year := o.Year
	if year == 0 {
		year = aocSubmitYear
	}
	return fmt.Sprintf("%s/%d/day/%d/answer", base, year, o.Day)
}

// classifySubmitResponse maps an AoC answer page to a small status without
// keeping or printing the page text.
func classifySubmitResponse(body []byte) submitStatus {
	text := strings.ToLower(html.UnescapeString(string(body)))
	switch {
	case strings.Contains(text, "not the right answer") ||
		strings.Contains(text, "that's not the right") ||
		strings.Contains(text, "that’s not the right"):
		return submitWrong
	case strings.Contains(text, "already solved") ||
		strings.Contains(text, "already complet") ||
		strings.Contains(text, "already got the right answer") ||
		strings.Contains(text, "solving the right level") ||
		strings.Contains(text, "already delivered"):
		return submitAlreadySolved
	case strings.Contains(text, "both parts of this puzzle are complete") ||
		strings.Contains(text, "deliver the supplies again") ||
		strings.Contains(text, "supplies have been delivered") ||
		strings.Contains(text, "you have completed advent of code") ||
		strings.Contains(text, "finished every puzzle in advent of code"):
		return submitCorrect
	case strings.Contains(text, "too recently") ||
		strings.Contains(text, "too soon") ||
		strings.Contains(text, "have to wait") ||
		strings.Contains(text, "rate limit") ||
		strings.Contains(text, "too many") ||
		strings.Contains(text, "repeated submission") ||
		strings.Contains(text, "submitting too") ||
		strings.Contains(text, "slow down"):
		return submitTooSoon
	case strings.Contains(text, "not logged in") ||
		strings.Contains(text, "don't seem to be logged in") ||
		strings.Contains(text, "please log in") ||
		strings.Contains(text, "log in to"):
		return submitNotLoggedIn
	case strings.Contains(text, "not unlocked") ||
		strings.Contains(text, "not available") ||
		strings.Contains(text, "not open") ||
		strings.Contains(text, "not yet"):
		return submitUnavailable
	case strings.Contains(text, "need to finish part 1") ||
		strings.Contains(text, "need to finish the first") ||
		strings.Contains(text, "is locked") ||
		strings.Contains(text, "locked until"):
		return submitLocked
	case strings.Contains(text, "that's the right answer") ||
		strings.Contains(text, "that’s the right answer") ||
		strings.Contains(text, "correct answer"):
		return submitCorrect
	default:
		return submitUnknown
	}
}

// submitAnswer posts one part once. Errors stay generic so the cookie, the
// response body and the endpoint never reach the terminal.
func submitAnswer(ctx context.Context, client *http.Client, endpoint, cookie string, level int, answer string) (submitStatus, error) {
	if _, err := validSessionCookie(cookie); err != nil {
		return submitUnknown, err
	}
	if level != 1 && level != 2 {
		return submitUnknown, errors.New("submission level must be 1 or 2")
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return submitUnknown, errors.New("submission answer is empty")
	}

	form := url.Values{}
	form.Set("level", strconv.Itoa(level))
	form.Set("answer", answer)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return submitUnknown, errors.New("could not build submission request")
	}
	req.Header.Set("User-Agent", aocSubmitAgent)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", "session="+cookie)

	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return submitUnknown, errors.New("could not reach Advent of Code")
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return submitTooSoon, nil
	default:
		return submitUnknown, fmt.Errorf("submission request failed: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, aocSubmitMaxBody+1))
	if err != nil {
		return submitUnknown, errors.New("could not read submission response")
	}
	if len(body) > aocSubmitMaxBody {
		return submitUnknown, errors.New("submission response is too large")
	}
	if strings.TrimSpace(string(body)) == "" {
		return submitUnknown, errors.New("empty submission response")
	}
	return classifySubmitResponse(body), nil
}

// submitAnswers submits in order and stops as soon as a part is not already
// solved or correct, so a wrong or rate-limited answer is never retried.
func submitAnswers(ctx context.Context, opts submitOptions, answers []dayAnswer) ([]submitOutcome, error) {
	if _, err := validSessionCookie(opts.Cookie); err != nil {
		return nil, err
	}
	if opts.Day < 1 || opts.Day > aocDayCount {
		return nil, fmt.Errorf("day must be a whole number from 1 to %d", aocDayCount)
	}
	if len(answers) == 0 {
		return nil, errors.New("no submission answers")
	}

	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	outcomes := make([]submitOutcome, 0, len(answers))
	for _, answer := range answers {
		status, err := submitAnswer(ctx, client, opts.endpoint(), opts.Cookie, answer.Level, answer.Value)
		if err != nil {
			return outcomes, err
		}
		outcomes = append(outcomes, submitOutcome{Level: answer.Level, Status: status})
		if status != submitCorrect && status != submitAlreadySolved {
			break
		}
	}
	return outcomes, nil
}

func submitSummary(day int, outcomes []submitOutcome) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Advent of Code %d day %d submissions\n", aocSubmitYear, day)
	for _, outcome := range outcomes {
		fmt.Fprintf(&out, "part %s: %s\n", submitPartName(outcome.Level), submitStatusText(outcome.Status))
	}
	return out.String()
}

// submitOutcomesSucceeded reports whether every attempted part is correct or
// was already solved, so a stopped run exits non-zero.
func submitOutcomesSucceeded(outcomes []submitOutcome) bool {
	if len(outcomes) == 0 {
		return false
	}
	for _, outcome := range outcomes {
		if outcome.Status != submitCorrect && outcome.Status != submitAlreadySolved {
			return false
		}
	}
	return true
}

func submitPartName(level int) string {
	if level == 1 {
		return "one"
	}
	return "two"
}

func submitStatusText(status submitStatus) string {
	switch status {
	case submitCorrect:
		return "correct"
	case submitAlreadySolved:
		return "already solved"
	case submitWrong:
		return "wrong answer; stopped"
	case submitTooSoon:
		return "too soon; wait before submitting again"
	case submitNotLoggedIn:
		return "not signed in; check the session cookie"
	case submitLocked:
		return "locked; finish the earlier part first"
	case submitUnavailable:
		return "not available yet"
	default:
		return "unexpected response; stopped"
	}
}

// daily area: check the Advent of Code unlock calendar and run the OpenCode
// submit command at most once per available day. The state file is owner-only,
// and every error is generic so paths, cookies and command output stay hidden.

type dailyState struct {
	LastDay        int    `json:"last_day"`
	LastAttemptDay int    `json:"last_attempt_day,omitempty"`
	AttemptDate    string `json:"attempt_date,omitempty"`
}

type dailyCommandRunner func(context.Context, []string) error

func dailyStatePath() string {
	return filepath.Join(appBaseDir(), ".tmp", "aoc", aocDailyStateName)
}

// aocUnlockTime returns the Advent of Code 2026 unlock instant for a day. AoC
// unlocks at midnight Eastern time, and December is on EST (UTC-5).
func aocUnlockTime(year, day int) time.Time {
	return time.Date(year, time.December, day, 0, 0, 0, 0, time.FixedZone("EST", -5*60*60))
}

func aocDayAvailable(now time.Time, year, day int) bool {
	if day < 1 || day > aocDayCount {
		return false
	}
	return !now.Before(aocUnlockTime(year, day))
}

func latestAocDay(now time.Time, year, first, last int) int {
	if first < 1 {
		first = 1
	}
	if last > aocDayCount {
		last = aocDayCount
	}
	if last < first {
		return 0
	}
	for day := last; day >= first; day-- {
		if aocDayAvailable(now, year, day) {
			return day
		}
	}
	return 0
}

// nextDailyAt returns the next local wall-clock occurrence of hour:minute,
// strictly after now, so a waiting timer never spins on the same instant.
func nextDailyAt(now time.Time, hour, minute int) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// planDaily picks the next day to submit. It starts at the configured first
// day, never skips an unfinished day, and skips a repeated attempt on the same
// local date so a failed run waits for the next daily trigger.
func planDaily(now time.Time, state dailyState, year, first, last int) (day int, latest int, ok bool) {
	latest = latestAocDay(now, year, first, last)
	if latest == 0 {
		return 0, 0, false
	}
	if first < 1 {
		first = 1
	}
	done := state.LastDay
	if done < first-1 {
		done = first - 1
	}
	if done >= latest {
		return 0, latest, false
	}
	target := done + 1
	if !aocDayAvailable(now, year, target) {
		return 0, latest, false
	}
	if state.LastAttemptDay == target && state.AttemptDate == now.Format("2006-01-02") {
		return 0, latest, false
	}
	return target, latest, true
}

func readDailyState(statePath string) dailyState {
	if statePath == "" {
		return dailyState{}
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		return dailyState{}
	}
	var state dailyState
	if err := json.Unmarshal(data, &state); err != nil {
		return dailyState{}
	}
	return state
}

func writeDailyState(statePath string, state dailyState) error {
	if statePath == "" {
		return errors.New("daily state path is empty")
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeOwnerOnlyFile(statePath, data)
}

func dailySubmitArgs(day int) ([]string, error) {
	if day < aocDailyFirstDay || day > aocDayCount {
		return nil, errors.New("daily submission day is out of range")
	}
	return []string{"run", fmt.Sprintf("./aoc submit %d", day)}, nil
}

// defaultDailyCommandRunner runs the OpenCode command with both output streams
// discarded, so a command failure cannot echo a cookie, response body or path.
func defaultDailyCommandRunner(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("missing daily command")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		return errors.New("opencode is not available")
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = appBaseDir()
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

func runDailySubmitWith(parent context.Context, day int, run dailyCommandRunner) error {
	args, err := dailySubmitArgs(day)
	if err != nil {
		return err
	}
	if run == nil {
		run = defaultDailyCommandRunner
	}
	ctx, cancel := context.WithTimeout(parent, aocDailyTimeout)
	defer cancel()
	if err := run(ctx, args); err != nil {
		return errors.New("opencode submit command failed")
	}
	return nil
}

// runDailyOnce performs one availability check and, when requested, one
// submission. It returns only generic errors; the state path never appears in
// output or in the returned error.
func runDailyOnce(now time.Time, statePath string, doRun bool, run dailyCommandRunner, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	state := readDailyState(statePath)
	day, latest, ok := planDaily(now, state, aocSubmitYear, aocDailyFirstDay, aocDayCount)
	if !ok {
		if latest == 0 {
			fmt.Fprintf(out, "Advent of Code %d: no day from %d is available yet\n", aocSubmitYear, aocDailyFirstDay)
		} else {
			fmt.Fprintf(out, "Advent of Code %d: no new day to submit; day %d is the latest available\n", aocSubmitYear, latest)
		}
		return nil
	}
	if !doRun {
		fmt.Fprintf(out, "Advent of Code %d day %d is available; would submit\n", aocSubmitYear, day)
		return nil
	}

	state.LastAttemptDay = day
	state.AttemptDate = now.Format("2006-01-02")
	if err := writeDailyState(statePath, state); err != nil {
		return errors.New("could not save daily timer state")
	}
	fmt.Fprintf(out, "Advent of Code %d day %d is available; submitting\n", aocSubmitYear, day)
	if err := runDailySubmitWith(context.Background(), day, run); err != nil {
		return err
	}
	state.LastDay = day
	if err := writeDailyState(statePath, state); err != nil {
		return errors.New("could not save daily timer state")
	}
	fmt.Fprintf(out, "Advent of Code %d day %d submitted\n", aocSubmitYear, day)
	return nil
}

func printDailyUsage() {
	fmt.Println("usage: aoc daily [--run] [--wait]")
	fmt.Println("Checks Advent of Code 2026 day availability from day 8.")
	fmt.Println("With --run, runs opencode run \"./aoc submit <day>\" for the next available day.")
	fmt.Println("With --wait, check now and then every day at 12:00 local time.")
	fmt.Println("State is kept in an owner-only file; no cookie, response body or path is printed.")
}

func parseDailyArgs(args []string) (run, wait, help bool, err error) {
	for _, arg := range args {
		switch arg {
		case "--run":
			run = true
		case "--wait":
			wait = true
		case "-h", "--help":
			help = true
		default:
			return false, false, false, errors.New("invalid daily arguments")
		}
	}
	return run, wait, help, nil
}

func runDaily(args []string) {
	doRun, wait, help, err := parseDailyArgs(args)
	if help {
		printDailyUsage()
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		printDailyUsage()
		os.Exit(2)
	}
	statePath := dailyStatePath()

	if !wait {
		if err := runDailyOnce(time.Now(), statePath, doRun, nil, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	// --wait makes the CLI itself the timer: check once at startup, then wait
	// for the next local 12:00. A failed run stays generic and the loop keeps
	// going so the next day is still attempted.
	if err := runDailyOnce(time.Now(), statePath, doRun, nil, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	for {
		next := nextDailyAt(time.Now(), aocDailyHour, aocDailyMinute)
		time.Sleep(time.Until(next))
		if err := runDailyOnce(time.Now(), statePath, doRun, nil, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}

// race area: fast-track one day. The first run submits Part One and records
// completion in an owner-only per-day state file, then prints done. A rerun
// skips Part One and submits Part Two. Errors stay generic so a cookie, a
// response body or a filesystem path never reaches the terminal.

type raceState struct {
	PartOneDone bool `json:"part_one_done"`
}

type raceOptions struct {
	Cookie         string
	Client         *http.Client
	BaseURL        string
	Year           int
	Day            int
	StatePath      string
	DayCachePath   string
	InputCachePath string
	Refresh        bool
	Now            time.Time
}

func raceStatePath(day int) string {
	return filepath.Join(appBaseDir(), ".tmp", "aoc", fmt.Sprintf("race-%d-%02d.json", aocSubmitYear, day))
}

func readRaceState(statePath string) raceState {
	if statePath == "" {
		return raceState{}
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		return raceState{}
	}
	var state raceState
	if err := json.Unmarshal(data, &state); err != nil {
		return raceState{}
	}
	return state
}

func writeRaceState(statePath string, state raceState) error {
	if strings.TrimSpace(statePath) == "" {
		return errors.New("race state path is empty")
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeOwnerOnlyFile(statePath, data)
}

func printRaceUsage() {
	fmt.Println("usage: aoc race <n> [--refresh]")
	fmt.Println("Fast-tracks Advent of Code 2026 day <n> (1-25): the first run submits part one and prints done, later runs submit part two.")
	fmt.Println("Runs only inside an OpenCode environment; days 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 and 12 have solvers.")
	fmt.Println("Race progress is kept in an owner-only per-day state file; no cookie, response body or path is printed.")
}

func parseRaceArgs(args []string) (int, bool, bool, error) {
	return parseDayFlags(args)
}

func runRace(args []string) {
	day, refresh, help, err := parseRaceArgs(args)
	if help {
		printRaceUsage()
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		printRaceUsage()
		os.Exit(2)
	}
	if !openCodeEnvFrom(os.Getenv) {
		fmt.Fprintln(os.Stderr, "aoc race only runs inside an OpenCode environment")
		os.Exit(1)
	}
	if !dayHasSolver(day) {
		fmt.Fprintln(os.Stderr, "only days 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 and 12 have solvers")
		os.Exit(2)
	}

	cookie, err := readSessionCookieFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	if err := runRaceOnce(ctx, raceOptions{
		Cookie:         cookie,
		Day:            day,
		StatePath:      raceStatePath(day),
		DayCachePath:   dayCachePath(day),
		InputCachePath: inputCachePath(day),
		Refresh:        refresh,
	}, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// runRaceOnce loads the cached or fresh puzzle and input, solves only the next
// part, submits it once, and records Part One completion before printing done.
func runRaceOnce(ctx context.Context, opts raceOptions, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	if opts.Day < 1 || opts.Day > aocDayCount {
		return fmt.Errorf("day must be a whole number from 1 to %d", aocDayCount)
	}
	if !dayHasSolver(opts.Day) {
		return errors.New("only days 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11 and 12 have solvers")
	}
	if strings.TrimSpace(opts.StatePath) == "" {
		return errors.New("race state path is empty")
	}

	state := readRaceState(opts.StatePath)
	target := 1
	if state.PartOneDone {
		target = 2
	}

	if _, _, err := loadDay(ctx, dayOptions{
		Cookie:    opts.Cookie,
		CachePath: opts.DayCachePath,
		Refresh:   opts.Refresh,
		Now:       opts.Now,
		Client:    opts.Client,
		BaseURL:   opts.BaseURL,
		Year:      opts.Year,
		Day:       opts.Day,
	}); err != nil {
		return err
	}
	input, _, err := loadInput(ctx, inputOptions{
		Cookie:    opts.Cookie,
		CachePath: opts.InputCachePath,
		Refresh:   opts.Refresh,
		Now:       opts.Now,
		Client:    opts.Client,
		BaseURL:   opts.BaseURL,
		Year:      opts.Year,
		Day:       opts.Day,
	})
	if err != nil {
		return err
	}
	answers, err := solveDayAnswers(opts.Day, input)
	if err != nil {
		return err
	}
	var answer dayAnswer
	found := false
	for _, candidate := range answers {
		if candidate.Level == target {
			answer = candidate
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("no answer for race part %d", target)
	}
	outcomes, err := submitAnswers(ctx, submitOptions{
		Cookie:  opts.Cookie,
		Client:  opts.Client,
		BaseURL: opts.BaseURL,
		Year:    opts.Year,
		Day:     opts.Day,
	}, []dayAnswer{answer})
	if err != nil {
		return err
	}
	fmt.Fprint(out, submitSummary(opts.Day, outcomes))
	if !submitOutcomesSucceeded(outcomes) {
		return errors.New("race submission did not succeed")
	}
	if target == 1 {
		state.PartOneDone = true
		if err := writeRaceState(opts.StatePath, state); err != nil {
			return errors.New("could not save race state")
		}
		fmt.Fprintln(out, "done")
	}
	return nil
}

// explain area: generate a Vietnamese page for one day under /day/<day>. The
// page is written to an owner-only file and served from disk; the index links
// only days that already have a generated page. Errors stay generic so a
// cookie, response body or filesystem path never reaches the terminal.

const explainIndexMarker = "<!-- DAYS -->"

type explainOptions struct {
	Cookie    string
	CachePath string
	OutputDir string
	Refresh   bool
	Now       time.Time
	Client    *http.Client
	BaseURL   string
	Year      int
	Day       int
}

func explainDir() string {
	return filepath.Join(appBaseDir(), ".tmp", "aoc", "explain")
}

func explainPagePath(dir string, day int) string {
	if dir == "" {
		dir = explainDir()
	}
	return filepath.Join(dir, fmt.Sprintf("day-%02d.html", day))
}

func explainPageExists(dir string, day int) bool {
	info, err := os.Stat(explainPagePath(dir, day))
	return err == nil && info.Mode().IsRegular()
}

// explainStory returns the narrative setting of the day in Vietnamese. Known
// solver days describe the scene; later days fall back to a generic
// introduction in plain language.
func explainStory(day int) string {
	switch day {
	case 1:
		return "Bạn làm việc ở một trạm quan trắc giữa vùng tuyết. Các thiết bị gửi về một danh sách ID bị xáo trộn, và bạn cần tìm ra những ID xuất hiện nhiều nhất và ít nhất để khôi phục tín hiệu."
	case 2:
		return "Bạn lái xe trượt tuyết qua sáu trạm màu xếp thành vòng. Mỗi chỉ dẫn đưa bạn đến trạm cùng màu; quay lại đúng trạm hiện tại nghĩa là đi thêm một vòng đầy."
	case 3:
		return "Bạn khảo sát một khu rừng và đánh dấu từng cây trên bản đồ. Nhiệm vụ là tìm những hình vuông có cả bốn góc đều là cây."
	case 4:
		return "Bạn vận hành một máy in mã vạch nhiều màu. Máy lặp lại một dãy lệnh, còn dấu hỏi là vị trí chưa đọc được trên băng giấy."
	case 5:
		return "Bạn tìm thấy một chiếc lò vi sóng với bảng nút kỳ lạ. Mỗi lần bấm, giá trị bốn chữ số trên màn hình lại biến đổi theo một phép toán."
	case 6:
		return "Bạn bước vào một căn phòng tối có lưới đèn hình vuông. Một danh sách dây nối cho biết những đèn nào kề nhau, nhưng vị trí của chúng đã bị xóa."
	case 7:
		return "Bạn nhận được một tấm bản đồ cổ với các chỉ dẫn vị trí: tọa độ tuyệt đối, vị trí tương đối và vị trí nằm giữa hai địa điểm. Cần giải mã để tìm đúng vật phẩm."
	case 8:
		return "Bạn dừng chân ở một trạm nghỉ trước khu thu gom hạt neutrino dưới lòng đất. Cánh cửa phía trước chỉ mở khi bạn nhập đúng mật khẩu được tạo ra từ một chuỗi ký tự mở rộng dần."
	case 9:
		return "Bạn cùng các chú Elf ghé một quán kem và phát hiện máy làm kem mềm đã hỏng. Khi mở máy ra, bạn thấy bảng mạch in bị trầy xước gần hết các đường dẫn, nên bạn phải đọc lại hình dạng từng đường để in một bảng mạch thay thế."
	case 11:
		return "Bạn cùng các chú Elf dừng chân ở một kho hàng khổng lồ gần Bắc Cực để lấy bản giấy chính thức của số pi. Một sự cố mất điện và một chú Elf tò mò đã làm đổ cà phê lên chiếc máy tính duy nhất chạy phần mềm quản lý kho, nên bạn phải chạy bản sao lưu chương trình bằng tay để tìm nơi cất giữ món đồ."
	default:
		return fmt.Sprintf("Đề bài Ngày %d thuộc Advent of Code %d. Câu chuyện và bối cảnh của ngày này sẽ được bổ sung khi bộ giải hoàn thiện.", day, aocDayYear)
	}
}

// explainProblem returns the concrete task statement in Vietnamese. It names
// both parts and their inputs without repeating puzzle answers or the input.
func explainProblem(day int) string {
	switch day {
	case 1:
		return "Cho một danh sách số nguyên không âm. Phần Một chọn ba ID xuất hiện nhiều nhất và nhân chúng lại; Phần Hai chọn ba ID xuất hiện ít nhất và nhân chúng lại. Khi số lần xuất hiện bằng nhau, ID nhỏ hơn đứng trước; token không phải số nguyên không âm bị bỏ qua."
	case 2:
		return "Chuỗi chỉ dẫn chỉ gồm sáu màu r, o, y, g, b, v. Phần Một đi đúng thứ tự và cộng quãng đường. Phần Hai được dùng lại các chỉ dẫn theo thứ tự tùy ý, mỗi lượt chọn màu còn lại đi xa nhất, rồi cộng quãng đường."
	case 3:
		return "Cho lưới chữ nhật chỉ gồm # (cây) và . (trống). Phần Một đếm hình vuông ngay ngắn theo lưới có bốn góc là cây. Phần Hai cũng đếm hình vuông bị xoay, mỗi hình chỉ tính một lần."
	case 4:
		return "Mỗi dòng là một mã vạch gồm sáu màu r, o, y, g, b và ký tự ?. Cần tìm dãy lệnh lặp lại ngắn nhất sao cho mọi vị trí đã biết ở cùng một chỗ trong dãy đều có cùng màu. Phần Một cộng độ dài dãy lặp ngắn nhất của từng dòng; Phần Hai bỏ hết xuống dòng, ghép thành một mã vạch rồi tính lại."
	case 5:
		return "Các nút được viết trong ngoặc vuông: số để nối thêm chữ số, *n để nhân, /n để chia, a->b để thay chữ số, oct để đổi sang hệ cơ số tám và bksp để xóa chữ số cuối. Bắt đầu từ 0. Phần Một cộng mọi giá trị khác nhau đạt được sau tối đa ba lần bấm; Phần Hai cộng mọi giá trị đạt được với số lần bấm tùy ý khi màn hình vẫn trong bốn chữ số."
	case 6:
		return "Mỗi dòng ID-other,other,... là các dây nối giữa những đèn kề nhau. Phần Một dựng lại lưới vuông và in ID của đèn ở chính giữa. Phần Hai xoay hoặc lật lưới sao cho đèn 1, 2, 3 lần lượt nằm ở (47,30), (29,59), (56,35), rồi in tọa độ của đèn 2026."
	case 7:
		return "Các dòng có dạng A is at x,y, A is x,y from B hoặc A is between B and C. Cần lập và giải các phương trình để xác định vị trí SHOVEL ở Phần Một và vị trí tên X ở Phần Hai; kết quả có thể chứa nửa đơn vị như 2.5."
	case 8:
		return "Đầu vào cho bạn một chuỗi khởi đầu (hạt giống), vị trí bắt đầu đọc và độ dài mật khẩu. Qua mỗi lượt N, chương trình cắt N chữ cái tính từ vị trí thứ N của chuỗi hiện tại, đảo ngược thứ tự rồi nối vào cuối chuỗi. Ở Phần Một, bạn đọc mật khẩu bắt đầu từ vị trí đã cho. Ở Phần Hai, vị trí bắt đầu được cộng thêm 100000000000000 nên chuỗi đầy đủ quá lớn để tạo ra trực tiếp; bạn phải lần ngược từng lượt để tìm đúng ký tự."
	case 9:
		return "Bảng mạch là một lưới các ô: # là vật cản, . là đường dẫn bị hỏng chưa rõ hình dạng, còn |, -, F, 7, L, J là những đường dẫn đã biết. Mỗi đường dẫn luôn nối đúng hai hướng: | nối trên và dưới, - nối trái và phải, F nối dưới và phải, 7 nối dưới và trái, L nối trên và phải, J nối trên và trái. Phần Một suy ra hình dạng của những ô . chỉ còn đúng một khả năng rồi cộng thời gian in của mọi đường đã biết hoặc đã suy ra. Thời gian in của một ô bằng thời gian gốc của hình dạng nhân với 1 + chỉ số hàng + 1000 × chỉ số cột, với hàng và cột đều đếm từ 0. Phần Hai điền nốt mọi ô . sao cho toàn bộ đường dẫn tạo thành một vòng kín duy nhất, rồi tính tổng thời gian in."
	case 11:
		return "Chương trình quản lý kho chỉ có một thanh ghi gọi là acc và hai dạng lệnh: acc = acc + X cộng X vào acc, còn acc = X - acc thay acc bằng X trừ acc. Mỗi lệnh có thể kèm điều kiện if acc < Y hoặc if acc > Y và chỉ được chạy khi điều kiện đúng. Phần Một nạp 2026 vào acc, chạy các lệnh từ trên xuống rồi đọc giá trị cuối cùng. Phần Hai hiểu chương trình theo chiều ngược lại: đếm mọi vị trí ban đầu, kể cả số âm, mà sau khi chạy sẽ cho ra 2026."
	default:
		return "Phần tóm tắt tiếng Việt chi tiết sẽ được bổ sung khi bộ giải của ngày này hoàn thiện. Trước mắt, trang giữ các bước đọc đề và xác định hai câu hỏi của Phần Một và Phần Hai."
	}
}

// explainApproach returns the solution steps in Vietnamese. It describes the
// algorithm only, never a puzzle answer, input, cookie or filesystem path.
func explainApproach(day int) []string {
	switch day {
	case 1:
		return []string{
			"Đếm số lần xuất hiện của từng ID, rồi sắp xếp từ nhiều đến ít; nếu hai ID xuất hiện cùng số lần thì ID nhỏ hơn đứng trước.",
			"Phần Một lấy ba ID đứng đầu; Phần Hai lấy ba ID đứng cuối.",
			"Nhân ba ID đã chọn và kiểm tra tràn số trước khi in kết quả.",
		}
	case 2:
		return []string{
			"Gán sáu màu cho sáu trạm màu và xử lý mỗi chỉ dẫn như một bước nhảy; bước cùng màu tương ứng một vòng đầy.",
			"Phần Một cộng dồn quãng đường theo chuỗi màu lặp lại.",
			"Phần Hai luôn chọn màu còn lại cho bước đi xa nhất tại mỗi lượt.",
		}
	case 3:
		return []string{
			"Đọc bản đồ thành lưới và ghi lại tọa độ các cây.",
			"Phần Một duyệt các cặp cây theo hàng, kiểm tra hai cột tương ứng để đếm hình vuông ngay ngắn theo lưới.",
			"Phần Hai coi mỗi cặp cây là một đường chéo, suy ra hai góc còn lại và chia đôi số lần đếm để mỗi hình vuông xoay chỉ được tính một lần.",
		}
	case 4:
		return []string{
			"Tìm dãy lệnh lặp lại ngắn nhất sao cho các màu đã biết ở cùng một vị trí trong dãy phải giống nhau.",
			"Phần Một tính độ dài dãy lặp ngắn nhất cho từng dòng rồi cộng lại.",
			"Phần Hai bỏ hết ký tự xuống dòng, ghép thành một mã vạch duy nhất rồi lặp lại cùng phép tính.",
		}
	case 5:
		return []string{
			"Bắt đầu từ 0 và lần lượt thử mọi nút hợp lệ để mở rộng các giá trị đạt được sau mỗi lần bấm, không thử lại giá trị đã có.",
			"Phần Một dừng sau ba lần bấm và cộng các giá trị khác nhau nhận được.",
			"Phần Hai chạy tiếp đến khi không còn giá trị mới trong giới hạn bốn chữ số, coi lần bấm vượt giới hạn là không đổi giá trị.",
		}
	case 6:
		return []string{
			"Đọc các dây nối thành các cặp đèn hai chiều kèm khoảng cách và kiểm tra mọi dây nối hai đèn kề nhau theo phương ngang hoặc dọc.",
			"Dựng lại tọa độ lưới từ khoảng cách tới hai góc kề nhau, rồi tìm đèn ở chính giữa.",
			"Phần Hai thử tám cách xoay hoặc lật hình vuông cùng phép dịch chuyển cố định bởi các đèn mốc, sau đó đọc tọa độ đèn cần tìm.",
		}
	case 7:
		return []string{
			"Lưu tọa độ ở dạng nhân đôi để biểu diễn chính xác khoảng lệch và nửa khoảng cách.",
			"Mỗi chỉ dẫn tạo một phương trình bậc nhất; giải các phương trình để tìm vị trí.",
			"Phần Một đọc vị trí SHOVEL; Phần Hai đọc vị trí có tên X, chỉ báo kết quả khi vị trí mục tiêu không phụ thuộc ẩn chưa xác định.",
		}
	case 8:
		return []string{
			"Đọc chuỗi khởi đầu, vị trí bắt đầu và độ dài mật khẩu; sau N lượt, tổng độ dài chuỗi bằng độ dài ban đầu cộng thêm 1 + 2 + ... + N.",
			"Khi cần tìm một ký tự ở vị trí xa, xác định lượt N đầu tiên mà chuỗi đã dài tới vị trí đó.",
			"Nếu ký tự nằm ở đoạn vừa nối thêm, tìm vị trí tương ứng phía trước lượt đó (do đoạn nối đã bị đảo ngược); lặp lại cho tới khi quay về chuỗi khởi đầu.",
			"Phần Một đọc từ vị trí ban đầu; Phần Hai cộng thêm 100000000000000 vào vị trí bắt đầu rồi đọc đủ độ dài cần lấy.",
		}
	case 9:
		return []string{
			"Đọc bảng thành lưới; mỗi ô đã biết giữ cố định cặp hướng của nó, còn mỗi ô . có sáu khả năng là |, -, F, 7, L hoặc J.",
			"Với từng ô, loại bỏ những hình dạng cần nối theo một hướng mà ô kề bên không thể nối ngược lại; vật cản và mép bảng buộc hướng đó phải tắt.",
			"Lặp lại việc loại bỏ cho tới khi không còn thay đổi. Phần Một cộng thời gian in của mọi ô chỉ còn đúng một hình dạng.",
			"Phần Hai thử các lựa chọn còn lại, gộp những cạnh đã chắc chắn và loại mọi vòng kín không phủ hết các đường dẫn, cho tới khi cả bảng là một vòng duy nhất.",
			"Cộng thời gian in của vòng kín hoàn chỉnh để ra kết quả Phần Hai.",
		}
	case 11:
		return []string{
			"Đọc từng dòng thành một lệnh, ghi lại đây là phép cộng hay phép trừ và điều kiện đi kèm nếu có.",
			"Phần Một đặt acc bằng 2026 rồi chạy lần lượt các lệnh; lệnh có điều kiện bị bỏ qua khi điều kiện sai.",
			"Phần Hai đi ngược từ giá trị đích 2026: với mỗi lệnh, tính tập giá trị đầu vào có thể dẫn tới tập giá trị đầu ra hiện tại.",
			"Vì mỗi lệnh biến một giá trị thành đúng một giá trị và nhánh bỏ qua giữ nguyên giá trị, tập này luôn là hợp các đoạn số nguyên; gộp các đoạn chồng nhau sau mỗi bước.",
			"Đếm tổng số số nguyên trong các đoạn còn lại để ra số vị trí ở Phần Hai.",
		}
	default:
		return []string{
			"Đọc kỹ đề bài, xác định dữ liệu đầu vào, các ràng buộc và hai câu hỏi của Phần Một và Phần Hai.",
			"Tách bài toán thành các bước nhỏ, kiểm tra bằng ví dụ trong đề rồi tối ưu theo kích thước dữ liệu thực tế.",
			"Bộ giải CLI cho ngày này chưa được bổ sung; trang sẽ được cập nhật khi có thuật toán tương ứng.",
		}
	}
}

// explainExample pairs a short Python snippet with a Vietnamese explanation of
// how the snippet works and what result it produces.
type explainExample struct {
	Code        string
	Explanation string
}

// explainExamples returns concrete, solver-grounded code examples in
// Vietnamese. Known days show a short Python snippet and explain it; days
// without a solver return no examples so the page can show a clear fallback
// note.
func explainExamples(day int) []explainExample {
	switch day {
	case 1:
		return []explainExample{
			{
				Code: `from collections import Counter

ids = []
for token in "1 1 1 2 2 3 4 4 5".split():
    if token.isdigit():          # bỏ qua token không phải số không âm
        ids.append(int(token))

counts = Counter(ids)
# counts = {1: 3, 2: 2, 3: 1, 4: 2, 5: 1}`,
				Explanation: "Đoạn mã tách từng token, bỏ qua token không phải số nguyên không âm rồi đếm số lần xuất hiện bằng Counter. Với dãy trên, ID 1 xuất hiện 3 lần; ID 2 và 4 xuất hiện 2 lần; ID 3 và 5 xuất hiện 1 lần.",
			},
			{
				Code: `ranked = sorted(counts.items(), key=lambda item: (-item[1], item[0]))
best = ranked[:3]                                           # 1, 2, 4
worst = sorted(counts.items(), key=lambda item: (item[1], item[0]))[:3]
# best  = [(1, 3), (2, 2), (4, 2)] => 1 * 2 * 4 = 8
# worst = [(3, 1), (5, 1), (2, 2)] => 3 * 5 * 2 = 30`,
				Explanation: "Sắp xếp giảm dần theo số lần xuất hiện; nếu hai ID xuất hiện cùng số lần thì ID nhỏ hơn đứng trước. Phần Một lấy ba ID đầu nên được 1, 2, 4 với 1 × 2 × 4 = 8; Phần Hai sắp xếp ngược lại nên được 3, 5, 2 với 3 × 5 × 2 = 30.",
			},
		}
	case 2:
		return []explainExample{
			{
				Code: `colors = "roygbv"
position = 0                     # bắt đầu ở r (0)
part_one = 0
for color in "gr":
    target = colors.index(color)
    step = target - position
    if step <= 0:
        step += 6                # cùng màu hoặc vòng lại là một vòng đầy
    part_one += step
    position = target
# gr: g = 3 bước, r = 3 bước => 6`,
				Explanation: "Mỗi ký tự được đổi thành chỉ số 0..5 theo thứ tự r, o, y, g, b, v. Với chuỗi gr, từ r (0) đến g (3) là 3 bước, rồi từ g (3) về r (0) là 3 bước nữa nên Phần Một được 6.",
			},
			{
				Code: `from collections import Counter

remaining = Counter("gr")
position = 0
part_two = 0
while sum(remaining.values()) > 0:
    best_color, best_step = None, 0
    for color in colors:
        if remaining[color] == 0:
            continue
        step = colors.index(color) - position
        if step <= 0:
            step += 6            # cùng màu hoặc vòng lại là một vòng đầy
        if step > best_step:
            best_color, best_step = color, step
    part_two += best_step
    position = colors.index(best_color)
    remaining[best_color] -= 1
# r trước: đứng yên một vòng đầy = 6 bước
# g sau:  0 -> 3 = 3 bước
# tổng = 6 + 3 = 9`,
				Explanation: "Phần Hai không giữ thứ tự ban đầu mà luôn chọn bước đi xa nhất từ vị trí hiện tại. Từ r, chọn r cho một vòng đầy 6 bước; sau đó chọn g được 3 bước nữa, nên kết quả là 9.",
			},
		}
	case 3:
		return []explainExample{
			{
				Code: `grid = ["#.#", "...", "#.#"]
rows, cols = len(grid), len(grid[0])
part_one = 0
for top in range(rows):
    for size in range(1, rows - top):
        bottom = top + size
        for left in range(cols - size):
            if (grid[top][left] == "#" and grid[top][left + size] == "#"
                    and grid[bottom][left] == "#" and grid[bottom][left + size] == "#"):
                part_one += 1
# Lưới #.# / ... / #.# => part_one = 1`,
				Explanation: "Hai vòng lặp chọn cạnh trên và kích thước hình vuông, vòng trong kiểm tra bốn góc có phải cây không. Với lưới 3×3 gồm các hàng #.#, ... và #.#, hình vuông cạnh 2 có đủ bốn góc là cây nên Phần Một đếm được 1.",
			},
			{
				Code: `trees = [(r, c) for r, row in enumerate(grid)
         for c, cell in enumerate(row) if cell == "#"]
part_two = 0
for i, (r1, c1) in enumerate(trees):
    for r2, c2 in trees[i + 1:]:
        # hai cây là một đường chéo, suy ra hai góc còn lại
        r3 = (r1 + r2 + c1 - c2) // 2
        c3 = (c1 + c2 + r2 - r1) // 2
        r4 = (r1 + r2 - c1 + c2) // 2
        c4 = (c1 + c2 - r2 + r1) // 2
        if (r3, c3) in trees and (r4, c4) in trees:
            part_two += 1
part_two //= 2      # mỗi hình vuông có hai đường chéo
# Lưới #.# / ... / #.# => part_two = 1`,
				Explanation: "Phần Hai coi hai cây bất kỳ là một đường chéo, suy ra hai góc còn lại rồi kiểm tra chúng. Mỗi hình vuông bị đếm hai lần theo hai đường chéo, nên kết quả cuối cùng được chia đôi; ví dụ này cũng cho 1.",
			},
		}
	case 4:
		return []explainExample{
			{
				Code: `def shortest_period(barcode):
    for period in range(1, len(barcode) + 1):
        seen = {}
        for i, color in enumerate(barcode):
            if color == "?":
                continue
            slot = i % period
            if slot in seen and seen[slot] != color:
                break
            seen[slot] = color
        else:
            return period
    return len(barcode)

# ryry => 2, rrrr => 1, r?g => 3`,
				Explanation: "Với mỗi độ dài dãy lặp có thể, đoạn mã gom các vị trí ở cùng một chỗ trong dãy và yêu cầu chúng cùng màu. ryry cần dãy lặp dài 2, rrrr cần dãy lặp dài 1, còn r?g cần dãy lặp dài 3 vì dãy dài 1 và 2 buộc r với g vào cùng một ô.",
			},
			{
				Code: `lines = ["ryry", "rrrr"]
part_one = sum(shortest_period(line) for line in lines)
part_two = shortest_period("".join(lines))
# Phần Một: 2 + 1 = 3
# Phần Hai: "ryryrrrr" => 7`,
				Explanation: "Phần Một tính riêng cho từng dòng rồi cộng lại nên được 2 + 1 = 3. Phần Hai bỏ hết ký tự xuống dòng, ghép hai dòng thành một mã vạch duy nhất rồi lặp lại phép tính, cho dãy lặp dài 7.",
			},
		}
	case 5:
		return []explainExample{
			{
				Code: `buttons = [lambda value: int(str(value) + "1")]   # nút [1]
reachable = {0}
current = {0}
for _ in range(3):
    next_values = set()
    for value in current:
        for button in buttons:
            result = button(value)
            if result not in reachable:
                reachable.add(result)
                next_values.add(result)
    current = next_values
part_one = sum(reachable)
# [1] => 1 + 11 + 111 = 123`,
				Explanation: "Bắt đầu từ 0, sau mỗi lần bấm đoạn mã thử mọi nút hợp lệ và chỉ giữ giá trị chưa từng gặp. Với nút [1], sau ba lần bấm ta được 1, 11 và 111 nên Phần Một cộng được 123.",
			},
			{
				Code: `reachable = {0}
frontier = [0]
while frontier:
    value = frontier.pop()
    for button in buttons:
        result = button(value)
        if result <= 9999 and result not in reachable:
            reachable.add(result)
            frontier.append(result)
part_two = sum(reachable)
# [1]: 1 + 11 + 111 + 1111 = 1234`,
				Explanation: "Phần Hai tiếp tục mở rộng cho đến khi không còn giá trị mới, coi lần bấm vượt quá 9999 là không đổi giá trị. Với nút [1], giá trị 1111 vẫn hợp lệ còn 11111 bị loại, nên tổng là 1234.",
			},
		}
	case 6:
		return []explainExample{
			{
				Code: `n = 3
ids = list(range(1, n * n + 1))
middle = ids[(n * n) // 2]
# Lưới 3×3 xếp ID 1..9 theo hàng => middle = 5`,
				Explanation: "Lưới vuông có cạnh lẻ nên có đúng một đèn ở giữa. Với lưới 3×3 xếp ID 1..9 theo hàng, ô giữa nằm ở tọa độ (1,1) và mang ID 5, đó là kết quả Phần Một.",
			},
			{
				Code: `def transform(point, symmetry):
    x, y = point
    choices = [(x, y), (y, -x), (-x, -y), (-y, x),
               (x, -y), (-x, y), (y, x), (-y, -x)]
    return choices[symmetry]

anchors = {1: (0, 0), 2: (2, 0), 3: (0, 2)}
grid = {1: (0, 0), 2: (2, 0), 3: (0, 2), 9: (2, 2)}
for symmetry in range(8):
    moved = {light: transform(point, symmetry) for light, point in grid.items()}
    dx = anchors[1][0] - moved[1][0]
    dy = anchors[1][1] - moved[1][1]
    moved = {light: (x + dx, y + dy) for light, (x, y) in moved.items()}
    if all(moved[light] == anchors[light] for light in anchors):
        answer = moved[9]
        break
# Lưới khớp ba đèn mốc => đèn 9 ở (2, 2)`,
				Explanation: "Phần Hai thử tám cách xoay hoặc lật hình vuông, dịch chuyển để đèn 1 khớp rồi kiểm tra cả ba đèn mốc. Cách khớp cả ba đèn cho biết hướng của lưới; ở ví dụ nhỏ này lưới giữ nguyên nên đèn 9 ở (2,2).",
			},
		}
	case 7:
		return []explainExample{
			{
				Code: `positions = {}
positions["A"] = (2, 4)
positions["SHOVEL"] = (positions["A"][0] + 1, positions["A"][1] + 1)
positions["X"] = (
    (positions["A"][0] + positions["SHOVEL"][0]) / 2,
    (positions["A"][1] + positions["SHOVEL"][1]) / 2,
)
# A = (2, 4), SHOVEL = (3, 5), X = (2.5, 4.5)`,
				Explanation: "Mỗi dòng được đọc thành một phương trình vị trí. A ở (2,4); SHOVEL lệch (1,1) từ A nên ở (3,5); X nằm giữa A và SHOVEL nên là trung điểm (2.5,4.5).",
			},
			{
				Code: `# Lưu tọa độ nhân đôi để nửa đơn vị vẫn là số nguyên.
A = (4, 8)
SHOVEL = (A[0] + 2, A[1] + 2)          # lệch (1, 1) sau khi nhân đôi
X = ((A[0] + SHOVEL[0]) // 2, (A[1] + SHOVEL[1]) // 2)
print(X[0] / 2, X[1] / 2)
# 2.5 4.5`,
				Explanation: "Bộ giải lưu tọa độ nhân đôi để biểu diễn chính xác khoảng lệch và nửa khoảng cách mà không dùng số thực. Sau khi giải các phương trình, kết quả được chia lại cho 2 khi in, nên X hiện ra là 2.5,4.5.",
			},
		}
	case 8:
		return []explainExample{
			{
				Code: `def extend(seed, need):
    text = seed
    step = 1
    while len(text) < need:
        text += text[step - 1:2 * step - 1][::-1]
        step += 1
    return text

text = extend("abcde", 67)
password = text[59:59 + 8]
# password = "dceacbed"`,
				Explanation: "Hàm này nối thêm từng đoạn sau mỗi lượt: ở lượt N, lấy N chữ cái bắt đầu từ vị trí N, đảo ngược rồi gắn vào cuối. Với chuỗi khởi đầu \"abcde\", vị trí thứ 60 (đếm từ 1) ứng với chỉ số 59, lấy tiếp 8 ký tự sẽ ra \"dceacbed\".",
			},
			{
				Code: `def letter_at(seed, position):
    while position >= len(seed):
        step = 1
        while len(seed) + step * (step + 1) // 2 <= position:
            step += 1
        before = len(seed) + (step - 1) * step // 2
        position = before + 2 * step - 2 - position
    return seed[position]

print(letter_at("abcde", 100000000000059))
# e`,
				Explanation: "Vì Phần Hai cộng thêm 100000000000000 vào vị trí bắt đầu nên không thể dựng toàn bộ chuỗi. Hàm lần ngược tìm lượt đầu tiên phủ tới vị trí cần lấy, ánh xạ ngược về đoạn trước đó, và lặp lại đến khi rơi vào chuỗi khởi đầu nên chỉ mất ít bước.",
			},
		}
	case 9:
		return []explainExample{
			{
				Code: `UP, RIGHT, DOWN, LEFT = 1, 2, 4, 8
shapes = {
    "|": UP | DOWN, "-": LEFT | RIGHT,
    "F": RIGHT | DOWN, "7": LEFT | DOWN,
    "L": UP | RIGHT, "J": UP | LEFT,
}

# Ô hỏng ở góc trên trái chỉ có thể là F:
# phía trên và bên trái là mép bảng nên hai hướng đó phải tắt.
possible = set(shapes)
for direction in (UP, LEFT):
    possible = {name for name in possible
                if not (shapes[name] & direction)}
print(possible)   # {'F'}`,
				Explanation: "Mỗi hình dạng được biểu diễn bằng một cặp hướng. Ô hỏng ở góc trên trái không thể nối lên trên hoặc sang trái vì đó là mép bảng, nên chỉ hình không dùng hai hướng này còn lại; kết quả là F.",
			},
			{
				Code: `base = {"|": 2, "-": 3, "F": 5, "7": 7, "L": 11, "J": 13}
board = ["F-7", "|#|", "L-J"]
total = 0
for row, line in enumerate(board):
    for col, tile in enumerate(line):
        if tile in base:
            factor = 1 + row + 1000 * col
            total += base[tile] * factor
print(total)   # 50104`,
				Explanation: "Mỗi ô có đường dẫn được nhân với hệ số vị trí 1 + hàng + 1000 × cột. Ô F ở góc trên trái có hệ số 1 nên tốn 5 micro giây; ô J ở góc dưới phải có hệ số 1 + 2 + 2000 = 2003 nên tốn 13 × 2003 = 26039 micro giây. Cộng tất cả các ô có đường dẫn và bỏ qua vật cản # được 50104 micro giây.",
			},
			{
				Code: `UP, RIGHT, DOWN, LEFT = 1, 2, 4, 8
shapes = {
    "|": UP | DOWN, "-": LEFT | RIGHT,
    "F": RIGHT | DOWN, "7": LEFT | DOWN,
    "L": UP | RIGHT, "J": UP | LEFT,
}
steps = {UP: (-1, 0), DOWN: (1, 0), LEFT: (0, -1), RIGHT: (0, 1)}

def single_loop(chosen):
    graph = {cell: [] for cell in chosen}
    for (row, col), shape in chosen.items():
        for direction, (dr, dc) in steps.items():
            if shapes[shape] & direction:
                other = (row + dr, col + dc)
                if other not in chosen:
                    return False
                graph[(row, col)].append(other)
    if any(len(edges) != 2 for edges in graph.values()):
        return False
    seen, stack = set(), [next(iter(graph))]
    while stack:
        cell = stack.pop()
        if cell not in seen:
            seen.add(cell)
            stack.extend(graph[cell])
    return len(seen) == len(graph)

chosen = {(0, 0): "F", (0, 1): "7", (1, 0): "L", (1, 1): "J"}
print(single_loop(chosen))   # True`,
				Explanation: "Mỗi cạnh nối hai ô kề nhau được thêm vào đồ thị. Một vòng kín hợp lệ khi mọi ô có đúng hai cạnh và cả đồ thị liên thông; với bốn ô xếp thành hình vuông, F, 7, L, J tạo thành một vòng kín nên hàm trả về True.",
			},
		}
	case 11:
		return []explainExample{
			{
				Code: `program = """acc = acc + 48 if acc < 460
acc = 1538 - acc
acc = 2109 - acc if acc > 1055
acc = acc + 513
acc = acc + -8 if acc > 1554
acc = 3937 - acc
acc = 4773 - acc if acc > 2385
acc = acc + 1 if acc > 2380
acc = 4765 - acc if acc < 2382
acc = acc + -1 if acc < 2384
acc = 4769 - acc if acc < 2385
acc = acc + -359"""

acc = 2026
for line in program.splitlines():
    parts = line.split()
    if len(parts) == 9:
        cmp, threshold = parts[7], int(parts[8])
        if (cmp == "<" and acc >= threshold) or (cmp == ">" and acc <= threshold):
            continue
    if parts[3] == "+":
        acc += int(parts[4])
    else:
        acc = int(parts[2]) - acc
print(acc)   # 3545`,
				Explanation: "Mỗi dòng được tách thành các từ để biết đây là phép cộng hay phép trừ. Khi có điều kiện, đoạn mã kiểm tra trước: nếu acc không thỏa điều kiện thì bỏ qua lệnh, ngược lại mới áp dụng phép tính. Chạy chương trình mẫu từ 2026 cho ra vị trí 3545.",
			},
			{
				Code: `def merge(spans):
    merged = []
    for lo, hi in sorted(spans):
        if merged and lo <= merged[-1][1] + 1:
            merged[-1] = (merged[-1][0], max(merged[-1][1], hi))
        else:
            merged.append((lo, hi))
    return merged

spans = [(2026, 2026)]
for line in reversed(program.splitlines()):
    parts = line.split()
    add = parts[3] == "+"
    value = int(parts[4]) if add else int(parts[2])
    cmp = parts[7] if len(parts) == 9 else None
    threshold = int(parts[8]) if cmp else 0
    next_spans = []
    for lo, hi in spans:
        if cmp:                                  # nhánh bỏ qua lệnh
            skip_lo = max(lo, threshold) if cmp == "<" else lo
            skip_hi = hi if cmp == "<" else min(hi, threshold)
            if skip_lo <= skip_hi:
                next_spans.append((skip_lo, skip_hi))
        if add:                                  # nhánh chạy lệnh
            lo, hi = lo - value, hi - value
        else:
            lo, hi = value - hi, value - lo
        if cmp:                                  # chỉ giữ giá trị chọn nhánh chạy
            lo = max(lo, threshold + 1) if cmp == ">" else lo
            hi = min(hi, threshold - 1) if cmp == "<" else hi
        if lo <= hi:
            next_spans.append((lo, hi))
    spans = merge(next_spans)

print(sum(hi - lo + 1 for lo, hi in spans))   # 40`,
				Explanation: "Đi ngược từ 2026, mỗi lệnh được đảo lại: phép cộng trừ đi X, còn X - acc được đảo thành X - giá trị. Lệnh có điều kiện tách thành hai nhánh: nhánh bỏ qua giữ nguyên giá trị và chỉ nhận những giá trị làm điều kiện sai, nhánh chạy lệnh chỉ nhận những giá trị làm điều kiện đúng. Các đoạn chồng nhau được gộp lại, cuối cùng cộng độ dài các đoạn được 40 vị trí.",
			},
		}
	default:
		return nil
	}
}

// explainNoSolverNote is the clear Vietnamese fallback shown in the concrete
// examples section for days that do not have a CLI solver yet.
func explainNoSolverNote(day int) string {
	return fmt.Sprintf("Bộ giải CLI cho Ngày %d chưa được bổ sung, nên chưa có ví dụ mã cụ thể. Ví dụ sẽ xuất hiện khi bộ giải của ngày này hoàn thiện.", day)
}

const explainPageCSS = `:root{color-scheme:dark;--ui:-apple-system,BlinkMacSystemFont,"SF Pro Text","SF Pro Display","Helvetica Neue",Arial,sans-serif;--mono:"SFMono-Regular",ui-monospace,"SF Mono",Menlo,Monaco,Consolas,"Liberation Mono",monospace}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:flex-start;justify-content:center;padding:32px 16px;background:#0b0f14;color:#d8dee9;font-family:var(--ui);line-height:1.65;-webkit-font-smoothing:antialiased;-moz-osx-font-smoothing:grayscale;text-rendering:optimizeLegibility}
.window{width:min(920px,100%);border:1px solid #2a3441;border-radius:12px;background:#11161d;box-shadow:0 24px 80px rgba(0,0,0,.55);overflow:hidden}
.bar{display:flex;align-items:center;gap:8px;padding:11px 14px;border-bottom:1px solid #26303c;background:#171e27}
.dot{width:12px;height:12px;border-radius:50%;display:inline-block}
.red{background:#ff5f57}.yellow{background:#febc2e}.green{background:#28c840}
.title{margin-left:10px;color:#8b98a8;font-size:12px;font-family:var(--mono)}
.screen{padding:26px 30px 32px}
.prompt{margin:0 0 22px;color:#7f8b9a;font-size:13px;font-family:var(--mono)}
.prompt b{color:#8bd5a0;font-weight:600}
h1{margin:0 0 8px;font-size:clamp(24px,4vw,38px);line-height:1.2;color:#f3f6fa}
h1 span{display:block;margin-top:8px;color:#8b98a8;font-size:14px;font-weight:400}
.tag{margin:0 0 28px;color:#9aa7b6}
section{margin-top:26px;padding-top:22px;border-top:1px solid #232d39}
h2{margin:0 0 12px;font-size:17px;color:#8bd5a0}
ol,ul{margin:0;padding-left:24px}
li{margin:8px 0}
.example{margin:0 0 22px}
.example pre{margin:0 0 10px;padding:14px 16px;border:1px solid #26303c;border-radius:8px;background:#0c1117;color:#c7d0db;font-family:var(--mono);font-size:13px;line-height:1.55;overflow-x:auto}
.example p{margin:0;color:#9aa7b6}
.note{margin:0;padding:12px 14px;border:1px dashed #3a4654;border-radius:8px;color:#9aa7b6}
.back{margin:28px 0 0}
a{color:#79b8ff;text-decoration:none}
a:hover{text-decoration:underline}
@media(max-width:560px){.screen{padding:20px 18px 26px}body{padding:16px 8px}}`

// buildExplainPage returns a self-contained Vietnamese page. It shows the four
// plain-language sections only: story, problem, approach and concrete examples
// that pair a Python snippet with an explanation.
func buildExplainPage(day int) string {
	title := fmt.Sprintf("Ngày %d — Advent of Code %d", day, aocDayYear)
	var out strings.Builder
	out.WriteString("<!doctype html>\n<html lang=\"vi\">\n<head>\n")
	out.WriteString("<meta charset=\"utf-8\">\n")
	out.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	fmt.Fprintf(&out, "<title>%s · aoc</title>\n", html.EscapeString(title))
	out.WriteString("<style>")
	out.WriteString(explainPageCSS)
	out.WriteString("</style>\n</head>\n<body>\n<main class=\"window\">\n")
	out.WriteString("<div class=\"bar\"><span class=\"dot red\"></span><span class=\"dot yellow\"></span><span class=\"dot green\"></span>")
	fmt.Fprintf(&out, "<span class=\"title\">aoc — Ngày %d</span></div>\n", day)
	out.WriteString("<div class=\"screen\">\n")
	fmt.Fprintf(&out, "<p class=\"prompt\"><b>~ %%</b> aoc explain %d</p>\n", day)
	fmt.Fprintf(&out, "<h1>Ngày %d<span>Advent of Code %d</span></h1>\n", day, aocDayYear)
	out.WriteString("<section>\n<h2>Tóm tắt câu chuyện</h2>\n")
	fmt.Fprintf(&out, "<p>%s</p>\n</section>\n", html.EscapeString(explainStory(day)))
	out.WriteString("<section>\n<h2>Bài toán cần giải</h2>\n")
	fmt.Fprintf(&out, "<p>%s</p>\n</section>\n", html.EscapeString(explainProblem(day)))
	out.WriteString("<section>\n<h2>Hướng giải</h2>\n<ol>\n")
	for _, step := range explainApproach(day) {
		fmt.Fprintf(&out, "<li>%s</li>\n", html.EscapeString(step))
	}
	out.WriteString("</ol>\n</section>\n")
	out.WriteString("<section>\n<h2>Ví dụ cụ thể</h2>\n")
	examples := explainExamples(day)
	if len(examples) == 0 {
		fmt.Fprintf(&out, "<p class=\"note\">%s</p>\n", html.EscapeString(explainNoSolverNote(day)))
	}
	for _, example := range examples {
		out.WriteString("<figure class=\"example\">\n")
		fmt.Fprintf(&out, "<pre><code class=\"language-python\">%s</code></pre>\n", html.EscapeString(example.Code))
		fmt.Fprintf(&out, "<p>%s</p>\n", html.EscapeString(example.Explanation))
		out.WriteString("</figure>\n")
	}
	out.WriteString("</section>\n")
	out.WriteString("<p class=\"back\"><a href=\"/\">← Danh sách ngày</a></p>\n")
	out.WriteString("</div>\n</main>\n</body>\n</html>\n")
	return out.String()
}

// renderIndexHTML lists every day in the index, but only links days that
// already have a generated explain page.
func renderIndexHTML(template, dir string) string {
	var days strings.Builder
	for day := 1; day <= aocDayCount; day++ {
		if explainPageExists(dir, day) {
			fmt.Fprintf(&days, "<li><a href=\"/day/%d\"><span class=\"num\">%02d</span><span class=\"label\">Ngày %d</span></a></li>\n", day, day, day)
			continue
		}
		fmt.Fprintf(&days, "<li class=\"pending\"><span class=\"num\">%02d</span><span class=\"label\">Ngày %d</span></li>\n", day, day)
	}
	page := strings.Replace(template, explainIndexMarker, days.String(), 1)
	if !strings.Contains(template, explainIndexMarker) {
		page = strings.Replace(page, "</body>", days.String()+"</body>", 1)
	}
	return page
}

func writeExplainPage(dir string, day int, page string) error {
	if day < 1 || day > aocDayCount {
		return fmt.Errorf("day must be a whole number from 1 to %d", aocDayCount)
	}
	return writeOwnerOnlyFile(explainPagePath(dir, day), []byte(page))
}

// generateExplainPage loads the puzzle from the cache or AoC so the day is
// validated, renders the Vietnamese page and writes it as an owner-only file.
// The raw puzzle text is never embedded; load errors stay generic and write
// errors are replaced so a filesystem path is never printed.
func generateExplainPage(ctx context.Context, opts explainOptions) error {
	if _, _, err := loadDay(ctx, dayOptions{
		Cookie:    opts.Cookie,
		CachePath: opts.CachePath,
		Refresh:   opts.Refresh,
		Now:       opts.Now,
		Client:    opts.Client,
		BaseURL:   opts.BaseURL,
		Year:      opts.Year,
		Day:       opts.Day,
	}); err != nil {
		return err
	}
	page := buildExplainPage(opts.Day)
	if err := writeExplainPage(opts.OutputDir, opts.Day, page); err != nil {
		return errors.New("could not write the explain page")
	}
	return nil
}

func printExplainUsage() {
	fmt.Println("usage: aoc explain <n> [--refresh]")
	fmt.Println("Generates the Vietnamese page at /day/<n> for Advent of Code 2026 day <n> (1-25).")
	fmt.Println("It uses the cached puzzle or fetches it with the saved session cookie.")
	fmt.Println("With --refresh, bypass the one-hour puzzle cache and fetch the page again.")
	fmt.Println("The page is written as an owner-only file and is linked from the index.")
}

func parseExplainArgs(args []string) (int, bool, bool, error) {
	return parseDayFlags(args)
}

func runExplain(args []string) {
	day, refresh, help, err := parseExplainArgs(args)
	if help {
		printExplainUsage()
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		printExplainUsage()
		os.Exit(2)
	}

	cookie, err := readSessionCookieFrom(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Set AOC_SESSION, or point AOC_SESSION_FILE at an owner-only file.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := generateExplainPage(ctx, explainOptions{
		Cookie:    cookie,
		CachePath: dayCachePath(day),
		OutputDir: explainDir(),
		Refresh:   refresh,
		Day:       day,
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Đã tạo trang /day/%d\n", day)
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
	return newHandlerAt(explainDir())
}

func newHandlerAt(explainBaseDir string) http.Handler {
	staticContent, err := fs.Sub(staticFS, "static")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}
	indexHTML, err := fs.ReadFile(staticContent, "index.html")
	if err != nil {
		log.Fatalf("read index.html: %v", err)
	}
	fileServer := http.FileServer(http.FS(noDirFS{staticContent}))
	serveIndex := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, renderIndexHTML(string(indexHTML), explainBaseDir))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.HandleFunc("GET /agent-hub/", handleAgentHubStatus)
	mux.HandleFunc("GET /agent-hub/index.txt", handleAgentHubIndex)
	mux.HandleFunc("GET /agent-hub/archive.txt", handleAgentHubArchive)
	mux.HandleFunc("GET /agent-hub/{token}", handleAgentHubToken)
	mux.HandleFunc("GET /agent-hub/{token}/", handleAgentHubToken)
	mux.HandleFunc("GET /day/{day}", func(w http.ResponseWriter, r *http.Request) {
		handleExplainDayAt(w, r, explainBaseDir)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			serveIndex(w)
			return
		}
		raw := r.URL.Path
		rel := strings.TrimPrefix(path.Clean(raw), "/")
		if rel == "" || rel == "." {
			serveIndex(w)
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

func handleExplainDayAt(w http.ResponseWriter, r *http.Request, dir string) {
	day, err := parseDayArg(r.PathValue("day"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(explainPagePath(dir, day))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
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
