;; Regression: active data segments must not be merged across overlapping
;; static segments or after a dynamic-offset segment.
(module
  (import "env" "off" (global i32))
  (memory (export "memory") 1)

  ;; Overlapping static segments: bytes 0..8 must be "AAXXBBXX".
  (data (i32.const 0) "XXXXXXXX")
  (data (i32.const 0) "AA")
  (data (i32.const 4) "BB")

  ;; Dynamic-offset segment followed by static segments with a gap:
  ;; with off=17, bytes 16..22 must be "CCYYDD".
  (data (global.get 0) "YYYY")
  (data (i32.const 16) "CC")
  (data (i32.const 20) "DD")
)
