;; Regression: ref.func must convert to any so select and loop parameters
;; inferred with := accept ref.null and other function signatures.
(module
  (type $t0 (func (result i32)))
  (type $t1 (func (param i32) (result i32)))
  (elem declare func $f0 $f1)

  (func $f0 (type $t0) (i32.const 11))
  (func $f1 (type $t1) (local.get 0))

  (func (export "select_null") (param $c i32) (result i32)
    (ref.is_null
      (select (result funcref) (ref.null func) (ref.func $f0) (local.get $c))))

  (func (export "loop_sigs") (param $c i32) (result i32)
    (ref.func $f0)
    (loop $L (param funcref) (result i32)
      (if (local.get $c)
        (then
          (local.set $c (i32.const 0))
          (ref.func $f1)
          (br $L)))
      (ref.is_null)))
)
