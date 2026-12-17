package main

import (
	"errors"
	"flag"
	"fmt"
	"go/types"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/tools/go/packages"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, output io.Writer) error {
	flags := flag.NewFlagSet("reset", flag.ContinueOnError)
	flags.SetOutput(output)
	root := flags.String("dir", ".", "Root directory of the Go packages to scan")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", flags.Args())
	}
	if err := generate(*root); err != nil {
		return err
	}
	_, err := fmt.Fprintln(output, "Reset generation completed.")
	return err
}

// generate validates every selected package before updating its owned outputs.
func generate(root string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolve root directory: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("inspect root directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("root is not a directory: %s", root)
	}
	config := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles,
		Dir:  root,
	}
	metadata, err := packages.Load(config, "./...")
	if err != nil {
		return fmt.Errorf("list packages: %w", err)
	}
	if err := loadedErrors(metadata); err != nil {
		return err
	}
	var selected []resetPackage
	for _, pkg := range metadata {
		spec, err := inspectPackage(pkg)
		if err != nil {
			return err
		}
		if len(spec.targets) != 0 || spec.owned {
			selected = append(selected, spec)
		}
	}
	if len(selected) == 0 {
		return nil
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].path < selected[j].path })

	// Stubs make new Reset methods visible across packages. Replacing the old
	// output also lets us recover after fields or marked types have been removed.
	config.Overlay = make(map[string][]byte, len(selected))
	for _, spec := range selected {
		config.Overlay[spec.output] = methodStubs(spec)
	}
	config.Mode = packages.LoadSyntax
	typed, err := packages.Load(config, "./...")
	if err != nil {
		return fmt.Errorf("load package types: %w", err)
	}
	if err := loadedErrors(typed); err != nil {
		return err
	}
	byPath := make(map[string]*packages.Package, len(typed))
	for _, pkg := range typed {
		byPath[pkg.PkgPath] = pkg
	}
	generated := make(map[*types.TypeName]bool)
	targets := make(map[string][]*types.Named, len(selected))
	for _, spec := range selected {
		pkg := byPath[spec.path]
		if pkg == nil || pkg.Types == nil {
			return fmt.Errorf("missing type information for package %s", spec.path)
		}
		for _, target := range spec.targets {
			object, ok := pkg.Types.Scope().Lookup(target.name).(*types.TypeName)
			if !ok {
				return fmt.Errorf("missing type information for %s.%s", spec.path, target.name)
			}
			named, ok := object.Type().(*types.Named)
			if !ok {
				return fmt.Errorf("%s.%s is not a defined struct", spec.path, target.name)
			}
			targets[spec.path] = append(targets[spec.path], named)
			generated[object] = true
		}
	}
	outputs := make([]resetOutput, 0, len(selected))
	for _, spec := range selected {
		var source []byte
		if len(spec.targets) != 0 {
			source, err = renderPackage(byPath[spec.path].Types, targets[spec.path], generated)
			if err != nil {
				return fmt.Errorf("render package %s: %w", spec.path, err)
			}
		}
		outputs = append(outputs, resetOutput{path: spec.output, source: source})
	}
	if err := validateGenerated(config, outputs); err != nil {
		return err
	}
	for _, output := range outputs {
		if len(output.source) == 0 {
			if err := os.Remove(output.path); err != nil {
				return fmt.Errorf("remove stale generated file: %w", err)
			}
			continue
		}
		if err := writeGenerated(output.path, output.source); err != nil {
			return err
		}
	}
	return nil
}
