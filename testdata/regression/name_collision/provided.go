package wasm2go

// Provided declarations whose names collide with debug names in name_collision.wat.
func _helper(m *Module) int32 { return 0 }
func _plain() int32           { return 0 }
