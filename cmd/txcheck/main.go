package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

// txcheck 以纯 go/ast 执行事务上下文传播静态检查（规范 §10.1）。
// 1. 识别直接调用 database.MustTx / inTx 的仓储方法集合；
// 2. 识别 RunTx / RunReadTx / RunReplicaReadTx 闭包入参作为带事务上下文源；
// 3. 只报能证明将裸 ctx（如 context.Background / c.Request().Context() 或自身拿来开 RunTx 的入口参数）
//    直接传入要求事务方法的调用点，支持 // txcheck:ignore <理由> 显式豁免。
func main() {
	if err := selfTest(); err != nil {
		fmt.Fprintf(os.Stderr, "txcheck self-test failed: %v\n", err)
		os.Exit(1)
	}
	stats, violations, err := scanRepo(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "txcheck error: %v\n", err)
		os.Exit(1)
	}
	if stats.mustTxDefs == 0 || stats.runTxDefs == 0 || stats.txRequiredMethods == 0 || stats.txBoundaries == 0 {
		fmt.Fprintf(os.Stderr, "txcheck scanner blind: %+v\n", stats)
		os.Exit(1)
	}
	if len(violations) > 0 {
		fmt.Fprintf(os.Stderr, "txcheck failed:\n%s\n", strings.Join(violations, "\n"))
		os.Exit(1)
	}
	fmt.Printf("txcheck: OK (tx-required methods=%d, tx boundaries=%d, bare-ctx violations=0)\n", stats.txRequiredMethods, stats.txBoundaries)
}

type scanStats struct {
	mustTxDefs        int
	runTxDefs         int
	txRequiredMethods int
	txBoundaries      int
}

func selfTest() error {
	src := `package sample
import "context"
type Repo struct{}
func (r *Repo) Create(ctx context.Context) error { _, _ = inTx(ctx); return nil }
func BadHandler(r *Repo) error {
	return r.Create(context.Background())
}`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "synthetic.go", src, parser.ParseComments)
	if err != nil {
		return err
	}
	reqMethods := map[string]bool{}
	collectTxRequired(file, reqMethods)
	if !reqMethods["Create"] {
		return fmt.Errorf("self-test failed to detect tx-required method Create")
	}
	viol := checkBareCtxCalls(fset, file, "synthetic.go", reqMethods)
	if len(viol) == 0 {
		return fmt.Errorf("self-test failed to detect bare context.Background() passed to Create")
	}
	return nil
}

func scanRepo(root string) (scanStats, []string, error) {
	var stats scanStats
	reqMethods := map[string]bool{}
	type parsedFile struct {
		path string
		fset *token.FileSet
		file *ast.File
	}
	var parsed []parsedFile

	dirs := []string{filepath.Join(root, "shared"), filepath.Join(root, "internal")}
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return walkErr
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				if fn.Recv == nil && fn.Name.Name == "MustTx" {
					stats.mustTxDefs++
				}
				if fn.Recv == nil && (fn.Name.Name == "RunTx" || fn.Name.Name == "RunReadTx" || fn.Name.Name == "RunReplicaReadTx") {
					stats.runTxDefs++
				}
			}
			collectTxRequired(file, reqMethods)
			stats.txBoundaries += countTxBoundaries(file)
			parsed = append(parsed, parsedFile{path: path, fset: fset, file: file})
			return nil
		})
		if err != nil {
			return stats, nil, err
		}
	}
	stats.txRequiredMethods = len(reqMethods)

	var violations []string
	for _, pf := range parsed {
		violations = append(violations, checkBareCtxCalls(pf.fset, pf.file, pf.path, reqMethods)...)
	}
	return stats, violations, nil
}

func collectTxRequired(file *ast.File, reqMethods map[string]bool) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Recv == nil {
			continue
		}
		usesGuard := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				if fun.Name == "inTx" {
					usesGuard = true
				}
			case *ast.SelectorExpr:
				if fun.Sel.Name == "MustTx" {
					usesGuard = true
				}
			}
			return !usesGuard
		})
		if usesGuard {
			reqMethods[fn.Name.Name] = true
		}
	}
}

func countTxBoundaries(file *ast.File) int {
	count := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isRunTxCall(call) {
			count++
		}
		return true
	})
	return count
}

func isRunTxCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "RunTx", "RunReadTx", "RunReplicaReadTx":
		return true
	default:
		return false
	}
}

func checkBareCtxCalls(fset *token.FileSet, file *ast.File, path string, reqMethods map[string]bool) []string {
	ignoreLines := map[int]bool{}
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if idx := strings.Index(c.Text, "txcheck:ignore"); idx >= 0 {
				reason := strings.TrimSpace(c.Text[idx+len("txcheck:ignore"):])
				if reason != "" {
					ignoreLines[fset.Position(c.Pos()).Line] = true
				}
			}
		}
	}

	var violations []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		// 收集本函数中显式传入 Run*Tx 的外层参数名（这些参数本身就是裸入口 ctx）。
		bareParams := map[string]bool{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isRunTxCall(call) || len(call.Args) == 0 {
				return true
			}
			if ident, ok := call.Args[0].(*ast.Ident); ok {
				bareParams[ident.Name] = true
			}
			return true
		})

		// 递归遍历函数体，记录 Run*Tx 闭包参数为合法事务 ctx。
		var walk func(node ast.Node, txVars map[string]bool)
		walk = func(node ast.Node, txVars map[string]bool) {
			if node == nil {
				return
			}
			ast.Inspect(node, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if isRunTxCall(call) && len(call.Args) >= 3 {
					if lit, ok := call.Args[2].(*ast.FuncLit); ok {
						inner := make(map[string]bool, len(txVars)+1)
						for k, v := range txVars {
							inner[k] = v
						}
						if lit.Type.Params != nil && len(lit.Type.Params.List) > 0 && len(lit.Type.Params.List[0].Names) > 0 {
							inner[lit.Type.Params.List[0].Names[0].Name] = true
						}
						walk(lit.Body, inner)
						return false
					}
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !reqMethods[sel.Sel.Name] || len(call.Args) == 0 {
					return true
				}
				line := fset.Position(call.Pos()).Line
				if ignoreLines[line] {
					return true
				}
				arg := call.Args[0]
				if isProvablyBareCtx(arg, bareParams, txVars) {
					violations = append(violations, fmt.Sprintf("%s:%d: call to tx-required method %s receives provably bare context", path, line, sel.Sel.Name))
				}
				return true
			})
		}
		walk(fn.Body, map[string]bool{})
	}
	return violations
}

func isProvablyBareCtx(expr ast.Expr, bareParams, txVars map[string]bool) bool {
	switch v := expr.(type) {
	case *ast.Ident:
		if txVars[v.Name] {
			return false
		}
		return bareParams[v.Name]
	case *ast.CallExpr:
		sel, ok := v.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		switch sel.Sel.Name {
		case "Background", "TODO", "Context":
			return true
		}
	}
	return false
}
