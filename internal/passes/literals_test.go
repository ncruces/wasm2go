package passes

import (
	"go/format"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestUnwrapLiterals(t *testing.T) {
	tests := []struct {
		name   string
		nanbox bool
		src    string
		want   string
	}{
		{
			name: "assign and return",
			src: `func f() int32 {
				var v0 int32
				v0 = i32(3)
				t0 := i64(-1)
				_ = t0
				return i32(0)
			}`,
			want: `func f() int32 {
				var v0 int32
				v0 = int32(3)
				t0 := int64(-1)
				_ = t0
				return int32(0)
			}`,
		},
		{
			name: "binary ops with runtime operand",
			src: `func f(v0 int32, v1 float64) int32 {
				v0 = (v0 + i32(15)) & i32(-16)
				v0 = i32(0) - v0
				v0 = int32(uint32(v0) % uint32(i32(2)))
				v1 = float64(v1 * f64(0.5))
				_ = v1
				return v0
			}`,
			want: `func f(v0 int32, v1 float64) int32 {
				v0 = (v0 + int32(15)) & int32(-16)
				v0 = int32(0) - v0
				v0 = int32(uint32(v0) % uint32(2))
				v1 = float64(v1 * float64(0.5))
				_ = v1
				return v0
			}`,
		},
		{
			name: "keep zero divisors and shifts and const-const",
			src: `func f(v0 int32) int32 {
				_ = v0 / i32(0)
				_ = uint32(v0) / uint32(i32(0))
				_ = uint32(v0) % uint32(i32(0))
				_ = i32(1) << 31
				_ = i32(0x7fffffff) + i32(1)
				_ = i32(0) == 0
				_ = maxMem + i32(1)
				return v0
			}`,
			want: `func f(v0 int32) int32 {
				_ = v0 / i32(0)
				_ = uint32(v0) / uint32(i32(0))
				_ = uint32(v0) % uint32(i32(0))
				_ = i32(1) << 31
				_ = i32(0x7fffffff) + i32(1)
				_ = i32(0) == 0
				_ = maxMem + i32(1)
				return v0
			}`,
		},
		{
			name: "keep float traps and narrowing or negative casts",
			src: `func f() {
				_ = -f32(0)
				_ = float32(f64(1e100))
				_ = -float64(f32(0))
				_ = -min(f32(0), f32(1))
				_ = uint32(i32(-1))
				_ = uint8(i32(511))
				_ = uint64(uint32(i64(5)))
			}`,
			want: `func f() {
				_ = -f32(0)
				_ = float32(f64(1e100))
				_ = -float64(f32(0))
				_ = -min(f32(0), f32(1))
				_ = uint32(i32(-1))
				_ = uint8(i32(511))
				_ = uint64(uint32(i64(5)))
			}`,
		},
		{
			name: "call args and safe memory addresses",
			src: `func f(m *Module, v0 int32) {
				store32(m.memory, uint64(uint32(i32(65548))), uint32(i32(0)))
				(m.fn0)(i32(1), f64(0.5))
				_ = m.memory[uint32(i32(16))]
				_ = m.memory[uint32(i32(-1))]
				_ = m.memory[uint64(uint32(i32(0x7ffffff0)))+32]
				_ = m.t0[i32(0)]
				_ = m.t0[i32(-1)]
				_ = m.t0[i64(1)]
			}`,
			want: `func f(m *Module, v0 int32) {
				store32(m.memory, uint64(65548), uint32(0))
				(m.fn0)(int32(1), float64(0.5))
				_ = m.memory[uint32(16)]
				_ = m.memory[uint32(i32(-1))]
				_ = m.memory[uint64(uint32(i32(0x7ffffff0)))+32]
				_ = m.t0[int32(0)]
				_ = m.t0[i32(-1)]
				_ = m.t0[i64(1)]
			}`,
		},
		{
			name:   "nanbox preserves 0, 1, -1 floats",
			nanbox: true,
			src: `func f(v0 float32, v1 float64) {
				v0 = float32(v0 + f32(0))
				v0 = float32(v0 * f32(1))
				v0 = float32(v0 * f32(-1))
				v0 = float32(v0 * f32(2.5))
				v1 = float64(v1 + f64(0))
				v1 = float64(v1 * f64(0.5))
			}`,
			want: `func f(v0 float32, v1 float64) {
				v0 = float32(v0 + f32(0))
				v0 = float32(v0 * f32(1))
				v0 = float32(v0 * f32(-1))
				v0 = float32(v0 * float32(2.5))
				v1 = float64(v1 + f64(0))
				v1 = float64(v1 * float64(0.5))
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "test.go", "package p\n"+tt.src, 0)
			if err != nil {
				t.Fatalf("parse src: %v", err)
			}
			UnwrapLiterals(file, tt.nanbox)

			var gotBuf strings.Builder
			if err := format.Node(&gotBuf, fset, file); err != nil {
				t.Fatalf("format got: %v", err)
			}

			wantFile, err := parser.ParseFile(fset, "want.go", "package p\n"+tt.want, 0)
			if err != nil {
				t.Fatalf("parse want: %v", err)
			}
			var wantBuf strings.Builder
			if err := format.Node(&wantBuf, fset, wantFile); err != nil {
				t.Fatalf("format want: %v", err)
			}

			if gotBuf.String() != wantBuf.String() {
				t.Errorf("mismatch:\ngot:\n%s\nwant:\n%s", gotBuf.String(), wantBuf.String())
			}
		})
	}
}
