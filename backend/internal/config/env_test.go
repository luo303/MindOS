package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLoadDotEnv 验证 .env 解析规则：注释、空行、行尾注释、引号、不覆盖已有环境变量。
func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	content := "# comment\nDB_HOST=db.internal\nDB_PORT=6543   # inline comment\nDB_NAME=\"my db\"\nDB_USER='quoted'\nEMPTY=\n"
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// 预设一个环境变量，验证 .env 不会覆盖它。
	t.Setenv("DB_USER", "from-process-env")

	if err := loadDotEnv(path); err != nil {
		t.Fatalf("loadDotEnv: %v", err)
	}

	cases := map[string]string{
		"DB_HOST": "db.internal",
		"DB_PORT": "6543",
		"DB_NAME": "my db",
		"DB_USER": "from-process-env",
		"EMPTY":   "",
	}
	for key, want := range cases {
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

// TestLoadDotEnvMissingFile 文件不存在不算错误（生产环境只注入环境变量）。
func TestLoadDotEnvMissingFile(t *testing.T) {
	if err := loadDotEnv(filepath.Join(t.TempDir(), "nope.env")); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
}

// TestEnvReaderFallbacks 确认只有"没填"才回退默认值。
func TestEnvReaderFallbacks(t *testing.T) {
	t.Setenv("X_INT", "")
	t.Setenv("X_DURATION", "   ")
	t.Setenv("X_BOOL", "")

	var reader envReader
	if got := reader.integer("X_INT", 7); got != 7 {
		t.Fatalf("integer = %d, want fallback 7", got)
	}
	if got := reader.duration("X_DURATION", time.Minute); got != time.Minute {
		t.Fatalf("duration = %v, want fallback 1m", got)
	}
	if got := reader.boolean("X_BOOL", true); !got {
		t.Fatal("boolean = false, want fallback true")
	}
	if err := reader.err(); err != nil {
		t.Fatalf("blank values must not produce errors: %v", err)
	}
}

// TestEnvReaderRejectsInvalidValues 确认类型填错会留下错误，而不是静默回退。
func TestEnvReaderRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		read  func(*envReader)
	}{
		{
			name:  "integer",
			key:   "X_INT",
			value: "abc",
			read:  func(r *envReader) { r.integer("X_INT", 7) },
		},
		{
			name:  "duration without unit",
			key:   "X_DURATION",
			value: "10",
			read:  func(r *envReader) { r.duration("X_DURATION", time.Minute) },
		},
		{
			name:  "bool",
			key:   "X_BOOL",
			value: "maybe",
			read:  func(r *envReader) { r.boolean("X_BOOL", true) },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)

			var reader envReader
			tc.read(&reader)

			err := reader.err()
			if err == nil {
				t.Fatal("expected a parse error")
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("error %q does not identify %s", err, tc.key)
			}
		})
	}
}
