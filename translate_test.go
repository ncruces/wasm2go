package main

import (
	"bytes"
	"encoding/binary"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

//go:generate go test -tags generator -run translate -args -unsafe
//go:generate go test -tags generator -run translate

func Test_translate(t *testing.T) {
	tests := []string{
		"fib", "loops", "memory", "primes", "recursion", "stack", "table", "trig",
		"regression/bulk_grow",
		"regression/data_merge_imported",
		"regression/data_merge_owned",
		"regression/float_const",
		"regression/loop_flush",
		"regression/oob_trap",
		"regression/ref_func",
		"regression/select_effect",
		"regression/store_grow",
		"regression/tee_self_loop",
	}
	if *unsafe {
		// Shared memory requires unsafe.
		tests = append(tests, "regression/shared_export")
	}
	for _, name := range tests {
		t.Run(name, func(t *testing.T) {
			path := "testdata/" + name + "/" + filepath.Base(name)

			in, err := os.Open(path + ".wasm")
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()

			var out bytes.Buffer
			err = translate(in, &out)
			if err != nil {
				t.Fatal(err)
			}

			err = os.WriteFile(path+".go", out.Bytes(), 0644)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Translates modules together with their provided-imports files.
func Test_translate_provided(t *testing.T) {
	for _, name := range []string{"provided_helper", "name_collision"} {
		t.Run(name, func(t *testing.T) {
			dir := "testdata/regression/" + name
			path := dir + "/" + name
			provided = stringFlags{dir + "/provided.go"}
			t.Cleanup(func() { provided = nil })

			in, err := os.Open(path + ".wasm")
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()

			var out bytes.Buffer
			if err := translate(in, &out); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path+".go", out.Bytes(), 0644); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func Test_memory64_tempShadow(t *testing.T) {
	sec := func(id byte, payload []byte) []byte {
		b := append([]byte{id}, binary.AppendUvarint(nil, uint64(len(payload)))...)
		return append(b, payload...)
	}

	// Function (param i64 i32) (result i32) with 65 selects (p0..p64) before i32.load.
	body := []byte{0x00}
	for range 65 {
		body = append(body, 0x41, 0x01, 0x41, 0x02, 0x20, 0x01, 0x1b, 0x21, 0x01)
	}
	body = append(body, 0x20, 0x00, 0x28, 0x00, 0x00, 0x20, 0x01, 0x6a, 0x0b)
	codeSec := append([]byte{0x01}, binary.AppendUvarint(nil, uint64(len(body)))...)
	codeSec = append(codeSec, body...)

	wasm := []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
	wasm = append(wasm, sec(1, []byte{0x01, 0x60, 0x02, 0x7e, 0x7f, 0x01, 0x7f})...)
	wasm = append(wasm, sec(3, []byte{0x01, 0x00})...)
	wasm = append(wasm, sec(5, []byte{0x01, 0x04, 0x01})...)
	wasm = append(wasm, sec(7, []byte{0x01, 0x01, 'f', 0x00, 0x00})...)
	wasm = append(wasm, sec(10, codeSec)...)

	var out bytes.Buffer
	if err := translate(bytes.NewReader(wasm), &out); err != nil {
		t.Fatal(err)
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "mem64.go", out.Bytes(), 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg := types.Config{Importer: importer.Default()}
	if _, err := cfg.Check("wasm2go", fset, []*ast.File{file}, nil); err != nil {
		t.Fatalf("generated code does not typecheck: %v", err)
	}
}

func Test_translateSpecTest(t *testing.T) {
	name := *pkg
	nans := *nanbox
	*pkg = "wasm2go"
	t.Cleanup(func() {
		*pkg = name
		*nanbox = nans
	})

	slices.Sort(skipModules)
	slices.Sort(nanboxModules)
	slices.Sort(specHostModules)

	filepath.WalkDir("internal/spectest/", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if !*unsafe && strings.HasSuffix(path, "/threads") {
				return filepath.SkipDir
			}
			if strings.HasSuffix(path, "skip") {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(path); ext == ".wasm" {
			moduleID := strings.TrimPrefix(filepath.Dir(path), "internal/spectest/")
			_, found := slices.BinarySearch(nanboxModules, moduleID)
			*nanbox = nans || found

			in, err := os.Open(path)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}
			defer in.Close()

			var out bytes.Buffer
			err = translate(in, &out)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}

			err = os.WriteFile(strings.TrimRight(path, ext)+".go", out.Bytes(), 0644)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}

			err = generateSpecTest(path)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}
		}
		return nil
	})
}

func generateSpecTest(path string) error {
	testDir := filepath.Dir(path)
	suiteDir := filepath.Dir(testDir)
	suiteName := filepath.Base(suiteDir)
	testFile := filepath.Join(testDir, "gen_test.go")
	wasmFile := filepath.Base(path)

	moduleID := strings.TrimPrefix(testDir, "internal/spectest/")

	if _, found := slices.BinarySearch(skipModules, moduleID); found {
		return nil
	}

	type specFileInfo struct {
		Version    string
		JSONFile   string
		WasmFile   string
		HostModule string
	}

	info := specFileInfo{
		Version:  getVersion(),
		JSONFile: filepath.ToSlash(filepath.Join("..", suiteName+".json")),
		WasmFile: wasmFile,
	}

	if _, found := slices.BinarySearch(specHostModules, moduleID); found {
		info.HostModule = `spectest.Host{T: t}`
	}

	tmpl, err := template.New("spectest").Parse(specTestTemplate)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, info); err != nil {
		return err
	}

	src, err := format.Source(buf.Bytes())
	if err != nil {
		return err
	}

	return os.WriteFile(testFile, src, 0644)
}

const specTestTemplate = `// Code generated by wasm2go {{.Version}}. DO NOT EDIT.

package wasm2go

import (
	"testing"

	"github.com/ncruces/wasm2go/internal/spectest"
)

func Test(t *testing.T) {
	spectest.TestModule(t, func() any {
		return New({{.HostModule}})
	}, "{{.JSONFile}}", "{{.WasmFile}}")
}
`

// These modules are translated, but are not tested
// (despite having testable assertions).
// Most need custom linking code for tests to run,
// which is manually implemented for few of them.
var skipModules = []string{
	// data.drop not supported
	"bulk-memory/bulk/bulk.5",

	// tables do not enforce maximum size
	"elem/elem.22",
	"elem/elem.23",
	"elem/elem.24",
	"elem/elem.26",
	"elem/elem.27",
	"elem/elem.28",
	"elem/elem.29",

	// these need custom linking
	"elem/elem.59",
	"elem/elem.60",
	"elem/elem.61",
	"elem/elem.66",
	"elem/elem.68",
	"linking/linking.1",
	"linking/linking.10",
	"linking/linking.11",
	"linking/linking.12",
	"linking/linking.13",
	"linking/linking.14",
	"linking/linking.16",
	"linking/linking.17",
	"linking/linking.18",
	"linking/linking.20",
	"linking/linking.21",
	"linking/linking.22",
	"linking/linking.23",
	"linking/linking.24",
	"linking/linking.26",
	"linking/linking.27",
	"linking/linking.28",
	"linking/linking.3",
	"linking/linking.30",
	"linking/linking.31",
	"linking/linking.32",
	"linking/linking.33",
	"linking/linking.34",
	"linking/linking.35",
	"linking/linking.36",
	"linking/linking.37",
	"linking/linking.38",
	"linking/linking.39",
	"linking/linking.4",
	"linking/linking.6",
	"linking/linking.7",
	"linking/linking.8",
	"memory_grow/memory_grow.6",
	"memory_grow/memory_grow.7",
	"ref_func/ref_func.1",
	"table/table.8",
	"table_grow/table_grow.6",
	"table_grow/table_grow.7",
	"threads/notify.0",
	"threads/wait.0",

	"bulk-memory/table_copy/table_copy.1",
	"bulk-memory/table_copy/table_copy.2",
	"bulk-memory/table_copy/table_copy.3",
	"bulk-memory/table_copy/table_copy.4",
	"bulk-memory/table_copy/table_copy.5",
	"bulk-memory/table_copy/table_copy.6",
	"bulk-memory/table_copy/table_copy.7",
	"bulk-memory/table_copy/table_copy.8",
	"bulk-memory/table_copy/table_copy.9",
	"bulk-memory/table_copy/table_copy.10",
	"bulk-memory/table_copy/table_copy.11",
	"bulk-memory/table_copy/table_copy.12",
	"bulk-memory/table_copy/table_copy.13",
	"bulk-memory/table_copy/table_copy.14",
	"bulk-memory/table_copy/table_copy.15",
	"bulk-memory/table_copy/table_copy.16",
	"bulk-memory/table_copy/table_copy.17",
	"bulk-memory/table_copy/table_copy.18",
	"bulk-memory/table_init/table_init.1",
	"bulk-memory/table_init/table_init.2",
	"bulk-memory/table_init/table_init.3",
	"bulk-memory/table_init/table_init.4",
	"bulk-memory/table_init/table_init.5",
	"bulk-memory/table_init/table_init.6",

	"memory64/table_copy64/table_copy64.1",
	"memory64/table_copy64/table_copy64.2",
	"memory64/table_copy64/table_copy64.3",
	"memory64/table_copy64/table_copy64.4",
	"memory64/table_copy64/table_copy64.5",
	"memory64/table_copy64/table_copy64.6",
	"memory64/table_copy64/table_copy64.7",
	"memory64/table_copy64/table_copy64.8",
	"memory64/table_copy64/table_copy64.9",
	"memory64/table_copy64/table_copy64.10",
	"memory64/table_copy64/table_copy64.11",
	"memory64/table_copy64/table_copy64.12",
	"memory64/table_copy64/table_copy64.13",
	"memory64/table_copy64/table_copy64.14",
	"memory64/table_copy64/table_copy64.15",
	"memory64/table_copy64/table_copy64.16",
	"memory64/table_copy64/table_copy64.17",
	"memory64/table_copy64/table_copy64.18",
	"memory64/table_init64/table_init64.1",
	"memory64/table_init64/table_init64.2",
	"memory64/table_init64/table_init64.3",
	"memory64/table_init64/table_init64.4",
	"memory64/table_init64/table_init64.5",
	"memory64/table_init64/table_init64.6",
	"memory64/table_init64/table_init64.7",
	"memory64/table_init64/table_init64.8",
	"memory64/table_init64/table_init64.9",
}

// These modules need the spectest host module.
var specHostModules = []string{
	"data/data.2",
	"data/data.4",
	"data/data.5",
	"data/data.6",
	"data/data.7",
	"data/data.8",
	"data/data.12",
	"data/data.15",
	"data/data.19",
	"data/data.21",
	"data/data.22",
	"data/data.23",
	"data/data.24",
	"data/data.25",
	"data/data.26",
	"data/data.32",
	"data/data.34",
	"data/data.38",
	"data/data.40",
	"data/data.42",
	"data/data.44",
	"elem/elem.3",
	"elem/elem.5",
	"elem/elem.6",
	"elem/elem.7",
	"elem/elem.13",
	"elem/elem.15",
	"elem/elem.18",
	"elem/elem.19",
	"elem/elem.20",
	"elem/elem.21",
	"elem/elem.27",
	"elem/elem.29",
	"elem/elem.31",
	"elem/elem.33",
	"elem/elem.57",
	"func_ptrs/func_ptrs.0",
	"global/global.0",
	"global/global.23",
	"globals/globals.14",
	"linking/linking.2",
	"linking/linking.35",
	"names/names.3",
	"return_call/return_call.0",
	"return_call_indirect/return_call_indirect.0",
	"start/start.5",
	"start/start.6",
	"start/start.7",
	"token/token.11",

	"extended-const/data/data.3",
	"extended-const/elem/elem.3",
}

// These modules test strict NaN canonicalization
// and require -nanbox.
var nanboxModules = []string{
	"f32/f32.0",
	"f64/f64.0",
	"float_misc/float_misc.0",
	"float_exprs/float_exprs.2",
	"float_exprs/float_exprs.3",
	"float_exprs/float_exprs.4",
	"float_exprs/float_exprs.5",
	"float_exprs/float_exprs.6",
	"float_exprs/float_exprs.7",
	"float_exprs/float_exprs.8",
	"float_exprs/float_exprs.9",
	"float_exprs/float_exprs.11",
	"float_exprs/float_exprs.23",
	"float_exprs/float_exprs.36",
	"float_exprs/float_exprs.74",
	"float_exprs/float_exprs.75",
	"float_exprs/float_exprs.89",
	"conversions/conversions.0",
}
