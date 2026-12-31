package main

import (
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/ncruces/wasm2go/internal/passes"
)

type funcCompiler struct {
	*translator

	typ  funcType
	ref  *ast.ParenExpr
	decl *ast.FuncDecl

	calls []*ast.CallExpr

	stack  stack[stackEntry]
	blocks stack[funcBlock]
	labels int
	temps  int

	memSlice    *ast.ParenExpr
	memReloads  []memReload
	memReads    int
	memFirstTop int
	memLastTop  int

	hasMod   bool
	provided bool
	callsFns bool
}

type entryKind int

const (
	entryConst entryKind = iota
	entryCond            // unevaluated condition
	entryExpr            // unevaluated expression
)

type stackEntry struct {
	kind entryKind
	expr ast.Expr
}

// Materializes all pending entryExpr and entryCond entries on the stack into temps.
func (fn *funcCompiler) flush() {
	if fn.blocks.top().unreachable {
		return
	}
	for i := range fn.stack {
		e := &fn.stack[i]
		switch e.kind {
		case entryExpr:
			tmp := fn.newTempVal()
			fn.blocks.top().emit(&ast.AssignStmt{
				Tok: token.DEFINE,
				Lhs: []ast.Expr{tmp},
				Rhs: []ast.Expr{e.expr}})
			e.kind = entryConst
			e.expr = tmp
		case entryCond:
			tmp := fn.newTempVar()
			fn.blocks.top().emit(&ast.DeclStmt{
				Decl: &ast.GenDecl{
					Tok: token.VAR,
					Specs: []ast.Spec{
						&ast.ValueSpec{
							Names: []*ast.Ident{tmp},
							Type:  newID("int32")}}},
			}, &ast.IfStmt{
				Cond: e.expr,
				Body: &ast.BlockStmt{
					List: []ast.Stmt{
						&ast.AssignStmt{
							Tok: token.ASSIGN,
							Lhs: []ast.Expr{tmp},
							Rhs: []ast.Expr{literal1}}}}})
			e.kind = entryConst
			e.expr = tmp
		}
	}
}

// Emits statements to the current function.
func (fn *funcCompiler) emit(stmts ...ast.Stmt) {
	if len(stmts) > 0 {
		fn.flush()
		fn.blocks.top().emit(stmts...)
	}
}

// Returns a statement to exit n blocks.
// Materializes - but does not pop - the stack!
// After an unconditional branch, the code is unreachable,
// stack shape is irrelevant.
// After a conditional branch, values are supposed to stay on the stack
// for the next instruction.
func (fn *funcCompiler) branch(n uint64) (stmts []ast.Stmt) {
	if fn.blocks.top().unreachable {
		return nil
	}

	fn.flush()
	// Target block index.
	i := uint64(len(fn.blocks)) - n - 1

	// Returning from the function body.
	if i == 0 {
		ret := &ast.ReturnStmt{}
		for _, e := range fn.stack.last(len(fn.typ.results)) {
			ret.Results = append(ret.Results, e.expr)
		}
		return []ast.Stmt{ret}
	}

	blk := &fn.blocks[i]
	stmt := &ast.AssignStmt{Tok: token.ASSIGN}
	if blk.loopPos == 0 {
		// Breaking out of a block, set its results.
		stmt.Lhs = blk.results
	} else {
		// Breaking to the start of a loop, set its parameters.
		stmt.Lhs = blk.params
	}
	if len(stmt.Lhs) > 0 {
		for _, e := range fn.stack.last(len(stmt.Lhs)) {
			stmt.Rhs = append(stmt.Rhs, e.expr)
		}
		stmts = append(stmts, stmt)
	}

	// Create a label for the block we're jumping to.
	if blk.label == nil {
		blk.label = fn.newLabel()
	}

	return append(stmts, &ast.BranchStmt{Tok: token.GOTO, Label: blk.label})
}

// Returns an expression that loads a byte from memory (an l-value).
func (fn *funcCompiler) load8(offset uint64) ast.Expr {
	return &ast.IndexExpr{
		X:     fn.mem(),
		Index: fn.popAddr(offset)}
}

// Returns an expression that loads bytes from memory.
func (fn *funcCompiler) load(typ string, offset uint64) (expr ast.Expr) {
	addr := fn.popAddr(offset)
	bits := typ[len(typ)-2:]

	// Load as unsigned, little-endian.
	expr = &ast.CallExpr{
		Fun:  newID("load" + bits),
		Args: []ast.Expr{fn.mem(), addr}}

	switch {
	case strings.HasPrefix(typ, "float"):
		// Convert to float.
		expr = &ast.CallExpr{
			Fun:  &ast.SelectorExpr{X: newID("math"), Sel: newID("Float" + bits + "frombits")},
			Args: []ast.Expr{expr}}
	case !strings.HasPrefix(typ, "u"):
		// Convert to signed, from unsigned.
		expr = convert(expr, typ)
	}
	return expr
}

// Returns a statement that stores bytes to memory.
func (fn *funcCompiler) store(typ string, offset uint64) ast.Stmt {
	val := fn.pop()
	addr := fn.popAddr(offset)
	bits := typ[len(typ)-2:]

	if strings.HasPrefix(typ, "float") {
		// Convert to float.
		val = &ast.CallExpr{
			Fun:  &ast.SelectorExpr{X: newID("math"), Sel: newID("Float" + bits + "bits")},
			Args: []ast.Expr{val}}
	} else {
		// Convert to unsigned.
		val = convert(val, "uint"+bits)
	}

	// Store as unsigned, little-endian.
	return &ast.ExprStmt{X: &ast.CallExpr{
		Fun:  newID("store" + bits),
		Args: []ast.Expr{fn.mem(), addr, val}}}
}

// Pushes expr (a literal, constant or materialized temporary) to the value stack.
func (fn *funcCompiler) pushConst(expr ast.Expr) {
	if fn.blocks.top().unreachable {
		return
	}
	fn.stack.append(stackEntry{expr: expr, kind: entryConst})
}

// Pushes a pure expression (no observable side effects, including traps) to the value stack.
func (fn *funcCompiler) pushPure(expr ast.Expr) {
	if fn.blocks.top().unreachable {
		return
	}
	fn.stack.append(stackEntry{expr: expr, kind: entryExpr})
	if *noopt {
		fn.flush()
	}
}

// Pushes a pure condition (no observable side effects, including traps) to the value stack.
func (fn *funcCompiler) pushCond(cond ast.Expr) {
	if fn.blocks.top().unreachable {
		return
	}
	fn.stack.append(stackEntry{expr: cond, kind: entryCond})
	if *noopt {
		fn.flush()
	}
}

// Calls push or pushPure.
func (fn *funcCompiler) pushPureIf(pure bool, expr ast.Expr) {
	if pure {
		fn.pushPure(expr)
	} else {
		fn.push(expr)
	}
}

// Pushes a side-effectful expression, or an expression sensitive to side-effects,
// (any observable side-effect, including traps) to the value stack.
//
// This should be the default, since treating an expression as pure
// could result in it being evaluated conditionally or
// being reordered relative to other side-effectful operations.
func (fn *funcCompiler) push(expr ast.Expr) {
	if fn.blocks.top().unreachable {
		return
	}

	tmp := fn.newTempVal()
	fn.blocks.top().emit(&ast.AssignStmt{
		Tok: token.DEFINE,
		Lhs: []ast.Expr{tmp},
		Rhs: []ast.Expr{expr}})
	fn.pushConst(tmp)
}

// Drops a value from the value stack.
func (fn *funcCompiler) drop() ast.Expr {
	if fn.blocks.top().unreachable {
		return nil
	}

	expr := fn.pop()
	if !*noopt {
		_, i32 := islit(expr, "i32")
		_, i64 := islit(expr, "i64")
		if i32 || i64 {
			return nil
		}
	}
	return expr
}

// Pops a value from the value stack.
func (fn *funcCompiler) pop() ast.Expr {
	if fn.blocks.top().unreachable {
		return literal0
	}

	if fn.stack.top().kind == entryCond {
		fn.flush()
	}
	return fn.stack.pop().expr
}

// Pops a condition from the value stack.
func (fn *funcCompiler) popCond() ast.Expr {
	if fn.blocks.top().unreachable {
		return newID("false")
	}

	entry := fn.stack.pop()
	if entry.kind == entryCond {
		return entry.expr
	}

	return &ast.BinaryExpr{
		X: entry.expr, Op: token.NEQ, Y: literal0}
}

// Pops an entry from the value stack.
func (fn *funcCompiler) popEntry() (entryKind, ast.Expr) {
	if fn.blocks.top().unreachable {
		return entryConst, literal0
	}

	entry := fn.stack.pop()
	return entry.kind, entry.expr
}

// Pops an address from the stack, adds an offset, and returns it.
func (fn *funcCompiler) popAddr(offset uint64) ast.Expr {
	offset = min(offset, fn.memory.max<<16)
	addr := fn.pop()

	// Ensures wrap-around traps correctly.
	if fn.memory.is64 {
		addr = convert(addr, "ptr64")
	} else if *unsafe || offset != 0 {
		// Widen so inlined accesses share a type for bounds-check proofs.
		addr = convert(addr, "uint32", "uint64")
	} else {
		// Keep safe zero-offset addresses uint32.
		// Remove this branch once safe helpers inline (#69).
		addr = convert(addr, "uint32")
	}
	if offset == 0 {
		return addr
	}
	return &ast.BinaryExpr{Op: token.ADD, X: addr, Y: uintLit(offset)}
}

// Executes a type conversion, first to types[0], then to types[1] and so on.
func (fn *funcCompiler) convert(types ...string) {
	fn.pushPure(convert(fn.pop(), types...))
}

// Executes a binary operator.
func (fn *funcCompiler) binOp(op token.Token) {
	fn.pushPureIf(op != token.QUO && op != token.REM,
		&ast.BinaryExpr{
			Y:  fn.pop(),
			X:  fn.pop(),
			Op: op})
}

// Executes a binary uint32 operator.
// Requires casts to unsigned and back.
func (fn *funcCompiler) binOpU32(op token.Token) {
	fn.pushPureIf(op != token.QUO && op != token.REM,
		convert(&ast.BinaryExpr{
			Y:  convert(fn.pop(), "uint32"),
			X:  convert(fn.pop(), "uint32"),
			Op: op,
		}, "int32"))
}

// Executes a binary uint64 operator.
// Requires casts to unsigned and back.
func (fn *funcCompiler) binOpU64(op token.Token) {
	fn.pushPureIf(op != token.QUO && op != token.REM,
		convert(&ast.BinaryExpr{
			Y:  convert(fn.pop(), "uint64"),
			X:  convert(fn.pop(), "uint64"),
			Op: op,
		}, "int64"))
}

// Executes a binary float64 operator.
// Requires casting the result,
// to avoid operations being combined against the Wasm spec.
func (fn *funcCompiler) binOpF64(op token.Token) {
	fn.pushPure(
		convert(&ast.BinaryExpr{
			Y:  fn.pop(),
			X:  fn.pop(),
			Op: op,
		}, "float64"))
}

// Executes a binary float32 operator.
// Requires casting the result,
// to avoid operations being combined against the Wasm spec.
func (fn *funcCompiler) binOpF32(op token.Token) {
	fn.pushPure(
		convert(&ast.BinaryExpr{
			Y:  fn.pop(),
			X:  fn.pop(),
			Op: op,
		}, "float32"))
}

// Executes a unary bitwise call.
func (fn *funcCompiler) bitOp(name string) {
	bits := name[len(name)-2:]

	fn.pushPure(
		convert(&ast.CallExpr{
			Fun: &ast.SelectorExpr{
				X:   newID("bits"),
				Sel: newID(name)},
			Args: []ast.Expr{convert(fn.pop(), "uint"+bits)},
		}, "int"+bits))
}

// Executes a unary float64 math call.
func (fn *funcCompiler) uniMath64(name string) {
	var call ast.Expr = &ast.CallExpr{
		Fun: &ast.SelectorExpr{
			X:   newID("math"),
			Sel: newID(name)},
		Args: []ast.Expr{fn.pop()}}
	// Bitwise abs preserves NaN payloads; rounding and sqrt must canonicalize NaNs.
	if *nanbox && name != "Abs" {
		call = &ast.CallExpr{Fun: newID("f64_canon"), Args: []ast.Expr{call}}
	}
	fn.pushPure(call)
}

// Executes a binary float64 math call.
func (fn *funcCompiler) binMath64(name string) {
	y := fn.pop()
	x := fn.pop()
	fn.pushPure(&ast.CallExpr{
		Fun: &ast.SelectorExpr{
			X:   newID("math"),
			Sel: newID(name)},
		Args: []ast.Expr{x, y}})
}

// Executes a unary float32 math call.
func (fn *funcCompiler) uniMath32(name string) {
	var call = convert(&ast.CallExpr{
		Fun: &ast.SelectorExpr{
			X:   newID("math"),
			Sel: newID(name)},
		Args: []ast.Expr{convert(fn.pop(), "float64")},
	}, "float32")
	if *nanbox {
		call = &ast.CallExpr{Fun: newID("f32_canon"), Args: []ast.Expr{call}}
	}
	fn.pushPure(call)
}

// Executes a Float32bits call.
func (fn *funcCompiler) float32bits() {
	fn.pushPure(
		convert(&ast.CallExpr{
			Fun: &ast.SelectorExpr{
				X:   newID("math"),
				Sel: newID("Float32bits")},
			Args: []ast.Expr{fn.pop()},
		}, "int32"))
}

// Executes a Float64bits call.
func (fn *funcCompiler) float64bits() {
	fn.pushPure(
		convert(&ast.CallExpr{
			Fun: &ast.SelectorExpr{
				X:   newID("math"),
				Sel: newID("Float64bits")},
			Args: []ast.Expr{fn.pop()},
		}, "int64"))
}

// Executes a Float32frombits call.
func (fn *funcCompiler) float32frombits() {
	fn.pushPure(&ast.CallExpr{
		Fun: &ast.SelectorExpr{
			X:   newID("math"),
			Sel: newID("Float32frombits")},
		Args: []ast.Expr{convert(fn.pop(), "uint32")}})
}

// Executes a Float64frombits call.
func (fn *funcCompiler) float64frombits() {
	fn.pushPure(&ast.CallExpr{
		Fun: &ast.SelectorExpr{
			X:   newID("math"),
			Sel: newID("Float64frombits")},
		Args: []ast.Expr{convert(fn.pop(), "uint64")}})
}

// Executes a unary helper call.
func (fn *funcCompiler) uniHelper(name string) {
	fn.pushPureIf(pureHelpers.has(name),
		&ast.CallExpr{
			Fun:  newID(name),
			Args: []ast.Expr{fn.pop()}})
}

// Executes a binary helper call.
func (fn *funcCompiler) binHelper(name string) {
	y := fn.pop()
	x := fn.pop()
	fn.pushPureIf(pureHelpers.has(name),
		&ast.CallExpr{
			Fun:  newID(name),
			Args: []ast.Expr{x, y}})
}

// Executes a signed division helper.
func (fn *funcCompiler) divHelper(typ string) {
	y := fn.pop()
	x := fn.pop()
	if v, ok := islit(y, typ); !ok {
		fn.push(&ast.CallExpr{Fun: newID(typ + "_div_s"), Args: []ast.Expr{x, y}})
	} else if v == -1 {
		fn.push(&ast.CallExpr{Fun: newID(typ + "_neg_s"), Args: []ast.Expr{x}})
	} else {
		fn.pushPureIf(v != 0, &ast.BinaryExpr{Op: token.QUO, X: x, Y: y})
	}
}

// Executes a bitwise shift helper.
func (fn *funcCompiler) bitHelper(name string) {
	typ, op, _ := strings.Cut(name, "_")
	y := fn.pop()
	x := fn.pop()

	v, ok := islit(y, typ)
	if !ok {
		fn.pushPureIf(pureHelpers.has(name),
			&ast.CallExpr{
				Fun:  newID(name),
				Args: []ast.Expr{x, y}})
		return
	}

	if typ == "i32" {
		v &= 31
	}
	y = intLit(v & 63)
	var expr ast.Expr
	switch op {
	case "shl":
		expr = &ast.BinaryExpr{Op: token.SHL, X: x, Y: y}
	case "shr_s":
		expr = &ast.BinaryExpr{Op: token.SHR, X: x, Y: y}
	case "shr_u":
		s := "int32"
		u := "uint32"
		if typ == "i64" {
			s = "int64"
			u = "uint64"
		}
		expr = convert(&ast.BinaryExpr{Op: token.SHR, X: convert(x, u), Y: y}, s)
	}
	fn.pushPure(expr)
}

// Executes a binary builtin call.
func (fn *funcCompiler) binBuiltin(name string) {
	y := fn.pop()
	x := fn.pop()
	fn.pushPureIf(name == "min" || name == "max",
		&ast.CallExpr{
			Fun:  newID(name),
			Args: []ast.Expr{x, y}})
}

// Executes a zero equality comparison operator.
func (fn *funcCompiler) eqzOp() {
	kind, expr := fn.popEntry()
	// This is often used to negate conditions.
	if kind == entryCond {
		fn.pushCond(&ast.UnaryExpr{Op: token.NOT, X: expr})
	} else {
		fn.pushCond(&ast.BinaryExpr{
			X: expr, Op: token.EQL, Y: literal0})
	}
}

// Executes a comparision operation.
func (fn *funcCompiler) cmpOp(op token.Token) {
	fn.pushCond(&ast.BinaryExpr{Y: fn.pop(), X: fn.pop(), Op: op})
}

// Executes a uint32 comparision operation.
// Requires casting to unsigned.
func (fn *funcCompiler) cmpOpU32(op token.Token) {
	fn.pushCond(&ast.BinaryExpr{
		Y:  convert(fn.pop(), "uint32"),
		X:  convert(fn.pop(), "uint32"),
		Op: op})
}

// Executes a uint64 comparision operation.
// Requires casting to unsigned.
func (fn *funcCompiler) cmpOpU64(op token.Token) {
	fn.pushCond(&ast.BinaryExpr{
		Y:  convert(fn.pop(), "uint64"),
		X:  convert(fn.pop(), "uint64"),
		Op: op})
}

func (fn *funcCompiler) newTempVal() *ast.Ident {
	id := tempVal(fn.temps)
	fn.temps++
	return id
}

func (fn *funcCompiler) newTempVar() *ast.Ident {
	id := tempVar(fn.temps)
	fn.temps++
	return id
}

func (fn *funcCompiler) newLabel() *ast.Ident {
	id := labelId(fn.labels)
	fn.labels++
	return id
}

const loopWeight = 8

func (fn *funcCompiler) inLoop() bool {
	for i := range fn.blocks {
		if fn.blocks[i].loopPos != 0 {
			return true
		}
	}
	return false
}

type memReload struct {
	body      *ast.BlockStmt
	pos       int
	topIdx    int
	prevReads int
	inLoop    bool
}

func (fn *funcCompiler) mem() ast.Expr {
	if *noopt || fn.blocks.top().unreachable {
		return fn.memory.selector
	}
	if fn.memSlice == nil {
		fn.memSlice = &ast.ParenExpr{X: fn.memory.selector}
	}
	topIdx := len(fn.blocks[0].body.List)
	if len(fn.blocks) > 1 {
		topIdx--
	}
	if fn.memReads == 0 {
		fn.memFirstTop = topIdx
	}
	if fn.inLoop() {
		fn.memReads += loopWeight
	} else {
		fn.memReads += 1
	}
	fn.memLastTop = topIdx
	return fn.memSlice
}

func (fn *funcCompiler) memMayGrow() {
	blk := fn.blocks.top()
	if *noopt || fn.memory == nil || blk.unreachable {
		return
	}
	fn.memReloads = append(fn.memReloads, memReload{
		body:      blk.body,
		pos:       len(blk.body.List),
		topIdx:    len(fn.blocks[0].body.List) - 1,
		prevReads: fn.memReads,
		inLoop:    fn.inLoop(),
	})
}

func (fn *funcCompiler) memFinish() {
	if fn.memReads == 0 {
		return
	}

	cost := 1
	var reloads []memReload
	for _, r := range fn.memReloads {
		// Skip reloads before the definition, and after the last use:
		// only a loop can reach a use that comes earlier.
		if fn.memFirstTop <= r.topIdx && r.topIdx <= fn.memLastTop &&
			(r.inLoop || r.prevReads < fn.memReads) {
			if r.inLoop {
				cost += loopWeight
			} else {
				cost += 1
			}
			reloads = append(reloads, r)
		}
	}
	if cost >= fn.memReads {
		return
	}

	mem := newID("mem")
	fn.memSlice.X = mem

	// Backwards, so positions stay valid.
	for _, r := range slices.Backward(reloads) {
		r.body.List = slices.Insert(r.body.List, r.pos, ast.Stmt(&ast.AssignStmt{
			Tok: token.ASSIGN,
			Lhs: []ast.Expr{mem},
			Rhs: []ast.Expr{fn.memory.selector},
		}))
	}

	// Define at the top level, before the statement with the first use.
	top := fn.blocks[0].body
	top.List = slices.Insert(top.List, fn.memFirstTop, ast.Stmt(&ast.AssignStmt{
		Tok: token.DEFINE,
		Lhs: []ast.Expr{mem},
		Rhs: []ast.Expr{fn.memory.selector},
	}))
}

func (fn *funcCompiler) cleanup() {
	fn.memFinish()

	if *interrupt && fn.callsFns {
		top := fn.blocks[0].body
		top.List = slices.Insert(top.List, 0, checkInterrupt())
	}

	// Sanity checks.
	passes.CheckMaterialized(fn.decl)

	// Go requires this one.
	if *noopt {
		passes.RemoveUnusedLocals(fn.decl)
		return
	}

	// Optimization passes.
	passes.RemoveSelfAssigns(fn.decl)
	passes.RemoveBlankAssigns(fn.decl)
	passes.RemoveUnusedLocals(fn.decl)
	passes.InlineSwitchGotos(fn.decl)
	passes.InlineSingleGotos(fn.decl)
	passes.UnnestSimple(fn.decl)
	passes.UnnestBlocks(fn.decl)
	passes.InlineSingleGotos(fn.decl)
	passes.RemoveEmptyStmts(fn.decl)
	passes.InlineGotoEnd(fn.decl)
	passes.InlineGotoReturn(fn.decl)
	passes.UnnestSimple(fn.decl)
}

type funcBlock struct {
	typ         funcType
	body        *ast.BlockStmt
	label       *ast.Ident
	ifStmt      *ast.IfStmt
	params      []ast.Expr
	results     []ast.Expr
	loopPos     int
	stackPos    int
	unreachable bool
	ifreachable bool
	elreachable bool
}

func (b *funcBlock) emit(stmts ...ast.Stmt) {
	if !b.unreachable {
		lst := &b.body.List
		*lst = append(*lst, stmts...)
	}
}

// Constructs an interrupt check statement.
func checkInterrupt() ast.Stmt {
	return &ast.IfStmt{
		Cond: &ast.CallExpr{
			Fun: &ast.SelectorExpr{
				X:   modSel(newID("interrupt")),
				Sel: newID("Load")}},
		Body: &ast.BlockStmt{
			List: []ast.Stmt{
				&ast.ExprStmt{
					X: &ast.CallExpr{
						Fun:  newID("panic"),
						Args: []ast.Expr{&ast.BasicLit{Kind: token.STRING, Value: `"wasm2go: interrupted"`}}}}}}}
}

// Constructs a type conversion, first to types[0], then to types[1] and so on.
func convert(expr ast.Expr, types ...string) ast.Expr {
	for _, t := range types {
		var done bool
		if !*noopt {
			expr, done = passes.UnwrapConversion(expr, t)
		}
		if !done {
			expr = &ast.CallExpr{Fun: newID(t), Args: []ast.Expr{expr}}
		}
	}
	return expr
}

// Constructs a direct call expression to fn with the given Wasm arguments.
func (fn *funcCompiler) callExpr(args ...ast.Expr) *ast.CallExpr {
	if fn.decl.Recv != nil {
		return &ast.CallExpr{Fun: modSel(fn.decl.Name), Args: args}
	}
	if fn.hasMod {
		args = append([]ast.Expr{newID("m")}, args...)
	}
	call := &ast.CallExpr{Fun: fn.decl.Name, Args: args}
	if !fn.provided && fn.hasMod {
		fn.calls = append(fn.calls, call)
	}
	return call
}

// Constructs a function value expression (for elements and ref.func).
func (fn *funcCompiler) refExpr() ast.Expr {
	if !fn.hasMod {
		return fn.decl.Name
	}
	if fn.ref == nil {
		if !fn.provided {
			fn.ref = &ast.ParenExpr{X: modSel(fn.decl.Name)}
		} else {
			args := make([]ast.Expr, len(fn.typ.params))
			for i := range fn.typ.params {
				args[i] = argVar(i)
			}
			call := &ast.CallExpr{
				Fun:  fn.decl.Name,
				Args: append([]ast.Expr{newID("m")}, args...),
			}
			var stmt ast.Stmt
			if len(fn.typ.results) == 0 {
				stmt = &ast.ExprStmt{X: call}
			} else {
				stmt = &ast.ReturnStmt{Results: []ast.Expr{call}}
			}
			fn.ref = &ast.ParenExpr{
				X: &ast.FuncLit{
					Type: fn.typ.toAST("a"),
					Body: &ast.BlockStmt{List: []ast.Stmt{stmt}},
				},
			}
		}
	}
	return fn.ref
}

// Promotes fn from a package-level function to a method on *Module.
// Callers must ensure that if !fn.hasMod, fn has no internal calls or refs.
func (fn *funcCompiler) makeMethod() {
	if fn.decl.Recv != nil {
		return
	}
	fn.decl.Recv = modRecvList
	if fn.hasMod {
		fn.decl.Type.Params.List = fn.decl.Type.Params.List[1:]
		sel := modSel(fn.decl.Name)
		for _, call := range fn.calls {
			call.Fun = sel
			call.Args = call.Args[1:]
		}
		if fn.ref != nil {
			fn.ref.X = sel
		}
	}
}

func islit(expr ast.Expr, typ string) (int64, bool) {
	if call, ok := expr.(*ast.CallExpr); ok {
		if name, ok := call.Fun.(*ast.Ident); ok && name.Name == typ {
			if lit, ok := call.Args[0].(*ast.BasicLit); ok {
				if val, err := strconv.ParseInt(lit.Value, 0, 64); err == nil {
					return val, true
				}
			}
		}
	}
	return 0, false
}
