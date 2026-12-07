;; Regression: active data segments targeting an imported memory must not
;; be merged with zero-filled gaps, which would clobber existing bytes.
(module
  (import "env" "mem" (memory 1))

  ;; Imported memory pre-filled with "ZZZZZZZZ": bytes 0..8 must be "AAZZBBZZ".
  (data (i32.const 0) "AA")
  (data (i32.const 4) "BB")
)
