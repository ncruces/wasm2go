package wasm2go

// The provided import reads memory through load64, which the module's own
// code never emits (it has no i64.load); the translator must emit the helper
// because this file references it.
func _peek(m *Module, addr int32) int64 {
	return int64(load64(m.memory, uint32(addr)))
}
