package sys

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// The trace file must never hold argv, environment values, paths or error text (#295). The guard is the API's
// shape: no exported function in the tracing files takes a string, an interface or a slice of them, so the only
// way a caller can put text in a span is a SpanName constant. This test fails when someone adds such a function.
// Tracing also adds no signal handler (#294): the files must not import os/signal.
func TestTraceAPITakesNoArbitraryText(t *testing.T) {
	// notWritten are the exceptions, each taking strings that never reach the file.
	notWritten := map[string]bool{"StartTrace": true} // session roots, compared with the trace path
	fset := token.NewFileSet()
	for _, file := range []string{"trace.go", "trace_exec.go", "tracepoll.go", "trace_event.go", "trace_step.go"} {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"os/signal"` {
				t.Errorf("%s imports os/signal; tracing must not handle signals", file)
			}
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() || fn.Type.Params == nil || notWritten[fn.Name.Name] {
				continue
			}
			for _, p := range fn.Type.Params.List {
				if bad(p.Type) {
					t.Errorf("%s: exported %s takes %s, which can carry arbitrary text", file, fn.Name.Name, types(p.Type))
				}
			}
		}
	}
}

func bad(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name == "string" || x.Name == "any"
	case *ast.InterfaceType:
		return true
	case *ast.ArrayType:
		return bad(x.Elt)
	case *ast.Ellipsis:
		return bad(x.Elt)
	}
	return false
}

func types(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return "a composite of them"
}
