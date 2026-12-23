//go:build !generator

package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"strings"
	"testing"
	"time"

	interrupt_test "github.com/ncruces/wasm2go/testdata/interrupt"
)

func Test_interrupt(t *testing.T) {
	mustInterrupt := func(fn func()) {
		t.Helper()
		var got any
		func() {
			defer func() { got = recover() }()
			fn()
		}()
		if got != interrupt_test.TrapInterrupted {
			t.Fatalf("got panic %#v, want %q", got, interrupt_test.TrapInterrupted)
		}
	}

	// Normal execution, clean disarm, and pooling reuse across contexts.
	m := interrupt_test.New()
	mem := *m.Xmemory().Slice()
	for i := range 10 {
		mem[i] = byte(i + 1)
	}
	stop := m.InterruptOn(context.Background())
	if got := m.Xsum_loop(10); got != 55 {
		t.Errorf("sum_loop(10) = %d, want 55", got)
	}
	if !stop() {
		t.Error("stop() = false for Background")
	}

	ctx, cancel := context.WithCancel(context.Background())
	stop = m.InterruptOn(ctx)
	if got := m.Xmem_loop(5); got != 40 {
		t.Errorf("mem_loop(5) = %d, want 40", got)
	}
	if got := m.Xrecurse(5); got != 5 {
		t.Errorf("recurse(5) = %d, want 5", got)
	}
	if got := m.Xindirect(5); got != 5 {
		t.Errorf("indirect(5) = %d, want 5", got)
	}
	if got := m.Xtail_call(5); got != 0 {
		t.Errorf("tail_call(5) = %d, want 0", got)
	}
	if got := m.Xtail_call_indirect(5); got != 0 {
		t.Errorf("tail_call_indirect(5) = %d, want 0", got)
	}
	if !stop() {
		t.Error("stop() = false for active ctx")
	}
	cancel()

	// Canceling after stop() must not fault m; zero-value Module also works.
	stop = m.InterruptOn(context.Background())
	if got := m.Xsum_loop(4); got != 10 || !stop() {
		t.Errorf("reuse failed: got %d", got)
	}
	var zm interrupt_test.Module
	if stop := zm.InterruptOn(context.Background()); zm.Xsum_loop(4) != 10 || !stop() {
		t.Error("zero-value Module failed")
	}

	// Already-canceled context faults synchronously on all loop/call entry points,
	// stays faulted, and leaves leaf functions untouched.
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	for _, call := range []func(*interrupt_test.Module){
		func(m *interrupt_test.Module) { m.Xspin() },
		func(m *interrupt_test.Module) { m.Xsum_loop(10) },
		func(m *interrupt_test.Module) { m.Xmem_loop(5) },
		func(m *interrupt_test.Module) { m.Xrecurse(5) },
		func(m *interrupt_test.Module) { m.Xindirect(5) },
		func(m *interrupt_test.Module) { m.Xtail_call(5) },
		func(m *interrupt_test.Module) { m.Xtail_call_indirect(5) },
	} {
		m := interrupt_test.New()
		if stop := m.InterruptOn(canceled); stop() {
			t.Fatal("stop() = true for canceled ctx")
		}
		mustInterrupt(func() { call(m) })
		if stop := m.InterruptOn(context.Background()); stop() {
			t.Fatal("stop() = true on faulted module")
		}
		mustInterrupt(func() { call(m) })
		if m.Xleaf(41) != 42 || m.Xdead_loop(42) != 42 || m.Xdead_call(42) != 42 {
			t.Error("leaf/dead functions unexpectedly affected")
		}
	}

	// Async cancellation and deadline on tight loop.
	m = interrupt_test.New()
	ctx, cancel = context.WithCancel(context.Background())
	stop = m.InterruptOn(ctx)
	time.AfterFunc(5*time.Millisecond, cancel)
	mustInterrupt(func() { m.Xspin() })
	if stop() {
		t.Error("stop() = true after async cancel")
	}

	m = interrupt_test.New()
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	stop = m.InterruptOn(ctx)
	mustInterrupt(func() { m.Xspin() })
	if stop() {
		t.Error("stop() = true after timeout")
	}
}

func Test_interrupt_codegen(t *testing.T) {
	conf := types.Config{Importer: importer.Default()}
	translateFile := func(path string, fn func()) (*ast.File, string) {
		t.Helper()
		prevInt, prevNoopt, prevUnsafe, prevDwarf, prevOut := *interrupt, *noopt, *unsafe, *dwarfline, *output
		defer func() {
			*interrupt, *noopt, *unsafe, *dwarfline, *output = prevInt, prevNoopt, prevUnsafe, prevDwarf, prevOut
		}()
		fn()
		in, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		var out bytes.Buffer
		if err := translate(in, &out); err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "out.go", out.Bytes(), 0)
		if err != nil {
			t.Fatalf("%s: invalid Go: %v", path, err)
		}
		if _, err := conf.Check(f.Name.Name, fset, []*ast.File{f}, nil); err != nil {
			t.Fatalf("%s: type check failed: %v", path, err)
		}
		return f, out.String()
	}

	f, src := translateFile("testdata/interrupt/interrupt.wasm", func() { *interrupt, *noopt = true, false })
	funcs := map[string]*ast.FuncDecl{}
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			funcs[fn.Name.Name] = fn
		}
	}
	target := func(name string) *ast.FuncDecl {
		fn := funcs[name]
		if fn.Recv != nil {
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok {
						fn = funcs[id.Name]
						return false
					}
				}
				return true
			})
		}
		return fn
	}
	hasCheck := func(fn *ast.FuncDecl) bool {
		var found bool
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "interrupt" {
				found = true
			}
			return !found
		})
		return found
	}
	for _, name := range []string{"Xleaf", "fn1", "Xdead_loop", "Xdead_call"} {
		if hasCheck(target(name)) {
			t.Errorf("%s unexpectedly has interrupt check", name)
		}
	}
	if len(funcs["fn1"].Type.Params.List) != 1 {
		t.Error("pure helper fn1 kept module parameter")
	}
	for _, name := range []string{"Xspin", "Xsum_loop", "Xmem_loop", "Xrecurse", "Xindirect", "Xtail_call", "Xtail_call_indirect"} {
		if !hasCheck(target(name)) {
			t.Errorf("%s missing interrupt check", name)
		}
	}

	// Non-wait modules omit done; atomic.wait modules include done and close(m.done).
	if strings.Contains(src, "m.done") {
		t.Error("non-wait module emitted m.done")
	}
	if _, src := translateFile("testdata/regression/shared_export/shared_export.wasm", func() { *interrupt, *unsafe = true, true }); !strings.Contains(src, "close(m.done)") || !strings.Contains(src, "m.waiters, m.done)") {
		t.Error("shared_export with -interrupt missing m.done wiring")
	}
	// Compatible with -noopt and -dwarfline, and absent when disabled.
	translateFile("testdata/interrupt/interrupt.wasm", func() { *interrupt, *noopt = true, true })
	translateFile("testdata/dwarfline/dwarfline.wasm", func() { *interrupt, *dwarfline, *output = true, true, "dwarfline.go" })
	if _, src := translateFile("testdata/interrupt/interrupt.wasm", func() { *interrupt = false }); strings.Contains(src, "InterruptOn") || strings.Contains(src, "TrapInterrupted") || strings.Contains(src, `"context"`) {
		t.Error("interrupt code emitted when disabled")
	}
}
