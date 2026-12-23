package main

import (
	"fmt"
	"go/ast"
	"strconv"
)

type wasmType byte

const (
	i32 wasmType = 127 - iota
	i64
	f32
	f64
	funcref   wasmType = 0x70
	externref wasmType = 0x6f
)

func (t wasmType) ref() bool {
	return t == funcref || t == externref
}

func (t wasmType) check() error {
	switch t {
	case i32, i64, f32, f64, funcref, externref:
		return nil
	default:
		return fmt.Errorf("unsupported type: 0x%02X", byte(t))
	}
}

func (t wasmType) ident() *ast.Ident {
	switch t {
	case i32:
		return newID("int32")
	case i64:
		return newID("int64")
	case f32:
		return newID("float32")
	case f64:
		return newID("float64")
	case funcref, externref:
		return newID("any")
	}
	panic(fmt.Sprintf("unsupported type: 0x%02X", byte(t)))
}

type funcType struct {
	params  string // wasmType of parameters
	results string // wasmType of results
}

func (t funcType) check() error {
	for _, t := range []byte(t.params) {
		if err := wasmType(t).check(); err != nil {
			return err
		}
	}
	for _, t := range []byte(t.results) {
		if err := wasmType(t).check(); err != nil {
			return err
		}
	}
	return nil
}

func (t funcType) toAST(prefix string) *ast.FuncType {
	return &ast.FuncType{
		Params:  paramsToAST(t.params, prefix),
		Results: resultsToAST(t.results),
	}
}

func (t funcType) toASTWithMod() *ast.FuncType {
	ft := t.toAST("v")
	ft.Params.List = append([]*ast.Field{modField}, ft.Params.List...)
	return ft
}

func paramsToAST(types, prefix string) *ast.FieldList {
	if prefix != "" && len(types) > 0 {
		var list stack[*ast.Field]
		for i, t := range []byte(types) {
			id := newID(prefix + strconv.Itoa(i))
			if i > 0 && t == types[i-1] {
				(*list.top()).Names = append((*list.top()).Names, id)
			} else {
				list.append(&ast.Field{
					Names: []*ast.Ident{id},
					Type:  wasmType(t).ident()})
			}
		}
		return &ast.FieldList{List: list}
	}

	list := make([]*ast.Field, len(types))
	for i, t := range []byte(types) {
		list[i] = &ast.Field{Type: wasmType(t).ident()}
	}
	return &ast.FieldList{List: list}
}

func resultsToAST(types string) *ast.FieldList {
	if len(types) == 0 {
		return nil
	}
	list := make([]*ast.Field, len(types))
	for i, t := range []byte(types) {
		list[i] = &ast.Field{Type: wasmType(t).ident()}
	}
	return &ast.FieldList{List: list}
}

type externKind byte

const (
	externFunction externKind = iota
	externTable
	externMemory
	externGlobal
)

type importDef struct {
	module string
	name   string
	kind   externKind
	fnType funcType
	typ    wasmType
	index  int
}

type tableDef struct {
	id       *ast.Ident
	imported bool
	is64     bool
	min      uint64
	max      uint64
}

func (m *tableDef) stype() string {
	if m.is64 {
		return "int64"
	}
	return "int32"
}

type memoryDef struct {
	id       *ast.Ident
	selector ast.Expr
	imported bool
	shared   bool
	waiters  bool
	is64     bool
	min      uint64
	max      uint64
}

func (m *memoryDef) stype() string {
	if m.is64 {
		return "int64"
	}
	return "int32"
}

func (m *memoryDef) utype() string {
	return "u" + m.stype()
}

type globalDef struct {
	id       *ast.Ident
	typ      wasmType
	mutable  bool
	imported bool
	init     ast.Expr
}

type export struct {
	kind  externKind
	index int
}

type elemSegment struct {
	init    []ast.Expr
	index   uint32
	offset  ast.Expr
	passive bool
	declive bool
}

type dataSegment struct {
	init    []byte
	offset  ast.Expr
	embed   *ast.ParenExpr
	passive bool
	merged  bool
}

type nameSubsection byte

const (
	nameModule nameSubsection = iota
	nameFunction
	nameLocal
	nameLabel
	nameType
	nameTable
	nameMemory
	nameGlobal
	nameElem
	nameData
)

type dylinkKind int

const dylinkMemInfo dylinkKind = 1

type dylinkDef struct {
	memorySize      int64
	memoryAlignment int64
	tableSize       int64
	tableAlignment  int64
}
