package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
