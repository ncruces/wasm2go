;; Regression: finite float literals must not participate in Go compile-time
;; constant folding, which drops the sign of -0.0 and rejects division by zero
;; or overflow to infinity.
(module
  (func (export "neg0_f32") (result f32)
    (f32.neg (f32.const 0)))

  (func (export "neg0_f64") (result f64)
    (f64.neg (f64.const 0)))

  (func (export "mul_under_f32") (result f32)
    (f32.mul (f32.const -1e-30) (f32.const 1e-30)))

  (func (export "mul_under_f64") (result f64)
    (f64.mul (f64.const -1e-200) (f64.const 1e-200)))

  (func (export "div0_f32") (result f32)
    (f32.div (f32.const 1) (f32.const 0)))

  (func (export "div0_f64") (result f64)
    (f64.div (f64.const 1) (f64.const 0)))

  (func (export "ovf_f32") (result f32)
    (f32.mul (f32.const 1e38) (f32.const 1e38)))

  (func (export "ovf_f64") (result f64)
    (f64.mul (f64.const 1e308) (f64.const 1e308)))

  (func (export "nan_f32") (result f32)
    (f32.div (f32.const 0) (f32.const 0)))

  (func (export "demote_ovf") (result f32)
    (f32.demote_f64 (f64.const 1e100)))

  (func (export "demote_under") (result f32)
    (f32.demote_f64 (f64.const -1e-200)))

  (func (export "promote_neg0") (result f64)
    (f64.neg (f64.promote_f32 (f32.const 0))))

  (func (export "min_neg0") (result f32)
    (f32.neg (f32.min (f32.const 0) (f32.const 1))))
)
