package main

import (
	"bytes"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestRenderGenericReceiverAvoidsNameCollisions(t *testing.T) {
	const source = `package fixture
type resetReceiver int
type resetZero int
type resetZeroValue int
type resetValueType int
type resetTarget int
type resetIndex int
type resetpkg int
type Buffer[resetReceiver any] struct {
	Value resetReceiver
	Array [2]int
	Plain struct { Name string }
}
type Secondary[T any] struct {
	Value T
	Plain struct { Count int }
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", source, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	config := &types.Config{Importer: importer.Default()}
	pkg, err := config.Check("example.com/fixture", fset, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := pkg.Scope().Lookup("Buffer").Type().(*types.Named)
	secondary := pkg.Scope().Lookup("Secondary").Type().(*types.Named)
	targets := []*types.Named{target, secondary}
	generated := map[*types.TypeName]bool{target.Obj(): true, secondary.Obj(): true}
	first, err := renderPackage(pkg, targets, generated)
	if err != nil {
		t.Fatal(err)
	}
	second, err := renderPackage(pkg, targets, generated)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("rendering the same package produced different output")
	}
	methods, err := parser.ParseFile(fset, "reset.gen.go", first, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Check(pkg.Path(), fset, []*ast.File{file, methods}, nil); err != nil {
		t.Fatalf("generated generic methods do not type-check: %v\n%s", err, first)
	}
	reflectionHelpers, zeroHelpers := 0, 0
	for _, declaration := range methods.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok && function.Recv == nil {
			if function.Type.TypeParams != nil {
				zeroHelpers++
			} else {
				reflectionHelpers++
			}
		}
	}
	if reflectionHelpers != 1 || zeroHelpers != 1 {
		t.Errorf("reflection/zero helpers = %d/%d, want one shared helper of each kind", reflectionHelpers, zeroHelpers)
	}
}

func TestRenderRejectsInvalidTargets(t *testing.T) {
	for _, source := range []string{
		"package fixture; type Invalid int",
		"package fixture; type Invalid struct { Reset int }",
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "fixture.go", source, 0)
		if err != nil {
			t.Fatal(err)
		}
		pkg, err := (&types.Config{}).Check("example.com/fixture", fset, []*ast.File{file}, nil)
		if err != nil {
			t.Fatal(err)
		}
		target := pkg.Scope().Lookup("Invalid").Type().(*types.Named)
		if output, err := renderPackage(pkg, []*types.Named{target}, nil); err == nil {
			t.Errorf("invalid target produced methods instead of an error: %s", output)
		}
	}
}

func TestRenderSkipsPointerArrayTypeCycles(t *testing.T) {
	const source = `package fixture
type RecursivePointer *RecursivePointer
type MutualPointer *OtherPointer
type OtherPointer *MutualPointer
type RecursiveArray [1]*RecursiveArray
type PointerArray *[1]PointerArray
type State struct {
	Pointer RecursivePointer
	Mutual MutualPointer
	Array RecursiveArray
	PointerToArray PointerArray
	Empty [0]int
	PointerToEmpty *[0]int
	NestedEmpty [2][0]int
	Value int
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	config := &types.Config{}
	pkg, err := config.Check("example.com/fixture", fset, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := pkg.Scope().Lookup("State").Type().(*types.Named)
	output, err := renderPackage(pkg, []*types.Named{target}, nil)
	if err != nil {
		t.Fatal(err)
	}
	methods, err := parser.ParseFile(fset, "reset.gen.go", output, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Check(pkg.Path(), fset, []*ast.File{file, methods}, nil); err != nil {
		t.Fatalf("methods for recursive pointer/array types do not type-check: %v\n%s", err, output)
	}
	ast.Inspect(methods, func(node ast.Node) bool {
		switch statement := node.(type) {
		case *ast.IfStmt:
			if len(statement.Body.List) == 0 {
				t.Error("generated an empty pointer guard")
			}
		case *ast.RangeStmt:
			t.Error("generated an unnecessary loop for a type without reset work")
		}
		return true
	})
}
