package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGenerateValidatesFinalOutputsBeforeMutating(t *testing.T) {
	root := newResetModule(t)
	for _, name := range []string{"a_existing", "b_stale", "z_invalid"} {
		writeResetFile(t, root, filepath.Join(name, "state.go"), "package state\n// generate:reset\ntype State struct { Old int }\n")
	}
	if err := generate(root); err != nil {
		t.Fatal(err)
	}
	type previousOutput struct {
		data    []byte
		modTime time.Time
	}
	previous := make(map[string]previousOutput)
	for _, name := range []string{"a_existing", "b_stale", "z_invalid"} {
		path := filepath.Join(root, name, "reset.gen.go")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		previous[path] = previousOutput{data: data, modTime: info.ModTime()}
	}

	// All of these packages type-check with the temporary Reset method stubs.
	// Final rendering would update, delete, and create earlier sorted outputs,
	// then fail in z_invalid because its clear function shadows the builtin.
	writeResetFile(t, root, "a_existing/state.go", "package state\n// generate:reset\ntype State struct { New string }\n")
	writeResetFile(t, root, "b_stale/state.go", "package state\ntype State struct { Old int }\n")
	writeResetFile(t, root, "c_new/state.go", "package state\n// generate:reset\ntype State struct { Value int }\n")
	writeResetFile(t, root, "z_invalid/state.go", "package state\nfunc clear() {}\n// generate:reset\ntype State struct { Values map[string]int }\n")
	var output bytes.Buffer
	err := run([]string{"-dir", root}, &output)
	if err == nil {
		t.Fatal("generation accepted an invalid final Reset method")
	}
	if !strings.Contains(err.Error(), "validate generated files") {
		t.Fatalf("generation failed before final validation: %v", err)
	}
	if output.Len() != 0 {
		t.Errorf("failed generation reported success: %q", output.String())
	}
	for path, before := range previous {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("previous output was removed: %s: %v", path, err)
			continue
		}
		if !bytes.Equal(data, before.data) {
			t.Errorf("previous output was changed: %s", path)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Error(err)
			continue
		}
		if !info.ModTime().Equal(before.modTime) {
			t.Errorf("previous output was rewritten: %s", path)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "c_new", "reset.gen.go")); !os.IsNotExist(err) {
		t.Errorf("failed validation created a new output file: %v", err)
	}
}

func TestGenerateValidatesPackageRemoval(t *testing.T) {
	for _, referenced := range []bool{false, true} {
		name := "unreferenced"
		if referenced {
			name = "referenced"
		}
		t.Run(name, func(t *testing.T) {
			root := newResetModule(t)
			const obsolete = generatedHeader + "\n\npackage obsolete\n"
			writeResetFile(t, root, "obsolete/reset.gen.go", obsolete)
			source := "package fixture\n"
			if referenced {
				source += "import _ \"resetfixture/obsolete\"\n"
			}
			source += "// generate:reset\ntype State struct { Value int }\n"
			writeResetFile(t, root, "state.go", source)
			err := generate(root)
			if referenced {
				if err == nil {
					t.Fatal("generation accepted removal of an imported package's last Go file")
				}
				if !strings.Contains(err.Error(), "validate generated files") {
					t.Fatalf("generation failed before final validation: %v", err)
				}
				data, err := os.ReadFile(filepath.Join(root, "obsolete", "reset.gen.go"))
				if err != nil || string(data) != obsolete {
					t.Errorf("failed validation changed obsolete output: %q, %v", data, err)
				}
				if _, err := os.Stat(filepath.Join(root, "reset.gen.go")); !os.IsNotExist(err) {
					t.Errorf("failed validation created new output: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(root, "obsolete", "reset.gen.go")); !os.IsNotExist(err) {
				t.Errorf("unreferenced obsolete output was not removed: %v", err)
			}
		})
	}
}
