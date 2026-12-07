package passes

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// UnwrapLiterals replaces i32/i64/f32/f64 helper calls with typed Go constants
// in contexts where Go cannot constant-fold them or reject them at compile time.
// When nanbox is true, float literals stay wrapped so Go's SSA backend cannot
// fold float constants into identity operands and skip NaN canonicalization.
func UnwrapLiterals(n ast.Node, nanbox bool) {
	ast.Inspect(n, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			for i, rhs := range n.Rhs {
				n.Rhs[i] = unwrapLiteral(rhs, true, nanbox)
			}
		case *ast.ReturnStmt:
			for i, res := range n.Results {
				n.Results[i] = unwrapLiteral(res, true, nanbox)
			}
		case *ast.CallExpr:
			if isRuntimeCall(n.Fun) {
				for i, arg := range n.Args {
					n.Args[i] = unwrapLiteral(arg, true, nanbox)
				}
			} else if id, ok := n.Fun.(*ast.Ident); ok && (id.Name == "min" || id.Name == "max") && len(n.Args) == 2 {
				if isRuntime(n.Args[0]) {
					n.Args[1] = unwrapLiteral(n.Args[1], true, nanbox)
				}
				if isRuntime(n.Args[1]) {
					n.Args[0] = unwrapLiteral(n.Args[0], true, nanbox)
				}
			}
		case *ast.BinaryExpr:
			if n.Op == token.SHL || n.Op == token.SHR {
				break
			}
			allowZero := n.Op != token.QUO && n.Op != token.REM
			if isRuntime(n.X) {
				n.Y = unwrapLiteral(n.Y, allowZero, nanbox)
			}
			if isRuntime(n.Y) {
				n.X = unwrapLiteral(n.X, true, nanbox)
			}
		case *ast.IndexExpr:
			n.Index = unwrapIndexLiteral(n.Index)
		}
		return true
	})
}

func unwrapLiteral(expr ast.Expr, allowZero, nanbox bool) ast.Expr {
	if _, dst, arg, val, _, ok := matchHelper(expr, nanbox); ok {
		if !allowZero && isZeroInt(val) {
			return expr
		}
		return &ast.CallExpr{Fun: ast.NewIdent(dst), Args: []ast.Expr{arg}}
	}
	if _, dst, arg, val, ok := matchWideningInt(expr); ok {
		if !allowZero && isZeroInt(val) {
			return expr
		}
		return &ast.CallExpr{Fun: ast.NewIdent(dst), Args: []ast.Expr{arg}}
	}
	return expr
}

func unwrapIndexLiteral(expr ast.Expr) ast.Expr {
	// Only non-negative i32 literals are guaranteed <= math.MaxInt32 (valid on 32-bit Go).
	if src, dst, arg, _, neg, ok := matchHelper(expr, false); ok && src == "i32" && !neg {
		return &ast.CallExpr{Fun: ast.NewIdent(dst), Args: []ast.Expr{arg}}
	}
	if src, dst, arg, _, ok := matchWideningInt(expr); ok && src == "i32" {
		return &ast.CallExpr{Fun: ast.NewIdent(dst), Args: []ast.Expr{arg}}
	}
	return expr
}

func matchHelper(expr ast.Expr, nanbox bool) (src, dst string, arg ast.Expr, val string, neg, ok bool) {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", "", nil, "", false, false
	}
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return "", "", nil, "", false, false
	}
	kind, val, neg, ok := matchLit(call.Args[0])
	if !ok {
		return "", "", nil, "", false, false
	}
	switch id.Name {
	case "i32":
		if kind == token.INT {
			return "i32", "int32", call.Args[0], val, neg, true
		}
	case "i64":
		if kind == token.INT {
			return "i64", "int64", call.Args[0], val, neg, true
		}
	case "f32":
		if !nanbox {
			return "f32", "float32", call.Args[0], val, neg, true
		}
	case "f64":
		if !nanbox {
			return "f64", "float64", call.Args[0], val, neg, true
		}
	}
	return "", "", nil, "", false, false
}

// matchWideningInt matches safe same-width or widening integer conversions of a
// non-negative i32/i64 helper call (e.g. uint32(i32(2)), uint64(uint32(i32(65548)))).
func matchWideningInt(expr ast.Expr) (src, dst string, arg ast.Expr, val string, ok bool) {
	outer, ok := expr.(*ast.CallExpr)
	if !ok || len(outer.Args) != 1 {
		return "", "", nil, "", false
	}
	id, ok := outer.Fun.(*ast.Ident)
	if !ok {
		return "", "", nil, "", false
	}
	inner := outer.Args[0]
	if id.Name == "uint64" {
		if mid, ok := inner.(*ast.CallExpr); ok && len(mid.Args) == 1 {
			if midID, ok := mid.Fun.(*ast.Ident); ok && midID.Name == "uint32" {
				if src, _, arg, val, neg, ok := matchHelper(mid.Args[0], false); ok && src == "i32" && !neg {
					return "i32", "uint64", arg, val, true
				}
				return "", "", nil, "", false
			}
		}
	}
	src, _, arg, val, neg, ok := matchHelper(inner, false)
	if !ok || neg {
		return "", "", nil, "", false
	}
	switch id.Name {
	case "uint32", "int64", "uint":
		if src == "i32" {
			return src, id.Name, arg, val, true
		}
	case "uint64":
		if src == "i32" || src == "i64" {
			return src, "uint64", arg, val, true
		}
	}
	return "", "", nil, "", false
}

func matchLit(expr ast.Expr) (kind token.Token, val string, neg, ok bool) {
	if u, ok := expr.(*ast.UnaryExpr); ok && u.Op == token.SUB {
		if lit, ok := u.X.(*ast.BasicLit); ok && (lit.Kind == token.INT || lit.Kind == token.FLOAT) {
			return lit.Kind, "-" + lit.Value, true, true
		}
		return 0, "", false, false
	}
	if lit, ok := expr.(*ast.BasicLit); ok && (lit.Kind == token.INT || lit.Kind == token.FLOAT) {
		return lit.Kind, lit.Value, strings.HasPrefix(lit.Value, "-"), true
	}
	return 0, "", false, false
}

func isZeroInt(val string) bool {
	v, err := strconv.ParseInt(val, 0, 64)
	return err == nil && v == 0
}

// isRuntime reports whether expr is guaranteed to be a non-constant runtime value.
// Returns false conservatively for literals, helper-wrapped literals, named constants,
// and constant-capable builtins.
func isRuntime(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return isLocalVar(e.Name)
	case *ast.SelectorExpr:
		id, ok := e.X.(*ast.Ident)
		return ok && id.Name == "m"
	case *ast.IndexExpr, *ast.StarExpr:
		return true
	case *ast.ParenExpr:
		return isRuntime(e.X)
	case *ast.UnaryExpr:
		return isRuntime(e.X)
	case *ast.BinaryExpr:
		return isRuntime(e.X) || isRuntime(e.Y)
	case *ast.CallExpr:
		if isRuntimeCall(e.Fun) {
			return true
		}
		if id, ok := e.Fun.(*ast.Ident); ok {
			if isNumericType(id.Name) && len(e.Args) == 1 {
				return isRuntime(e.Args[0])
			}
			if id.Name == "min" || id.Name == "max" {
				for _, arg := range e.Args {
					if isRuntime(arg) {
						return true
					}
				}
			}
		}
	}
	return false
}

func isRuntimeCall(fun ast.Expr) bool {
	if p, ok := fun.(*ast.ParenExpr); ok {
		fun = p.X
	}
	switch f := fun.(type) {
	case *ast.SelectorExpr:
		id, ok := f.X.(*ast.Ident)
		return !ok || id.Name != "unsafe"
	case *ast.TypeAssertExpr:
		return true
	case *ast.Ident:
		return !isNumericType(f.Name) && !isBuiltinOrLit(f.Name)
	}
	return false
}

func isLocalVar(name string) bool {
	return len(name) >= 2 && (name[0] == 'v' || name[0] == 't' || name[0] == 'p') && name[1] >= '0' && name[1] <= '9'
}

func isNumericType(name string) bool {
	switch name {
	case "int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "byte", "uint16", "uint32", "uint64", "uintptr",
		"float32", "float64", "rune":
		return true
	}
	return false
}

func isBuiltinOrLit(name string) bool {
	switch name {
	case "i32", "i64", "f32", "f64",
		"any", "bool", "string",
		"append", "cap", "clear", "close", "complex", "copy", "delete",
		"imag", "len", "make", "max", "min", "new", "panic", "print",
		"println", "real", "recover":
		return true
	}
	return false
}
