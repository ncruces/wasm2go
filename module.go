package main

import (
	"cmp"
	"go/ast"
	"go/token"
	"maps"
	"slices"

	"github.com/ncruces/wasm2go/internal/mangle"
)

var modField = &ast.Field{
	Names: []*ast.Ident{newID("m")},
	Type:  &ast.StarExpr{X: newID("Module")}}

var modRecvList = &ast.FieldList{List: []*ast.Field{modField}}

func (t *translator) createModuleStruct() ast.Decl {
	var fields []*ast.Field
	// Interrupt: atomic.Bool (and done channel if atomic.wait/notify is used).
	if *interrupt {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{newID("interrupt")},
			Type:  &ast.SelectorExpr{X: newID("atomic"), Sel: newID("Bool")}})
		if t.memory != nil && t.memory.waiters {
			fields = append(fields, &ast.Field{
				Names: []*ast.Ident{newID("done")},
				Type: &ast.ChanType{
					Dir:   ast.SEND | ast.RECV,
					Value: &ast.StructType{Fields: &ast.FieldList{}}}})
		}
	}
	// Tables: owned are []any; imported *[]any.
	for _, tab := range t.tables {
		var typ ast.Expr = &ast.ArrayType{Elt: newID("any")}
		if tab.imported {
			typ = &ast.StarExpr{X: typ}
		}
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{tab.id},
			Type:  typ})
	}
	// Elements: table initializers, [][]any.
	if len(t.elements) > 0 {
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{newID("elements")},
			Type:  &ast.ArrayType{Elt: &ast.ArrayType{Elt: newID("any")}}})
	}
	// Memory: owned an embedded wasmMemory; imported a *[]byte and a Memory field.
	if t.memory != nil {
		if t.memory.imported {
			fields = append(fields, &ast.Field{
				Names: []*ast.Ident{t.memory.id},
				Type:  &ast.StarExpr{X: &ast.ArrayType{Elt: newID("byte")}},
			}, &ast.Field{Names: []*ast.Ident{newID("memImp")}, Type: newID("Memory")})
			if t.memory.shared || t.memory.waiters {
				fields = append(fields, &ast.Field{
					Names: []*ast.Ident{newID("waiters")},
					Type:  &ast.StarExpr{X: &ast.SelectorExpr{X: newID("sync"), Sel: newID("Map")}}})
			}
		} else {
			// The []byte (and waiters) are promoted from wasmMemory.
			fields = append(fields, &ast.Field{Type: newID("wasmMemory")})
		}
	}
	// Globals: owned/immutable are type; imported *type.
	for _, g := range t.globals {
		var typ ast.Expr = g.typ.ident()
		if g.imported && g.mutable {
			typ = &ast.StarExpr{X: typ}
		}
		fields = append(fields, &ast.Field{
			Names: []*ast.Ident{g.id},
			Type:  typ})
	}
	// Imported modules.
	seen := set[string]{}
	for _, imp := range t.imports {
		if seen.add(imp.module) {
			fields = append(fields, &ast.Field{
				Names: []*ast.Ident{mangle.ID(imp.module, mangle.Internal)},
				Type:  mangle.ID(imp.module, mangle.Exported)})
		}
	}

	return &ast.GenDecl{
		Tok: token.TYPE,
		Specs: []ast.Spec{
			&ast.TypeSpec{
				Name: newID("Module"),
				Type: &ast.StructType{Fields: &ast.FieldList{List: fields}}}},
	}
}

func (t *translator) createMemoryConsts() ast.Decl {
	return &ast.GenDecl{
		Tok: token.CONST,
		Specs: []ast.Spec{
			&ast.ValueSpec{
				Names:  []*ast.Ident{newID("minMem")},
				Values: []ast.Expr{uintLit(t.memory.min)}},
			&ast.ValueSpec{
				Names:  []*ast.Ident{newID("maxMem")},
				Values: []ast.Expr{uintLit(t.memory.max)}}}}
}

func (t *translator) createMemoryLimits() ast.Decl {
	return &ast.FuncDecl{
		Name: newID("MemoryLimits"),
		Type: &ast.FuncType{
			Results: &ast.FieldList{
				List: []*ast.Field{{
					Names: []*ast.Ident{
						newID("min"),
						newID("max")},
					Type: newID("int64")}}}},
		Body: &ast.BlockStmt{
			List: []ast.Stmt{&ast.ReturnStmt{
				Results: []ast.Expr{
					newID("minMem"),
					newID("maxMem")}}}}}
}

func (t *translator) createNewFunc() ast.Decl {
	// Create a new instance of module.
	body := &ast.BlockStmt{
		List: []ast.Stmt{
			&ast.AssignStmt{
				Tok: token.DEFINE,
				Lhs: []ast.Expr{newID("m")},
				Rhs: []ast.Expr{&ast.CallExpr{
					Fun:  newID("new"),
					Args: []ast.Expr{newID("Module")}}}}}}

	// Create the params, and initialize fields.
	params := []*ast.Field{}
	locals := map[string]*ast.Ident{}
	{
		var i int
		for _, imp := range t.imports {
			if locals[imp.module] != nil {
				continue
			}
			local := localVar(i)
			locals[imp.module] = local
			i++

			params = append(params, &ast.Field{
				Names: []*ast.Ident{local},
				Type:  mangle.ID(imp.module, mangle.Exported)})
			body.List = append(body.List, &ast.AssignStmt{
				Tok: token.ASSIGN,
				Lhs: []ast.Expr{modSel(mangle.ID(imp.module, mangle.Internal))},
				Rhs: []ast.Expr{local}})
		}
	}

	// Initialize interrupt channel for atomic.wait.
	if *interrupt && t.memory != nil && t.memory.waiters {
		body.List = append(body.List, &ast.AssignStmt{
			Tok: token.ASSIGN,
			Lhs: []ast.Expr{modSel(newID("done"))},
			Rhs: []ast.Expr{&ast.CallExpr{
				Fun: newID("make"),
				Args: []ast.Expr{&ast.ChanType{
					Dir:   ast.SEND | ast.RECV,
					Value: &ast.StructType{Fields: &ast.FieldList{}}}}}}})
	}
	// Create owned tables.
	for _, tab := range t.tables {
		if tab.imported || tab.min == 0 {
			continue
		}
		body.List = append(body.List, &ast.AssignStmt{
			Tok: token.ASSIGN,
			Lhs: []ast.Expr{modSel(tab.id)},
			Rhs: []ast.Expr{&ast.CallExpr{
				Fun: newID("make"),
				Args: []ast.Expr{
					&ast.ArrayType{Elt: newID("any")},
					uintLit(tab.min)}}}})
	}
	// Create owned memory.
	if t.memory != nil {
		if !t.memory.imported {
			args := []ast.Expr{
				&ast.ArrayType{Elt: newID("byte")},
				&ast.BinaryExpr{X: newID("minMem"), Op: token.SHL, Y: literal16},
			}
			if t.memory.shared {
				args = append(args, &ast.BinaryExpr{X: newID("maxMem"), Op: token.SHL, Y: literal16})
			}
			body.List = append(body.List, &ast.AssignStmt{
				Tok: token.ASSIGN,
				Lhs: []ast.Expr{t.memory.selector},
				Rhs: []ast.Expr{&ast.CallExpr{Fun: newID("make"), Args: args}}})
			if t.memory.shared {
				body.List = append(body.List, &ast.AssignStmt{
					Tok: token.ASSIGN,
					Lhs: []ast.Expr{modSel(newID("waiters"))},
					Rhs: []ast.Expr{&ast.CallExpr{
						Fun:  newID("new"),
						Args: []ast.Expr{&ast.SelectorExpr{X: newID("sync"), Sel: newID("Map")}}}}})
			}
		}
	}

	// Set imported tables, globals and memory.
	for _, imp := range t.imports {
		switch imp.kind {
		case externTable:
			body.List = append(body.List, &ast.AssignStmt{
				Tok: token.ASSIGN,
				Lhs: []ast.Expr{modSel(t.tables[imp.index].id)},
				Rhs: []ast.Expr{&ast.CallExpr{
					Fun: &ast.SelectorExpr{
						X:   locals[imp.module],
						Sel: mangle.ID(imp.name, mangle.Exported)}}}})

		case externGlobal:
			var rhs ast.Expr = &ast.CallExpr{
				Fun: &ast.SelectorExpr{
					X:   locals[imp.module],
					Sel: mangle.ID(imp.name, mangle.Exported)}}
			if !t.globals[imp.index].mutable {
				rhs = &ast.StarExpr{X: rhs}
			}
			body.List = append(body.List, &ast.AssignStmt{
				Tok: token.ASSIGN,
				Lhs: []ast.Expr{modSel(t.globals[imp.index].id)},
				Rhs: []ast.Expr{rhs}})

		case externMemory:
			expr := modSel(newID("memImp"))
			body.List = append(body.List, &ast.AssignStmt{
				Tok: token.ASSIGN,
				Lhs: []ast.Expr{expr},
				Rhs: []ast.Expr{&ast.CallExpr{
					Fun: &ast.SelectorExpr{
						X:   locals[imp.module],
						Sel: mangle.ID(imp.name, mangle.Exported)}}},
			}, &ast.AssignStmt{
				Tok: token.ASSIGN,
				Lhs: []ast.Expr{modSel(t.memory.id)},
				Rhs: []ast.Expr{&ast.CallExpr{Fun: &ast.SelectorExpr{X: expr, Sel: newID("Slice")}}}})

			if t.memory.shared {
				body.List = append(body.List, &ast.AssignStmt{
					Tok: token.ASSIGN,
					Lhs: []ast.Expr{modSel(newID("waiters"))},
					Rhs: []ast.Expr{&ast.CallExpr{Fun: &ast.SelectorExpr{X: expr, Sel: newID("Waiters")}}}})
			}
		}
	}

	// Intialize the tables.
	if len(t.elements) > 0 {
		elts := make([]ast.Expr, len(t.elements))
		for i, elem := range t.elements {
			if elem.declive {
				elts[i] = newID("nil")
			} else {
				elts[i] = &ast.CompositeLit{Elts: elem.init}
			}
		}
		body.List = append(body.List, &ast.AssignStmt{
			Tok: token.ASSIGN,
			Lhs: []ast.Expr{modSel(newID("elements"))},
			Rhs: []ast.Expr{&ast.CompositeLit{
				Type: &ast.ArrayType{Elt: &ast.ArrayType{Elt: newID("any")}},
				Elts: elts}}})

		for i, elem := range t.elements {
			if elem.passive || elem.declive {
				continue
			}
			var tab ast.Expr = modSel(t.tables[elem.index].id)
			if t.tables[elem.index].imported {
				tab = &ast.StarExpr{X: tab}
			}
			elems := &ast.IndexExpr{
				X:     modSel(newID("elements")),
				Index: intLit(int64(i))}
			body.List = append(body.List,
				&ast.ExprStmt{X: &ast.CallExpr{
					Fun: newID("table_init"),
					Args: []ast.Expr{
						tab, elems,
						convert(elem.offset, t.tables[elem.index].stype()),
						literal0,
						&ast.CallExpr{Fun: newID("len"), Args: []ast.Expr{elems}}}}},
				&ast.AssignStmt{
					Tok: token.ASSIGN,
					Lhs: []ast.Expr{elems},
					Rhs: []ast.Expr{newID("nil")}})
		}
	}
	// Intialize the memory.
	for i, seg := range t.data {
		if seg.passive || seg.merged {
			continue
		}
		body.List = append(body.List, &ast.ExprStmt{
			X: &ast.CallExpr{
				Fun: newID("memory_init"),
				Args: []ast.Expr{
					t.memory.selector,
					t.dataExpr(i),
					convert(seg.offset, t.memory.utype()),
					literal0,
					&ast.CallExpr{Fun: newID("len"), Args: []ast.Expr{t.dataExpr(i)}}}}})
	}
	// Create and initialize owned globals.
	for _, g := range t.globals {
		if g.imported {
			continue
		}
		body.List = append(body.List, &ast.AssignStmt{
			Tok: token.ASSIGN,
			Lhs: []ast.Expr{modSel(g.id)},
			Rhs: []ast.Expr{g.init}})
	}

	// Initialize imported modules.
	for _, param := range params {
		body.List = append(body.List, &ast.IfStmt{
			Init: &ast.AssignStmt{
				Tok: token.DEFINE,
				Lhs: []ast.Expr{newID("i"), newID("ok")},
				Rhs: []ast.Expr{&ast.TypeAssertExpr{
					X: &ast.CallExpr{Fun: newID("any"), Args: []ast.Expr{param.Names[0]}},
					Type: &ast.InterfaceType{
						Methods: &ast.FieldList{List: []*ast.Field{{
							Names: []*ast.Ident{newID("Init")},
							Type: &ast.FuncType{
								Params: &ast.FieldList{List: []*ast.Field{{
									Type: newID("any")}}}}}}}}}}},
			Cond: newID("ok"),
			Body: &ast.BlockStmt{
				List: []ast.Stmt{&ast.ExprStmt{
					X: &ast.CallExpr{
						Fun:  &ast.SelectorExpr{X: newID("i"), Sel: newID("Init")},
						Args: []ast.Expr{newID("m")}}}}}})
	}
	// Call start function.
	if t.start != 0 {
		body.List = append(body.List, &ast.ExprStmt{
			X: t.functions[^t.start].callExpr()})
	}

	body.List = append(body.List, &ast.ReturnStmt{Results: []ast.Expr{newID("m")}})

	return &ast.FuncDecl{
		Name: newID("New"),
		Type: &ast.FuncType{
			Params:  &ast.FieldList{List: params},
			Results: &ast.FieldList{List: []*ast.Field{{Type: &ast.StarExpr{X: newID("Module")}}}}},
		Body: body}
}

func (t *translator) createInterruptOnFunc() ast.Decl {
	ctxID := newID("ctx")

	boolFunc := func() *ast.FuncType {
		return &ast.FuncType{
			Results: &ast.FieldList{List: []*ast.Field{{Type: newID("bool")}}}}
	}
	retBoolFunc := func(val string) ast.Stmt {
		return &ast.ReturnStmt{
			Results: []ast.Expr{&ast.FuncLit{
				Type: boolFunc(),
				Body: &ast.BlockStmt{
					List: []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{newID(val)}}}}}}}
	}
	setInterrupt := func() ast.Stmt {
		if t.memory == nil || !t.memory.waiters {
			return &ast.ExprStmt{
				X: &ast.CallExpr{
					Fun: &ast.SelectorExpr{
						X:   modSel(newID("interrupt")),
						Sel: newID("Store")},
					Args: []ast.Expr{newID("true")}}}
		}
		return &ast.IfStmt{
			Cond: &ast.BinaryExpr{
				X: &ast.UnaryExpr{
					Op: token.NOT,
					X: &ast.CallExpr{
						Fun: &ast.SelectorExpr{
							X:   modSel(newID("interrupt")),
							Sel: newID("Swap")},
						Args: []ast.Expr{newID("true")}}},
				Op: token.LAND,
				Y: &ast.BinaryExpr{
					X:  modSel(newID("done")),
					Op: token.NEQ,
					Y:  newID("nil")}},
			Body: &ast.BlockStmt{
				List: []ast.Stmt{&ast.ExprStmt{
					X: &ast.CallExpr{
						Fun:  newID("close"),
						Args: []ast.Expr{modSel(newID("done"))}}}}}}
	}

	return &ast.FuncDecl{
		Recv: modRecvList,
		Name: newID("InterruptOn"),
		Type: &ast.FuncType{
			Params: &ast.FieldList{List: []*ast.Field{{
				Names: []*ast.Ident{ctxID},
				Type:  &ast.SelectorExpr{X: newID("context"), Sel: newID("Context")}}}},
			Results: &ast.FieldList{List: []*ast.Field{{Type: boolFunc()}}}},
		Body: &ast.BlockStmt{
			List: []ast.Stmt{
				// if m.interrupt.Load() { return func() bool { return false } }
				&ast.IfStmt{
					Cond: &ast.CallExpr{
						Fun: &ast.SelectorExpr{
							X:   modSel(newID("interrupt")),
							Sel: newID("Load")}},
					Body: &ast.BlockStmt{List: []ast.Stmt{retBoolFunc("false")}}},
				// if ctx.Done() == nil { return func() bool { return true } }
				&ast.IfStmt{
					Cond: &ast.BinaryExpr{
						X: &ast.CallExpr{
							Fun: &ast.SelectorExpr{X: ctxID, Sel: newID("Done")}},
						Op: token.EQL,
						Y:  newID("nil")},
					Body: &ast.BlockStmt{List: []ast.Stmt{retBoolFunc("true")}}},
				// if ctx.Err() != nil { ...; return func() bool { return false } }
				&ast.IfStmt{
					Cond: &ast.BinaryExpr{
						X: &ast.CallExpr{
							Fun: &ast.SelectorExpr{X: ctxID, Sel: newID("Err")}},
						Op: token.NEQ,
						Y:  newID("nil")},
					Body: &ast.BlockStmt{
						List: []ast.Stmt{
							setInterrupt(),
							retBoolFunc("false")}}},
				// return context.AfterFunc(ctx, func() { ... })
				&ast.ReturnStmt{
					Results: []ast.Expr{&ast.CallExpr{
						Fun: &ast.SelectorExpr{X: newID("context"), Sel: newID("AfterFunc")},
						Args: []ast.Expr{
							ctxID,
							&ast.FuncLit{
								Type: &ast.FuncType{},
								Body: &ast.BlockStmt{
									List: []ast.Stmt{setInterrupt()}}}}}}}}}}
}

func (t *translator) createHostInterfaces() []ast.Decl {
	ifaces := map[string][]*ast.Field{}

	seen := set[struct{ module, name string }]{}
	for _, imp := range t.imports {
		if !seen.add(struct{ module, name string }{imp.module, imp.name}) {
			continue
		}

		var typ ast.Expr
		switch imp.kind {
		case externFunction:
			typ = imp.fnType.toAST("v")
		case externTable: // *[]any
			typ = &ast.FuncType{Results: &ast.FieldList{List: []*ast.Field{{Type: &ast.StarExpr{X: &ast.ArrayType{Elt: newID("any")}}}}}}
		case externGlobal: // *type
			typ = &ast.FuncType{Results: &ast.FieldList{List: []*ast.Field{{Type: &ast.StarExpr{X: imp.typ.ident()}}}}}
		case externMemory: // Memory
			typ = &ast.FuncType{Results: &ast.FieldList{List: []*ast.Field{{Type: newID("Memory")}}}}
		}

		ifaces[imp.module] = append(ifaces[imp.module], &ast.Field{
			Names: []*ast.Ident{mangle.ID(imp.name, mangle.Exported)},
			Type:  typ})
	}

	decls := make([]ast.Decl, 0, len(ifaces))
	for _, name := range slices.Sorted(maps.Keys(ifaces)) {
		methods := ifaces[name]
		slices.SortFunc(methods, func(a, b *ast.Field) int {
			return cmp.Compare(a.Names[0].Name, b.Names[0].Name)
		})
		decls = append(decls, &ast.GenDecl{
			Tok: token.TYPE,
			Specs: []ast.Spec{&ast.TypeSpec{
				Assign: 1,
				Name:   mangle.ID(name, mangle.Exported),
				Type:   &ast.InterfaceType{Methods: &ast.FieldList{List: methods}}}}})
	}
	return decls
}

func (t *translator) createMemoryTypes(exported bool) []ast.Decl {
	var decls []ast.Decl
	// Memory interface as a type alias.
	if !*nohost && (exported || t.memory.imported) {
		iface := &ast.InterfaceType{Methods: &ast.FieldList{
			List: []*ast.Field{{
				Names: []*ast.Ident{newID("Slice")},
				Type: &ast.FuncType{
					Results: &ast.FieldList{
						List: []*ast.Field{{Type: &ast.StarExpr{
							X: &ast.ArrayType{Elt: newID("byte")}}}}}},
			}, {
				Names: []*ast.Ident{newID("Grow")},
				Type: &ast.FuncType{
					Params: &ast.FieldList{
						List: []*ast.Field{{
							Names: []*ast.Ident{newID("delta"), newID("max")},
							Type:  newID("int64")}}},
					Results: &ast.FieldList{
						List: []*ast.Field{{Type: newID("int64")}}}}}}}}

		if t.memory.shared {
			iface.Methods.List = append(iface.Methods.List, &ast.Field{
				Names: []*ast.Ident{newID("Waiters")},
				Type: &ast.FuncType{
					Results: &ast.FieldList{
						List: []*ast.Field{{Type: &ast.StarExpr{
							X: &ast.SelectorExpr{X: newID("sync"), Sel: newID("Map")}}}}}}})
		}

		decls = append(decls,
			&ast.GenDecl{
				Tok: token.TYPE,
				Specs: []ast.Spec{&ast.TypeSpec{
					Assign: 1, Name: newID("Memory"), Type: iface}}})
	}
	// Memory structure for owned memory.
	// It is embedded in Module, so its fields are promoted.
	if !t.memory.imported {
		fields := []*ast.Field{{
			Names: []*ast.Ident{t.memory.id},
			Type:  &ast.ArrayType{Elt: newID("byte")}}}
		if t.memory.shared || t.memory.waiters {
			fields = append(fields, &ast.Field{
				Names: []*ast.Ident{newID("waiters")},
				Type:  &ast.StarExpr{X: &ast.SelectorExpr{X: newID("sync"), Sel: newID("Map")}}})
		}
		decls = append(decls, &ast.GenDecl{
			Tok: token.TYPE,
			Specs: []ast.Spec{&ast.TypeSpec{
				Name: newID("wasmMemory"),
				Type: &ast.StructType{Fields: &ast.FieldList{List: fields}}}}})
	}
	// Methods implementing the Memory interface for exported owned memory.
	if !t.memory.imported && exported {
		name := "memory_grow"
		if t.memory.shared {
			name = "atomic_memory_grow"
			needsUnsafe("shared memory")
		}

		recv := &ast.FieldList{List: []*ast.Field{{Names: []*ast.Ident{newID("m")}, Type: &ast.StarExpr{X: newID("wasmMemory")}}}}
		mem := &ast.UnaryExpr{Op: token.AND, X: modSel(t.memory.id)}

		decls = append(decls, &ast.FuncDecl{
			Recv: recv,
			Name: newID("Slice"),
			Type: &ast.FuncType{Results: &ast.FieldList{List: []*ast.Field{{Type: &ast.StarExpr{X: &ast.ArrayType{Elt: newID("byte")}}}}}},
			Body: &ast.BlockStmt{List: []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{mem}}}},
		}, &ast.FuncDecl{
			Recv: recv,
			Name: newID("Grow"),
			Type: &ast.FuncType{
				Params:  &ast.FieldList{List: []*ast.Field{{Names: []*ast.Ident{newID("delta"), newID("max")}, Type: newID("int64")}}},
				Results: &ast.FieldList{List: []*ast.Field{{Type: newID("int64")}}}},
			Body: &ast.BlockStmt{List: []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{&ast.CallExpr{
				Fun: newID(name),
				Args: []ast.Expr{mem, newID("delta"), &ast.CallExpr{
					Fun:  newID("min"),
					Args: []ast.Expr{newID("max"), newID("maxMem")}}}}}}}}})

		if t.memory.shared {
			decls = append(decls, &ast.FuncDecl{
				Recv: recv,
				Name: newID("Waiters"),
				Type: &ast.FuncType{
					Results: &ast.FieldList{List: []*ast.Field{{Type: &ast.StarExpr{X: &ast.SelectorExpr{X: newID("sync"), Sel: newID("Map")}}}}}},
				Body: &ast.BlockStmt{List: []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{
					modSel(newID("waiters"))}}}}})
		}
	}
	return decls
}

func (t *translator) createExportMethods() []ast.Decl {
	var decls []ast.Decl

	names := make([]string, 0, len(t.exports))
	for name := range t.exports {
		names = append(names, name)
	}
	slices.Sort(names)

	for _, name := range names {
		exp := t.exports[name]
		name := mangle.Name(name, mangle.Exported)

		var decl = &ast.FuncDecl{
			Recv: modRecvList,
			Name: ast.NewIdent(name),
			Type: &ast.FuncType{},
			Body: &ast.BlockStmt{}}

		switch exp.kind {
		case externFunction:
			fn := &t.functions[exp.index]
			if !fn.provided && fn.decl.Recv == nil && (fn.hasMod || len(fn.calls) == 0 && fn.ref == nil) {
				fn.decl.Name.Name = name
				fn.makeMethod()
				continue
			}
			decl.Type = fn.typ.toAST("v")
			args := make([]ast.Expr, len(fn.typ.params))
			for i := range fn.typ.params {
				args[i] = localVar(i)
			}
			call := fn.callExpr(args...)
			if len(fn.typ.results) == 0 {
				decl.Body.List = []ast.Stmt{&ast.ExprStmt{X: call}}
			} else {
				decl.Body.List = []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{call}}}
			}
			if fn.provided && fn.hasMod && fn.ref != nil {
				fn.ref.X = modSel(decl.Name)
			}
		case externTable:
			tab := t.tables[exp.index]
			decl.Type.Results = &ast.FieldList{List: []*ast.Field{{Type: &ast.StarExpr{X: &ast.ArrayType{Elt: newID("any")}}}}}
			var ret ast.Expr = modSel(tab.id)
			if !tab.imported {
				ret = &ast.UnaryExpr{Op: token.AND, X: ret}
			}
			decl.Body.List = []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{ret}}}
		case externGlobal:
			g := t.globals[exp.index]
			decl.Type.Results = &ast.FieldList{List: []*ast.Field{{Type: &ast.StarExpr{X: g.typ.ident()}}}}
			var ret ast.Expr = modSel(g.id)
			if !(g.imported && g.mutable) {
				ret = &ast.UnaryExpr{Op: token.AND, X: ret}
			}
			decl.Body.List = []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{ret}}}
		case externMemory:
			decl.Type.Results = &ast.FieldList{List: []*ast.Field{{Type: newID("Memory")}}}
			if t.memory.imported {
				decl.Body.List = []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{modSel(newID("memImp"))}}}
			} else {
				decl.Body.List = []ast.Stmt{&ast.ReturnStmt{Results: []ast.Expr{
					&ast.UnaryExpr{Op: token.AND, X: modSel(newID("wasmMemory"))}}}}
			}
		}

		decls = append(decls, decl)
	}
	return decls
}

func (t *translator) createDylinkConstants() ast.Decl {
	return &ast.FuncDecl{
		Name: newID("DylinkInfo"),
		Type: &ast.FuncType{
			Results: &ast.FieldList{
				List: []*ast.Field{{
					Names: []*ast.Ident{
						newID("memorySize"),
						newID("memoryAlignment"),
						newID("tableSize"),
						newID("tableAlignment")},
					Type: newID("int64")}}}},
		Body: &ast.BlockStmt{
			List: []ast.Stmt{&ast.ReturnStmt{
				Results: []ast.Expr{
					intLit(t.dylink.memorySize),
					intLit(1 << t.dylink.memoryAlignment),
					intLit(t.dylink.tableSize),
					intLit(1 << t.dylink.tableAlignment)}}}}}
}
