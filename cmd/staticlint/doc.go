// Command staticlint checks Go packages with the project's analysis multichecker.
// It combines 35 standard vet analyzers, all 95 Staticcheck SA analyzers, three
// additional Staticcheck checks, two independent public analyzers, and the local
// noexit rule: 136 registered checks in total.
//
// # Running the checker
//
// Run these commands from the module root, using the project's Go 1.26.4 toolchain:
//
//	go run ./cmd/staticlint ./...
//	go run ./cmd/staticlint ./internal/handler ./internal/audit
//
// Package patterns have the same meaning as in go list. The ./... pattern checks
// the module's packages, including the checker itself. Test files and test-package
// variants are included by default; -test=false excludes them. The usual Go build
// constraints, target platform, module dependencies, and environment apply.
//
// To build and run a reusable executable on Linux or macOS:
//
//	mkdir -p .cache
//	go build -o .cache/staticlint ./cmd/staticlint
//	./.cache/staticlint ./...
//
// To do the same in Windows PowerShell:
//
//	New-Item -ItemType Directory -Force .cache | Out-Null
//	go build -o .cache/staticlint.exe ./cmd/staticlint
//	.\.cache\staticlint.exe ./...
//
// The executable also implements the go vet tool protocol:
//
//	go vet -vettool ./.cache/staticlint ./...
//
// On Windows, use ./.cache/staticlint.exe as the -vettool argument. This lets go vet
// supply compiled-package configuration and arrange the analysis of dependencies.
//
// # Flags and diagnostics
//
// General help lists the registered analyzers and their flags. Analyzer-specific
// help explains a rule, its options, and any restrictions in more detail:
//
//	go run ./cmd/staticlint help
//	go run ./cmd/staticlint help noexit
//	go run ./cmd/staticlint help SA1000
//	go run ./cmd/staticlint -flags
//	go run ./cmd/staticlint -json ./...
//
// The -flags command prints flag metadata as JSON and exits without checking
// packages. The -json option instead runs the analysis and emits structured
// diagnostics. Flags must precede package arguments.
//
// All registered checks are enabled by default. Setting any analyzer flag to true
// selects only the explicitly enabled analyzers, with their prerequisite passes.
// If no analyzer is explicitly enabled, false flags disable individual checks:
//
//	go run ./cmd/staticlint -noexit ./...
//	go run ./cmd/staticlint -SA1000 -bodyclose ./...
//	go run ./cmd/staticlint -QF1006=false ./...
//
// These are multichecker flags; the standalone Staticcheck command's -checks
// option is not a flag of this command. Analyzer names are case-sensitive.
//
// In ordinary text mode, a built executable exits with status 0 when clean, 3
// when analysis produces diagnostics, and 1 for loading or analysis failures;
// invalid flag syntax exits with status 2. Use the built executable when a script
// needs the checker's exact exit status, since go run and go vet are wrappers.
// In -json mode diagnostics alone do not cause a nonzero exit status: consumers
// must inspect the JSON diagnostics and errors, rather than relying solely on the
// status. Text mode is appropriate for a CI gate based on the process exit code.
//
// # How analysis is performed
//
// The command passes its analyzer registry to multichecker.Main. The driver
// validates the analyzer dependency graph, loads and type-checks the selected
// packages through go/packages, runs each analyzer's required passes, and reports
// diagnostics at source positions. Analyzers may use syntax trees, go/types
// information, SSA or Staticcheck's intermediate representation, and facts shared
// between packages. Helper passes are dependencies rather than additional
// independently enabled checks in the catalog below. Analysis reads the source;
// it does not start the metrics server or agent.
//
// Direct tool dependencies are pinned in go.mod and verified by go.sum:
// golang.org/x/tools v0.54.0, honnef.co/go/tools v0.8.2,
// github.com/gostaticanalysis/nilerr v0.1.2, and github.com/timakin/bodyclose
// v0.0.0-20261107224203-8bb60b19bea4. Staticcheck's historical staticcheck.io site
// now documents the honnef.co/go/tools module at https://staticcheck.dev/.
// The complete SA registry is taken from the pinned staticcheck.Analyzers slice,
// so every SA analyzer in that version is included without a handwritten filter.
//
// # Standard analyzers
//
// These analyzers come from golang.org/x/tools/go/analysis/passes and match the
// standard vet check set used with Go 1.26. Names below are command-line names;
// composites and copylocks are exported by packages composite and copylock.
//
//   - appends: finds append calls that do not append any values.
//   - asmdecl: compares assembly declarations and argument layouts with Go declarations.
//   - assign: detects assignments that leave the assigned value unchanged.
//   - atomic: checks common errors in sync/atomic operations.
//   - bools: detects suspicious combinations of boolean expressions.
//   - buildtag: validates go:build and legacy +build constraints and their placement.
//   - cgocall: checks violations of cgo's rules for passing Go pointers to C.
//   - composites: detects unkeyed literals of externally defined struct types.
//   - copylocks: detects copying values containing locks, including by arguments or results.
//   - defers: catches expressions such as time.Since evaluated before a deferred call.
//   - directive: validates recognized toolchain directives, including go:debug.
//   - errorsas: checks whether the target passed to errors.As has a valid pointer type.
//   - framepointer: detects assembly that overwrites an unsaved frame pointer.
//   - hostport: finds dial addresses formatted in a way that breaks IPv6 hosts.
//   - httpresponse: detects use of an HTTP response before its error is handled.
//   - ifaceassert: finds interface assertions that cannot succeed because methods conflict.
//   - loopclosure: detects unsafe captures of iteration variables for affected Go versions.
//   - lostcancel: finds context cancellation functions that are not called on all paths.
//   - nilfunc: detects pointless comparisons of declared functions with nil.
//   - printf: checks formatting verbs, argument types, and printf-like wrappers.
//   - shift: detects shifts at or beyond an integer value's bit width.
//   - sigchanyzer: checks that channels supplied to signal.Notify are buffered.
//   - slog: validates keys and argument structure in log/slog calls.
//   - stdmethods: checks signatures of methods named after standard interface methods.
//   - stdversion: reports standard-library APIs newer than a file's declared Go version.
//   - stringintconv: detects integer-to-string conversions likely intended as decimal formatting.
//   - structtag: validates struct-tag syntax and suspicious field-tag combinations.
//   - testinggoroutine: finds test-fatal or skip operations called from another goroutine.
//   - tests: validates test, benchmark, fuzz-test, and example names and signatures.
//   - timeformat: detects likely month/day swaps in time formatting layouts.
//   - unmarshal: checks that decode and unmarshal destinations can receive decoded data.
//   - unreachable: reports statements that cannot be executed.
//   - unsafeptr: detects invalid uintptr-to-unsafe.Pointer conversion patterns.
//   - unusedresult: finds ignored results of selected side-effect-free functions.
//   - waitgroup: checks sync.WaitGroup usage, including Add calls inside new goroutines.
//
// # Staticcheck safety analyzers (SA)
//
// The following is the complete SA catalog in honnef.co/go/tools v0.8.2. Some
// checks depend on the target Go version or platform and therefore legitimately
// produce no diagnostic for code targeting a version that has fixed the issue.
// Full explanations and examples are available through help SAxxxx and
// https://staticcheck.dev/docs/checks/.
//
//   - SA1000: validates constant regular-expression patterns.
//   - SA1001: validates constant text and HTML templates.
//   - SA1002: detects invalid layouts supplied to time.Parse.
//   - SA1003: rejects unsupported argument types used with encoding/binary.
//   - SA1004: detects very small untyped sleep durations that may lack a time unit.
//   - SA1005: finds exec.Command program names that mistakenly include arguments.
//   - SA1006: detects dynamic printf format strings used without formatting arguments.
//   - SA1007: validates constant URLs passed to net/url parsing functions.
//   - SA1008: finds noncanonical keys used directly in an http.Header map.
//   - SA1010: detects FindAll calls with a zero result limit.
//   - SA1011: finds invalid UTF-8 input to string operations requiring valid UTF-8.
//   - SA1012: detects nil context.Context arguments.
//   - SA1013: detects the offset and whence arguments being swapped in Seek.
//   - SA1014: finds nonpointer destinations passed to unmarshal or decode operations.
//   - SA1015: detects time.Tick resource leaks when targeting affected Go versions.
//   - SA1016: reports attempts to subscribe to signals that cannot be intercepted.
//   - SA1017: detects unbuffered channels passed to signal.Notify.
//   - SA1018: detects strings.Replace calls whose zero count makes them ineffective.
//   - SA1019: reports references to deprecated declarations.
//   - SA1020: validates host-and-port constants used by network listener functions.
//   - SA1021: recommends semantic IP-address comparison instead of comparing IP bytes.
//   - SA1023: detects Writer implementations that modify the caller's input buffer.
//   - SA1024: finds duplicate characters in string cutsets.
//   - SA1025: detects unsafe uses of Timer.Reset's return value on affected Go versions.
//   - SA1026: finds attempts to marshal unsupported channel or function values.
//   - SA1027: detects unaligned 64-bit atomic operations on platforms requiring alignment.
//   - SA1028: detects nonslice values supplied to sort.Slice.
//   - SA1029: detects inappropriate context.WithValue keys.
//   - SA1030: validates arguments supplied to strconv functions.
//   - SA1031: detects overlapping source and destination buffers in encoding operations.
//   - SA1032: detects reversed target and error arguments in errors.Is.
//   - SA2000: detects WaitGroup.Add calls made too late inside their goroutines.
//   - SA2001: finds empty critical sections with no protected operation.
//   - SA2002: detects test-aborting or test-skipping calls in a non-test goroutine.
//   - SA2003: detects deferred Lock calls that likely should have been Unlock calls.
//   - SA3000: detects TestMain control flow that can conceal test failures.
//   - SA3001: detects assignments to the testing framework's benchmark iteration count.
//   - SA4000: finds suspicious binary expressions with identical operands.
//   - SA4001: detects mistaken assumptions that dereferencing and taking an address copies data.
//   - SA4003: finds impossible unsigned comparisons with negative values.
//   - SA4004: finds loops that always stop during their first iteration.
//   - SA4005: detects writes to struct fields whose updated value cannot be observed.
//   - SA4006: finds assigned values overwritten before they are read.
//   - SA4008: detects loop conditions whose controlling variable is never changed.
//   - SA4009: finds function arguments overwritten before their first use.
//   - SA4010: finds append results that are never used.
//   - SA4011: detects break statements that do not affect surrounding control flow.
//   - SA4012: detects comparisons with NaN that cannot behave as intended.
//   - SA4013: finds redundant double boolean negation.
//   - SA4014: finds repeated conditions in the same if/else chain.
//   - SA4015: detects ineffective floating-point rounding of converted integers.
//   - SA4016: finds bitwise operations that leave their input unchanged.
//   - SA4017: detects ignored results of functions with no side effects.
//   - SA4018: detects assignments of variables to themselves.
//   - SA4019: detects repeated identical build constraints.
//   - SA4020: finds type-switch cases made unreachable by earlier cases.
//   - SA4021: detects append calls with no appended values.
//   - SA4022: finds comparisons of a variable's address with nil.
//   - SA4023: detects impossible comparisons between interface values and untyped nil.
//   - SA4024: finds checks for values a builtin function cannot return.
//   - SA4025: detects constant integer divisions that unexpectedly evaluate to zero.
//   - SA4026: detects attempts to represent floating-point negative zero as a Go constant.
//   - SA4027: finds mutations of the detached values returned by URL.Query.
//   - SA4028: detects remainder calculations with divisor one, which always produce zero.
//   - SA4029: detects sorting calls whose result cannot affect the intended slice.
//   - SA4030: finds ineffective random-number generation.
//   - SA4031: detects nil checks on values that are known to be nonnil.
//   - SA4032: finds unsupported runtime.GOOS or runtime.GOARCH constant comparisons.
//   - SA5000: detects writes to nil maps.
//   - SA5001: detects deferred resource closes placed before an error check.
//   - SA5002: detects empty infinite loops that spin without useful work.
//   - SA5003: finds deferred calls that cannot run because their function never returns.
//   - SA5004: detects busy loops formed by selects with empty default branches.
//   - SA5005: detects finalizers that retain the objects they are meant to finalize.
//   - SA5007: detects unconditional infinite recursion.
//   - SA5008: validates struct field tags and their use by relevant encoders.
//   - SA5009: validates printf-style calls and their formatting arguments.
//   - SA5010: detects type assertions that can never succeed.
//   - SA5012: detects odd-length slices passed to operations that require pairs.
//   - SA6000: finds repeated regexp compilation inside loops.
//   - SA6001: detects avoidable allocations when byte slices are used for map lookup.
//   - SA6002: detects allocations caused by storing nonpointer values in sync.Pool.
//   - SA6003: finds unnecessary string-to-rune-slice conversions before iteration.
//   - SA6005: detects inefficient case-insensitive comparison through case conversion.
//   - SA6006: finds byte slices unnecessarily converted to strings for io.WriteString.
//   - SA9001: finds deferred calls in range loops whose timing may be unexpected.
//   - SA9002: detects file modes written in misleading nonoctal notation.
//   - SA9003: finds empty if or else bodies that may indicate an omitted operation.
//   - SA9004: detects constant groups where only the first constant has the intended type.
//   - SA9005: finds attempts to marshal structs with no serializable exported fields.
//   - SA9006: detects dubious shifts of fixed-width integer values.
//   - SA9007: detects deletion of directories that should be preserved.
//   - SA9008: finds type-assertion else branches that likely use the wrong value.
//   - SA9009: detects compiler directives whose placement makes them ineffective.
//   - SA9010: detects deferred calls that fail to invoke a returned cleanup function.
//
// # Additional Staticcheck classes
//
// These checks intentionally represent each of the S, ST, and QF categories:
//
//   - S1000 (simple): replaces a single-case select with a channel send or receive,
//     and suitable repeated receives with a range loop.
//   - ST1005 (stylecheck): checks that error strings use composable capitalization
//     and punctuation rather than sentence-style formatting.
//   - QF1006 (quickfix): suggests moving an initial if/break condition into the
//     surrounding for loop's condition.
//
// # Independent public analyzers
//
//   - bodyclose, from github.com/timakin/bodyclose/passes/bodyclose: checks that
//     HTTP response bodies are closed after successful requests so connections
//     and resources can be released. It is an SSA-based analysis.
//   - nilerr, from github.com/gostaticanalysis/nilerr: detects a nil error result
//     in a branch where an error was known to be nonnil, and returns of an error
//     in branches where that error was known to be nil.
//
// # Local noexit analyzer
//
// The noexit analyzer rejects a direct os.Exit call in a top-level func main of
// package main. It inspects calls in main's statements, conditional blocks, and
// loops; defer os.Exit and go os.Exit are included. A go/types lookup identifies
// the actual os.Exit function, so renamed imports, dot imports, and parentheses
// are handled without reporting a shadowed os identifier or an unrelated Exit.
//
// This is a lexical rule rather than call-graph analysis. Other functions,
// methods, function-literal bodies (including immediately invoked literals),
// function variables referring to os.Exit, and indirect exits through logging
// helpers are outside its scope. Go-generated test harnesses are excluded; their
// os.Exit calls belong to the testing toolchain rather than application code.
// Developer-written main functions remain checked when test analysis is enabled.
// A direct call can be moved into a dedicated termination helper when required.
// The analyzer is tested with analysistest fixtures containing both permitted
// and forbidden code.
// Its package documentation is available with:
//
//	go doc ./cmd/staticlint/noexit
//
// # Testing and coverage
//
// Run the tests, then inspect total statement coverage, from the module root:
//
//	go test ./... -coverprofile coverage.out
//	go tool cover -func coverage.out
//
// The final total line is the statement-weighted project coverage; it is not the
// arithmetic mean of package percentages. The sprint target is at least 55%.
// Analyzer fixtures under testdata are checked by analysistest rather than run as
// application packages by the ./... pattern.
package main
