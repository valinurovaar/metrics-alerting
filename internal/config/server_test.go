package config

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeServerConfig(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func parseServerForTest(t *testing.T, args []string, env map[string]string) Server {
	t.Helper()
	cfg, err := ParseServer(args, func(name string) string { return env[name] }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestServerDefaultAndPartialConfig(t *testing.T) {
	want := Server{Address: "localhost:8080", StoreInterval: 300 * time.Second}
	if got, err := ParseServer(nil, nil, nil); err != nil || got != want {
		t.Fatalf("default config with nil inputs = %+v, %v; want %+v", got, err, want)
	}
	for _, data := range []string{"", "{}", `{"address":"localhost:8080"}`} {
		var args []string
		if data != "" {
			args = []string{"-c", writeServerConfig(t, data)}
		}
		if got := parseServerForTest(t, args, nil); got != want {
			t.Errorf("config with %q = %+v, want %+v", data, got, want)
		}
	}
	args := []string{"-c", writeServerConfig(t, `{"address":"partial.example:9090"}`)}
	want.Address = "partial.example:9090"
	if got := parseServerForTest(t, args, nil); got != want {
		t.Errorf("partial config = %+v, want %+v", got, want)
	}
}

func TestServerConfigLayersCoverAllOptions(t *testing.T) {
	path := writeServerConfig(t, `{
		"address":"file.example:8081", "restore":true, "store_interval":"1250ms",
		"store_file":"file.db", "database_dsn":"file-dsn", "key":"file-key",
		"crypto_key":"file-private.pem", "audit_file":"file.jsonl", "audit_url":"https://file.example/audit"
	}`)
	want := Server{
		Address: "file.example:8081", Restore: true, StoreInterval: 1250 * time.Millisecond,
		StoreFile: "file.db", DatabaseDSN: "file-dsn", Key: "file-key", CryptoKey: "file-private.pem",
		AuditFile: "file.jsonl", AuditURL: "https://file.example/audit",
	}
	args := []string{"-config", path}
	if got := parseServerForTest(t, args, nil); got != want {
		t.Fatalf("file config = %+v, want %+v", got, want)
	}
	args = append(args,
		"-a", "flag.example:8082", "-r=false", "-i", "0", "-f", "flag.db", "-d", "flag-dsn",
		"-k", "flag-key", "-crypto-key", "flag-private.pem", "-audit-file", "flag.jsonl", "-audit-url", "https://flag.example/audit",
	)
	want = Server{
		Address: "flag.example:8082", StoreInterval: 0, StoreFile: "flag.db", DatabaseDSN: "flag-dsn",
		Key: "flag-key", CryptoKey: "flag-private.pem", AuditFile: "flag.jsonl", AuditURL: "https://flag.example/audit",
	}
	if got := parseServerForTest(t, args, nil); got != want {
		t.Fatalf("explicit flags config = %+v, want %+v", got, want)
	}
	env := map[string]string{
		"ADDRESS": "env.example:8083", "RESTORE": "true", "STORE_INTERVAL": "2", "STORE_FILE": "env.db",
		"DATABASE_DSN": "env-dsn", "KEY": "env-key", "CRYPTO_KEY": "env-private.pem",
		"AUDIT_FILE": "env.jsonl", "AUDIT_URL": "https://env.example/audit",
	}
	want = Server{
		Address: "env.example:8083", Restore: true, StoreInterval: 2 * time.Second, StoreFile: "env.db",
		DatabaseDSN: "env-dsn", Key: "env-key", CryptoKey: "env-private.pem", AuditFile: "env.jsonl", AuditURL: "https://env.example/audit",
	}
	if got := parseServerForTest(t, args, env); got != want {
		t.Fatalf("environment config = %+v, want %+v", got, want)
	}
}

func TestServerExplicitDefaultAndEmptyFlagsOverrideFile(t *testing.T) {
	path := writeServerConfig(t, `{
		"address":"file.example:8081", "restore":true, "store_interval":"1s", "store_file":"file.db",
		"database_dsn":"file-dsn", "key":"file-key", "crypto_key":"file.pem", "audit_file":"file.jsonl", "audit_url":"https://example.com/audit"
	}`)
	args := []string{
		"-c", path, "-a=localhost:8080", "-r=false", "-i=300", "-f=", "-d=", "-k=", "-crypto-key=", "-audit-file=", "-audit-url=",
	}
	want := Server{Address: "localhost:8080", StoreInterval: 300 * time.Second}
	if got := parseServerForTest(t, args, map[string]string{"ADDRESS": "", "STORE_FILE": "", "KEY": ""}); got != want {
		t.Errorf("explicit default/empty config = %+v, want %+v", got, want)
	}
}

func TestServerConfigPathAliasesAndEnvironment(t *testing.T) {
	first := writeServerConfig(t, `{"address":"first.example:8081"}`)
	second := writeServerConfig(t, `{"address":"second.example:8082"}`)
	for _, test := range []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{"short", []string{"-c", first}, nil, "first.example:8081"},
		{"long", []string{"-config=" + first}, nil, "first.example:8081"},
		{"last long alias", []string{"-c", first, "-config", second}, nil, "second.example:8082"},
		{"last short alias", []string{"-config", second, "-c", first}, nil, "first.example:8081"},
		{"environment only", nil, map[string]string{"CONFIG": second}, "second.example:8082"},
		{"environment overrides alias", []string{"-c", "missing-flag.json"}, map[string]string{"CONFIG": second}, "second.example:8082"},
		{"empty environment retains alias", []string{"-config", first}, map[string]string{"CONFIG": ""}, "first.example:8081"},
		{"empty final alias disables file", []string{"-config", first, "-c="}, nil, "localhost:8080"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := parseServerForTest(t, test.args, test.env).Address; got != test.want {
				t.Errorf("address = %q, want %q", got, test.want)
			}
		})
	}
}

func TestServerZeroIntervalsAndFalseRestore(t *testing.T) {
	path := writeServerConfig(t, `{"restore":true, "store_interval":"500ms"}`)
	cfg := parseServerForTest(t, []string{"-c", path}, map[string]string{"STORE_INTERVAL": "0", "RESTORE": "false"})
	if cfg.Restore || cfg.StoreInterval != 0 {
		t.Errorf("zero/false environment = %+v", cfg)
	}
	path = writeServerConfig(t, `{"restore":false, "store_interval":"0s"}`)
	cfg = parseServerForTest(t, []string{"-c", path}, nil)
	if cfg.Restore || cfg.StoreInterval != 0 {
		t.Errorf("zero/false JSON = %+v", cfg)
	}
}

func TestServerStoreFileEnvironmentAlias(t *testing.T) {
	for _, env := range []map[string]string{
		{"FILE_STORAGE_PATH": "legacy.db"},
		{"STORE_FILE": "canonical.db"},
		{"FILE_STORAGE_PATH": "legacy.db", "STORE_FILE": "canonical.db"},
	} {
		want := env["STORE_FILE"]
		if want == "" {
			want = env["FILE_STORAGE_PATH"]
		}
		if got := parseServerForTest(t, []string{"-f", "flag.db"}, env).StoreFile; got != want {
			t.Errorf("store_file = %q for %v, want %q", got, env, want)
		}
	}
}

func TestServerInvalidEnvironmentRetainsLowerPriorityValues(t *testing.T) {
	path := writeServerConfig(t, `{"restore":true, "store_interval":"500ms"}`)
	for _, invalid := range []string{"invalid", "1s", "999999999999999999999999999", "9223372036854775807"} {
		env := map[string]string{"STORE_INTERVAL": invalid, "RESTORE": "invalid"}
		var warnings bytes.Buffer
		cfg, err := ParseServer([]string{"-c", path}, func(name string) string { return env[name] }, &warnings)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.StoreInterval != 500*time.Millisecond || !cfg.Restore {
			t.Errorf("invalid env changed file settings: %+v", cfg)
		}
		if !strings.Contains(warnings.String(), "STORE_INTERVAL") || !strings.Contains(warnings.String(), "RESTORE") {
			t.Errorf("missing invalid environment warnings: %s", &warnings)
		}
	}
	// An invalid environment value must preserve an explicit flag as well.
	env := map[string]string{"STORE_INTERVAL": "bad", "RESTORE": "bad"}
	cfg := parseServerForTest(t, []string{"-c", path, "-i=7", "-r=false"}, env)
	if cfg.StoreInterval != 7*time.Second || cfg.Restore {
		t.Errorf("invalid env changed flag settings: %+v", cfg)
	}
}

func TestServerRejectsInvalidFilesEvenWhenOverridden(t *testing.T) {
	for _, data := range []string{
		`{"store_interval":"-1s"}`, `{"store_interval":"invalid"}`, `{"store_interval":1}`, `{"restore":"true"}`,
		`{"unknown":true}`, `{"address":null}`, `{"restore":null}`, `{"store_interval":null}`,
		`null`, `[]`, `{"address":"localhost:8080"} {}`, `{"address":`,
	} {
		path := writeServerConfig(t, data)
		if _, err := ParseServer([]string{"-config", path, "-i=1", "-r=false"}, func(string) string { return "" }, io.Discard); err == nil {
			t.Errorf("invalid file %s was accepted", data)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, test := range []struct {
		args []string
		env  map[string]string
	}{
		{args: []string{"-c", missing}},
		{env: map[string]string{"CONFIG": missing}},
	} {
		if _, err := ParseServer(test.args, func(name string) string { return test.env[name] }, io.Discard); err == nil {
			t.Error("missing configuration file was ignored")
		}
	}
}

func TestServerHelpAndArgumentErrors(t *testing.T) {
	_, err := ParseServer([]string{"-h"}, func(string) string { return "missing.json" }, io.Discard)
	if !errors.Is(err, flag.ErrHelp) {
		t.Errorf("help error = %v, want flag.ErrHelp", err)
	}
	for _, args := range [][]string{
		{"-unknown"}, {"-c"}, {"-r=not-bool"}, {"-i=not-number"}, {"unexpected"}, {"-i=" + strconv.FormatInt(1<<63-1, 10)},
	} {
		if _, err := ParseServer(args, func(string) string { return "" }, nil); err == nil {
			t.Errorf("invalid arguments %v were accepted", args)
		}
	}
}
