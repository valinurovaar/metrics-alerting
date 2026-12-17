package config

import (
	"encoding/json"
	"flag"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDurationUnmarshalJSON(t *testing.T) {
	for _, test := range []struct {
		text string
		want time.Duration
	}{
		{`"1s"`, time.Second},
		{`"500ms"`, 500 * time.Millisecond},
		{`"1m2.5s"`, 62500 * time.Millisecond},
		{`"0s"`, 0},
		{`"-1s"`, -time.Second},
	} {
		t.Run(test.text, func(t *testing.T) {
			var got Duration
			if err := json.Unmarshal([]byte(test.text), &got); err != nil || time.Duration(got) != test.want {
				t.Fatalf("duration = %v, %v; want %v", time.Duration(got), err, test.want)
			}
		})
	}
	for _, text := range []string{`null`, `1`, `true`, `{}`, `[]`, `""`, `"1"`, `"soon"`, `"999999999999h"`, `"1s`} {
		t.Run("invalid "+text, func(t *testing.T) {
			got := Duration(time.Minute)
			if err := json.Unmarshal([]byte(text), &got); err == nil {
				t.Fatal("accepted invalid duration")
			}
			if got != Duration(time.Minute) {
				t.Fatal("invalid input changed duration")
			}
		})
	}
}

func TestLoadJSON(t *testing.T) {
	type options struct {
		Address  string   `json:"address"`
		Restore  bool     `json:"restore"`
		Interval Duration `json:"interval"`
	}
	writeFile := func(t *testing.T, data string) string {
		t.Helper()
		filename := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(filename, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return filename
	}
	t.Run("partial object preserves existing values", func(t *testing.T) {
		got := options{Address: "default:8080", Restore: true, Interval: Duration(time.Second)}
		filename := writeFile(t, `{"address":"file:9090","restore":false}`)
		if err := LoadJSON(filename, &got); err != nil {
			t.Fatal(err)
		}
		if got != (options{Address: "file:9090", Interval: Duration(time.Second)}) {
			t.Fatalf("loaded options = %+v", got)
		}
	})
	t.Run("optional file", func(t *testing.T) {
		got := options{Address: "default"}
		if err := LoadJSON("", &got); err != nil || got.Address != "default" {
			t.Fatalf("optional file = %+v, %v", got, err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		if err := LoadJSON(filepath.Join(t.TempDir(), "absent.json"), &options{}); err == nil {
			t.Fatal("missing file was ignored")
		}
	})
	t.Run("directory", func(t *testing.T) {
		if err := LoadJSON(t.TempDir(), &options{}); err == nil {
			t.Fatal("directory was accepted as file")
		}
	})
	for _, data := range []string{
		``, `null`, `[]`, `"config"`, `42`,
		`{"address":`, `{} {}`, `{} trailing`,
		`{"unknown":true}`, `{"address":null}`, `{"restore":null}`, `{"interval":null}`,
		`{"address":42}`, `{"restore":"true"}`, `{"interval":1}`,
		"{\n// comment\n\"address\":\"local\"\n}",
	} {
		t.Run("invalid "+data, func(t *testing.T) {
			filename := writeFile(t, data)
			if err := LoadJSON(filename, &options{}); err == nil {
				t.Fatal("invalid configuration was accepted")
			} else if !strings.Contains(err.Error(), strconv.Quote(filename)) {
				t.Fatalf("error has no filename: %v", err)
			}
		})
	}
}

func TestConfigPathAliasesAndEnvironment(t *testing.T) {
	for _, test := range []struct {
		args []string
		env  string
		want string
	}{
		{nil, "", ""},
		{[]string{"-c", "short.json"}, "", "short.json"},
		{[]string{"-config=long.json"}, "", "long.json"},
		{[]string{"-c=first.json", "-config=second.json"}, "", "second.json"},
		{[]string{"-config=first.json", "-c=second.json"}, "", "second.json"},
		{[]string{"-c=flag.json"}, "env.json", "env.json"},
		{[]string{"-c="}, "env.json", "env.json"},
	} {
		flags := flag.NewFlagSet("test", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		filename := ConfigPath(flags)
		if err := flags.Parse(test.args); err != nil {
			t.Fatal(err)
		}
		got := SelectedPath(*filename, func(name string) string {
			if name != "CONFIG" {
				t.Fatalf("unexpected environment lookup %s", name)
			}
			return test.env
		})
		if got != test.want {
			t.Errorf("path for %v/%q = %q, want %q", test.args, test.env, got, test.want)
		}
	}
}

func TestVisitedRetainsExplicitZeroValues(t *testing.T) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.Bool("restore", false, "")
	flags.Int("seconds", 0, "")
	flags.String("key", "", "")
	flags.String("address", "", "")
	if err := flags.Parse([]string{"-restore=false", "-seconds=0", "-key="}); err != nil {
		t.Fatal(err)
	}
	got := Visited(flags)
	if len(got) != 3 || !got["restore"] || !got["seconds"] || !got["key"] || got["address"] {
		t.Fatalf("explicit flags = %v", got)
	}
}

func TestSeconds(t *testing.T) {
	for _, value := range []int{0, 1, -1, 300} {
		got, err := Seconds(value)
		if err != nil || got != time.Duration(value)*time.Second {
			t.Errorf("Seconds(%d) = %v, %v", value, got, err)
		}
	}
	if strconv.IntSize < 64 {
		return
	}
	maxSeconds := int64(math.MaxInt64 / int64(time.Second))
	minSeconds := int64(math.MinInt64 / int64(time.Second))
	for _, value := range []int64{maxSeconds, minSeconds} {
		if got, err := Seconds(int(value)); err != nil || got != time.Duration(value)*time.Second {
			t.Errorf("Seconds(%d) = %v, %v", value, got, err)
		}
	}
	for _, value := range []int64{maxSeconds + 1, minSeconds - 1, math.MaxInt64, math.MinInt64} {
		if _, err := Seconds(int(value)); err == nil {
			t.Errorf("Seconds(%d) overflow was accepted", value)
		}
	}
}
