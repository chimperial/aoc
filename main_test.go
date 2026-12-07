package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testDBEnv      = "GBASE_TEST_DB"
	defaultTestDB  = ".tmp/test/app-test.db"
	testDBGuardMsg = "refusing to run tests: the test database must differ from the regular database and from the backups-registered database"
)

// resolveTestDBPath returns the test database setting. The environment wins;
// otherwise the default lives under .tmp and is git-ignored.
func resolveTestDBPath() string {
	if value := strings.TrimSpace(os.Getenv(testDBEnv)); value != "" {
		return value
	}
	return defaultTestDB
}

// samePath compares two paths after making them absolute.
func samePath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}

// backupRegisteredDB reads the private backup config and returns its database
// mapping, if any. It never returns the token.
func backupRegisteredDB(root string) string {
	data, err := os.ReadFile(filepath.Join(root, ".backup-config"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Items map[string]string `json:"items"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.Items["db"])
}

// guardTestDBPath rejects a test database that equals the regular database or
// the backups-registered database. The message never prints a real path.
func guardTestDBPath(testPath string, forbidden ...string) error {
	for _, candidate := range forbidden {
		if samePath(testPath, candidate) {
			return fmt.Errorf("%s", testDBGuardMsg)
		}
	}
	return nil
}

func TestMain(m *testing.M) {
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, testDBGuardMsg)
		os.Exit(1)
	}
	testPath := resolveTestDBPath()
	forbidden := []string{appDBPath}
	if registered := backupRegisteredDB(root); registered != "" {
		if !filepath.IsAbs(registered) {
			registered = filepath.Join(root, registered)
		}
		forbidden = append(forbidden, registered)
	}
	if err := guardTestDBPath(testPath, forbidden...); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	dir := filepath.Dir(testPath)
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintln(os.Stderr, testDBGuardMsg)
		os.Exit(1)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		fmt.Fprintln(os.Stderr, testDBGuardMsg)
		os.Exit(1)
	}
	file, err := os.OpenFile(testPath, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		fmt.Fprintln(os.Stderr, testDBGuardMsg)
		os.Exit(1)
	}
	_ = file.Close()
	_ = os.Chmod(testPath, 0600)
	_ = os.Setenv(testDBEnv, testPath)
	_ = os.Setenv("TMPDIR", dir)

	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestHealthz(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "ok" {
		t.Fatalf("body = %q, want %q", body, "ok")
	}
}

func TestSchemaEmbedded(t *testing.T) {
	if strings.TrimSpace(schemaSQL) == "" {
		t.Fatal("embedded schema.sql is empty")
	}
}

func TestAgentHubStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/agent-hub/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{"app: aoc", "domain: aoc.sondoha.com", "status: ok"} {
		if !strings.Contains(body, want) {
			t.Fatalf("agent hub status missing %q:\n%s", want, body)
		}
	}
}

func TestAgentHubIndexServed(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/agent-hub/index.txt", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := rec.Body.String(); !strings.Contains(body, "aoc local agent hub") {
		t.Fatalf("agent hub index = %q", body)
	}
}

func TestAgentHubCarriesReviewURLRule(t *testing.T) {
	if !strings.Contains(agentHubIndex, "public review URL only") {
		t.Fatal("agent hub index is missing the public review URL rule")
	}
}

func TestStaticRootServed(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := rec.Body.String(); !strings.Contains(body, "aoc") {
		t.Fatalf("root body missing app name: %q", body)
	}
}

func TestStaticNestedFileServed(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/index.html", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestStaticMissingFileReturns404(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/no-such-file.txt", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestStaticTraversalBlocked(t *testing.T) {
	for _, p := range []string{"/../main.go", "/..%2Fmain.go"} {
		rec := httptest.NewRecorder()
		newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("path %s status = %d, want %d", p, rec.Code, http.StatusNotFound)
		}
	}
}

func TestStaticOutsideStaticBlocked(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/main.go", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestStaticHiddenFileBlocked(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.hidden", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

const testLeaderboardJSON = `{
  "event": "2026",
  "owner_id": 1,
  "members": {
    "1": {"id": 1, "name": "Alice", "stars": 8, "local_score": 100, "global_score": 0, "last_star_ts": 1},
    "2": {"id": 2, "name": "Bob", "stars": 12, "local_score": 200, "global_score": 0, "last_star_ts": 2},
    "3": {"id": 3, "name": "", "stars": 3, "local_score": 50, "global_score": 0, "last_star_ts": 3}
  }
}`

func TestLeaderboardCacheTTL(t *testing.T) {
	if aocLeaderboardTTL < 900*time.Second {
		t.Fatalf("cache TTL = %v, want at least 900s", aocLeaderboardTTL)
	}
}

func TestLeaderboardCacheFresh(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "leaderboard.json")
	if err := writeLeaderboardCache(cachePath, now, []byte(testLeaderboardJSON)); err != nil {
		t.Fatal("could not seed leaderboard cache")
	}

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(testLeaderboardJSON))
	}))
	defer server.Close()

	lb, cached, err := loadLeaderboard(context.Background(), leaderboardOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(aocLeaderboardTTL - time.Second),
		Client:    server.Client(),
		BaseURL:   server.URL,
	})
	if err != nil {
		t.Fatalf("fresh cache load failed: %v", err)
	}
	if !cached {
		t.Fatal("fresh cache was not used")
	}
	if requests != 0 {
		t.Fatalf("network requests = %d, want 0", requests)
	}
	if lb.Members["1"].Name != "Alice" {
		t.Fatal("fresh cache returned unexpected data")
	}
}

func TestLeaderboardCacheExpired(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "leaderboard.json")
	if err := writeLeaderboardCache(cachePath, now, []byte(testLeaderboardJSON)); err != nil {
		t.Fatal("could not seed leaderboard cache")
	}

	requests := 0
	userAgent := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		userAgent = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(testLeaderboardJSON))
	}))
	defer server.Close()

	lb, cached, err := loadLeaderboard(context.Background(), leaderboardOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(aocLeaderboardTTL),
		Client:    server.Client(),
		BaseURL:   server.URL,
	})
	if err != nil {
		t.Fatalf("expired cache load failed: %v", err)
	}
	if cached {
		t.Fatal("expired cache was used")
	}
	if requests != 1 {
		t.Fatalf("network requests = %d, want 1", requests)
	}
	if userAgent != aocLeaderboardAgent {
		t.Fatalf("User-Agent = %q, want a clear app agent", userAgent)
	}
	if lb.Event != "2026" {
		t.Fatal("expired cache did not refresh from the network")
	}
	if _, ok := readLeaderboardCache(cachePath, now.Add(aocLeaderboardTTL+time.Second), aocLeaderboardTTL); !ok {
		t.Fatal("refreshed cache was not written")
	}
}

func TestLeaderboardRefreshBypassesCache(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "leaderboard.json")
	if err := writeLeaderboardCache(cachePath, now, []byte(testLeaderboardJSON)); err != nil {
		t.Fatal("could not seed leaderboard cache")
	}

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(testLeaderboardJSON))
	}))
	defer server.Close()

	_, cached, err := loadLeaderboard(context.Background(), leaderboardOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(time.Minute),
		Refresh:   true,
		Client:    server.Client(),
		BaseURL:   server.URL,
	})
	if err != nil {
		t.Fatalf("refresh load failed: %v", err)
	}
	if cached {
		t.Fatal("refresh should bypass the cache")
	}
	if requests != 1 {
		t.Fatalf("network requests = %d, want 1", requests)
	}
}

func TestLeaderboardMissingCookie(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	_, _, err := loadLeaderboard(context.Background(), leaderboardOptions{
		CachePath: filepath.Join(t.TempDir(), "leaderboard.json"),
		Client:    server.Client(),
		BaseURL:   server.URL,
	})
	if err == nil {
		t.Fatal("missing cookie should fail")
	}
	if requests != 0 {
		t.Fatalf("network requests = %d, want 0", requests)
	}
}

func TestLeaderboardNon200(t *testing.T) {
	cookie := "super-secret-cookie"
	cachePath := filepath.Join(t.TempDir(), "leaderboard.json")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer server.Close()

	_, _, err := loadLeaderboard(context.Background(), leaderboardOptions{
		Cookie:    cookie,
		CachePath: cachePath,
		Client:    server.Client(),
		BaseURL:   server.URL,
	})
	if err == nil {
		t.Fatal("non-200 response should fail")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("error = %q, want status code", err)
	}
	if strings.Contains(err.Error(), cookie) {
		t.Fatal("error leaked the session cookie")
	}
	if strings.Contains(err.Error(), cachePath) {
		t.Fatal("error leaked the cache path")
	}
}

func TestLeaderboardInvalidResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>please log in</html>"))
	}))
	defer server.Close()

	_, _, err := loadLeaderboard(context.Background(), leaderboardOptions{
		Cookie:    "test-session",
		CachePath: filepath.Join(t.TempDir(), "leaderboard.json"),
		Client:    server.Client(),
		BaseURL:   server.URL,
	})
	if err == nil {
		t.Fatal("non-JSON response should fail")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "session") {
		t.Fatalf("error = %q, want a session hint", err)
	}
	if strings.Contains(err.Error(), "log in") {
		t.Fatal("error leaked the response body")
	}
}

func TestSessionCookieSources(t *testing.T) {
	lookup := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}

	got, err := readSessionCookieFrom(lookup(map[string]string{aocSessionEnv: "  abc123  "}))
	if err != nil || got != "abc123" {
		t.Fatal("environment cookie should be trimmed and accepted")
	}

	if _, err := readSessionCookieFrom(lookup(map[string]string{aocSessionEnv: "abc\nInjected: yes"})); err == nil {
		t.Fatal("cookie with a newline should be rejected")
	}
}

func TestSessionCookieFilePermissions(t *testing.T) {
	sessionPath := filepath.Join(t.TempDir(), "session")
	if err := os.WriteFile(sessionPath, []byte("file-cookie\n"), 0600); err != nil {
		t.Fatal("could not write test session file")
	}
	lookup := func(key string) string {
		if key == aocSessionFileEnv {
			return sessionPath
		}
		return ""
	}

	got, err := readSessionCookieFrom(lookup)
	if err != nil || got != "file-cookie" {
		t.Fatal("owner-only session file should be accepted")
	}

	if err := os.Chmod(sessionPath, 0644); err != nil {
		t.Fatal("could not adjust test session file")
	}
	if _, err := readSessionCookieFrom(lookup); err == nil {
		t.Fatal("group/world-readable session file should be rejected")
	}
}

func TestWizardSavesOwnerOnlySession(t *testing.T) {
	sessionPath := filepath.Join(t.TempDir(), "aoc", "session")
	const cookie = "abc123def456"
	var out bytes.Buffer

	if err := runSessionWizard(strings.NewReader(cookie+"\n"), &out, sessionPath); err != nil {
		t.Fatalf("wizard failed: %v", err)
	}
	data, err := os.ReadFile(sessionPath)
	if err != nil {
		t.Fatal("wizard did not write the session file")
	}
	if strings.TrimSpace(string(data)) != cookie {
		t.Fatal("wizard wrote an unexpected session value")
	}
	info, err := os.Stat(sessionPath)
	if err != nil {
		t.Fatal("could not stat the session file")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("session file mode = %04o, want 0600", perm)
	}
	text := out.String()
	if strings.Contains(text, cookie) {
		t.Fatal("wizard echoed the session cookie")
	}
	if strings.Contains(text, sessionPath) || strings.Contains(text, filepath.Dir(sessionPath)) {
		t.Fatal("wizard leaked a filesystem path")
	}
}

func TestWizardRejectsEmptyCookie(t *testing.T) {
	sessionPath := filepath.Join(t.TempDir(), "session")
	var out bytes.Buffer

	err := runSessionWizard(strings.NewReader("\n"), &out, sessionPath)
	if err == nil {
		t.Fatal("empty cookie should fail")
	}
	if _, statErr := os.Stat(sessionPath); !os.IsNotExist(statErr) {
		t.Fatal("empty cookie should not create a session file")
	}
	if strings.Contains(err.Error(), sessionPath) {
		t.Fatal("error leaked the session path")
	}
}

func TestWizardRejectsInvalidCookie(t *testing.T) {
	inputs := []string{
		"abc def\n",
		strings.Repeat("a", aocSessionMaxLen+1) + "\n",
	}
	for _, input := range inputs {
		sessionPath := filepath.Join(t.TempDir(), "session")
		var out bytes.Buffer
		if err := runSessionWizard(strings.NewReader(input), &out, sessionPath); err == nil {
			t.Fatal("invalid cookie should fail")
		}
		if _, err := os.Stat(sessionPath); !os.IsNotExist(err) {
			t.Fatal("invalid cookie should not create a session file")
		}
	}
}

func TestWriteOwnerOnlyFileTightensPermissions(t *testing.T) {
	sessionPath := filepath.Join(t.TempDir(), "session")
	if err := os.WriteFile(sessionPath, []byte("old\n"), 0644); err != nil {
		t.Fatal("could not seed the session file")
	}
	if err := writeOwnerOnlyFile(sessionPath, []byte("new\n")); err != nil {
		t.Fatal("owner-only write failed")
	}
	info, err := os.Stat(sessionPath)
	if err != nil {
		t.Fatal("could not stat the session file")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("session file mode = %04o, want 0600", perm)
	}
}

func TestWizardWriteErrorIsGeneric(t *testing.T) {
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0600); err != nil {
		t.Fatal("could not create the blocking file")
	}
	const cookie = "secret-cookie-value"
	var out bytes.Buffer

	err := runSessionWizard(strings.NewReader(cookie+"\n"), &out, filepath.Join(blocked, "session"))
	if err == nil {
		t.Fatal("write failure should fail the wizard")
	}
	if strings.Contains(err.Error(), cookie) {
		t.Fatal("error leaked the session cookie")
	}
	if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), blocked) {
		t.Fatal("error leaked a filesystem path")
	}
}

func TestLeaderboardSummaryOrder(t *testing.T) {
	lb := leaderboardData{
		Event: "2026",
		Members: map[string]leaderboardMember{
			"1": {ID: 1, Name: "Alice", LocalScore: 100, Stars: 8},
			"2": {ID: 2, Name: "Bob", LocalScore: 200, Stars: 12},
			"3": {ID: 3, Name: "", LocalScore: 50, Stars: 3},
		},
	}
	out := leaderboardSummary(lb, "1696953")
	if !strings.Contains(out, "Advent of Code 2026 private leaderboard 1696953") {
		t.Fatalf("summary missing header: %q", out)
	}
	if !strings.Contains(out, "(anonymous)") {
		t.Fatal("summary should label anonymous members")
	}
	bob := strings.Index(out, "Bob")
	alice := strings.Index(out, "Alice")
	anon := strings.Index(out, "(anonymous)")
	if bob < 0 || alice < 0 || anon < 0 || !(bob < alice && alice < anon) {
		t.Fatalf("summary is not sorted by local score: %q", out)
	}
}
