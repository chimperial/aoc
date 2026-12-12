package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"math"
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

func TestAgentHubCarriesExplainRedeployRule(t *testing.T) {
	if !strings.Contains(agentHubIndex, "update the index UI") || !strings.Contains(agentHubIndex, "redeploy the app") {
		t.Fatal("agent hub index is missing the explain page index and redeploy rule")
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

func TestStaticIndexUsesAppleSystemFonts(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`lang="vi"`, "-apple-system", "BlinkMacSystemFont", `"SF Pro Text"`,
		`"Helvetica Neue"`, "font-family:var(--ui)", `"SFMono-Regular"`,
		"ui-monospace", `"SF Mono"`, "font-family:var(--mono)",
		"-webkit-font-smoothing:antialiased", "đoạn mã Python",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("index missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"đoạn mã Go", "Đề bài gốc", "phá hòa"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("index still contains %q:\n%s", unwanted, body)
		}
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

func TestExplainDayArgValidation(t *testing.T) {
	for _, raw := range []string{"1", "25", " 7 ", "07"} {
		day, refresh, help, err := parseExplainArgs([]string{raw})
		if err != nil || help || refresh {
			t.Fatalf("parseExplainArgs(%q) = %d, %v, %v, %v", raw, day, refresh, help, err)
		}
	}
	if day, refresh, help, err := parseExplainArgs([]string{"3", "--refresh"}); err != nil || help || !refresh || day != 3 {
		t.Fatalf("refresh args = %d, %v, %v, %v", day, refresh, help, err)
	}
	if _, _, help, err := parseExplainArgs([]string{"--help"}); err != nil || !help {
		t.Fatalf("help args = %v, %v", help, err)
	}
	for _, raw := range []string{"", "0", "26", "abc", "1.5", "-1"} {
		_, _, _, err := parseExplainArgs([]string{raw})
		if err == nil {
			t.Fatalf("parseExplainArgs(%q) should fail", raw)
		}
		if raw != "" && strings.Contains(err.Error(), raw) {
			t.Fatalf("error leaked rejected day %q: %v", raw, err)
		}
	}
	if _, _, _, err := parseExplainArgs(nil); err == nil {
		t.Fatal("missing day should fail")
	}
	if _, _, _, err := parseExplainArgs([]string{"1", "2"}); err == nil {
		t.Fatal("two days should fail")
	}
}

func TestExplainPageVietnameseContentAndTheme(t *testing.T) {
	page := buildExplainPage(1)
	sections := []string{
		"Tóm tắt câu chuyện", "Bài toán cần giải", "Hướng giải",
		"Ví dụ cụ thể",
	}
	last := -1
	for _, want := range sections {
		index := strings.Index(page, want)
		if index < 0 {
			t.Fatalf("explain page missing section %q", want)
		}
		if index <= last {
			t.Fatalf("explain page section %q is out of order", want)
		}
		last = index
	}
	for _, want := range []string{
		`lang="vi"`, "Ngày 1", "Advent of Code 2026", "aoc explain 1",
		"-apple-system", "BlinkMacSystemFont", `"SF Pro Text"`, `"Helvetica Neue"`,
		`"SFMono-Regular"`, "ui-monospace", `"SF Mono"`, "#11161d", "#8bd5a0",
		"1 × 2 × 4 = 8", "3 × 5 × 2 = 30",
		`<pre><code class="language-python">`, "from collections import Counter",
		"counts = Counter(ids)", "Đoạn mã tách từng token",
		"cùng số lần", "ID nhỏ hơn đứng trước",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("explain page missing %q", want)
		}
	}
	for _, unwanted := range []string{
		"Bốn phần: câu chuyện, bài toán, hướng giải và ví dụ cụ thể.",
		"Đề bài gốc", "phá hòa", "<script>", "Nội dung gốc",
		`class="language-go"`, "counts := map[int64]int{}",
	} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("explain page still contains %q", unwanted)
		}
	}
	unknown := buildExplainPage(10)
	for _, want := range []string{
		"Đề bài Ngày 10", "Bài toán cần giải",
		"Bộ giải CLI cho Ngày 10 chưa được bổ sung",
		"chưa có ví dụ mã cụ thể",
	} {
		if !strings.Contains(unknown, want) {
			t.Fatalf("generic explain page missing %q", want)
		}
	}
	for _, unwanted := range []string{
		"Bốn phần", "Đề bài gốc", "phá hòa",
		`<pre><code class="language-python">`,
	} {
		if strings.Contains(unknown, unwanted) {
			t.Fatalf("generic explain page still contains %q", unwanted)
		}
	}
	for day := 1; day <= 25; day++ {
		page := buildExplainPage(day)
		for _, unwanted := range []string{"Bốn phần", "Đề bài gốc", "phá hòa"} {
			if strings.Contains(page, unwanted) {
				t.Fatalf("day %d page still contains %q", day, unwanted)
			}
		}
	}
}

func TestExplainExamplesMatchSolvers(t *testing.T) {
	day1, err := solveDay1("1 1 1 2 2 3 4 4 5")
	if err != nil {
		t.Fatalf("day 1 example failed: %v", err)
	}
	if day1.PartOne.Product != 8 || day1.PartTwo.Product != 30 {
		t.Fatalf("day 1 example products = %d, %d, want 8, 30", day1.PartOne.Product, day1.PartTwo.Product)
	}

	day2, err := solveDay2("gr")
	if err != nil {
		t.Fatalf("day 2 example failed: %v", err)
	}
	if day2.PartOne != 6 || day2.PartTwo != 9 {
		t.Fatalf("day 2 example = %d, %d, want 6, 9", day2.PartOne, day2.PartTwo)
	}

	day3, err := solveDay3("#.#\n...\n#.#")
	if err != nil {
		t.Fatalf("day 3 example failed: %v", err)
	}
	if day3.PartOne != 1 || day3.PartTwo != 1 {
		t.Fatalf("day 3 example = %d, %d, want 1, 1", day3.PartOne, day3.PartTwo)
	}

	day4, err := solveDay4("ryry\nrrrr")
	if err != nil {
		t.Fatalf("day 4 example failed: %v", err)
	}
	if day4.PartOne != 3 || day4.PartTwo != 7 {
		t.Fatalf("day 4 example = %d, %d, want 3, 7", day4.PartOne, day4.PartTwo)
	}

	day5, err := solveDay5("[1]")
	if err != nil {
		t.Fatalf("day 5 example failed: %v", err)
	}
	if day5.PartOne != 123 || day5.PartTwo != 1234 {
		t.Fatalf("day 5 example = %d, %d, want 123, 1234", day5.PartOne, day5.PartTwo)
	}

	day7, err := solveDay7("A is at 2,4\nSHOVEL is 1,1 from A\nX is between A and SHOVEL")
	if err != nil {
		t.Fatalf("day 7 example failed: %v", err)
	}
	if day7.PartOne != "3,5" || day7.PartTwo != "2.5,4.5" {
		t.Fatalf("day 7 example = %q, %q, want 3,5 and 2.5,4.5", day7.PartOne, day7.PartTwo)
	}

	day8, err := solveDay8(day8ExampleInput)
	if err != nil {
		t.Fatalf("day 8 example failed: %v", err)
	}
	if day8.PartOne != "dceacbed" || day8.PartTwo != "edebcaac" {
		t.Fatalf("day 8 example = %q, %q, want dceacbed and edebcaac", day8.PartOne, day8.PartTwo)
	}

	for _, day := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 11} {
		examples := explainExamples(day)
		if len(examples) == 0 {
			t.Fatalf("day %d has a solver but no code examples", day)
		}
		for _, example := range examples {
			if strings.TrimSpace(example.Code) == "" {
				t.Fatalf("day %d example has no code snippet", day)
			}
			if strings.TrimSpace(example.Explanation) == "" {
				t.Fatalf("day %d example has no Vietnamese explanation", day)
			}
			if strings.Contains(example.Explanation, "phá hòa") {
				t.Fatalf("day %d example still uses jargon: %q", day, example.Explanation)
			}
			for _, goOnly := range []string{"package main", "func ", ":= ", "fmt."} {
				if strings.Contains(example.Code, goOnly) {
					t.Fatalf("day %d example still uses Go syntax %q: %q", day, goOnly, example.Code)
				}
			}
			if !strings.Contains(example.Code, "#") && !strings.Contains(example.Code, "=") {
				t.Fatalf("day %d example is not readable Python code: %q", day, example.Code)
			}
		}
	}
	day1Plain := strings.Join([]string{
		explainExamples(1)[1].Explanation,
		strings.Join(explainApproach(1), " "),
	}, " ")
	for _, want := range []string{"cùng số lần", "ID nhỏ hơn"} {
		if !strings.Contains(day1Plain, want) {
			t.Fatalf("day 1 equal-count explanation missing %q: %q", want, day1Plain)
		}
	}
	if examples := explainExamples(10); len(examples) != 0 {
		t.Fatalf("day 10 has no solver but returned %d code examples", len(examples))
	}
	fallback := explainNoSolverNote(10)
	if !strings.Contains(fallback, "Ngày 10") || !strings.Contains(fallback, "chưa") ||
		strings.Contains(fallback, "Bốn phần") || strings.Contains(fallback, "phá hòa") {
		t.Fatalf("day 10 fallback note = %q", fallback)
	}
}

const testDay8HTML = `<!DOCTYPE html>
<html>
<head>
<title>Day 8 - Advent of Code 2026</title>
<script>alert("day8-secret-script")</script>
</head>
<body>
<main>
<article class="day-desc">
<h2>--- Day 8: Neutrino Harvester ---</h2>
<p>Raw puzzle marker day8-raw-puzzle-text: start from the seed and extend it.</p>
</article>
<article class="day-desc">
<h2>--- Part Two ---</h2>
<p>Raw part two marker day8-raw-part-two.</p>
</article>
</main>
</body>
</html>`

func TestExplainDay8ExactVietnameseCopy(t *testing.T) {
	story := `Bạn dừng chân ở một trạm nghỉ trước khu thu gom hạt neutrino dưới lòng đất. Cánh cửa phía trước chỉ mở khi bạn nhập đúng mật khẩu được tạo ra từ một chuỗi ký tự mở rộng dần.`
	problem := `Đầu vào cho bạn một chuỗi khởi đầu (hạt giống), vị trí bắt đầu đọc và độ dài mật khẩu. Qua mỗi lượt N, chương trình cắt N chữ cái tính từ vị trí thứ N của chuỗi hiện tại, đảo ngược thứ tự rồi nối vào cuối chuỗi. Ở Phần Một, bạn đọc mật khẩu bắt đầu từ vị trí đã cho. Ở Phần Hai, vị trí bắt đầu được cộng thêm 100000000000000 nên chuỗi đầy đủ quá lớn để tạo ra trực tiếp; bạn phải lần ngược từng lượt để tìm đúng ký tự.`
	approach := []string{
		"Đọc chuỗi khởi đầu, vị trí bắt đầu và độ dài mật khẩu; sau N lượt, tổng độ dài chuỗi bằng độ dài ban đầu cộng thêm 1 + 2 + ... + N.",
		"Khi cần tìm một ký tự ở vị trí xa, xác định lượt N đầu tiên mà chuỗi đã dài tới vị trí đó.",
		"Nếu ký tự nằm ở đoạn vừa nối thêm, tìm vị trí tương ứng phía trước lượt đó (do đoạn nối đã bị đảo ngược); lặp lại cho tới khi quay về chuỗi khởi đầu.",
		"Phần Một đọc từ vị trí ban đầu; Phần Hai cộng thêm 100000000000000 vào vị trí bắt đầu rồi đọc đủ độ dài cần lấy.",
	}
	explanations := []string{
		`Hàm này nối thêm từng đoạn sau mỗi lượt: ở lượt N, lấy N chữ cái bắt đầu từ vị trí N, đảo ngược rồi gắn vào cuối. Với chuỗi khởi đầu "abcde", vị trí thứ 60 (đếm từ 1) ứng với chỉ số 59, lấy tiếp 8 ký tự sẽ ra "dceacbed".`,
		`Vì Phần Hai cộng thêm 100000000000000 vào vị trí bắt đầu nên không thể dựng toàn bộ chuỗi. Hàm lần ngược tìm lượt đầu tiên phủ tới vị trí cần lấy, ánh xạ ngược về đoạn trước đó, và lặp lại đến khi rơi vào chuỗi khởi đầu nên chỉ mất ít bước.`,
	}

	if got := explainStory(8); got != story {
		t.Fatalf("day 8 story = %q", got)
	}
	if got := explainProblem(8); got != problem {
		t.Fatalf("day 8 problem = %q", got)
	}
	gotApproach := explainApproach(8)
	if len(gotApproach) != len(approach) {
		t.Fatalf("day 8 approach has %d steps, want %d", len(gotApproach), len(approach))
	}
	for i := range approach {
		if gotApproach[i] != approach[i] {
			t.Fatalf("day 8 approach step %d = %q", i+1, gotApproach[i])
		}
	}

	examples := explainExamples(8)
	if len(examples) != 2 {
		t.Fatalf("day 8 has %d code examples, want 2", len(examples))
	}
	for i, wantCode := range []string{"def extend(seed, need):", "def letter_at(seed, position):"} {
		if !strings.Contains(examples[i].Code, wantCode) {
			t.Fatalf("day 8 example %d is missing %q: %q", i+1, wantCode, examples[i].Code)
		}
		if examples[i].Explanation != explanations[i] {
			t.Fatalf("day 8 example %d explanation = %q", i+1, examples[i].Explanation)
		}
	}

	sections := []string{"Tóm tắt câu chuyện", "Bài toán cần giải", "Hướng giải", "Ví dụ cụ thể"}
	page := buildExplainPage(8)
	last := -1
	for _, want := range sections {
		index := strings.Index(page, want)
		if index < 0 {
			t.Fatalf("day 8 page missing section %q", want)
		}
		if index <= last {
			t.Fatalf("day 8 page section %q is out of order", want)
		}
		last = index
	}
	wantCopy := append([]string{story, problem}, approach...)
	wantCopy = append(wantCopy, explanations...)
	for _, want := range wantCopy {
		if !strings.Contains(page, html.EscapeString(want)) {
			t.Fatalf("day 8 page missing exact copy %q", want)
		}
	}
	for _, unwanted := range []string{"Bốn phần", "Đề bài gốc", "Neutrino Harvester", "day8-raw-puzzle-text", "day8-raw-part-two"} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("day 8 page still contains %q", unwanted)
		}
	}

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "day8.html")
	if err := writeDayCache(cachePath, now, testDay8HTML); err != nil {
		t.Fatal("could not seed day 8 cache")
	}
	outDir := t.TempDir()
	cookie := "day8-session-secret"
	if err := generateExplainPage(context.Background(), explainOptions{
		Cookie:    cookie,
		CachePath: cachePath,
		OutputDir: outDir,
		Now:       now.Add(time.Minute),
		Day:       8,
	}); err != nil {
		t.Fatalf("day 8 generate failed: %v", err)
	}
	pagePath := explainPagePath(outDir, 8)
	data, err := os.ReadFile(pagePath)
	if err != nil {
		t.Fatal("generated day 8 page is missing")
	}
	body := string(data)
	for _, want := range append([]string{sections[0], sections[1], sections[2], sections[3]}, wantCopy...) {
		if !strings.Contains(body, html.EscapeString(want)) {
			t.Fatalf("generated day 8 page missing %q", want)
		}
	}
	for _, unwanted := range []string{
		cookie, cachePath, outDir,
		"Neutrino Harvester", "day8-raw-puzzle-text", "day8-raw-part-two",
		"day8-secret-script", "Bốn phần", "Đề bài gốc",
	} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("generated day 8 page leaked or embedded %q", unwanted)
		}
	}
	info, err := os.Stat(pagePath)
	if err != nil {
		t.Fatal("generated day 8 page is missing")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("generated day 8 page mode = %04o, want 0600", perm)
	}
}

func TestExplainDay9ExactVietnameseCopy(t *testing.T) {
	story := `Bạn cùng các chú Elf ghé một quán kem và phát hiện máy làm kem mềm đã hỏng. Khi mở máy ra, bạn thấy bảng mạch in bị trầy xước gần hết các đường dẫn, nên bạn phải đọc lại hình dạng từng đường để in một bảng mạch thay thế.`
	problem := `Bảng mạch là một lưới các ô: # là vật cản, . là đường dẫn bị hỏng chưa rõ hình dạng, còn |, -, F, 7, L, J là những đường dẫn đã biết. Mỗi đường dẫn luôn nối đúng hai hướng: | nối trên và dưới, - nối trái và phải, F nối dưới và phải, 7 nối dưới và trái, L nối trên và phải, J nối trên và trái. Phần Một suy ra hình dạng của những ô . chỉ còn đúng một khả năng rồi cộng thời gian in của mọi đường đã biết hoặc đã suy ra. Thời gian in của một ô bằng thời gian gốc của hình dạng nhân với 1 + chỉ số hàng + 1000 × chỉ số cột, với hàng và cột đều đếm từ 0. Phần Hai điền nốt mọi ô . sao cho toàn bộ đường dẫn tạo thành một vòng kín duy nhất, rồi tính tổng thời gian in.`
	approach := []string{
		"Đọc bảng thành lưới; mỗi ô đã biết giữ cố định cặp hướng của nó, còn mỗi ô . có sáu khả năng là |, -, F, 7, L hoặc J.",
		"Với từng ô, loại bỏ những hình dạng cần nối theo một hướng mà ô kề bên không thể nối ngược lại; vật cản và mép bảng buộc hướng đó phải tắt.",
		"Lặp lại việc loại bỏ cho tới khi không còn thay đổi. Phần Một cộng thời gian in của mọi ô chỉ còn đúng một hình dạng.",
		"Phần Hai thử các lựa chọn còn lại, gộp những cạnh đã chắc chắn và loại mọi vòng kín không phủ hết các đường dẫn, cho tới khi cả bảng là một vòng duy nhất.",
		"Cộng thời gian in của vòng kín hoàn chỉnh để ra kết quả Phần Hai.",
	}
	explanations := []string{
		"Mỗi hình dạng được biểu diễn bằng một cặp hướng. Ô hỏng ở góc trên trái không thể nối lên trên hoặc sang trái vì đó là mép bảng, nên chỉ hình không dùng hai hướng này còn lại; kết quả là F.",
		"Mỗi ô có đường dẫn được nhân với hệ số vị trí 1 + hàng + 1000 × cột. Ô F ở góc trên trái có hệ số 1 nên tốn 5 micro giây; ô J ở góc dưới phải có hệ số 1 + 2 + 2000 = 2003 nên tốn 13 × 2003 = 26039 micro giây. Cộng tất cả các ô có đường dẫn và bỏ qua vật cản # được 50104 micro giây.",
		"Mỗi cạnh nối hai ô kề nhau được thêm vào đồ thị. Một vòng kín hợp lệ khi mọi ô có đúng hai cạnh và cả đồ thị liên thông; với bốn ô xếp thành hình vuông, F, 7, L, J tạo thành một vòng kín nên hàm trả về True.",
	}

	if got := explainStory(9); got != story {
		t.Fatalf("day 9 story = %q", got)
	}
	if got := explainProblem(9); got != problem {
		t.Fatalf("day 9 problem = %q", got)
	}
	gotApproach := explainApproach(9)
	if len(gotApproach) != len(approach) {
		t.Fatalf("day 9 approach has %d steps, want %d", len(gotApproach), len(approach))
	}
	for i := range approach {
		if gotApproach[i] != approach[i] {
			t.Fatalf("day 9 approach step %d = %q", i+1, gotApproach[i])
		}
	}

	examples := explainExamples(9)
	if len(examples) != 3 {
		t.Fatalf("day 9 has %d code examples, want 3", len(examples))
	}
	for i, wantCode := range []string{
		"possible = set(shapes)",
		"factor = 1 + row + 1000 * col",
		"def single_loop(chosen):",
	} {
		if !strings.Contains(examples[i].Code, wantCode) {
			t.Fatalf("day 9 example %d is missing %q: %q", i+1, wantCode, examples[i].Code)
		}
		if examples[i].Explanation != explanations[i] {
			t.Fatalf("day 9 example %d explanation = %q", i+1, examples[i].Explanation)
		}
	}

	page := buildExplainPage(9)
	wantCopy := append([]string{story, problem}, approach...)
	wantCopy = append(wantCopy, explanations...)
	for _, want := range wantCopy {
		if !strings.Contains(page, html.EscapeString(want)) {
			t.Fatalf("day 9 page missing exact copy %q", want)
		}
	}
	for _, unwanted := range []string{
		"Bộ giải CLI cho Ngày 9 chưa được bổ sung",
		"Peaceful Parlor", "Bốn phần", "Đề bài gốc",
	} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("day 9 page still contains %q", unwanted)
		}
	}
}

func TestExplainDay11ExactVietnameseCopy(t *testing.T) {
	story := `Bạn cùng các chú Elf dừng chân ở một kho hàng khổng lồ gần Bắc Cực để lấy bản giấy chính thức của số pi. Một sự cố mất điện và một chú Elf tò mò đã làm đổ cà phê lên chiếc máy tính duy nhất chạy phần mềm quản lý kho, nên bạn phải chạy bản sao lưu chương trình bằng tay để tìm nơi cất giữ món đồ.`
	problem := `Chương trình quản lý kho chỉ có một thanh ghi gọi là acc và hai dạng lệnh: acc = acc + X cộng X vào acc, còn acc = X - acc thay acc bằng X trừ acc. Mỗi lệnh có thể kèm điều kiện if acc < Y hoặc if acc > Y và chỉ được chạy khi điều kiện đúng. Phần Một nạp 2026 vào acc, chạy các lệnh từ trên xuống rồi đọc giá trị cuối cùng. Phần Hai hiểu chương trình theo chiều ngược lại: đếm mọi vị trí ban đầu, kể cả số âm, mà sau khi chạy sẽ cho ra 2026.`
	approach := []string{
		"Đọc từng dòng thành một lệnh, ghi lại đây là phép cộng hay phép trừ và điều kiện đi kèm nếu có.",
		"Phần Một đặt acc bằng 2026 rồi chạy lần lượt các lệnh; lệnh có điều kiện bị bỏ qua khi điều kiện sai.",
		"Phần Hai đi ngược từ giá trị đích 2026: với mỗi lệnh, tính tập giá trị đầu vào có thể dẫn tới tập giá trị đầu ra hiện tại.",
		"Vì mỗi lệnh biến một giá trị thành đúng một giá trị và nhánh bỏ qua giữ nguyên giá trị, tập này luôn là hợp các đoạn số nguyên; gộp các đoạn chồng nhau sau mỗi bước.",
		"Đếm tổng số số nguyên trong các đoạn còn lại để ra số vị trí ở Phần Hai.",
	}
	explanations := []string{
		"Mỗi dòng được tách thành các từ để biết đây là phép cộng hay phép trừ. Khi có điều kiện, đoạn mã kiểm tra trước: nếu acc không thỏa điều kiện thì bỏ qua lệnh, ngược lại mới áp dụng phép tính. Chạy chương trình mẫu từ 2026 cho ra vị trí 3545.",
		"Đi ngược từ 2026, mỗi lệnh được đảo lại: phép cộng trừ đi X, còn X - acc được đảo thành X - giá trị. Lệnh có điều kiện tách thành hai nhánh: nhánh bỏ qua giữ nguyên giá trị và chỉ nhận những giá trị làm điều kiện sai, nhánh chạy lệnh chỉ nhận những giá trị làm điều kiện đúng. Các đoạn chồng nhau được gộp lại, cuối cùng cộng độ dài các đoạn được 40 vị trí.",
	}

	if got := explainStory(11); got != story {
		t.Fatalf("day 11 story = %q", got)
	}
	if got := explainProblem(11); got != problem {
		t.Fatalf("day 11 problem = %q", got)
	}
	gotApproach := explainApproach(11)
	if len(gotApproach) != len(approach) {
		t.Fatalf("day 11 approach has %d steps, want %d", len(gotApproach), len(approach))
	}
	for i := range approach {
		if gotApproach[i] != approach[i] {
			t.Fatalf("day 11 approach step %d = %q", i+1, gotApproach[i])
		}
	}

	examples := explainExamples(11)
	if len(examples) != 2 {
		t.Fatalf("day 11 has %d code examples, want 2", len(examples))
	}
	for i, wantCode := range []string{
		"print(acc)   # 3545",
		"print(sum(hi - lo + 1 for lo, hi in spans))   # 40",
	} {
		if !strings.Contains(examples[i].Code, wantCode) {
			t.Fatalf("day 11 example %d is missing %q: %q", i+1, wantCode, examples[i].Code)
		}
		if examples[i].Explanation != explanations[i] {
			t.Fatalf("day 11 example %d explanation = %q", i+1, examples[i].Explanation)
		}
	}

	page := buildExplainPage(11)
	wantCopy := append([]string{story, problem}, approach...)
	wantCopy = append(wantCopy, explanations...)
	for _, want := range wantCopy {
		if !strings.Contains(page, html.EscapeString(want)) {
			t.Fatalf("day 11 page missing exact copy %q", want)
		}
	}
	for _, unwanted := range []string{
		"Bộ giải CLI cho Ngày 11 chưa được bổ sung",
		"Sprawling Warehouse", "Bốn phần", "Đề bài gốc",
	} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("day 11 page still contains %q", unwanted)
		}
	}
}

func TestExplainDay7ExactVietnameseCopy(t *testing.T) {
	story := `Bạn nhận được một tấm bản đồ cổ với các chỉ dẫn vị trí: tọa độ tuyệt đối, vị trí tương đối và vị trí nằm giữa hai địa điểm. Cần giải mã để tìm đúng vật phẩm.`
	problem := `Các dòng có dạng A is at x,y, A is x,y from B hoặc A is between B and C. Cần lập và giải các phương trình để xác định vị trí SHOVEL ở Phần Một và vị trí tên X ở Phần Hai; kết quả có thể chứa nửa đơn vị như 2.5.`
	approach := []string{
		"Lưu tọa độ ở dạng nhân đôi để biểu diễn chính xác khoảng lệch và nửa khoảng cách.",
		"Mỗi chỉ dẫn tạo một phương trình bậc nhất; giải các phương trình để tìm vị trí.",
		"Phần Một đọc vị trí SHOVEL; Phần Hai đọc vị trí có tên X, chỉ báo kết quả khi vị trí mục tiêu không phụ thuộc ẩn chưa xác định.",
	}
	explanations := []string{
		"Mỗi dòng được đọc thành một phương trình vị trí. A ở (2,4); SHOVEL lệch (1,1) từ A nên ở (3,5); X nằm giữa A và SHOVEL nên là trung điểm (2.5,4.5).",
		"Bộ giải lưu tọa độ nhân đôi để biểu diễn chính xác khoảng lệch và nửa khoảng cách mà không dùng số thực. Sau khi giải các phương trình, kết quả được chia lại cho 2 khi in, nên X hiện ra là 2.5,4.5.",
	}

	if got := explainStory(7); got != story {
		t.Fatalf("day 7 story = %q", got)
	}
	if got := explainProblem(7); got != problem {
		t.Fatalf("day 7 problem = %q", got)
	}
	gotApproach := explainApproach(7)
	if len(gotApproach) != len(approach) {
		t.Fatalf("day 7 approach has %d steps, want %d", len(gotApproach), len(approach))
	}
	for i := range approach {
		if gotApproach[i] != approach[i] {
			t.Fatalf("day 7 approach step %d = %q", i+1, gotApproach[i])
		}
	}

	examples := explainExamples(7)
	if len(examples) != 2 {
		t.Fatalf("day 7 has %d code examples, want 2", len(examples))
	}
	for i, wantCode := range []string{
		`positions["SHOVEL"]`,
		"SHOVEL = (A[0] + 2, A[1] + 2)",
	} {
		if !strings.Contains(examples[i].Code, wantCode) {
			t.Fatalf("day 7 example %d is missing %q: %q", i+1, wantCode, examples[i].Code)
		}
		if examples[i].Explanation != explanations[i] {
			t.Fatalf("day 7 example %d explanation = %q", i+1, examples[i].Explanation)
		}
	}

	page := buildExplainPage(7)
	wantCopy := append([]string{story, problem}, approach...)
	wantCopy = append(wantCopy, explanations...)
	for _, want := range wantCopy {
		if !strings.Contains(page, html.EscapeString(want)) {
			t.Fatalf("day 7 page missing exact copy %q", want)
		}
	}
	for _, unwanted := range []string{
		"Bộ giải CLI cho Ngày 7 chưa được bổ sung",
		"Bốn phần", "Đề bài gốc",
	} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("day 7 page still contains %q", unwanted)
		}
	}
}

func TestExplainIndexLinksOnlyGeneratedDays(t *testing.T) {
	dir := t.TempDir()
	if err := writeExplainPage(dir, 3, buildExplainPage(3)); err != nil {
		t.Fatal("could not write explain page")
	}
	if err := writeExplainPage(dir, 20, buildExplainPage(20)); err != nil {
		t.Fatal("could not write explain page")
	}
	page := renderIndexHTML("<html><body><!-- DAYS --></body></html>", dir)
	for _, want := range []string{`href="/day/3"`, `href="/day/20"`, "Ngày 4", "Ngày 25"} {
		if !strings.Contains(page, want) {
			t.Fatalf("index missing %q:\n%s", want, page)
		}
	}
	for _, unwanted := range []string{`href="/day/4"`, `href="/day/25"`} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("index linked a day without content: %q", unwanted)
		}
	}
	info, err := os.Stat(explainPagePath(dir, 3))
	if err != nil {
		t.Fatal("generated explain page is missing")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("explain page mode = %04o, want 0600", perm)
	}
}

func TestExplainDayRouteServesGeneratedPage(t *testing.T) {
	dir := t.TempDir()
	if err := writeExplainPage(dir, 2, buildExplainPage(2)); err != nil {
		t.Fatal("could not write explain page")
	}
	handler := newHandlerAt(dir)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/day/2", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("day status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Ngày 2") || !strings.Contains(body, "Hướng giải") ||
		!strings.Contains(body, "Ví dụ cụ thể") || !strings.Contains(body, "6 + 3 = 9") {
		t.Fatalf("day page missing Vietnamese content:\n%s", body)
	}
	for _, unwanted := range []string{"Bốn phần", "Đề bài gốc", "phá hòa"} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("day page still contains %q:\n%s", unwanted, body)
		}
	}

	for _, path := range []string{"/day/1", "/day/26", "/day/abc", "/day/2/"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want %d", path, rec.Code, http.StatusNotFound)
		}
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	index := rec.Body.String()
	if !strings.Contains(index, `href="/day/2"`) {
		t.Fatal("index does not link the generated day")
	}
	if strings.Contains(index, `href="/day/1"`) {
		t.Fatal("index linked a day without content")
	}
}

func TestExplainGenerateWritesOwnerOnlyPage(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "day.html")
	if err := writeDayCache(cachePath, now, testDayHTML); err != nil {
		t.Fatal("could not seed day cache")
	}
	outDir := t.TempDir()
	if err := generateExplainPage(context.Background(), explainOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		OutputDir: outDir,
		Now:       now.Add(time.Minute),
		Day:       1,
	}); err != nil {
		t.Fatalf("generate failed: %v", err)
	}
	pagePath := explainPagePath(outDir, 1)
	data, err := os.ReadFile(pagePath)
	if err != nil {
		t.Fatal("generated page is missing")
	}
	body := string(data)
	for _, want := range []string{
		"Tóm tắt câu chuyện", "Bài toán cần giải", "Hướng giải", "Ví dụ cụ thể",
		`<pre><code class="language-python">`, "from collections import Counter",
		"counts = Counter(ids)", "-apple-system", "ui-monospace",
		"Đoạn mã tách từng token", "cùng số lần",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("generated page missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{
		"Bốn phần: câu chuyện, bài toán, hướng giải và ví dụ cụ thể.",
		"Đề bài gốc", "phá hòa", "Trebuchet?!", "1abc2", "Second part text.",
		"&#39;first&#39;", "Nội dung gốc", "<em>your</em>",
		"secret-script", "alert(", `class="language-go"`, "counts := map[int64]int{}",
	} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("generated page still contains %q:\n%s", unwanted, body)
		}
	}
	if strings.Contains(body, "test-session") {
		t.Fatal("generated page leaked the session cookie")
	}
	if strings.Contains(body, cachePath) || strings.Contains(body, outDir) {
		t.Fatal("generated page leaked a filesystem path")
	}
	info, err := os.Stat(pagePath)
	if err != nil {
		t.Fatal("generated page is missing")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("generated page mode = %04o, want 0600", perm)
	}
}

func TestExplainWriteErrorDoesNotLeakPath(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "day.html")
	if err := writeDayCache(cachePath, now, testDayHTML); err != nil {
		t.Fatal("could not seed day cache")
	}
	outDir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(outDir, []byte("x"), 0600); err != nil {
		t.Fatal("could not seed output path")
	}
	err := generateExplainPage(context.Background(), explainOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		OutputDir: outDir,
		Now:       now.Add(time.Minute),
		Day:       1,
	})
	if err == nil {
		t.Fatal("write failure should fail")
	}
	if err.Error() != "could not write the explain page" {
		t.Fatalf("error = %q, want a generic write error", err)
	}
	if strings.Contains(err.Error(), outDir) || strings.Contains(err.Error(), cachePath) {
		t.Fatalf("write error leaked a filesystem path: %v", err)
	}
}

func TestExplainGenerateNon200DoesNotLeak(t *testing.T) {
	cookie := "super-secret-cookie"
	cachePath := filepath.Join(t.TempDir(), "day.html")
	outDir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied body secret", http.StatusForbidden)
	}))
	defer server.Close()

	err := generateExplainPage(context.Background(), explainOptions{
		Cookie:    cookie,
		CachePath: cachePath,
		OutputDir: outDir,
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err == nil {
		t.Fatal("non-200 response should fail")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("error = %q, want status code", err)
	}
	for _, unwanted := range []string{cookie, cachePath, outDir, "denied body secret"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Fatalf("error leaked %q: %v", unwanted, err)
		}
	}
	if _, statErr := os.Stat(explainPagePath(outDir, 1)); !os.IsNotExist(statErr) {
		t.Fatal("a failed fetch wrote an explain page")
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

const testDayHTML = `<!DOCTYPE html>
<html>
<head>
<title>Day 1 - Advent of Code 2026</title>
<style>.day-desc { color: red; }</style>
<script>alert("secret-script")</script>
</head>
<body>
<nav>navigation noise</nav>
<main>
<article class="day-desc">
<h2>--- Day 1: Trebuchet?! ---</h2>
<p>Something is wrong with global snow production &amp; we need <em>your</em> help.</p>
<p>Find the two numbers &#39;first&#39; and last.</p>
<pre><code>1abc2
pqr3stu8vwx</code></pre>
</article>
<article class="day-desc">
<h2>--- Part Two ---</h2>
<p>Second part text.</p>
</article>
</main>
</body>
</html>`

func TestDayArgValidation(t *testing.T) {
	valid := map[string]int{
		"1":    1,
		"7":    7,
		"25":   25,
		" 12 ": 12,
		"007":  7,
	}
	for raw, want := range valid {
		day, err := parseDayArg(raw)
		if err != nil {
			t.Fatalf("day %q should be accepted: %v", raw, err)
		}
		if day != want {
			t.Fatalf("day %q parsed as %d, want %d", raw, day, want)
		}
	}

	for _, raw := range []string{"", "  ", "0", "-1", "+3", "26", "100", "abc", "1.5", "1 2"} {
		if day, err := parseDayArg(raw); err == nil {
			t.Fatalf("day %q should be rejected, got %d", raw, day)
		}
	}
}

func TestParseDayFlags(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		day     int
		refresh bool
		help    bool
		wantErr bool
	}{
		{name: "plain", args: []string{"3"}, day: 3},
		{name: "refresh first", args: []string{"--refresh", "4"}, day: 4, refresh: true},
		{name: "refresh last", args: []string{"5", "--refresh"}, day: 5, refresh: true},
		{name: "help", args: []string{"--help"}, help: true},
		{name: "missing day", args: []string{"--refresh"}, wantErr: true},
		{name: "two days", args: []string{"1", "2"}, wantErr: true},
		{name: "unknown flag", args: []string{"--bogus", "1"}, wantErr: true},
		{name: "invalid day", args: []string{"0"}, wantErr: true},
	}
	for _, tc := range cases {
		day, refresh, help, err := parseDayFlags(tc.args)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("%s: expected an error", tc.name)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if day != tc.day || refresh != tc.refresh || help != tc.help {
			t.Fatalf("%s: got day=%d refresh=%t help=%t, want day=%d refresh=%t help=%t",
				tc.name, day, refresh, help, tc.day, tc.refresh, tc.help)
		}
	}
}

func TestExtractPuzzleText(t *testing.T) {
	text := extractPuzzleText(testDayHTML)
	for _, want := range []string{
		"--- Day 1: Trebuchet?! ---",
		"global snow production & we need your help",
		"Find the two numbers 'first' and last.",
		"--- Part Two ---",
		"Second part text.",
		"1abc2",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("puzzle text missing %q:\n%s", want, text)
		}
	}
	if first, second := strings.Index(text, "--- Day 1:"), strings.Index(text, "--- Part Two ---"); first < 0 || second < 0 || first >= second {
		t.Fatalf("puzzle text does not keep Part One before Part Two:\n%s", text)
	}
	for _, unwanted := range []string{"<p>", "</article>", "alert(", "secret-script", "color: red", "navigation noise"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("puzzle text kept %q:\n%s", unwanted, text)
		}
	}
}

func TestExtractPuzzleTextFallbackMain(t *testing.T) {
	text := extractPuzzleText(`<html><body><main><h1>Title</h1><p>Body &amp; more</p></main></body></html>`)
	if text != "Title\n\nBody & more" {
		t.Fatalf("fallback text = %q", text)
	}
}

func TestExtractPuzzleTextRejectsNonPuzzlePage(t *testing.T) {
	if text := extractPuzzleText(`<html><body><p>please log in</p></body></html>`); text != "" {
		t.Fatalf("non-puzzle page produced text: %q", text)
	}
}

func TestDayCacheFresh(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "day.html")
	if err := writeDayCache(cachePath, now, testDayHTML); err != nil {
		t.Fatal("could not seed day cache")
	}

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	text, cached, err := loadDay(context.Background(), dayOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(aocDayTTL - time.Second),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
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
	if !strings.Contains(text, "Trebuchet?!") {
		t.Fatalf("fresh cache returned unexpected text: %q", text)
	}
}

func TestDayCacheExpiredRefreshes(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "day.html")
	if err := writeDayCache(cachePath, now, "<html><body><p>stale</p></body></html>"); err != nil {
		t.Fatal("could not seed day cache")
	}

	requests := 0
	userAgent := ""
	cookieHeader := ""
	requestPath := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		userAgent = r.Header.Get("User-Agent")
		cookieHeader = r.Header.Get("Cookie")
		requestPath = r.URL.Path
		_, _ = w.Write([]byte(testDayHTML))
	}))
	defer server.Close()

	text, cached, err := loadDay(context.Background(), dayOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(aocDayTTL),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       2,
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
	if userAgent != aocDayAgent {
		t.Fatalf("User-Agent = %q, want a clear app agent", userAgent)
	}
	if cookieHeader != "session=test-session" {
		t.Fatal("request did not send the session cookie")
	}
	if requestPath != "/2026/day/2" {
		t.Fatalf("request path = %q, want /2026/day/2", requestPath)
	}
	if !strings.Contains(text, "Trebuchet?!") {
		t.Fatal("expired cache did not refresh from the network")
	}
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal("refreshed cache was not written")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("day cache mode = %04o, want 0600", perm)
	}
	if _, ok := readDayCache(cachePath, now.Add(aocDayTTL+time.Second), aocDayTTL); !ok {
		t.Fatal("refreshed cache could not be read back")
	}
}

func TestDayRefreshBypassesCache(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "day.html")
	if err := writeDayCache(cachePath, now, `<html><body><p>stale</p></body></html>`); err != nil {
		t.Fatal("could not seed day cache")
	}
	if _, ok := readDayCache(cachePath, now.Add(time.Minute), aocDayTTL); !ok {
		t.Fatal("seeded cache should be fresh")
	}

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(testDayHTML))
	}))
	defer server.Close()

	text, cached, err := loadDay(context.Background(), dayOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(time.Minute),
		Refresh:   true,
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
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
	for _, want := range []string{"Trebuchet?!", "--- Part Two ---", "Second part text."} {
		if !strings.Contains(text, want) {
			t.Fatalf("refreshed text missing %q:\n%s", want, text)
		}
	}
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal("refreshed cache was not written")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("day cache mode = %04o, want 0600", perm)
	}
	if _, ok := readDayCache(cachePath, now.Add(time.Minute), aocDayTTL); !ok {
		t.Fatal("refreshed cache could not be read back")
	}
}

func TestDayMissingCookie(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	_, _, err := loadDay(context.Background(), dayOptions{
		CachePath: filepath.Join(t.TempDir(), "day.html"),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err == nil {
		t.Fatal("missing cookie should fail")
	}
	if requests != 0 {
		t.Fatalf("network requests = %d, want 0", requests)
	}
}

func TestDayInvalidDay(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	_, _, err := loadDay(context.Background(), dayOptions{
		Cookie:    "test-session",
		CachePath: filepath.Join(t.TempDir(), "day.html"),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       0,
	})
	if err == nil {
		t.Fatal("day 0 should fail")
	}
	if requests != 0 {
		t.Fatalf("network requests = %d, want 0", requests)
	}
}

func TestDayNon200DoesNotLeak(t *testing.T) {
	cookie := "super-secret-cookie"
	cachePath := filepath.Join(t.TempDir(), "day.html")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied body secret", http.StatusForbidden)
	}))
	defer server.Close()

	_, _, err := loadDay(context.Background(), dayOptions{
		Cookie:    cookie,
		CachePath: cachePath,
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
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
	if strings.Contains(err.Error(), "denied body secret") {
		t.Fatal("error leaked the response body")
	}
	if _, statErr := os.Stat(cachePath); !os.IsNotExist(statErr) {
		t.Fatal("a failed fetch wrote a cache file")
	}
}

func TestDayInvalidPageDoesNotLeak(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body><p>please log in</p></body></html>"))
	}))
	defer server.Close()

	_, _, err := loadDay(context.Background(), dayOptions{
		Cookie:    "test-session",
		CachePath: filepath.Join(t.TempDir(), "day.html"),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err == nil {
		t.Fatal("non-puzzle response should fail")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "session") {
		t.Fatalf("error = %q, want a session hint", err)
	}
	if strings.Contains(err.Error(), "please log in") {
		t.Fatal("error leaked the response body")
	}
}

func TestDaySummaryHeader(t *testing.T) {
	out := daySummary(2, "Puzzle text.", true)
	for _, want := range []string{"Advent of Code 2026 day 2", "(cached)", "Puzzle text."} {
		if !strings.Contains(out, want) {
			t.Fatalf("day summary missing %q:\n%s", want, out)
		}
	}
}

func TestInputDayValidation(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	for _, day := range []int{0, 26, -1} {
		_, _, err := loadInput(context.Background(), inputOptions{
			Cookie:    "test-session",
			CachePath: filepath.Join(t.TempDir(), "input.txt"),
			Client:    server.Client(),
			BaseURL:   server.URL,
			Day:       day,
		})
		if err == nil {
			t.Fatalf("day %d should be rejected", day)
		}
	}
	if requests != 0 {
		t.Fatalf("network requests = %d, want 0", requests)
	}
}

func TestInputCacheOwnerOnly(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "input.txt")
	const body = "3 1 2\n"

	requests := 0
	userAgent := ""
	cookieHeader := ""
	requestPath := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		userAgent = r.Header.Get("User-Agent")
		cookieHeader = r.Header.Get("Cookie")
		requestPath = r.URL.Path
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	got, cached, err := loadInput(context.Background(), inputOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now,
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err != nil {
		t.Fatalf("input load failed: %v", err)
	}
	if cached {
		t.Fatal("first load should not be cached")
	}
	if got != body {
		t.Fatalf("input = %q, want %q", got, body)
	}
	if requests != 1 {
		t.Fatalf("network requests = %d, want 1", requests)
	}
	if userAgent != aocInputAgent {
		t.Fatalf("User-Agent = %q, want a clear app agent", userAgent)
	}
	if cookieHeader != "session=test-session" {
		t.Fatal("request did not send the session cookie")
	}
	if requestPath != "/2026/day/1/input" {
		t.Fatalf("request path = %q, want /2026/day/1/input", requestPath)
	}
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatal("input cache was not written")
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("input cache mode = %04o, want 0600", perm)
	}

	got, cached, err = loadInput(context.Background(), inputOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(aocInputTTL - time.Second),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err != nil {
		t.Fatalf("cached input load failed: %v", err)
	}
	if !cached || got != body {
		t.Fatal("fresh cache was not used")
	}
	if requests != 1 {
		t.Fatalf("network requests = %d, want 1", requests)
	}
}

func TestInputCacheExpiredRefreshes(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cachePath := filepath.Join(t.TempDir(), "input.txt")
	if err := writeInputCache(cachePath, now, "stale input\n"); err != nil {
		t.Fatal("could not seed input cache")
	}

	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte("fresh input\n"))
	}))
	defer server.Close()

	got, cached, err := loadInput(context.Background(), inputOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Now:       now.Add(aocInputTTL),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err != nil {
		t.Fatalf("expired cache load failed: %v", err)
	}
	if cached || got != "fresh input\n" {
		t.Fatal("expired cache was used")
	}
	if requests != 1 {
		t.Fatalf("network requests = %d, want 1", requests)
	}
	if body, ok := readInputCache(cachePath, now.Add(aocInputTTL+time.Second), aocInputTTL); !ok || body != "fresh input\n" {
		t.Fatal("refreshed input cache could not be read back")
	}
}

func TestInputMissingCookie(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	_, _, err := loadInput(context.Background(), inputOptions{
		CachePath: filepath.Join(t.TempDir(), "input.txt"),
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err == nil {
		t.Fatal("missing cookie should fail")
	}
	if requests != 0 {
		t.Fatalf("network requests = %d, want 0", requests)
	}
}

func TestInputNon200DoesNotLeak(t *testing.T) {
	cookie := "super-secret-cookie"
	cachePath := filepath.Join(t.TempDir(), "input.txt")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied body secret", http.StatusForbidden)
	}))
	defer server.Close()

	_, _, err := loadInput(context.Background(), inputOptions{
		Cookie:    cookie,
		CachePath: cachePath,
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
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
	if strings.Contains(err.Error(), "denied body secret") {
		t.Fatal("error leaked the response body")
	}
	if _, statErr := os.Stat(cachePath); !os.IsNotExist(statErr) {
		t.Fatal("a failed fetch wrote a cache file")
	}
}

func TestInputInvalidResponseDoesNotLeak(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "input.txt")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>Please log in to get your puzzle input.</body></html>"))
	}))
	defer server.Close()

	_, _, err := loadInput(context.Background(), inputOptions{
		Cookie:    "test-session",
		CachePath: cachePath,
		Client:    server.Client(),
		BaseURL:   server.URL,
		Day:       1,
	})
	if err == nil {
		t.Fatal("login page should fail")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "session") {
		t.Fatalf("error = %q, want a session hint", err)
	}
	if strings.Contains(err.Error(), "puzzle input") || strings.Contains(err.Error(), "<html>") {
		t.Fatal("error leaked the response body")
	}
	if _, statErr := os.Stat(cachePath); !os.IsNotExist(statErr) {
		t.Fatal("an invalid response wrote a cache file")
	}
}

func TestSolveDay1CountsAndProducts(t *testing.T) {
	solution, err := solveDay1("5 5 5 3 3 7 7 7 7 2 2 2 2 2")
	if err != nil {
		t.Fatalf("solve failed: %v", err)
	}
	wantIDs := []int64{2, 7, 5}
	for i, want := range wantIDs {
		if solution.PartOne.IDs[i] != want {
			t.Fatalf("part one ID %d = %d, want %d", i, solution.PartOne.IDs[i], want)
		}
	}
	if solution.PartOne.Product != 70 {
		t.Fatalf("part one product = %d, want 70", solution.PartOne.Product)
	}
	wantLeastIDs := []int64{3, 5, 7}
	for i, want := range wantLeastIDs {
		if solution.PartTwo.IDs[i] != want {
			t.Fatalf("part two ID %d = %d, want %d", i, solution.PartTwo.IDs[i], want)
		}
	}
	if solution.PartTwo.Product != 105 {
		t.Fatalf("part two product = %d, want 105", solution.PartTwo.Product)
	}
}

func TestSolveDay1TieBreaksBySmallerID(t *testing.T) {
	solution, err := solveDay1("9 9 4 4 6 6 1 1 1")
	if err != nil {
		t.Fatalf("solve failed: %v", err)
	}
	wantIDs := []int64{1, 4, 6}
	for i, want := range wantIDs {
		if solution.PartOne.IDs[i] != want {
			t.Fatalf("part one ID %d = %d, want %d (ties break by smaller ID)", i, solution.PartOne.IDs[i], want)
		}
	}
	if solution.PartOne.Product != 24 {
		t.Fatalf("part one product = %d, want 24", solution.PartOne.Product)
	}
	wantLeastIDs := []int64{4, 6, 9}
	for i, want := range wantLeastIDs {
		if solution.PartTwo.IDs[i] != want {
			t.Fatalf("part two ID %d = %d, want %d (ties break by smaller ID)", i, solution.PartTwo.IDs[i], want)
		}
	}
	if solution.PartTwo.Product != 216 {
		t.Fatalf("part two product = %d, want 216", solution.PartTwo.Product)
	}
}

func TestSolveDay1SkipsInvalidTokens(t *testing.T) {
	solution, err := solveDay1("1 x 2 -3 3 3")
	if err != nil {
		t.Fatalf("solve failed: %v", err)
	}
	wantIDs := []int64{3, 1, 2}
	for i, want := range wantIDs {
		if solution.PartOne.IDs[i] != want {
			t.Fatalf("part one ID %d = %d, want %d", i, solution.PartOne.IDs[i], want)
		}
	}
	if solution.PartOne.Product != 6 {
		t.Fatalf("part one product = %d, want 6", solution.PartOne.Product)
	}
	wantLeastIDs := []int64{1, 2, 3}
	for i, want := range wantLeastIDs {
		if solution.PartTwo.IDs[i] != want {
			t.Fatalf("part two ID %d = %d, want %d", i, solution.PartTwo.IDs[i], want)
		}
	}
	if solution.PartTwo.Product != 6 {
		t.Fatalf("part two product = %d, want 6", solution.PartTwo.Product)
	}
}

func TestSolveDay1NeedsThreeIDs(t *testing.T) {
	for _, input := range []string{"", "1 1 1 2 2", "only text"} {
		if _, err := solveDay1(input); err == nil {
			t.Fatalf("input %q should fail with fewer than three distinct IDs", input)
		}
	}
}

func TestSolveDay1Overflow(t *testing.T) {
	huge := fmt.Sprintf("%d %d %d", int64(math.MaxInt64), int64(math.MaxInt64-1), int64(math.MaxInt64-2))
	if _, err := solveDay1(huge); err == nil {
		t.Fatal("overflowing part one product should fail")
	}
	partTwoOverflow := fmt.Sprintf("2 2 2 2 3 3 3 3 4 4 4 4 %d %d %d",
		int64(math.MaxInt64), int64(math.MaxInt64-1), int64(math.MaxInt64-2))
	if _, err := solveDay1(partTwoOverflow); err == nil {
		t.Fatal("overflowing part two product should fail")
	}
}

func TestInputAndDay1SummaryHeaders(t *testing.T) {
	if out := inputSummary(2, "12 34\n", true); !strings.Contains(out, "day 2 input") || !strings.Contains(out, "(cached)") || !strings.Contains(out, "12 34") {
		t.Fatalf("input summary = %q", out)
	}
	solution, err := solveDay1("4 4 5 5 6 6 7 7 7")
	if err != nil {
		t.Fatalf("solve failed: %v", err)
	}
	out := day1Summary(solution, false)
	for _, want := range []string{
		"day 1 solution",
		"part one most frequent IDs: 7, 4, 5",
		"part one product: 140",
		"part two least frequent IDs: 4, 5, 6",
		"part two product: 120",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 1 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day1Summary(solution, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 1 summary missing cache marker:\n%s", cachedOut)
	}
}

func TestSolveDay2PartOneExamples(t *testing.T) {
	cases := []struct {
		program string
		want    int64
	}{
		{"obbvb", 16},
		{"roygbv", 11},
		{"vbgyor", 30},
		{"vvvvvv", 35},
		{"r", 6},
		{"o", 1},
	}
	for _, tc := range cases {
		solution, err := solveDay2(tc.program)
		if err != nil {
			t.Fatalf("solve %q failed: %v", tc.program, err)
		}
		if solution.PartOne != tc.want {
			t.Fatalf("solve %q part one = %d, want %d", tc.program, solution.PartOne, tc.want)
		}
	}
}

func TestSolveDay2PartTwoExamples(t *testing.T) {
	cases := []struct {
		program string
		want    int64
	}{
		{"rybryb", 32},
		{"vrvbvg", 33},
		{"groovyyoyo", 55},
		{"roygbvroygbvroygbv", 103},
		{"vvvvvv", 35},
		{"r", 6},
		{"o", 1},
	}
	for _, tc := range cases {
		solution, err := solveDay2(tc.program)
		if err != nil {
			t.Fatalf("solve %q failed: %v", tc.program, err)
		}
		if solution.PartTwo != tc.want {
			t.Fatalf("solve %q part two = %d, want %d", tc.program, solution.PartTwo, tc.want)
		}
	}
}

func TestSolveDay2IgnoresWhitespace(t *testing.T) {
	solution, err := solveDay2(" ob bv b \n")
	if err != nil {
		t.Fatalf("solve failed: %v", err)
	}
	if solution.PartOne != 16 || solution.PartTwo != 25 {
		t.Fatalf("parts = %d, %d, want 16, 25", solution.PartOne, solution.PartTwo)
	}
}

func TestSolveDay2RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", "   \n", "rox", "r2"} {
		if _, err := solveDay2(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay2SummaryHeader(t *testing.T) {
	out := day2Summary(day2Solution{PartOne: 3362, PartTwo: 32}, false)
	for _, want := range []string{"day 2 solution", "part one distance: 3362", "part two distance: 32"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 2 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day2Summary(day2Solution{PartOne: 3362, PartTwo: 32}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 2 summary missing cache marker:\n%s", cachedOut)
	}
}

func TestSolveDay3Examples(t *testing.T) {
	cases := []struct {
		name string
		grid string
		want int64
	}{
		{
			"single square",
			"#...#\n.....\n.....\n.....\n#...#",
			1,
		},
		{
			"offset square",
			".#..#\n.....\n.....\n.#..#\n.....",
			1,
		},
		{
			"small square",
			".....\n.....\n.##..\n.##..\n.....",
			1,
		},
		{
			"mixed square",
			"#.###\n.##.#\n##.##\n.#.#.\n.##.#",
			1,
		},
		{
			"nested squares",
			"#..#\n.##.\n.##.\n#..#",
			2,
		},
		{
			"overlapping squares",
			"#...#\n.....\n..#.#\n.....\n#.#.#",
			2,
		},
		{
			"spaced squares",
			"#...#..\n.......\n..#...#\n.......\n#...#..\n.......\n..#...#",
			2,
		},
		{
			"dense squares",
			".##..\n.##.#\n.....\n#.##.\n..##.",
			2,
		},
		{
			"grid of trees",
			"#.#.#\n.....\n#.#.#\n.....\n#.#.#",
			5,
		},
		{
			"full map",
			"#####\n#####\n#####\n#####\n#####",
			30,
		},
	}
	for _, tc := range cases {
		solution, err := solveDay3(tc.grid)
		if err != nil {
			t.Fatalf("%s: solve failed: %v", tc.name, err)
		}
		if solution.PartOne != tc.want {
			t.Fatalf("%s: part one squares = %d, want %d", tc.name, solution.PartOne, tc.want)
		}
	}
}

func TestSolveDay3PartTwoExamples(t *testing.T) {
	cases := []struct {
		name string
		grid string
		want int64
	}{
		{
			"axis-aligned square",
			"#...#\n.....\n.....\n.....\n#...#",
			1,
		},
		{
			"rotated square",
			".#...\n....#\n.....\n#....\n...#.",
			1,
		},
		{
			"diamond",
			"..#..\n.....\n#...#\n.....\n..#..",
			1,
		},
		{
			"large rotated square",
			"....#..\n.......\n#......\n.......\n......#\n.......\n..#....",
			1,
		},
		{
			"three by three points",
			"#..#..#\n.......\n.......\n#..#..#\n.......\n.......\n#..#..#",
			6,
		},
		{
			"rotated and aligned",
			"..#....\n....#..\n.#....#\n...#...\n#....#.\n..#....\n....#..",
			6,
		},
		{
			"mixed five",
			"#.###\n.##.#\n##.##\n.#.#.\n.##.#",
			5,
		},
		{
			"full seven by seven",
			"#######\n#######\n#######\n#######\n#######\n#######\n#######",
			196,
		},
	}
	for _, tc := range cases {
		solution, err := solveDay3(tc.grid)
		if err != nil {
			t.Fatalf("%s: solve failed: %v", tc.name, err)
		}
		if solution.PartTwo != tc.want {
			t.Fatalf("%s: part two squares = %d, want %d", tc.name, solution.PartTwo, tc.want)
		}
	}
}

func TestSolveDay3RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", "   \n", "#.#\n#\n.#", "#.#\n#x#\n#.#", "\n#.#\n\n#.#\n"} {
		if _, err := solveDay3(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay3SummaryHeader(t *testing.T) {
	out := day3Summary(day3Solution{PartOne: 7, PartTwo: 11}, false)
	for _, want := range []string{"day 3 solution", "part one squares: 7", "part two squares: 11"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 3 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day3Summary(day3Solution{PartOne: 7, PartTwo: 11}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 3 summary missing cache marker:\n%s", cachedOut)
	}
}

func TestSolveDay4PartOneExamples(t *testing.T) {
	cases := []struct {
		name     string
		barcodes string
		want     int64
	}{
		{"puzzle example", "rgbrgbrgbr\n?rv\no??v???y\n??bg?v??\n??b?????\n???", 16},
		{"single known color", "r", 1},
		{"single unknown color", "?", 1},
		{"full period", "rgbrgb", 3},
		{"partial period", "roygbv", 6},
		{"unknowns fill gaps", "r??b", 2},
	}
	for _, tc := range cases {
		solution, err := solveDay4(tc.barcodes)
		if err != nil {
			t.Fatalf("%s: solve failed: %v", tc.name, err)
		}
		if solution.PartOne != tc.want {
			t.Fatalf("%s: part one instructions = %d, want %d", tc.name, solution.PartOne, tc.want)
		}
	}
}

func TestSolveDay4PartTwoExamples(t *testing.T) {
	cases := []struct {
		name     string
		barcodes string
		want     int64
	}{
		{
			"puzzle example",
			"rro??\n?g\n?g???\n??r?????\n??g?\n??\nyy?v?o\n???v\nb?g??\n?y??v?or\n????r?o\n??\n?????\n?r??v?r",
			16,
		},
		{"single line", "rgbrgb", 3},
		{"split period", "rgb\nrgb", 3},
	}
	for _, tc := range cases {
		solution, err := solveDay4(tc.barcodes)
		if err != nil {
			t.Fatalf("%s: solve failed: %v", tc.name, err)
		}
		if solution.PartTwo != tc.want {
			t.Fatalf("%s: part two instructions = %d, want %d", tc.name, solution.PartTwo, tc.want)
		}
	}
}

func TestSolveDay4RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", "   \n", "rgb\n\nrgb", "rgbx", "#"} {
		if _, err := solveDay4(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay4SummaryHeader(t *testing.T) {
	out := day4Summary(day4Solution{PartOne: 16, PartTwo: 29}, false)
	for _, want := range []string{"day 4 solution", "part one instructions: 16", "part two instructions: 29"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 4 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day4Summary(day4Solution{PartOne: 16, PartTwo: 29}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 4 summary missing cache marker:\n%s", cachedOut)
	}
}

func TestSolveDay5PartOneExamples(t *testing.T) {
	cases := []struct {
		name    string
		buttons string
		want    int64
	}{
		{"puzzle example", "[9] [*9] [/2] [1->9] [oct] [bksp]", 4268},
		{"no buttons pressed only", "[bksp]", 0},
		{"single digit", "[1]", 123},
		{"repeat digit", "[5]", 615},
		{"replace zero", "[0->8]", 8},
		{"multiply zero", "[*3]", 0},
	}
	for _, tc := range cases {
		solution, err := solveDay5(tc.buttons)
		if err != nil {
			t.Fatalf("%s: solve failed: %v", tc.name, err)
		}
		if solution.PartOne != tc.want {
			t.Fatalf("%s: part one sum = %d, want %d", tc.name, solution.PartOne, tc.want)
		}
	}
}

func TestSolveDay5PartTwoExamples(t *testing.T) {
	cases := []struct {
		name    string
		buttons string
		want    int64
	}{
		{"puzzle example", "[9] [*9] [/2] [1->9] [oct] [bksp]", 35332647},
		{"no growth", "[bksp]", 0},
		{"repeat digit stops at four digits", "[5]", 6170},
		{"multiply zero", "[*3]", 0},
	}
	for _, tc := range cases {
		solution, err := solveDay5(tc.buttons)
		if err != nil {
			t.Fatalf("%s: solve failed: %v", tc.name, err)
		}
		if solution.PartTwo != tc.want {
			t.Fatalf("%s: part two sum = %d, want %d", tc.name, solution.PartTwo, tc.want)
		}
	}
}

func TestSolveDay5RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{"", "   \n", "9", "[]", "[x]", "[*]", "[/0]", "[1-9]"} {
		if _, err := solveDay5(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay5SummaryHeader(t *testing.T) {
	out := day5Summary(day5Solution{PartOne: 4268, PartTwo: 29}, false)
	for _, want := range []string{"day 5 solution", "part one sum: 4268", "part two sum: 29"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 5 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day5Summary(day5Solution{PartOne: 4268, PartTwo: 29}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 5 summary missing cache marker:\n%s", cachedOut)
	}
}

const day6ExampleInput = `7-8
6-9,8
1-4,6
5-7,6,2
9-2,4
3-1
8-3`

func TestSolveDay6Example(t *testing.T) {
	targets := []day6OrientationTarget{
		{ID: 1, X: 11, Y: 20},
		{ID: 2, X: 10, Y: 22},
		{ID: 3, X: 12, Y: 20},
	}
	solution, err := solveDay6WithTargets(day6ExampleInput, targets, 7)
	if err != nil {
		t.Fatalf("day 6 solve failed: %v", err)
	}
	if solution.PartOne != 6 {
		t.Fatalf("part one middle light = %d, want 6", solution.PartOne)
	}
	if solution.PartTwo != "12,22" {
		t.Fatalf("part two coordinates = %q, want 12,22", solution.PartTwo)
	}
}

func TestSolveDay6RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"",
		"7",
		"7-7",
		"7-x",
		"7-8\n\n8-3",
		"1-2\n2-3\n3-1",
		"1-2\n2-3\n3-4\n4-1",
	} {
		if _, err := solveDay6(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay6SummaryHeader(t *testing.T) {
	out := day6Summary(day6Solution{PartOne: 987, PartTwo: "31,53"}, false)
	for _, want := range []string{"day 6 solution", "part one middle light: 987", "part two coordinates: 31,53"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 6 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day6Summary(day6Solution{PartOne: 987, PartTwo: "31,53"}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 6 summary missing cache marker:\n%s", cachedOut)
	}
}

const day7ExampleInput = `A is at 10606,13707
B is +17,-161 from A
C is -91,+60 from D
E is at 10379,13888
G is +0,-0 from H
SHOVEL is between F and C
F is at 9960,13817
D is between E and B
X is +1,+2 from SHOVEL`

func TestSolveDay7Example(t *testing.T) {
	solution, err := solveDay7(day7ExampleInput)
	if err != nil {
		t.Fatalf("day 7 solve failed: %v", err)
	}
	if solution.PartOne != "10185,13797" {
		t.Fatalf("part one coordinates = %q, want 10185,13797", solution.PartOne)
	}
	if solution.PartTwo != "10186,13799" {
		t.Fatalf("part two coordinates = %q, want 10186,13799", solution.PartTwo)
	}
}

func TestSolveDay7SimultaneousRules(t *testing.T) {
	solution, err := solveDay7("A is at 0,0\nB is between A and C\nC is between A and B\nSHOVEL is at 10,20\nX is at 30,40")
	if err != nil {
		t.Fatalf("day 7 simultaneous solve failed: %v", err)
	}
	if solution.PartOne != "10,20" || solution.PartTwo != "30,40" {
		t.Fatalf("day 7 coordinates = %q and %q, want 10,20 and 30,40", solution.PartOne, solution.PartTwo)
	}
}

func TestSolveDay7HalfCoordinate(t *testing.T) {
	solution, err := solveDay7("A is at 0,0\nB is at 1,0\nSHOVEL is between A and B\nX is at 2,2")
	if err != nil {
		t.Fatalf("day 7 half solve failed: %v", err)
	}
	if solution.PartOne != "0.5,0" {
		t.Fatalf("part one coordinates = %q, want 0.5,0", solution.PartOne)
	}
}

func TestSolveDay7RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"",
		"   \n",
		"SHOVEL",
		"SHOVEL is at 1",
		"SHOVEL is between A",
		"SHOVEL is +1,+2",
		"SHOVEL is +1,+2 from",
		"A is at 1,2",
		"A is at 1,2\nA is at 3,4",
		"A is at 0,0\nB is +1,+0 from A\nA is at 2,0",
		"SHOVEL is at 1,2\nX is +1,+0 from MISSING",
	} {
		if _, err := solveDay7(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay7SummaryHeader(t *testing.T) {
	out := day7Summary(day7Solution{PartOne: "10,20", PartTwo: "30,40"}, false)
	for _, want := range []string{"day 7 solution", "part one coordinates: 10,20", "part two coordinates: 30,40"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 7 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day7Summary(day7Solution{PartOne: "10,20", PartTwo: "30,40"}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 7 summary missing cache marker:\n%s", cachedOut)
	}
}

const day8ExampleInput = `Seed: abcde
Password start: 60
Password length: 8`

func TestSolveDay8Example(t *testing.T) {
	solution, err := solveDay8(day8ExampleInput)
	if err != nil {
		t.Fatalf("day 8 solve failed: %v", err)
	}
	if solution.PartOne != "dceacbed" {
		t.Fatalf("part one password = %q, want dceacbed", solution.PartOne)
	}
	if solution.PartTwo != "edebcaac" {
		t.Fatalf("part two password = %q, want edebcaac", solution.PartTwo)
	}
}

func TestDay8RandomAccessMatchesExtension(t *testing.T) {
	seed := "abcde"
	extended := seed
	for step := int64(1); int64(len(extended)) < 20000; step++ {
		copied := []byte(extended[step-1 : step-1+step])
		for i, j := 0, len(copied)-1; i < j; i, j = i+1, j-1 {
			copied[i], copied[j] = copied[j], copied[i]
		}
		extended += string(copied)
	}
	params := day8Params{Seed: seed, Start: 1, Length: 1}
	for _, position := range []int64{0, 1, 4, 5, 6, 59, 1234, int64(len(extended)) - 1} {
		letter, err := day8LetterAt(params, position)
		if err != nil {
			t.Fatalf("day 8 letter at %d failed: %v", position, err)
		}
		if letter != extended[position] {
			t.Fatalf("day 8 letter at %d = %q, want %q", position, letter, extended[position])
		}
	}
}

func TestSolveDay8RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"",
		"Seed: abcde",
		"Seed: abcde\nPassword start: 60",
		"Seed: abcde\nPassword length: 8",
		"Seed:\nPassword start: 60\nPassword length: 8",
		"Seed: ab1de\nPassword start: 60\nPassword length: 8",
		"Seed: abcde\nPassword start: 0\nPassword length: 8",
		"Seed: abcde\nPassword start: 60\nPassword length: 0",
		"Seed: abcde\nPassword start: abc\nPassword length: 8",
		"Seed: abcde\nPassword start: 60\nPassword length: eight",
	} {
		if _, err := solveDay8(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay8SummaryHeader(t *testing.T) {
	out := day8Summary(day8Solution{PartOne: "dceacbed", PartTwo: "edebcaac"}, false)
	for _, want := range []string{"day 8 solution", "part one password: dceacbed", "part two password: edebcaac"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 8 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day8Summary(day8Solution{PartOne: "dceacbed", PartTwo: "edebcaac"}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 8 summary missing cache marker:\n%s", cachedOut)
	}
	if partial := day8Summary(day8Solution{PartOne: "dceacbed"}, false); strings.Contains(partial, "part two") {
		t.Fatalf("day 8 summary without part two should omit it:\n%s", partial)
	}
}

const day9ExampleInput = `...#..
......
F...F.
L..7..
......
...#..`

func TestSolveDay9Example(t *testing.T) {
	solution, err := solveDay9(day9ExampleInput)
	if err != nil {
		t.Fatalf("day 9 solve failed: %v", err)
	}
	if solution.PartOne != 290521 {
		t.Fatalf("part one microseconds = %d, want 290521", solution.PartOne)
	}
	if solution.PartTwo != 662985 {
		t.Fatalf("part two microseconds = %d, want 662985", solution.PartTwo)
	}
}

func TestSolveDay9LargerExample(t *testing.T) {
	input := `..........
.|.F..|...
..|....-..
...L.F-..J
L...#...-.
.....-...|
..7#L..|..
|.........
..||..-.-.
..........`
	solution, err := solveDay9(input)
	if err != nil {
		t.Fatalf("day 9 larger solve failed: %v", err)
	}
	if solution.PartOne != 1853455 {
		t.Fatalf("part one microseconds = %d, want 1853455", solution.PartOne)
	}
	if solution.PartTwo != 2663193 {
		t.Fatalf("part two microseconds = %d, want 2663193", solution.PartTwo)
	}
}

func TestSolveDay9RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"",
		"...",
		"##\n##",
		"...#\n...\n...#",
		"F-7\n|X|\nL-J",
	} {
		if _, err := solveDay9(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay9SummaryHeader(t *testing.T) {
	out := day9Summary(day9Solution{PartOne: 290521, PartTwo: 662985}, false)
	for _, want := range []string{"day 9 solution", "part one microseconds: 290521", "part two microseconds: 662985"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 9 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day9Summary(day9Solution{PartOne: 290521, PartTwo: 662985}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 9 summary missing cache marker:\n%s", cachedOut)
	}
	if partial := day9Summary(day9Solution{PartOne: 290521}, false); strings.Contains(partial, "part two") {
		t.Fatalf("day 9 summary without part two should omit it:\n%s", partial)
	}
}

func TestDay10Example(t *testing.T) {
	solution, err := solveDay10(day10ExampleInput)
	if err != nil {
		t.Fatalf("day 10 solve failed: %v", err)
	}
	if solution.PartOne != 48384 {
		t.Fatalf("part one instructions = %d, want 48384", solution.PartOne)
	}
	if solution.PartTwo != 11424 {
		t.Fatalf("part two instructions = %d, want 11424", solution.PartTwo)
	}
}

func TestDay10MinimumInstructionsPicksDistinctShelters(t *testing.T) {
	regions, err := parseDay10Regions("@.S\n.S.\n@..")
	if err != nil {
		t.Fatalf("day 10 parse failed: %v", err)
	}
	value, err := day10MinimumInstructions(regions[0])
	if err != nil {
		t.Fatalf("day 10 minimum failed: %v", err)
	}
	if value != 4 {
		t.Fatalf("minimum instructions = %d, want 4", value)
	}
}

func TestSolveDay10RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"",
		"...",
		"@#S",
		"@@S",
		"@S\n@",
		"@X",
		"@..\n.S.\n@..\n\n@#S",
	} {
		if _, err := solveDay10(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay10SummaryHeader(t *testing.T) {
	out := day10Summary(day10Solution{PartOne: 48384, PartTwo: 11424}, false)
	for _, want := range []string{"day 10 solution", "part one instructions: 48384", "part two instructions: 11424"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 10 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day10Summary(day10Solution{PartOne: 48384, PartTwo: 11424}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 10 summary missing cache marker:\n%s", cachedOut)
	}
	if partial := day10Summary(day10Solution{PartOne: 48384}, false); strings.Contains(partial, "part two") {
		t.Fatalf("day 10 summary without part two should omit it:\n%s", partial)
	}
}

func TestDay10HasSolver(t *testing.T) {
	if !dayHasSolver(10) {
		t.Fatal("day 10 should have a solver")
	}
	if !dayHasSolver(11) {
		t.Fatal("day 11 should have a solver")
	}
	if !dayHasSolver(12) {
		t.Fatal("day 12 should have a solver")
	}
	if dayHasSolver(13) {
		t.Fatal("day 13 should not have a solver yet")
	}
}

const day11ExampleInput = `acc = acc + 48 if acc < 460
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
acc = acc + -359`

func TestDay11Example(t *testing.T) {
	solution, err := solveDay11(day11ExampleInput)
	if err != nil {
		t.Fatalf("day 11 solve failed: %v", err)
	}
	if solution.PartOne != 3545 {
		t.Fatalf("part one location = %d, want 3545", solution.PartOne)
	}
	if solution.PartTwo != 40 {
		t.Fatalf("part two location count = %d, want 40", solution.PartTwo)
	}
}

func TestDay11PreimagesFindListedLocations(t *testing.T) {
	program, err := parseDay11Program(day11ExampleInput)
	if err != nil {
		t.Fatalf("day 11 parse failed: %v", err)
	}
	spans := day11Preimages(program, day11TargetItem)
	wanted := []int64{
		412, 415, 416, 421, 422, 423, 424, 429, 430, 433, 438, 441, 442, 447,
		448, 449, 450, 455, 456, 459, 460, 463, 464, 469, 470, 471, 472, 477,
		478, 481, 486, 489, 490, 495, 496, 497, 498, 503, 504, 507,
	}
	found := make([]int64, 0, len(wanted))
	for _, span := range spans {
		for value := span.lo; value <= span.hi; value++ {
			found = append(found, value)
		}
	}
	if len(found) != len(wanted) {
		t.Fatalf("preimages = %v, want %v", found, wanted)
	}
	for index, value := range wanted {
		if found[index] != value {
			t.Fatalf("preimages = %v, want %v", found, wanted)
		}
	}
	for _, value := range found {
		if got := day11Run(program, value); got != day11TargetItem {
			t.Fatalf("location %d runs to %d, want %d", value, got, day11TargetItem)
		}
	}
}

func TestSolveDay11RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"",
		"acc = 5",
		"acc = acc * 5",
		"acc = acc + x",
		"acc = acc + 5 if acc = 3",
		"acc = acc + 5 if acc < x",
		"acc = five - acc",
	} {
		if _, err := solveDay11(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay11SummaryHeader(t *testing.T) {
	out := day11Summary(day11Solution{PartOne: 3545, PartTwo: 40}, false)
	for _, want := range []string{"day 11 solution", "part one location: 3545", "part two location: 40"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 11 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day11Summary(day11Solution{PartOne: 3545, PartTwo: 40}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 11 summary missing cache marker:\n%s", cachedOut)
	}
	if partial := day11Summary(day11Solution{PartOne: 3545}, false); strings.Contains(partial, "part two") {
		t.Fatalf("day 11 summary without part two should omit it:\n%s", partial)
	}
}

const day10ExampleInput = `###################
#@#...#@....#@....#
#.#.#.#.###.#.#####
#...#.#.#.#.#.#...#
#.#####.#.#.#.#.#.#
#....S#...#S#...#S#
###################

#########################
#@..#.#@....#@..#.#@....#
#.###.#.#####.#.#.#####.#
#.....#.#...#.#.#.#.#...#
#####.#.#.###.###.#.#.###
#....S#....S#....S#....S#
#########################

#########################
#@..#...#@....#.#@......#
#.#.#.#.#.#####.#.#.#####
#.#...#.#.#.....#.#.....#
#.#######.#.###.#.#####.#
#...#...#.#...#.#.#...#.#
#.#.#.###.###.#.#.###.#.#
#.#....S#.....#S#...#..S#
#########################`

func TestSubmitOpenCodeGating(t *testing.T) {
	lookup := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}

	if !openCodeEnvFrom(lookup(map[string]string{aocOpenCodeEnv: "1"})) {
		t.Fatal("OPENCODE=1 should enable submit")
	}
	if !openCodeEnvFrom(lookup(map[string]string{aocOpenCodeIDEnv: "ses_test"})) {
		t.Fatal("an OpenCode session id should enable submit")
	}
	for _, values := range []map[string]string{
		{},
		{aocOpenCodeEnv: "0"},
		{aocOpenCodeEnv: "yes"},
		{aocOpenCodeIDEnv: "   "},
	} {
		if openCodeEnvFrom(lookup(values)) {
			t.Fatalf("environment %v should not enable submit", values)
		}
	}
}

func TestSubmitDayArgValidation(t *testing.T) {
	valid := map[string]int{
		"1":    1,
		"7":    7,
		"25":   25,
		" 12 ": 12,
		"007":  7,
	}
	for raw, want := range valid {
		day, refresh, help, err := parseSubmitArgs([]string{raw})
		if err != nil || help || refresh {
			t.Fatalf("day %q should be accepted: %v", raw, err)
		}
		if day != want {
			t.Fatalf("day %q parsed as %d, want %d", raw, day, want)
		}
	}
	for _, raw := range []string{"", "  ", "0", "-1", "+3", "26", "100", "abc", "1.5", "1 2"} {
		if day, _, _, err := parseSubmitArgs([]string{raw}); err == nil {
			t.Fatalf("day %q should be rejected, got %d", raw, day)
		}
	}
	if _, _, help, err := parseSubmitArgs([]string{"--help"}); err != nil || !help {
		t.Fatal("--help should show submit usage")
	}
	if _, refresh, _, err := parseSubmitArgs([]string{"--refresh", "3"}); err != nil || !refresh {
		t.Fatal("--refresh should be accepted")
	}
}

func TestSubmitAnswerFormatsRequest(t *testing.T) {
	var gotMethod, gotPath, gotCookie, gotAgent, gotContentType, gotLevel, gotAnswer string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotCookie = r.Header.Get("Cookie")
		gotAgent = r.Header.Get("User-Agent")
		gotContentType = r.Header.Get("Content-Type")
		_ = r.ParseForm()
		gotLevel = r.PostFormValue("level")
		gotAnswer = r.PostFormValue("answer")
		_, _ = w.Write([]byte("<p>That's the right answer!</p>"))
	}))
	defer server.Close()

	opts := submitOptions{
		Cookie:  "test-session",
		Client:  server.Client(),
		BaseURL: server.URL,
		Day:     2,
	}
	status, err := submitAnswer(context.Background(), opts.Client, opts.endpoint(), opts.Cookie, 2, "3362")
	if err != nil {
		t.Fatalf("submission failed: %v", err)
	}
	if status != submitCorrect {
		t.Fatalf("status = %d, want correct", status)
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/2026/day/2/answer" {
		t.Fatalf("path = %q, want /2026/day/2/answer", gotPath)
	}
	if gotCookie != "session=test-session" {
		t.Fatal("request did not send the session cookie")
	}
	if gotAgent != aocSubmitAgent {
		t.Fatalf("User-Agent = %q, want a clear app agent", gotAgent)
	}
	if gotContentType != "application/x-www-form-urlencoded" {
		t.Fatalf("Content-Type = %q", gotContentType)
	}
	if gotLevel != "2" || gotAnswer != "3362" {
		t.Fatalf("form level=%q answer=%q, want 2 and 3362", gotLevel, gotAnswer)
	}
}

func TestSubmitResponseClassification(t *testing.T) {
	cases := []struct {
		name string
		body string
		want submitStatus
	}{
		{"correct", "<p>That's the right answer!</p>", submitCorrect},
		{"correct entity", "<p>That&#39;s the right answer!</p>", submitCorrect},
		{"wrong", "<p>That's not the right answer.</p>", submitWrong},
		{"already solved", "<p>You've already solved part 1, you got the right answer first time!</p>", submitAlreadySolved},
		{"already completed level", "<p>You don't seem to be solving the right level.  Did you already complete it?</p>", submitAlreadySolved},
		{"too soon", "<p>You gave an answer too recently; you have to wait 59s.</p>", submitTooSoon},
		{"not logged in", "<p>You don't seem to be logged in; please log in.</p>", submitNotLoggedIn},
		{"locked", "<p>You need to finish part 1 first.</p>", submitLocked},
		{"unavailable", "<p>This puzzle is not unlocked yet.</p>", submitUnavailable},
		{"unknown", "<p>Something else happened.</p>", submitUnknown},
	}
	for _, tc := range cases {
		if got := classifySubmitResponse([]byte(tc.body)); got != tc.want {
			t.Fatalf("%s: status = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestSubmitNon200DoesNotLeak(t *testing.T) {
	const cookie = "super-secret-cookie"
	const bodySecret = "denied body secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, bodySecret, http.StatusForbidden)
	}))
	defer server.Close()

	endpoint := server.URL + "/2026/day/1/answer"
	_, err := submitAnswer(context.Background(), server.Client(), endpoint, cookie, 1, "42")
	if err == nil {
		t.Fatal("non-200 response should fail")
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("error = %q, want status code", err)
	}
	for _, secret := range []string{cookie, bodySecret, server.URL, "/2026/day/1/answer"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked %q: %q", secret, err)
		}
	}
}

func TestSubmitAnswersStopsOnWrongOrRateLimited(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		status submitStatus
	}{
		{"wrong", "That's not the right answer.", submitWrong},
		{"too soon", "You gave an answer too recently; you have to wait.", submitTooSoon},
		{"not logged in", "You don't seem to be logged in.", submitNotLoggedIn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			levels := []string{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				_ = r.ParseForm()
				levels = append(levels, r.PostFormValue("level"))
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			outcomes, err := submitAnswers(context.Background(), submitOptions{
				Cookie:  "test-session",
				Client:  server.Client(),
				BaseURL: server.URL,
				Day:     1,
			}, []dayAnswer{{Level: 1, Value: "10"}, {Level: 2, Value: "20"}})
			if err != nil {
				t.Fatalf("submission failed: %v", err)
			}
			if requests != 1 {
				t.Fatalf("requests = %d, want 1 (no retry)", requests)
			}
			if len(levels) != 1 || levels[0] != "1" {
				t.Fatalf("levels = %v, want only part 1", levels)
			}
			if len(outcomes) != 1 || outcomes[0].Status != tc.status {
				t.Fatalf("outcomes = %v, want one %d outcome", outcomes, tc.status)
			}
		})
	}
}

func TestSubmitAnswersContinuesAfterAlreadySolved(t *testing.T) {
	requests := 0
	level := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_ = r.ParseForm()
		level = r.PostFormValue("level")
		if level == "1" {
			_, _ = w.Write([]byte("You've already solved part 1, you got the right answer first time!"))
			return
		}
		_, _ = w.Write([]byte("That's the right answer!"))
	}))
	defer server.Close()

	outcomes, err := submitAnswers(context.Background(), submitOptions{
		Cookie:  "test-session",
		Client:  server.Client(),
		BaseURL: server.URL,
		Day:     1,
	}, []dayAnswer{{Level: 1, Value: "10"}, {Level: 2, Value: "20"}})
	if err != nil {
		t.Fatalf("submission failed: %v", err)
	}
	if requests != 2 {
		t.Fatalf("requests = %d, want 2", requests)
	}
	if len(outcomes) != 2 || outcomes[0].Status != submitAlreadySolved || outcomes[1].Status != submitCorrect {
		t.Fatalf("outcomes = %v, want already solved then correct", outcomes)
	}
}

func TestSubmitAnswersRejectsBadInputBeforeRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer server.Close()

	if _, err := submitAnswers(context.Background(), submitOptions{
		Client:  server.Client(),
		BaseURL: server.URL,
		Day:     1,
	}, []dayAnswer{{Level: 1, Value: "10"}}); err == nil {
		t.Fatal("missing cookie should fail")
	}
	if _, err := submitAnswers(context.Background(), submitOptions{
		Cookie:  "test-session",
		Client:  server.Client(),
		BaseURL: server.URL,
		Day:     0,
	}, []dayAnswer{{Level: 1, Value: "10"}}); err == nil {
		t.Fatal("invalid day should fail")
	}
	if _, err := submitAnswers(context.Background(), submitOptions{
		Cookie:  "test-session",
		Client:  server.Client(),
		BaseURL: server.URL,
		Day:     1,
	}, nil); err == nil {
		t.Fatal("missing answers should fail")
	}
	if requests != 0 {
		t.Fatalf("network requests = %d, want 0", requests)
	}
}

func TestSolveDayAnswersParts(t *testing.T) {
	day1, err := solveDayAnswers(1, "5 5 5 3 3 7 7 7 7 2 2 2 2 2")
	if err != nil {
		t.Fatalf("day 1 answers failed: %v", err)
	}
	if len(day1) != 2 || day1[0].Level != 1 || day1[0].Value != "70" || day1[1].Level != 2 || day1[1].Value != "105" {
		t.Fatalf("day 1 answers = %v, want part one 70 and part two 105", day1)
	}

	day2Solution, err := solveDay2("obbvb")
	if err != nil {
		t.Fatalf("day 2 solve failed: %v", err)
	}
	day2, err := solveDayAnswers(2, "obbvb")
	if err != nil {
		t.Fatalf("day 2 answers failed: %v", err)
	}
	if len(day2) != 2 || day2[0].Value != "16" || day2[1].Value != fmt.Sprint(day2Solution.PartTwo) {
		t.Fatalf("day 2 answers = %v, want both solver parts", day2)
	}

	day3, err := solveDayAnswers(3, "#...#\n.....\n.....\n.....\n#...#")
	if err != nil {
		t.Fatalf("day 3 answers failed: %v", err)
	}
	if len(day3) != 2 || day3[0].Value != "1" || day3[1].Value != "1" {
		t.Fatalf("day 3 answers = %v, want both parts of 1", day3)
	}

	day4, err := solveDayAnswers(4, "rgbrgbrgbr\n?rv\no??v???y\n??bg?v??\n??b?????\n???")
	if err != nil {
		t.Fatalf("day 4 answers failed: %v", err)
	}
	if len(day4) != 2 || day4[0].Level != 1 || day4[0].Value != "16" || day4[1].Level != 2 || day4[1].Value != "29" {
		t.Fatalf("day 4 answers = %v, want part one 16 and part two 29", day4)
	}

	day7, err := solveDayAnswers(7, day7ExampleInput)
	if err != nil {
		t.Fatalf("day 7 answers failed: %v", err)
	}
	if len(day7) != 2 || day7[0].Value != "10185,13797" || day7[1].Value != "10186,13799" {
		t.Fatalf("day 7 answers = %v, want SHOVEL and X coordinates", day7)
	}

	day8, err := solveDayAnswers(8, day8ExampleInput)
	if err != nil {
		t.Fatalf("day 8 answers failed: %v", err)
	}
	if len(day8) != 2 || day8[0].Level != 1 || day8[0].Value != "dceacbed" || day8[1].Level != 2 || day8[1].Value != "edebcaac" {
		t.Fatalf("day 8 answers = %v, want both passwords", day8)
	}

	day9, err := solveDayAnswers(9, day9ExampleInput)
	if err != nil {
		t.Fatalf("day 9 answers failed: %v", err)
	}
	if len(day9) != 2 || day9[0].Level != 1 || day9[0].Value != "290521" || day9[1].Level != 2 || day9[1].Value != "662985" {
		t.Fatalf("day 9 answers = %v, want both print times", day9)
	}

	if _, err := solveDayAnswers(15, "anything"); err == nil {
		t.Fatal("day 15 has no solver and should fail")
	}
}

func TestSubmitSummary(t *testing.T) {
	out := submitSummary(1, []submitOutcome{
		{Level: 1, Status: submitCorrect},
		{Level: 2, Status: submitTooSoon},
	})
	for _, want := range []string{"day 1 submissions", "part one: correct", "part two: too soon"} {
		if !strings.Contains(out, want) {
			t.Fatalf("submit summary missing %q:\n%s", want, out)
		}
	}
}

func TestSubmitOutcomesSucceeded(t *testing.T) {
	cases := []struct {
		name     string
		outcomes []submitOutcome
		want     bool
	}{
		{"both correct", []submitOutcome{{Level: 1, Status: submitCorrect}, {Level: 2, Status: submitCorrect}}, true},
		{"already then correct", []submitOutcome{{Level: 1, Status: submitAlreadySolved}, {Level: 2, Status: submitCorrect}}, true},
		{"wrong", []submitOutcome{{Level: 1, Status: submitWrong}}, false},
		{"part two too soon", []submitOutcome{{Level: 1, Status: submitCorrect}, {Level: 2, Status: submitTooSoon}}, false},
		{"empty", nil, false},
	}
	for _, tc := range cases {
		if got := submitOutcomesSucceeded(tc.outcomes); got != tc.want {
			t.Fatalf("%s: got %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestDailyUnlockCalendar(t *testing.T) {
	est := time.FixedZone("EST", -5*60*60)
	beforeDay8 := time.Date(2026, time.December, 8, 0, 0, 0, 0, est).Add(-time.Second)
	day8 := time.Date(2026, time.December, 8, 0, 0, 0, 0, est)

	if aocDayAvailable(beforeDay8, 2026, 8) {
		t.Fatal("day 8 should not be available one second before its Eastern unlock")
	}
	if !aocDayAvailable(day8, 2026, 8) {
		t.Fatal("day 8 should be available at its Eastern unlock")
	}
	if !aocDayAvailable(day8, 2026, 7) {
		t.Fatal("day 7 should already be available")
	}
	if day := latestAocDay(beforeDay8, 2026, aocDailyFirstDay, aocDayCount); day != 0 {
		t.Fatalf("latest day before day 8 = %d, want none", day)
	}
	if day := latestAocDay(day8, 2026, aocDailyFirstDay, aocDayCount); day != 8 {
		t.Fatalf("latest day at day 8 unlock = %d, want 8", day)
	}
	day10 := time.Date(2026, time.December, 10, 12, 0, 0, 0, est)
	if day := latestAocDay(day10, 2026, aocDailyFirstDay, aocDayCount); day != 10 {
		t.Fatalf("latest day on December 10 = %d, want 10", day)
	}
}

func TestDailyPlanStartsAtDayEight(t *testing.T) {
	est := time.FixedZone("EST", -5*60*60)
	at := func(day, hour int) time.Time {
		return time.Date(2026, time.December, day, hour, 0, 0, 0, est)
	}
	cases := []struct {
		name string
		now  time.Time
		st   dailyState
		want int
		ok   bool
	}{
		{"before day 8", at(7, 12), dailyState{}, 0, false},
		{"day 8 unlock", at(8, 0), dailyState{}, 8, true},
		{"day 8 already done", at(8, 12), dailyState{LastDay: 8}, 0, false},
		{"day 9 next", at(9, 12), dailyState{LastDay: 8}, 9, true},
		{"day 8 catch up", at(10, 12), dailyState{LastDay: 7}, 8, true},
		{"same-day retry blocked", at(8, 12), dailyState{LastAttemptDay: 8, AttemptDate: "2026-12-08"}, 0, false},
		{"next-day retry", at(9, 12), dailyState{LastAttemptDay: 8, AttemptDate: "2026-12-08"}, 8, true},
		{"season complete", at(26, 12), dailyState{LastDay: 25}, 0, false},
	}
	for _, tc := range cases {
		day, _, ok := planDaily(tc.now, tc.st, 2026, aocDailyFirstDay, aocDayCount)
		if ok != tc.ok || day != tc.want {
			t.Fatalf("%s: day=%d ok=%t, want day=%d ok=%t", tc.name, day, ok, tc.want, tc.ok)
		}
	}
}

func TestNextDailyAtNoon(t *testing.T) {
	loc := time.FixedZone("local", 9*60*60)
	day := func(hour, minute int) time.Time {
		return time.Date(2026, time.December, 8, hour, minute, 0, 0, loc)
	}
	wantNoon := time.Date(2026, time.December, 8, 12, 0, 0, 0, loc)
	wantNextNoon := time.Date(2026, time.December, 9, 12, 0, 0, 0, loc)

	if got := nextDailyAt(day(11, 0), aocDailyHour, aocDailyMinute); !got.Equal(wantNoon) {
		t.Fatalf("11:00 next = %v, want %v", got, wantNoon)
	}
	if got := nextDailyAt(day(12, 0), aocDailyHour, aocDailyMinute); !got.Equal(wantNextNoon) {
		t.Fatalf("12:00 next = %v, want %v", got, wantNextNoon)
	}
	if got := nextDailyAt(day(13, 0), aocDailyHour, aocDailyMinute); !got.Equal(wantNextNoon) {
		t.Fatalf("13:00 next = %v, want %v", got, wantNextNoon)
	}
}

func TestDailySubmitArgs(t *testing.T) {
	args, err := dailySubmitArgs(8)
	if err != nil {
		t.Fatalf("day 8 arguments failed: %v", err)
	}
	if len(args) != 2 || args[0] != "run" || args[1] != "./aoc submit 8" {
		t.Fatalf("day 8 arguments = %v, want run ./aoc submit 8", args)
	}
	if args, err := dailySubmitArgs(25); err != nil || args[1] != "./aoc submit 25" {
		t.Fatalf("day 25 arguments = %v, err=%v", args, err)
	}
	for _, day := range []int{0, 7, 26} {
		if _, err := dailySubmitArgs(day); err == nil {
			t.Fatalf("day %d should be rejected before day 8 or past day 25", day)
		}
	}
}

func TestDailySubmitDoesNotLeakOutput(t *testing.T) {
	const secret = "secret-cookie-value"
	const privatePath = "/private/home/owner/file"
	var got []string
	err := runDailySubmitWith(context.Background(), 8, func(ctx context.Context, args []string) error {
		got = append([]string(nil), args...)
		return fmt.Errorf("failed with %s at %s", secret, privatePath)
	})
	if err == nil {
		t.Fatal("a failed command should return an error")
	}
	if len(got) != 2 || got[0] != "run" || got[1] != "./aoc submit 8" {
		t.Fatalf("command arguments = %v", got)
	}
	for _, leak := range []string{secret, privatePath} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error leaked %q: %v", leak, err)
		}
	}
}

func TestDailyOnceTracksStateWithoutLeaks(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "daily.json")
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.FixedZone("EST", -5*60*60))

	var calls [][]string
	run := func(ctx context.Context, args []string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}
	out := &strings.Builder{}
	if err := runDailyOnce(now, statePath, true, run, out); err != nil {
		t.Fatalf("daily run failed: %v", err)
	}
	if len(calls) != 1 || calls[0][1] != "./aoc submit 8" {
		t.Fatalf("calls = %v, want one day 8 submission", calls)
	}
	state := readDailyState(statePath)
	if state.LastDay != 8 {
		t.Fatalf("state last day = %d, want 8", state.LastDay)
	}
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatalf("state file missing: %v", err)
	}
	if info.Mode().Perm()&0077 != 0 {
		t.Fatalf("state file mode = %o, want owner-only", info.Mode().Perm())
	}
	for _, leak := range []string{dir, statePath, "cookie", "session"} {
		if strings.Contains(out.String(), leak) {
			t.Fatalf("output leaked %q: %s", leak, out.String())
		}
	}

	if err := runDailyOnce(now, statePath, true, run, out); err != nil {
		t.Fatalf("second daily run failed: %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("calls after completed day = %d, want no duplicate", len(calls))
	}

	nextDay := now.AddDate(0, 0, 1)
	if err := runDailyOnce(nextDay, statePath, true, run, out); err != nil {
		t.Fatalf("next daily run failed: %v", err)
	}
	if len(calls) != 2 || calls[1][1] != "./aoc submit 9" {
		t.Fatalf("calls after next day = %v, want day 9", calls)
	}
}

func TestDailyFailureWaitsForNextDay(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "daily.json")
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.FixedZone("EST", -5*60*60))

	calls := 0
	fail := func(ctx context.Context, args []string) error {
		calls++
		return fmt.Errorf("failure on %s", args[1])
	}
	err := runDailyOnce(now, statePath, true, fail, nil)
	if err == nil {
		t.Fatal("a failed daily submission should return an error")
	}
	if strings.Contains(err.Error(), "failure on") || strings.Contains(err.Error(), dir) {
		t.Fatalf("error leaked command output or path: %v", err)
	}
	state := readDailyState(statePath)
	if state.LastDay != 0 || state.LastAttemptDay != 8 || state.AttemptDate != "2026-12-08" {
		t.Fatalf("state after failure = %+v, want an attempt but no completed day", state)
	}
	if err := runDailyOnce(now, statePath, true, fail, nil); err != nil {
		t.Fatalf("same-day repeat failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("same-day calls = %d, want no duplicate attempt", calls)
	}
	if err := runDailyOnce(now.AddDate(0, 0, 1), statePath, true, fail, nil); err == nil {
		t.Fatal("next-day retry should fail again")
	}
	if calls != 2 {
		t.Fatalf("next-day calls = %d, want one retry", calls)
	}
}

func TestDailyStateErrorDoesNotLeakPath(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state-as-directory")
	if err := os.MkdirAll(statePath, 0700); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.FixedZone("EST", -5*60*60))
	called := false
	err := runDailyOnce(now, statePath, true, func(ctx context.Context, args []string) error {
		called = true
		return nil
	}, nil)
	if err == nil {
		t.Fatal("a state write failure should return an error")
	}
	if called {
		t.Fatal("the command should not run when state cannot be saved")
	}
	for _, leak := range []string{dir, statePath, "state-as-directory"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error leaked %q: %v", leak, err)
		}
	}
}

func TestParseDailyArgs(t *testing.T) {
	cases := []struct {
		args []string
		run  bool
		wait bool
		help bool
		ok   bool
	}{
		{nil, false, false, false, true},
		{[]string{"--run"}, true, false, false, true},
		{[]string{"--wait"}, false, true, false, true},
		{[]string{"--run", "--wait"}, true, true, false, true},
		{[]string{"--help"}, false, false, true, true},
		{[]string{"--bogus"}, false, false, false, false},
	}
	for _, tc := range cases {
		run, wait, help, err := parseDailyArgs(tc.args)
		if (err == nil) != tc.ok || run != tc.run || wait != tc.wait || help != tc.help {
			t.Fatalf("args %v = run:%t wait:%t help:%t err:%v", tc.args, run, wait, help, err)
		}
	}
}

func TestRaceDayArgValidation(t *testing.T) {
	valid := map[string]int{
		"1":    1,
		"7":    7,
		"25":   25,
		" 12 ": 12,
		"007":  7,
	}
	for raw, want := range valid {
		day, refresh, help, err := parseRaceArgs([]string{raw})
		if err != nil || help || refresh {
			t.Fatalf("day %q should be accepted: %v", raw, err)
		}
		if day != want {
			t.Fatalf("day %q parsed as %d, want %d", raw, day, want)
		}
	}
	for _, raw := range []string{"", "  ", "0", "-1", "+3", "26", "100", "abc", "1.5", "1 2"} {
		if day, _, _, err := parseRaceArgs([]string{raw}); err == nil {
			t.Fatalf("day %q should be rejected, got %d", raw, day)
		}
	}
	if _, _, help, err := parseRaceArgs([]string{"--help"}); err != nil || !help {
		t.Fatal("--help should show race usage")
	}
	if day, refresh, _, err := parseRaceArgs([]string{"--refresh", "3"}); err != nil || !refresh || day != 3 {
		t.Fatal("--refresh should be accepted")
	}
}

func newRaceTestOptions(t *testing.T, server *httptest.Server, dir string, now time.Time) raceOptions {
	t.Helper()
	return raceOptions{
		Cookie:         "test-session",
		Client:         server.Client(),
		BaseURL:        server.URL,
		Year:           2026,
		Day:            1,
		StatePath:      filepath.Join(dir, "race.json"),
		DayCachePath:   filepath.Join(dir, "day.html"),
		InputCachePath: filepath.Join(dir, "input.txt"),
		Now:            now,
	}
}

func newRaceTestServer(t *testing.T, levels *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/answer"):
			_ = r.ParseForm()
			*levels = append(*levels, r.PostFormValue("level"))
			_, _ = w.Write([]byte("<p>That's the right answer!</p>"))
		case strings.HasSuffix(r.URL.Path, "/input"):
			_, _ = w.Write([]byte("5 5 5 1 1 2\n"))
		default:
			_, _ = w.Write([]byte(testDayHTML))
		}
	}))
}

func TestRaceFirstRunThenPartTwo(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var levels []string
	server := newRaceTestServer(t, &levels)
	defer server.Close()
	opts := newRaceTestOptions(t, server, dir, now)

	firstOut := &strings.Builder{}
	if err := runRaceOnce(context.Background(), opts, firstOut); err != nil {
		t.Fatalf("first race run failed: %v", err)
	}
	if len(levels) != 1 || levels[0] != "1" {
		t.Fatalf("first run levels = %v, want only part 1", levels)
	}
	if !strings.Contains(firstOut.String(), "done") {
		t.Fatalf("first run should print done:\n%s", firstOut.String())
	}
	if state := readRaceState(opts.StatePath); !state.PartOneDone {
		t.Fatal("first run should record part one completion")
	}
	info, err := os.Stat(opts.StatePath)
	if err != nil {
		t.Fatalf("race state file missing: %v", err)
	}
	if info.Mode().Perm()&0077 != 0 {
		t.Fatalf("race state mode = %o, want owner-only", info.Mode().Perm())
	}
	for _, leak := range []string{dir, opts.StatePath, opts.Cookie} {
		if strings.Contains(firstOut.String(), leak) {
			t.Fatalf("first run output leaked %q: %s", leak, firstOut.String())
		}
	}

	secondOut := &strings.Builder{}
	if err := runRaceOnce(context.Background(), opts, secondOut); err != nil {
		t.Fatalf("second race run failed: %v", err)
	}
	if len(levels) != 2 || levels[0] != "1" || levels[1] != "2" {
		t.Fatalf("second run levels = %v, want part 2 after part 1", levels)
	}
	if strings.Contains(secondOut.String(), "done") {
		t.Fatalf("second run should skip part one and not print done:\n%s", secondOut.String())
	}
	if state := readRaceState(opts.StatePath); !state.PartOneDone {
		t.Fatal("second run should keep part one complete")
	}
}

func TestRaceErrorsDoNotLeak(t *testing.T) {
	const bodySecret = "denied response body secret"
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/input") {
			http.Error(w, bodySecret, http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(testDayHTML))
	}))
	defer server.Close()
	opts := newRaceTestOptions(t, server, dir, now)

	err := runRaceOnce(context.Background(), opts, nil)
	if err == nil {
		t.Fatal("a forbidden input response should fail")
	}
	for _, leak := range []string{bodySecret, opts.Cookie, server.URL, dir, opts.StatePath, opts.DayCachePath, opts.InputCachePath} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error leaked %q: %v", leak, err)
		}
	}
}

func TestRaceStateErrorDoesNotLeakPath(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var levels []string
	server := newRaceTestServer(t, &levels)
	defer server.Close()
	opts := newRaceTestOptions(t, server, dir, now)
	opts.StatePath = filepath.Join(dir, "state-as-directory")
	if err := os.MkdirAll(opts.StatePath, 0700); err != nil {
		t.Fatalf("setup failed: %v", err)
	}

	err := runRaceOnce(context.Background(), opts, nil)
	if err == nil {
		t.Fatal("a state write failure should return an error")
	}
	for _, leak := range []string{dir, opts.StatePath, "state-as-directory"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error leaked %q: %v", leak, err)
		}
	}
}

const day12ExampleInput = `Room "T":

92tt9
2929t
TTt2T
ttt29
99t9t

##.##
##..#
..#..
#...#
##.##

Room "t":

t9tt9
9t2tt
t9t9t
tt22t
9tt29

##.##
##..#
..#..
#..##
##.##

Room "9":

92229
ttt9t
t2ttt
t9t29
9tt9t

##.##
###.#
..#..
#.###
##.##

Room "2":

92299
222t2
222t2
9t222
29229

##.##
#..##
..#..
##..#
##.##`

func TestDay12Example(t *testing.T) {
	solution, err := solveDay12(day12ExampleInput)
	if err != nil {
		t.Fatalf("day 12 solve failed: %v", err)
	}
	if solution.PartOne != 19472200 {
		t.Fatalf("part one steps = %d, want 19472200", solution.PartOne)
	}
	if solution.PartTwo != "0" {
		t.Fatalf("part two delivery = %q, want 0", solution.PartTwo)
	}
}

func TestSolveDay12RejectsInvalidInput(t *testing.T) {
	for _, input := range []string{
		"",
		"Room \"T\":\n\n123\n456\n\n##\n##",
		"Room \"T\":\n\n123\n456\n789\n\n###\n###\n###",
		"Room \"T\":\n\nT\n\n#",
		"Room \"T\":\n\nX\n\n.",
		"Room \"9\":\n\n9\n\n.",
	} {
		if _, err := solveDay12(input); err == nil {
			t.Fatalf("input %q should fail", input)
		}
	}
}

func TestDay12SummaryHeader(t *testing.T) {
	out := day12Summary(day12Solution{PartOne: 19472200, PartTwo: "0"}, false)
	for _, want := range []string{"day 12 solution", "part one steps: 19472200", "part two delivery: 0"} {
		if !strings.Contains(out, want) {
			t.Fatalf("day 12 summary missing %q:\n%s", want, out)
		}
	}
	if cachedOut := day12Summary(day12Solution{PartOne: 19472200, PartTwo: "0"}, true); !strings.Contains(cachedOut, "(cached)") {
		t.Fatalf("cached day 12 summary missing cache marker:\n%s", cachedOut)
	}
	if partial := day12Summary(day12Solution{PartOne: 19472200}, false); strings.Contains(partial, "part two") {
		t.Fatalf("day 12 summary without part two should omit it:\n%s", partial)
	}
}
