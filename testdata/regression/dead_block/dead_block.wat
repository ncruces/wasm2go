;; Regression: unreachable blocks with params must not underflow or corrupt the stack.
(module
  (func (export "dead_block") (result i32)
    unreachable
    (block (param i32) (result i32) nop))

  (func (export "dead_loop") (result i32)
    unreachable
    (loop (param i32 i64) (result i32) drop))

  (func (export "dead_if") (result i32)
    unreachable
    (if (param i32 i64) (result i32) (then drop) (else drop)))

  (func (export "live_outer_dead_inner") (result i32)
    (i32.const 100)
    (block (result i32)
      (br 0 (i32.const 200))
      (block (param i32 i32) (result i32) drop))
    i32.add)

  (func (export "live_if_dead_then") (param i32) (result i32)
    (i32.const 10)
    (if (result i32) (local.get 0)
      (then
        (br 0 (i32.const 20))
        (if (param i32 i32) (result i32) (then drop) (else drop)))
      (else
        (i32.const 30)))
    i32.add))
