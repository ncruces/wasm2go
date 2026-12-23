(module
  (memory (export "memory") 1)
  (table 2 funcref)
  (elem (i32.const 0) $indirect_step $indirect_tail_step)

  ;; Pure leaf export: must not get an interrupt check.
  (func $leaf (export "leaf") (param $x i32) (result i32)
    (i32.add (local.get $x) (i32.const 1))
  )

  ;; Pure internal leaf helper: keeps RemoveModuleParam working under -interrupt.
  (func $pure_helper (param $x i32) (result i32)
    (i32.add (local.get $x) (i32.const 1))
  )

  ;; Unreachable loop after return: must not get an interrupt check.
  (func (export "dead_loop") (param $x i32) (result i32)
    (return (local.get $x))
    (loop $l (result i32)
      (br $l)
    )
  )

  ;; Unreachable call after return: must not trigger non-leaf check.
  (func (export "dead_call") (param $x i32) (result i32)
    (return (local.get $x))
    (call $leaf (local.get $x))
  )

  ;; Tight infinite loop.
  (func (export "spin")
    (loop $l
      (br $l)
    )
  )

  ;; Counted loop using block parameter.
  (func (export "sum_loop") (param $n i32) (result i32)
    (local $acc i32)
    (local $i i32)
    (local.get $n)
    (loop $l (param i32) (result i32)
      (local.set $i)
      (if (i32.le_s (local.get $i) (i32.const 0))
        (then (return (local.get $acc)))
      )
      (local.set $acc (i32.add (local.get $acc) (local.get $i)))
      (br $l (i32.sub (local.get $i) (i32.const 1)))
    )
  )

  ;; Loop that reads memory twice and calls a helper (exercises memFinish + memReload + loop check).
  (func (export "mem_loop") (param $n i32) (result i32)
    (local $i i32)
    (local $acc i32)
    (loop $l
      (if (i32.ge_s (local.get $i) (local.get $n))
        (then (return (local.get $acc)))
      )
      (local.set $acc
        (i32.add
          (local.get $acc)
          (i32.add
            (i32.load8_u (local.get $i))
            (call $pure_helper (i32.load8_u (i32.add (local.get $i) (i32.const 1))))
          )
        )
      )
      (local.set $i (i32.add (local.get $i) (i32.const 1)))
      (br $l)
    )
    (local.get $acc)
  )

  ;; Direct recursion (no loop).
  (func $recurse (export "recurse") (param $n i32) (result i32)
    (if (result i32) (i32.eqz (local.get $n))
      (then (i32.const 0))
      (else (i32.add (i32.const 1) (call $recurse (i32.sub (local.get $n) (i32.const 1)))))
    )
  )

  ;; Indirect recursion via call_indirect (no loop).
  (func $indirect_step (export "indirect") (param $n i32) (result i32)
    (if (result i32) (i32.eqz (local.get $n))
      (then (i32.const 0))
      (else
        (i32.add
          (i32.const 1)
          (call_indirect (param i32) (result i32)
            (i32.sub (local.get $n) (i32.const 1))
            (i32.const 0)
          )
        )
      )
    )
  )

  ;; Tail-call recursion via return_call (no loop).
  (func $tail_step (export "tail_call") (param $n i32) (result i32)
    (if (i32.eqz (local.get $n))
      (then (return (i32.const 0)))
    )
    (return_call $tail_step (i32.sub (local.get $n) (i32.const 1)))
  )

  ;; Tail-call recursion via return_call_indirect (no loop).
  (func $indirect_tail_step (export "tail_call_indirect") (param $n i32) (result i32)
    (if (i32.eqz (local.get $n))
      (then (return (i32.const 0)))
    )
    (return_call_indirect (param i32) (result i32)
      (i32.sub (local.get $n) (i32.const 1))
      (i32.const 1)
    )
  )
)
