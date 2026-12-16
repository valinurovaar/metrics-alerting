// Command reset generates reusable Reset methods for annotated struct types.
// Run it from the module root, using the project's Go toolchain:
//
//	go run ./cmd/reset
//	go run ./cmd/reset -dir /path/to/module
//	go doc ./cmd/reset
//
// The -dir option selects the root directory to scan; its default is the current
// directory. Package loading follows the Go ./... pattern below that directory,
// with the active platform and build constraints. Test files, vendor, testdata,
// hidden directories, and nested modules are outside that package pattern.
//
// # Marking types
//
// Place a generate:reset comment in a struct declaration's documentation:
//
//	// generate:reset
//	type Batch struct {
//		Count int
//		Names []string
//		Tags  map[string]string
//		Child *Batch
//	}
//
// A marker on an individual type in a grouped declaration selects that type;
// a marker above the whole type group selects every type in that group. Each
// selected type must be a defined struct rather than an alias. The generator
// reports conflicts with an existing user-written Reset method or an output
// file it does not own, instead of overwriting those declarations.
//
// # Generated files and reset rules
//
// All selected types in one package share a reset.gen.go file in that package's
// directory. Generated files have the standard Code generated header and are
// formatted with go/format. Run the command again after changing fields or type
// annotations; generator-owned output is rebuilt from the current declarations.
// Repeating generation without source changes produces identical output.
// Generated methods have pointer receivers and return immediately on nil.
// Before writing or deleting any output, the generator type-checks all final
// files together. Rendering or validation errors preserve the previous outputs.
//
// Basic fields receive their zero values: numbers become zero, strings become
// empty strings, and booleans become false. Slices are resliced to length zero,
// preserving nil slices, capacity, and their backing arrays. Maps are cleared
// in place, preserving their identity and nil state. Slice elements outside the
// new length are not overwritten, and map values are not reset before removal.
//
// Non-nil pointers retain their addresses and recursively reset the values they
// point to; nil pointers stay nil. This also applies to pointers to slices,
// maps, arrays, and other pointers. A nested struct with a zero-argument,
// no-result Reset method delegates to that method. This includes other types
// selected for generation, even in another package. Nested structs without a
// matching Reset method receive their zero value through a type-inferred generic
// helper, so imported unexported element types need not be named. Arrays reset
// each element according to the same rules; blank fields are skipped. Channels, functions,
// and interfaces are set to nil.
//
// The generator uses syntax trees to find markers and Go type information to
// distinguish named slices, maps, pointers, and structs. Concrete field types
// use ordinary typed assignments and method calls, without reflection or a type
// assertion on a concrete pointer. Fields declared with a type parameter use a
// private generated reflection helper: it applies the same reset rules to the
// instantiated field kind, preserving pointer addresses and slice/map storage.
// Reflection is generated only when a type-parameter field needs that helper.
//
// Recursive type chains made only of pointers and arrays, with no resettable
// leaf value, need no assignments and are left unchanged. This is different
// from tracking cycles between live objects: Reset follows non-nil child
// pointers and invokes user-written methods synchronously, without detecting
// cycles through child Reset calls. Callers must also provide any synchronization
// needed when the same object is accessed by other goroutines.
package main
