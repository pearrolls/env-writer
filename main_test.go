package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "env.json")
	output := filepath.Join(dir, "output")
	src, _ := os.ReadFile("env.example.json")
	if err := os.WriteFile(input, src, 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-input", input, "-out", output}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{".env.debug", ".env.test", ".env.release"} {
		info, err := os.Stat(filepath.Join(output, filename))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("permissions: %v", info.Mode())
		}
	}
	sentinel := filepath.Join(output, ".env.release")
	if err := os.WriteFile(sentinel, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, []byte(`[{"group":"g","values":{"A":{"dev":"1"}}}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-input", input, "-out", output}, &stdout, &stderr); err == nil {
		t.Fatal("expected failure")
	}
	data, _ := os.ReadFile(sentinel)
	if string(data) != "unchanged" {
		t.Fatal("invalid input modified output")
	}
	entries, _ := os.ReadDir(output)
	if len(entries) != 3 {
		t.Fatal("temporary file leaked")
	}
	for _, env := range []string{"../prod", "prod,prod", "description", "label", ""} {
		if err := run([]string{"-env", env}, &stdout, &stderr); err == nil {
			t.Fatalf("accepted %q", env)
		}
	}
	if err := run([]string{"-h"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
}

func TestEscaping(t *testing.T) {
	for _, tc := range []struct {
		input any
		want  string
	}{{nil, ""}, {"", ""}, {"8080", "8080"}, {"a b", "'a b'"}, {"a'b", `"a'b"`}, {"one\ntwo", `"one\ntwo"`}, {"a'$x", `"a'\$x"`}} {
		got, err := envValue(tc.input)
		if err != nil || got != tc.want {
			t.Fatalf("%q: got %q, %v; want %q", tc.input, got, err, tc.want)
		}
	}
}

func TestExample(t *testing.T) {
	src, err := os.ReadFile("env.example.json")
	if err != nil {
		t.Fatal(err)
	}
	files, err := convert(src, []string{"dev", "test", "prod"})
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"dev", "test", "prod"} {
		text := string(files[env])
		previous := -1
		for _, key := range []string{"BASE_URL", "ENVIRONMENT", "SERVICE_BASE_URL", "PORT", "LOG_FORMAT", "LOG_LEVEL", "DB_HOST", "DB_PORT"} {
			index := strings.Index(text, "\n"+key+"=")
			if index <= previous {
				t.Fatalf("%s: missing or unordered %s", env, key)
			}
			previous = index
		}
		if !strings.Contains(text, "# 기본 설정\n") || !strings.Contains(text, "# 데이터베이스 설정\n") {
			t.Fatal("missing group comments")
		}
	}
	for _, expected := range []string{"BASE_URL=http://prod.localhost\n", "PORT=\n", "LOG_LEVEL=info\n", "DB_HOST=prod-db.example.com\n"} {
		if !strings.Contains(string(files["prod"]), expected) {
			t.Fatalf("missing %q", expected)
		}
	}
	if !strings.Contains(string(files["dev"]), "ENVIRONMENT=development\n") ||
		!strings.Contains(string(files["test"]), "ENVIRONMENT=testing\n") {
		t.Fatal("incorrect environment selection")
	}
}

// TestInstalledCLI는 소스가 없는 여러 프로젝트에서 설치된 명령의 동작을 검증한다.
func TestInstalledCLI(t *testing.T) {
	binDir := t.TempDir()
	executable := filepath.Join(binDir, "env-writer")
	if runtime.GOOS == "windows" {
		executable += ".exe"
	}
	install := exec.Command("go", "install", ".")
	install.Env = append(os.Environ(), "GOBIN="+binDir)
	if output, err := install.CombinedOutput(); err != nil {
		t.Fatalf("install: %v\n%s", err, output)
	}
	for i := 0; i < 2; i++ {
		project := t.TempDir()
		invoke := func(args ...string) ([]byte, error) {
			cmd := exec.Command(executable, args...)
			cmd.Dir = project
			return cmd.CombinedOutput()
		}
		if output, err := invoke("-init"); err != nil {
			t.Fatalf("init: %v\n%s", err, output)
		}
		input := filepath.Join(project, "env.json")
		original, err := os.ReadFile(input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := invoke("-init"); err == nil {
			t.Fatal("initialization overwrote existing input")
		}
		unchanged, _ := os.ReadFile(input)
		if !bytes.Equal(original, unchanged) {
			t.Fatal("input changed")
		}
		if output, err := invoke(); err != nil {
			t.Fatalf("convert: %v\n%s", err, output)
		}
		expected, err := convert(original, []string{"dev", "test", "prod"})
		if err != nil {
			t.Fatal(err)
		}
		for env, want := range expected {
			filenames := map[string]string{"dev": ".env.debug", "test": ".env.test", "prod": ".env.release"}
			got, err := os.ReadFile(filepath.Join(project, filenames[env]))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("wrong output for %s", env)
			}
		}
	}
}

func TestInvalidInput(t *testing.T) {
	for name, src := range map[string]string{
		"bad root": `{}`, "empty": `[]`, "trailing content": `[] []`, "comment": `/*`,
		"missing env":        `[{"group":"g","values":{"A":{"dev":"1"}}}]`,
		"numeric":            `[{"group":"g","values":{"A":{"prod":1}}}]`,
		"invalid key":        `[{"group":"g","values":{"A-B":{"prod":"1"}}}]`,
		"duplicate key":      `[{"group":"g","values":{"A":{"prod":"1","prod":"2"}}}]`,
		"duplicate variable": `[{"group":"g","values":{"A":{"prod":"1"}}},{"group":"h","values":{"A":{"prod":"2"}}}]`,
		"description":        `[{"group":"g","values":{"A":{"description":null,"prod":"1"}}}]`,
		"nul":                `[{"group":"g","values":{"A":{"prod":"\u0000"}}}]`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := convert([]byte(src), []string{"prod"}); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestJSONAndLiteralValues(t *testing.T) {
	src := []byte(
		`[{"group":"g", "values": {"URL":{"label":"one\ntwo","description":["설명"],"prod":"https://host/a//b/*c*/"}, "TOKEN":{"prod":" a#b$HOME\\x "}}}]`,
	)
	files, err := convert(src, []string{"prod"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(files["prod"])
	for _, expected := range []string{"# one\n# two\n", "URL=https://host/a//b/*c*/\n", "TOKEN=' a#b$HOME\\x '\n"} {
		if !strings.Contains(s, expected) {
			t.Fatalf("missing %q in %q", expected, s)
		}
	}
}

// TestLabelComments는 설명 대신 label만 변수 주석으로 출력하는지 검증한다.
func TestLabelComments(t *testing.T) {
	src := []byte(`[{"group":"설정","values":{
 "A":{"label":"표시 이름","description":["상세 설명"],"prod":"1"},
 "B":{"description":["주석으로 출력하면 안 된다"],"prod":"2"},
 "C":{"label":"","description":["빈 label 설명"],"prod":"3"}
 }}]`)
	files, err := convert(src, []string{"prod"})
	if err != nil {
		t.Fatal(err)
	}
	output := string(files["prod"])
	if !strings.HasSuffix(output, "# 표시 이름\nA=1\nB=2\nC=3\n") {
		t.Fatalf("unexpected comments: %s", output)
	}
	for _, value := range []string{"null", "123", "true"} {
		input := []byte(`[{"group":"설정","values":{"A":{"label":` + value + `,"prod":"1"}}}]`)
		if _, err := convert(input, []string{"prod"}); err == nil {
			t.Fatalf("accepted label %s", value)
		}
	}
}

// TestStrictJSON은 입력에서 주석과 후행 쉼표를 거부하는지 검증한다.
func TestStrictJSON(t *testing.T) {
	valid := `[{"group":"설정","values":{"A":{"label":"이름","prod":"1"}}}]`
	for _, input := range []string{
		"// 주석\n" + valid,
		"/* 주석 */" + valid,
		valid + " // 주석",
		`[{"group":"설정","values":{"A":{"prod":"1",}}}]`,
		`[{"group":"설정","values":{"A":{"prod":"1"}},}]`,
		`[{"group":"설정","values":{"A":{"prod":"1"}}},]`,
	} {
		if _, err := convert([]byte(input), []string{"prod"}); err == nil {
			t.Fatalf("accepted invalid JSON: %s", input)
		}
	}
	if !json.Valid(exampleConfig) {
		t.Fatal("embedded example is not valid JSON")
	}
}

// TestDescriptionFormats checks text and legacy arrays without changing output.
func TestDescriptionFormats(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		valid       bool
	}{
		{"여러 설명", `["첫 설명","둘째 설명"]`, true},
		{"빈 배열", `[]`, true},
		{"문자열", `"설명"`, true},
		{"여러 줄 문자열", `"첫 설명\n\n둘째 설명"`, true},
		{"빈 문자열", `""`, true},
		{"null", `null`, false},
		{"객체", `{}`, false},
		{"숫자 요소", `["설명",1]`, false},
		{"null 요소", `[null]`, false},
		{"중첩 배열", `[["설명"]]`, false},
		{"불리언 요소", `[false]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := []byte(`[{"group":"설정","values":{"A":{"label":"이름","description":` + tc.value + `,"prod":"1"}}}]`)
			files, err := convert(input, []string{"prod"})
			if !tc.valid {
				if err == nil {
					t.Fatal("expected validation error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(string(files["prod"]), "# 이름\nA=1\n") {
				t.Fatal("description changed output")
			}
		})
	}
}

// TestGroupEnabled는 기본 활성화, 비활성 그룹 제외, 불리언 검증을 확인한다.
func TestGroupEnabled(t *testing.T) {
	input := []byte(`[
 {"group":"비활성","enabled":false,"values":{"IGNORED":{"dev":"1"}}},
 {"group":"활성","enabled":true,"values":{"A":{"prod":"1"}}},
 {"group":"기본","values":{"B":{"prod":"2"}}}
 ]`)
	files, err := convert(input, []string{"prod"})
	if err != nil {
		t.Fatal(err)
	}
	output := string(files["prod"])
	if strings.Contains(output, "비활성") || strings.Contains(output, "IGNORED") || strings.HasPrefix(output, "\n") {
		t.Fatalf("unexpected output: %s", output)
	}
	if !strings.Contains(output, "# 활성\n") || !strings.Contains(output, "A=1\n") || !strings.Contains(output, "# 기본\n") || !strings.Contains(output, "B=2\n") {
		t.Fatalf("missing enabled groups: %s", output)
	}
	files, err = convert([]byte(`[{"group":"비활성","enabled":false,"values":{}}]`), []string{"prod"})
	if err != nil || len(files["prod"]) != 0 {
		t.Fatalf("all disabled: %v, %s", err, files["prod"])
	}
	for _, value := range []string{`"true"`, `null`, `1`, `[]`} {
		_, err := convert([]byte(`[{"group":"설정","enabled":`+value+`,"values":{"A":{"prod":"1"}}}]`), []string{"prod"})
		if err == nil {
			t.Fatalf("accepted enabled %s", value)
		}
	}
	var groups []struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.Unmarshal(exampleConfig, &groups); err != nil {
		t.Fatal(err)
	}
	for _, group := range groups {
		if group.Enabled == nil || !*group.Enabled {
			t.Fatal("example group must have enabled=true")
		}
	}
}
