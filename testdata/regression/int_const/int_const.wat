;; Regression: integer constants must wrap on overflow, trap on division by zero
;; or signed division overflow, preserve signed/unsigned conversions, and avoid
;; invalid Go constant slice indices on both 32-bit and 64-bit targets.
(module
  (table 1 funcref)
  (memory 1)

  ;; Extended-const global initializers that overflow signed ranges.
  (global (export "g_add_ovf") i32 (i32.add (i32.const 0x7fffffff) (i32.const 1)))
  (global (export "g_mul64_ovf") i64 (i64.mul (i64.const 0x7fffffffffffffff) (i64.const 2)))

  ;; Division/remainder by constant 0 (variable and constant LHS).
  (func (export "div_s0") (param i32) (result i32)
    (i32.div_s (local.get 0) (i32.const 0)))
  (func (export "rem_s0") (param i32) (result i32)
    (i32.rem_s (local.get 0) (i32.const 0)))
  (func (export "div_u0") (param i32) (result i32)
    (i32.div_u (local.get 0) (i32.const 0)))
  (func (export "rem_u0") (param i32) (result i32)
    (i32.rem_u (local.get 0) (i32.const 0)))
  (func (export "const_div_s0") (result i32)
    (i32.div_s (i32.const 1) (i32.const 0)))
  (func (export "const_div_u0") (result i32)
    (i32.div_u (i32.const 1) (i32.const 0)))
  (func (export "const_rem64_0") (result i64)
    (i64.rem_u (i64.const 5) (i64.const 0)))

  ;; Signed division overflow and remainder edge cases.
  (func (export "const_div_ovf") (result i32)
    (i32.div_s (i32.const -2147483648) (i32.const -1)))
  (func (export "const_rem_ovf") (result i32)
    (i32.rem_s (i32.const -2147483648) (i32.const -1)))

  ;; Overflowing integer arithmetic and shifts on constants.
  (func (export "add_ovf") (result i32)
    (i32.add (i32.const 0x7fffffff) (i32.const 1)))
  (func (export "sub_ovf") (result i32)
    (i32.sub (i32.const -2147483648) (i32.const 1)))
  (func (export "mul_ovf") (result i32)
    (i32.mul (i32.const 0x10000) (i32.const 0x10000)))
  (func (export "mul64_ovf") (result i64)
    (i64.mul (i64.const 0x7fffffffffffffff) (i64.const 2)))
  (func (export "shl32_ovf") (result i32)
    (i32.shl (i32.const 1) (i32.const 31)))
  (func (export "shl64_ovf") (result i64)
    (i64.shl (i64.const 1) (i64.const 63)))
  (func (export "shru32") (result i32)
    (i32.shr_u (i32.const -1) (i32.const 1)))

  ;; Integer conversions and integer-to-float conversions on constants.
  (func (export "wrap_i64") (result i32)
    (i32.wrap_i64 (i64.const 0x1ffffffff)))
  (func (export "extend_u") (result i64)
    (i64.extend_i32_u (i32.const -1)))
  (func (export "extend8_s") (result i32)
    (i32.extend8_s (i32.const 0x1ff)))
  (func (export "conv_u64") (result f64)
    (f64.convert_i64_u (i64.const -1)))
  (func (export "conv_neg0") (result f32)
    (f32.neg (f32.convert_i32_s (i32.const 0))))

  ;; Negative or >2GiB constant memory and table indices.
  (func (export "load8_neg") (result i32)
    (i32.load8_u (i32.const -1)))
  (func (export "load8_off") (result i32)
    (i32.load8_u offset=32 (i32.const 0x7ffffff0)))
  (func (export "load32_neg") (result i32)
    (i32.load (i32.const -1)))
  (func (export "store8_neg")
    (i32.store8 (i32.const -1) (i32.const 0x1ff)))
  (func (export "table_get_neg") (result i32)
    (ref.is_null (table.get 0 (i32.const -1))))
  (func (export "table_set_neg")
    (table.set 0 (i32.const -1) (ref.null func)))
  (func (export "call_ind_neg") (result i32)
    (call_indirect (result i32) (i32.const -1)))
)
