//go:build !generator

package main

import (
	_ "embed"
	"math"
	"testing"

	loops_test "github.com/ncruces/wasm2go/testdata/loops"
	memory_test "github.com/ncruces/wasm2go/testdata/memory"
	bulk_grow_test "github.com/ncruces/wasm2go/testdata/regression/bulk_grow"
	data_merge_imported_test "github.com/ncruces/wasm2go/testdata/regression/data_merge_imported"
	data_merge_owned_test "github.com/ncruces/wasm2go/testdata/regression/data_merge_owned"
	dead_block_test "github.com/ncruces/wasm2go/testdata/regression/dead_block"
	float_const_test "github.com/ncruces/wasm2go/testdata/regression/float_const"
	int_const_test "github.com/ncruces/wasm2go/testdata/regression/int_const"
	loop_flush_test "github.com/ncruces/wasm2go/testdata/regression/loop_flush"
	name_collision_test "github.com/ncruces/wasm2go/testdata/regression/name_collision"
	oob_trap_test "github.com/ncruces/wasm2go/testdata/regression/oob_trap"
	provided_helper_test "github.com/ncruces/wasm2go/testdata/regression/provided_helper"
	ref_func_test "github.com/ncruces/wasm2go/testdata/regression/ref_func"
	select_test "github.com/ncruces/wasm2go/testdata/regression/select_effect"
	shared_export_test "github.com/ncruces/wasm2go/testdata/regression/shared_export"
	store_grow_test "github.com/ncruces/wasm2go/testdata/regression/store_grow"
)

func Test_regression_exported_memory_grow(t *testing.T) {
	m := memory_test.New()
	mem := m.Xmemory()

	// memory.wat declares (memory (export "memory") 1 100), so a larger
	// importer max must not grow past 100 pages.
	if got := mem.Grow(100, 65536); got != -1 {
		t.Errorf("Grow(100, 65536) = %d, want -1", got)
	}
	if got := m.Xwasm_size(); got != 1 {
		t.Errorf("wasm_size() = %d, want 1", got)
	}
	if got := mem.Grow(99, 65536); got != 1 {
		t.Errorf("Grow(99, 65536) = %d, want 1", got)
	}
	if got := m.Xwasm_size(); got != 100 {
		t.Errorf("wasm_size() = %d, want 100", got)
	}
	if got := mem.Grow(1, 65536); got != -1 {
		t.Errorf("Grow(1, 65536) = %d, want -1", got)
	}
}

func Test_regression_bulk_grow(t *testing.T) {
	mustTrap := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: expected out-of-bounds trap", name)
			}
		}()
		f()
	}

	m := bulk_grow_test.New()

	// Before any growth the backing slices are exact, so these already trap.
	mustTrap("memory.fill past end", func() { m.Xfill(65536, 0xAA, 16) })
	mustTrap("table.fill past end", func() { m.Xtfill(1, 1) })

	// One page of growth: len is 128 KiB, but append leaves cap > len.
	if got := m.Xgrow(1); got != 1 {
		t.Fatalf("grow(1) = %d, want 1", got)
	}
	mem := *m.Xmemory().Slice()
	t.Logf("after memory.grow: len=%d cap=%d", len(mem), cap(mem))

	const end = 2 << 16
	mustTrap("memory.fill past grown end", func() { m.Xfill(end, 0xAA, 16) })
	mustTrap("memory.copy src past grown end", func() { m.Xcopy(0, end, 16) })
	mustTrap("memory.copy dst past grown end", func() { m.Xcopy(end, 0, 16) })
	mustTrap("memory.init past grown end", func() { m.Xinit(end, 0, 4) })

	// If the fill and copy above did not trap, bytes written past the end
	// were just read back into bounds.
	if got := m.Xld8(0); got != 0 {
		t.Errorf("ld8(0) = %#x, want 0: bytes written past the end were read back", got)
	}

	// Same for tables: 1 -> 2 -> 3 elements leaves cap 4.
	m.Xtgrow(1)
	if got := m.Xtgrow(1); got != 2 {
		t.Fatalf("table.grow(1) = %d, want 2", got)
	}
	mustTrap("table.fill past grown end", func() { m.Xtfill(3, 1) })
}

type dataMergeImportedHost []byte

func (h dataMergeImportedHost) Slice() *[]byte                        { return (*[]byte)(&h) }
func (h dataMergeImportedHost) Grow(delta, max int64) int64           { return -1 }
func (h dataMergeImportedHost) Xmem() data_merge_imported_test.Memory { return h }

func Test_regression_data_merge_imported(t *testing.T) {
	env := make(dataMergeImportedHost, 65536)
	copy(env, "ZZZZZZZZ")
	data_merge_imported_test.New(env)

	if got := string(env[0:8]); got != "AAZZBBZZ" {
		t.Errorf("mem[0:8] = %q, want %q", got, "AAZZBBZZ")
	}
}

type dataMergeOwnedHost int32

func (h dataMergeOwnedHost) Xoff() *int32 { return (*int32)(&h) }

func Test_regression_data_merge_owned(t *testing.T) {
	var env dataMergeOwnedHost = 17
	m := data_merge_owned_test.New(&env)
	mem := *m.Xmemory().Slice()

	if got := string(mem[0:8]); got != "AAXXBBXX" {
		t.Errorf("mem[0:8] = %q, want %q", got, "AAXXBBXX")
	}
	if got := string(mem[16:22]); got != "CCYYDD" {
		t.Errorf("mem[16:22] = %q, want %q", got, "CCYYDD")
	}
}

func Test_regression_dead_block(t *testing.T) {
	m := dead_block_test.New()

	mustTrap := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: expected unreachable trap", name)
			}
		}()
		f()
	}

	mustTrap("dead_block", func() { m.Xdead_block() })
	mustTrap("dead_loop", func() { m.Xdead_loop() })
	mustTrap("dead_if", func() { m.Xdead_if() })

	if got := m.Xlive_outer_dead_inner(); got != 300 {
		t.Errorf("live_outer_dead_inner() = %d, want 300", got)
	}
	if got := m.Xlive_if_dead_then(1); got != 30 {
		t.Errorf("live_if_dead_then(1) = %d, want 30", got)
	}
	if got := m.Xlive_if_dead_then(0); got != 40 {
		t.Errorf("live_if_dead_then(0) = %d, want 40", got)
	}
}

func Test_regression_float_const(t *testing.T) {
	m := float_const_test.New()

	if got := math.Float32bits(m.Xneg0_f32()); got != 0x80000000 {
		t.Errorf("neg0_f32() = %#08x, want 0x80000000 (-0.0)", got)
	}
	if got := math.Float64bits(m.Xneg0_f64()); got != 0x8000000000000000 {
		t.Errorf("neg0_f64() = %#016x, want 0x8000000000000000 (-0.0)", got)
	}
	if got := math.Float32bits(m.Xmul_under_f32()); got != 0x80000000 {
		t.Errorf("mul_under_f32() = %#08x, want 0x80000000 (-0.0)", got)
	}
	if got := math.Float64bits(m.Xmul_under_f64()); got != 0x8000000000000000 {
		t.Errorf("mul_under_f64() = %#016x, want 0x8000000000000000 (-0.0)", got)
	}
	if got := math.Float32bits(m.Xdiv0_f32()); got != 0x7f800000 {
		t.Errorf("div0_f32() = %#08x, want 0x7f800000 (+Inf)", got)
	}
	if got := math.Float64bits(m.Xdiv0_f64()); got != 0x7ff0000000000000 {
		t.Errorf("div0_f64() = %#016x, want 0x7ff0000000000000 (+Inf)", got)
	}
	if got := math.Float32bits(m.Xovf_f32()); got != 0x7f800000 {
		t.Errorf("ovf_f32() = %#08x, want 0x7f800000 (+Inf)", got)
	}
	if got := math.Float64bits(m.Xovf_f64()); got != 0x7ff0000000000000 {
		t.Errorf("ovf_f64() = %#016x, want 0x7ff0000000000000 (+Inf)", got)
	}
	if got := m.Xnan_f32(); !math.IsNaN(float64(got)) {
		t.Errorf("nan_f32() = %v, want NaN", got)
	}
	if got := math.Float32bits(m.Xdemote_ovf()); got != 0x7f800000 {
		t.Errorf("demote_ovf() = %#08x, want 0x7f800000 (+Inf)", got)
	}
	if got := math.Float32bits(m.Xdemote_under()); got != 0x80000000 {
		t.Errorf("demote_under() = %#08x, want 0x80000000 (-0.0)", got)
	}
	if got := math.Float64bits(m.Xpromote_neg0()); got != 0x8000000000000000 {
		t.Errorf("promote_neg0() = %#016x, want 0x8000000000000000 (-0.0)", got)
	}
	if got := math.Float32bits(m.Xmin_neg0()); got != 0x80000000 {
		t.Errorf("min_neg0() = %#08x, want 0x80000000 (-0.0)", got)
	}
}

func Test_regression_int_const(t *testing.T) {
	m := int_const_test.New()

	mustTrap := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: expected trap", name)
			}
		}()
		f()
	}

	if got := *m.Xg_add_ovf(); got != math.MinInt32 {
		t.Errorf("g_add_ovf = %d, want %d", got, math.MinInt32)
	}
	if got := *m.Xg_mul64_ovf(); got != -2 {
		t.Errorf("g_mul64_ovf = %d, want -2", got)
	}

	mustTrap("div_s0", func() { m.Xdiv_s0(5) })
	mustTrap("rem_s0", func() { m.Xrem_s0(5) })
	mustTrap("div_u0", func() { m.Xdiv_u0(5) })
	mustTrap("rem_u0", func() { m.Xrem_u0(5) })
	mustTrap("const_div_s0", func() { m.Xconst_div_s0() })
	mustTrap("const_div_u0", func() { m.Xconst_div_u0() })
	mustTrap("const_rem64_0", func() { m.Xconst_rem64_0() })

	mustTrap("const_div_ovf", func() { m.Xconst_div_ovf() })
	if got := m.Xconst_rem_ovf(); got != 0 {
		t.Errorf("const_rem_ovf() = %d, want 0", got)
	}

	if got := m.Xadd_ovf(); got != math.MinInt32 {
		t.Errorf("add_ovf() = %d, want %d", got, math.MinInt32)
	}
	if got := m.Xsub_ovf(); got != math.MaxInt32 {
		t.Errorf("sub_ovf() = %d, want %d", got, math.MaxInt32)
	}
	if got := m.Xmul_ovf(); got != 0 {
		t.Errorf("mul_ovf() = %d, want 0", got)
	}
	if got := m.Xmul64_ovf(); got != -2 {
		t.Errorf("mul64_ovf() = %d, want -2", got)
	}
	if got := m.Xshl32_ovf(); got != math.MinInt32 {
		t.Errorf("shl32_ovf() = %d, want %d", got, math.MinInt32)
	}
	if got := m.Xshl64_ovf(); got != math.MinInt64 {
		t.Errorf("shl64_ovf() = %d, want %d", got, math.MinInt64)
	}
	if got := m.Xshru32(); got != math.MaxInt32 {
		t.Errorf("shru32() = %d, want %d", got, math.MaxInt32)
	}

	if got := m.Xwrap_i64(); got != -1 {
		t.Errorf("wrap_i64() = %d, want -1", got)
	}
	if got := m.Xextend_u(); got != 0xffffffff {
		t.Errorf("extend_u() = %#x, want 0xffffffff", got)
	}
	if got := m.Xextend8_s(); got != -1 {
		t.Errorf("extend8_s() = %d, want -1", got)
	}
	if got := m.Xconv_u64(); got != 0x1p64 {
		t.Errorf("conv_u64() = %g, want 0x1p64", got)
	}
	if got := math.Float32bits(m.Xconv_neg0()); got != 0x80000000 {
		t.Errorf("conv_neg0() = %#08x, want 0x80000000 (-0.0)", got)
	}

	mustTrap("load8_neg", func() { m.Xload8_neg() })
	mustTrap("load8_off", func() { m.Xload8_off() })
	mustTrap("load32_neg", func() { m.Xload32_neg() })
	mustTrap("store8_neg", func() { m.Xstore8_neg() })
	mustTrap("table_get_neg", func() { m.Xtable_get_neg() })
	mustTrap("table_set_neg", func() { m.Xtable_set_neg() })
	mustTrap("call_ind_neg", func() { m.Xcall_ind_neg() })
}

func Test_regression_loop_flush(t *testing.T) {
	m := loop_flush_test.New()

	if got := m.Xexpr_before_loop(0); got != 0 {
		t.Errorf("expr_before_loop(0) = %d, want 0", got)
	}
	if got := m.Xcond_before_loop(0); got != 1 {
		t.Errorf("cond_before_loop(0) = %d, want 1", got)
	}
}

type nameCollisionHost struct{}

func (nameCollisionHost) Xext() int32 { return 100 }

func Test_regression_name_collision(t *testing.T) {
	m := name_collision_test.New(nameCollisionHost{})

	if got := m.Xtest(); got != 118 {
		t.Errorf("test() = %d, want 118", got)
	}
}

func Test_regression_oob_trap(t *testing.T) {
	m := oob_trap_test.New()

	mustTrap := func(name string, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s: expected out-of-bounds trap", name)
			}
		}()
		f()
	}

	// In-bounds at the very edge of the 64 KiB memory.
	m.Xst32(65532, -1)
	if got := m.Xld32(65532); got != -1 {
		t.Errorf("ld32(65532) = %d, want -1", got)
	}
	if got := m.Xld16(65534); got != 0xffff {
		t.Errorf("ld16(65534) = %d, want 65535", got)
	}

	// First byte past the end, and accesses straddling the end.
	mustTrap("ld32 first past end", func() { m.Xld32(65536) })
	mustTrap("ld32 straddling end", func() { m.Xld32(65533) })
	mustTrap("ld16 straddling end", func() { m.Xld16(65535) })
	mustTrap("ld64 straddling end", func() { m.Xld64(65529) })
	mustTrap("st32 straddling end", func() { m.Xst32(65533, 0) })
	mustTrap("st64 first past end", func() { m.Xst64(65536, 0) })

	// Huge static offset: effective address up to 2^33-2 must trap, not wrap.
	mustTrap("static offset 0xffffffff", func() { m.Xld32o(0) })
	mustTrap("static offset at max address", func() { m.Xld32o(-1) })

	// After growth, formerly out-of-bounds addresses become valid,
	// and the trap boundary moves to the new end.
	if got := m.Xgrow(1); got != 1 {
		t.Fatalf("grow(1) = %d, want 1", got)
	}
	m.Xst32(65536, 42)
	if got := m.Xld32(65536); got != 42 {
		t.Errorf("ld32(65536) = %d after grow, want 42", got)
	}
	mustTrap("ld32 past grown end", func() { m.Xld32(131073) })
}

func Test_regression_provided_helper(t *testing.T) {
	m := provided_helper_test.New()

	if got := m.Xtest(); got != 0x0807060504030201 {
		t.Errorf("test() = %#x, want 0x0807060504030201 (provided import must be able to call load64)", got)
	}
}

func Test_regression_ref_func(t *testing.T) {
	m := ref_func_test.New()

	if got := m.Xselect_null(1); got != 1 {
		t.Errorf("select_null(1) = %d, want 1", got)
	}
	if got := m.Xselect_null(0); got != 0 {
		t.Errorf("select_null(0) = %d, want 0", got)
	}
	if got := m.Xloop_sigs(1); got != 0 {
		t.Errorf("loop_sigs(1) = %d, want 0", got)
	}
}

func Test_regression_select_effect(t *testing.T) {
	m := select_test.New()

	if got := m.Xtest(0); got != 5 {
		t.Errorf("test(0) = %d, want 5", got)
	}
	if got := m.Xcounter(); got != 1 {
		t.Errorf("counter = %d after test(0), want 1 (operand must run unconditionally)", got)
	}

	if got := m.Xtest(1); got != 100 {
		t.Errorf("test(1) = %d, want 100", got)
	}
	if got := m.Xcounter(); got != 2 {
		t.Errorf("counter = %d after test(1), want 2", got)
	}
}

func Test_regression_shared_export(t *testing.T) {
	m := shared_export_test.New()
	mem := m.Xmemory()

	// The export must view the module's own memory, not a copy.
	if mem.Slice() != m.Xmemory().Slice() {
		t.Error("Slice() is not stable")
	}
	if got := mem.Grow(0, 1); got != 1 {
		t.Errorf("Grow(0) = %d, want 1", got)
	}
	if mem.Waiters() == nil {
		t.Fatal("Waiters() is nil")
	}
	if got := m.Xwait0(); got != 2 {
		t.Errorf("wait0() = %d, want 2 (timed out)", got)
	}
}

func Test_regression_store_grow(t *testing.T) {
	m := store_grow_test.New()

	if got := m.Xtest(); got != 12345 {
		t.Errorf("test() = %d, want 12345 (store must use memory slice after memory.grow)", got)
	}
	if got := m.Xsize(); got != 2 {
		t.Errorf("size = %d, want 2", got)
	}
	if got := m.Xgrow_mid(); got != 12345 {
		t.Errorf("grow_mid() = %d, want 12345 (local mem must reload after memory.grow)", got)
	}
	if got := m.Xsize(); got != 3 {
		t.Errorf("size = %d, want 3", got)
	}
}

func Test_memory_limits(t *testing.T) {
	if min, max := memory_test.MemoryLimits(); min != 1 || max != 100 {
		t.Errorf("memory: MemoryLimits() = (%d, %d), want (1, 100)", min, max)
	}
	if min, max := loops_test.MemoryLimits(); min != 80 || max != 65536 {
		t.Errorf("loops: MemoryLimits() = (%d, %d), want (80, 65536)", min, max)
	}
	if min, max := shared_export_test.MemoryLimits(); min != 1 || max != 1 {
		t.Errorf("shared_export: MemoryLimits() = (%d, %d), want (1, 1)", min, max)
	}
}
