package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// 예제 설정을 실행 파일에 포함해 다른 프로젝트에서도 초기화할 수 있게 한다.
//
//go:embed env.example.json
var exampleConfig []byte

type object []pair

type pair struct {
	key   string
	value any
}

var keyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// comment는 여러 줄의 설명을 각 줄마다 주석으로 변환한다.
func comment(s string) string {
	return "# " + strings.ReplaceAll(
		strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"),
		"\n",
		"\n# ",
	) + "\n"
}

// convert는 입력 전체를 검증한 뒤 환경별 출력 내용을 생성한다.
func convert(src []byte, envs []string) (map[string][]byte, error) {
	d := json.NewDecoder(bytes.NewReader(src))
	d.UseNumber()
	root, err := decode(d)
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected content after root array")
	}
	groups, ok := root.([]any)
	if !ok {
		return nil, fmt.Errorf("root must be an array of groups")
	}
	if len(groups) == 0 {
		return nil, fmt.Errorf("at least one group is required")
	}
	buffers := map[string]*strings.Builder{}
	for _, env := range envs {
		buffers[env] = &strings.Builder{}
	}
	seen := map[string]bool{}
	for i, raw := range groups {
		group, ok := raw.(object)
		if !ok {
			return nil, fmt.Errorf("group %d must be an object", i+1)
		}
		for _, p := range group {
			if p.key != "group" && p.key != "enabled" && p.key != "values" {
				return nil, fmt.Errorf("unknown group field %q", p.key)
			}
		}
		nameRaw, _ := get(group, "group")
		name, ok := nameRaw.(string)
		if !ok || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("group %d requires a nonempty group name", i+1)
		}
		// enabled가 없으면 활성화하고 false인 그룹은 출력에서 제외한다.
		enabled := true
		if raw, exists := get(group, "enabled"); exists {
			var ok bool
			enabled, ok = raw.(bool)
			if !ok {
				return nil, fmt.Errorf("group %q.enabled must be a boolean", name)
			}
		}
		if !enabled {
			continue
		}
		valuesRaw, _ := get(group, "values")
		values, ok := valuesRaw.(object)
		if !ok || len(values) == 0 {
			return nil, fmt.Errorf("group %q requires a nonempty values object", name)
		}
		for _, b := range buffers {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("# ")
			b.WriteString(strings.Repeat("~", 79))
			b.WriteString("\n")
			b.WriteString(comment(name))
			b.WriteString("# ")
			b.WriteString(strings.Repeat("~", 79))
			b.WriteString("\n\n")
		}
		for _, p := range values {
			if !keyPattern.MatchString(p.key) {
				return nil, fmt.Errorf("invalid variable name %q", p.key)
			}
			if seen[p.key] {
				return nil, fmt.Errorf("duplicate variable %q", p.key)
			}
			seen[p.key] = true
			fields, ok := p.value.(object)
			if !ok {
				return nil, fmt.Errorf("%s must be an object", p.key)
			}
			label := ""
			// Use label for output comments and validate description metadata.
			if raw, exists := get(fields, "label"); exists {
				var ok bool
				label, ok = raw.(string)
				if !ok {
					return nil, fmt.Errorf("%s.label must be a string", p.key)
				}
			}
			if raw, exists := get(fields, "description"); exists {
				switch description := raw.(type) {
				case string:
				case []any:
					for i, item := range description {
						if _, ok := item.(string); !ok {
							return nil, fmt.Errorf("%s.description[%d] must be a string", p.key, i)
						}
					}
				default:
					return nil, fmt.Errorf("%s.description must be a string or an array of strings", p.key)
				}
			}
			for _, f := range fields {
				if f.key != "description" && f.key != "label" {
					if _, err := envValue(f.value); err != nil {
						return nil, fmt.Errorf("%s.%s: %w", p.key, f.key, err)
					}
				}
			}
			for _, env := range envs {
				value, exists := get(fields, env)
				if !exists {
					return nil, fmt.Errorf("%s is missing environment %q", p.key, env)
				}
				rendered, err := envValue(value)
				if err != nil {
					return nil, fmt.Errorf("%s.%s: %w", p.key, env, err)
				}
				b := buffers[env]
				if label != "" {
					b.WriteString(comment(label))
				}
				b.WriteString(p.key)
				b.WriteString("=")
				b.WriteString(rendered)
				b.WriteString("\n")
			}
		}
	}
	result := map[string][]byte{}
	for env, b := range buffers {
		result[env] = []byte(b.String())
	}
	return result, nil
}

// decode는 객체의 선언 순서를 유지하고 중복 키를 거부한다.
func decode(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := t.(json.Delim)
	if !ok {
		return t, nil
	}
	switch delim {
	case '{':
		result := object{}
		seen := map[string]bool{}
		for d.More() {
			t, err := d.Token()
			if err != nil {
				return nil, err
			}
			k, ok := t.(string)
			if !ok {
				return nil, fmt.Errorf("expected object key")
			}
			if seen[k] {
				return nil, fmt.Errorf("duplicate key %q", k)
			}
			seen[k] = true
			v, err := decode(d)
			if err != nil {
				return nil, err
			}
			result = append(result, pair{k, v})
		}
		_, err := d.Token()
		return result, err
	case '[':
		result := []any{}
		for d.More() {
			v, err := decode(d)
			if err != nil {
				return nil, err
			}
			result = append(result, v)
		}
		_, err := d.Token()
		return result, err
	default:
		return nil, fmt.Errorf("unexpected delimiter %q", delim)
	}
}

// envValue는 null을 빈 값으로 변환하고 특수 문자가 있는 문자열을 인용한다.
func envValue(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("value must be a string or null")
	}
	if strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("value contains NUL")
	}
	if s == "" {
		return "", nil
	}
	if strings.ContainsAny(s, " \t\r\n#'\"\\$`") {
		// 작은따옴표로 달러 기호, 해시, 공백, 역슬래시를 원문 그대로 보존한다.
		if !strings.Contains(s, "'") && !strings.ContainsAny(s, "\r\n") {
			return "'" + s + "'", nil
		}
		s = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\r", "\\r", "\t", "\\t", "$", "\\$", "`", "\\`").
			Replace(s)
		return "\"" + s + "\"", nil
	}
	return s, nil
}

// get은 선언 순서를 바꾸지 않고 지정한 키의 값을 조회한다.
func get(o object, key string) (any, bool) {
	for _, p := range o {
		if p.key == key {
			return p.value, true
		}
	}
	return nil, false
}

// main은 명령줄 인자를 받아 변환기를 실행한다.
func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "env-writer:", err)
		os.Exit(1)
	}
}

// outputFilename은 기존 환경 키를 출력 파일명에 대응시킨다.
func outputFilename(env string) string {
	switch env {
	case "dev":
		return ".env.debug"
	case "prod":
		return ".env.release"
	default:
		return ".env." + env
	}
}

// run은 호출한 프로젝트의 작업 디렉터리를 기준으로 상대 경로를 해석한다.
func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("env-writer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	initialize := fs.Bool(
		"init",
		false,
		"create an example input file without overwriting an existing file",
	)
	input := fs.String("input", "env.json", "input JSON file")
	out := fs.String("out", ".", "output directory")
	selected := fs.String("env", "dev,test,prod", "comma-separated environments")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	if *initialize {
		// 기존 설정을 덮어쓰지 않도록 배타적으로 생성한다.
		f, err := os.OpenFile(*input, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return fmt.Errorf("initialize input: %w", err)
		}
		_, writeErr := f.Write(exampleConfig)
		closeErr := f.Close()
		if writeErr != nil {
			_ = os.Remove(*input)
			return writeErr
		}
		if closeErr != nil {
			_ = os.Remove(*input)
			return closeErr
		}
		fmt.Fprintln(stdout, "Created "+*input)
		return nil
	}
	envs := strings.Split(*selected, ",")
	seen := map[string]bool{}
	for i, env := range envs {
		env = strings.TrimSpace(env)
		if !keyPattern.MatchString(env) || (env == "description" || env == "label") {
			return fmt.Errorf("invalid environment %q", env)
		}
		if seen[env] {
			return fmt.Errorf("duplicate environment %q", env)
		}
		seen[env] = true
		envs[i] = env
	}
	src, err := os.ReadFile(*input)
	if err != nil {
		return fmt.Errorf("read input: %w", err)
	}
	files, err := convert(src, envs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0700); err != nil {
		return err
	}
	// 모든 출력 파일을 먼저 준비한 뒤 교체한다. 임시 파일 권한은 0600으로 제한한다.
	staged := map[string]string{}
	defer func() {
		for _, name := range staged {
			_ = os.Remove(name)
		}
	}()
	for _, env := range envs {
		path := filepath.Join(*out, outputFilename(env))
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		inAbs, err := filepath.Abs(*input)
		if err != nil {
			return err
		}
		if absolute == inAbs {
			return fmt.Errorf("output would overwrite input")
		}
		f, err := os.CreateTemp(*out, ".env-writer-*")
		if err != nil {
			return err
		}
		staged[env] = f.Name()
		_, writeErr := f.Write(files[env])
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	for _, env := range envs {
		path := filepath.Join(*out, outputFilename(env))
		if err := os.Rename(staged[env], path); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Generated "+path)
	}
	return nil
}
