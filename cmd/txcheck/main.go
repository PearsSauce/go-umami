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
// 1. 识别直接调用 database.MustTx / inTx 的仓储方法集合，并通过不动点传播扩展至直接透传 ctx 参数的包装函数；
// 2. 扫描范围覆盖 shared/、internal/ 与组合根 cmd/fx/；
// 3. 拦截将裸 ctx（如 context.Background / c.Request().Context() 或自身拿来开 RunTx 的入口参数）
//    直接传入要求事务方法/函数的调用点，支持 // txcheck:ignore <理由> 显式豁免。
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
func (r *Repo) createHelper(ctx context.Context) error { return r.Create(ctx) }
func BadHandler(r *Repo) error {
	return r.Create(context.Background())
}
func BadTransitiveHandler(r *Repo) error {
	return r.createHelper(context.Background())
}`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "synthetic.go", src, parser.ParseComments)
	if err != nil {
		return err
	}
	reqExported := map[string]bool{}
	reqLocal := map[string]map[string]bool{}
	pf := parsedFile{path: "synthetic.go", pkgDir: "synthetic", fset: fset, file: file}
	collectTxRequired(pf, reqExported, reqLocal)
	propagateTxRequired([]parsedFile{pf}, reqExported, reqLocal)
	if !reqExported["Create"] || !reqLocal["synthetic"]["createHelper"] {
		return fmt.Errorf("self-test failed to detect direct/transitive tx-required methods: exp=%+v loc=%+v", reqExported, reqLocal)
	}
	viol := checkBareCtxCalls(pf, reqExported, reqLocal)
	if len(viol) < 2 {
		return fmt.Errorf("self-test failed to detect both direct and transitive bare context calls: %v", viol)
	}
	return nil
}

type parsedFile struct {
	path   string
	pkgDir string
	fset   *token.FileSet
	file   *ast.File
}

func scanRepo(root string) (scanStats, []string, error) {
	var stats scanStats
	reqExported := map[string]bool{}
	reqLocal := map[string]map[string]bool{}
	var parsed []parsedFile

	dirs := []string{
		filepath.Join(root, "shared"),
		filepath.Join(root, "internal"),
		filepath.Join(root, "cmd", "fx"),
	}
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
			pf := parsedFile{path: path, pkgDir: filepath.Dir(path), fset: fset, file: file}
			collectTxRequired(pf, reqExported, reqLocal)
			stats.txBoundaries += countTxBoundaries(file)
			parsed = append(parsed, pf)
			return nil
		})
		if err != nil {
			return stats, nil, err
		}
	}
	propagateTxRequired(parsed, reqExported, reqLocal)
	totalLocal := 0
	for _, m := range reqLocal {
		totalLocal += len(m)
	}
	stats.txRequiredMethods = len(reqExported) + totalLocal

	var violations []string
	for _, pf := range parsed {
		violations = append(violations, checkBareCtxCalls(pf, reqExported, reqLocal)...)
	}
	return stats, violations, nil
}

func markTxRequired(pkgDir, name string, reqExported map[string]bool, reqLocal map[string]map[string]bool) bool {
	if ast.IsExported(name) {
		if reqExported[name] {
			return false
		}
		reqExported[name] = true
		return true
	}
	if reqLocal[pkgDir] == nil {
		reqLocal[pkgDir] = map[string]bool{}
	}
	if reqLocal[pkgDir][name] {
		return false
	}
	reqLocal[pkgDir][name] = true
	return true
}

func isTxRequired(pkgDir, name string, reqExported map[string]bool, reqLocal map[string]map[string]bool) bool {
	if ast.IsExported(name) {
		return reqExported[name]
	}
	return reqLocal[pkgDir][name]
}

func collectTxRequired(pf parsedFile, reqExported map[string]bool, reqLocal map[string]map[string]bool) {
	for _, decl := range pf.file.Decls {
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
			markTxRequired(pf.pkgDir, fn.Name.Name, reqExported, reqLocal)
		}
	}
}

// propagateTxRequired 以不动点迭代向上传递事务需求：
// 导出方法跨包通过接口名匹配，非导出函数/方法严格限定在同一包目录内匹配，消除跨包同名误报。
func propagateTxRequired(files []parsedFile, reqExported map[string]bool, reqLocal map[string]map[string]bool) {
	changed := true
	for changed {
		changed = false
		for _, pf := range files {
			for _, decl := range pf.file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil || fn.Type.Params == nil || len(fn.Type.Params.List) == 0 {
					continue
				}
				name := fn.Name.Name
				if isTxRequired(pf.pkgDir, name, reqExported, reqLocal) ||
					name == "inTx" || name == "MustTx" || name == "RunTx" || name == "RunReadTx" || name == "RunReplicaReadTx" {
					continue
				}
				ctxParam := firstContextParamName(fn.Type.Params.List)
				if ctxParam == "" {
					continue
				}
				opensTxOnParam := false
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || !isRunTxCall(call) || len(call.Args) == 0 {
						return true
					}
					if id, ok := call.Args[0].(*ast.Ident); ok && id.Name == ctxParam {
						opensTxOnParam = true
						return false
					}
					return true
				})
				if opensTxOnParam {
					continue
				}
				if forwardsCtxToTxRequired(pf.pkgDir, fn.Body, ctxParam, reqExported, reqLocal) {
					if markTxRequired(pf.pkgDir, name, reqExported, reqLocal) {
						changed = true
					}
				}
			}
		}
	}
}

func firstContextParamName(params []*ast.Field) string {
	for _, field := range params {
		sel, ok := field.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Context" {
			continue
		}
		if len(field.Names) > 0 && field.Names[0].Name != "_" {
			return field.Names[0].Name
		}
	}
	return ""
}

func forwardsCtxToTxRequired(pkgDir string, body *ast.BlockStmt, ctxParam string, reqExported map[string]bool, reqLocal map[string]map[string]bool) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isRunTxCall(call) {
			return false
		}
		callee := calledFuncName(call)
		if callee != "" && isTxRequired(pkgDir, callee, reqExported, reqLocal) && len(call.Args) > 0 {
			if id, ok := call.Args[0].(*ast.Ident); ok && id.Name == ctxParam {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func calledFuncName(call *ast.CallExpr) string {
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name
	case *ast.Ident:
		return f.Name
	default:
		return ""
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

func checkBareCtxCalls(pf parsedFile, reqExported map[string]bool, reqLocal map[string]map[string]bool) []string {
	fset := pf.fset
	file := pf.file
	path := pf.path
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
				callee := calledFuncName(call)
				if callee == "" || !isTxRequired(pf.pkgDir, callee, reqExported, reqLocal) || len(call.Args) == 0 {
					return true
				}
				line := fset.Position(call.Pos()).Line
				if ignoreLines[line] {
					return true
				}
				arg := call.Args[0]
				if isProvablyBareCtx(arg, bareParams, txVars) {
					violations = append(violations, fmt.Sprintf("%s:%d: call to tx-required func/method %s receives provably bare context", path, line, callee))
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
