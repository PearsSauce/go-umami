package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reCreateTable = regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z_][a-zA-Z0-9_]*)`)
	reReferences  = regexp.MustCompile(`(?i)REFERENCES\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*\(`)
)

type seatMigration struct {
	seat   string
	file   string
	tables []string
	refs   []string
}

func main() {
	if err := selfTest(); err != nil {
		fmt.Fprintf(os.Stderr, "ddlcheck self-test failed: %v\n", err)
		os.Exit(1)
	}
	if err := run("."); err != nil {
		fmt.Fprintf(os.Stderr, "ddlcheck failed:\n%v\n", err)
		os.Exit(1)
	}
	fmt.Println("ddlcheck: OK (AllModules order, cross-seat FK graph, and module.go fx boundary verified)")
}

// selfTest 用合成违规样本验证扫描器能稳定捕获跨座建表倒置，防止扫描器静默失效（通则 §9.1）。
func selfTest() error {
	order := map[string]int{"workspace.website": 0, "iam.user": 1}
	migs := []seatMigration{
		{seat: "iam.user", file: "synthetic/001_users.sql", tables: []string{"iam_users"}},
		{seat: "workspace.website", file: "synthetic/001_websites.sql", tables: []string{"workspace_websites"}, refs: []string{"iam_users"}},
	}
	if err := validateOrder(order, migs); err == nil {
		return fmt.Errorf("expected cross-seat order violation to be rejected")
	}
	return nil
}

func run(root string) error {
	order, err := parseAllModulesOrder(filepath.Join(root, "cmd", "fx", "modules.go"))
	if err != nil {
		return err
	}
	if len(order) == 0 {
		return fmt.Errorf("scanner blind: no modules found in cmd/fx/modules.go")
	}

	var violations []string
	var migs []seatMigration

	// 1. 校验 internal/<域>/<座> 内仅 module.go 允许出现 fx. 标记（通则 §1.4）。
	// 2. 收集全部 migrations/*.sql 的建表与 REFERENCES 边。
	internalRoot := filepath.Join(root, "internal")
	err = filepath.WalkDir(internalRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(internalRoot, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) < 3 {
			return nil
		}
		seat := parts[0] + "." + parts[1]

		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") && filepath.Base(path) != "module.go" {
			if hasFxImport(path) {
				violations = append(violations, fmt.Sprintf("%s: fx import is only allowed in module.go", path))
			}
		}

		if strings.Contains(filepath.ToSlash(rel), "/infrastructure/repository/migrations/") && strings.HasSuffix(path, ".sql") {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			m := seatMigration{seat: seat, file: path}
			for _, match := range reCreateTable.FindAllStringSubmatch(string(raw), -1) {
				m.tables = append(m.tables, strings.ToLower(match[1]))
			}
			for _, match := range reReferences.FindAllStringSubmatch(string(raw), -1) {
				m.refs = append(m.refs, strings.ToLower(match[1]))
			}
			migs = append(migs, m)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if len(migs) == 0 {
		return fmt.Errorf("scanner blind: zero migrations discovered under internal/")
	}
	if err := validateOrder(order, migs); err != nil {
		violations = append(violations, err.Error())
	}
	if len(violations) > 0 {
		return fmt.Errorf("%s", strings.Join(violations, "\n"))
	}
	return nil
}

func parseAllModulesOrder(path string) (map[string]int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	aliasToSeat := map[string]string{}
	for _, imp := range file.Imports {
		importPath := strings.Trim(imp.Path.Value, `"`)
		idx := strings.Index(importPath, "/internal/")
		if idx < 0 {
			continue
		}
		seg := strings.Split(importPath[idx+len("/internal/"):], "/")
		if len(seg) != 2 {
			continue
		}
		seat := seg[0] + "." + seg[1]
		alias := seg[1]
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		aliasToSeat[alias] = seat
	}

	order := map[string]int{}
	seq := 0
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Module" {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if seat, found := aliasToSeat[ident.Name]; found {
			order[seat] = seq
			seq++
		}
		return true
	})
	return order, nil
}

func validateOrder(order map[string]int, migs []seatMigration) error {
	tableOwner := map[string]string{}
	var errs []string

	for _, m := range migs {
		if _, ok := order[m.seat]; !ok {
			errs = append(errs, fmt.Sprintf("%s: seat %q has migrations but is not registered in cmd/fx/modules.go AllModules", m.file, m.seat))
		}
		for _, tbl := range m.tables {
			if prev, exists := tableOwner[tbl]; exists && prev != m.seat {
				errs = append(errs, fmt.Sprintf("%s: table %q already owned by seat %q", m.file, tbl, prev))
			}
			tableOwner[tbl] = m.seat
		}
	}

	for _, m := range migs {
		myOrder, myOK := order[m.seat]
		if !myOK {
			continue
		}
		for _, ref := range m.refs {
			owner, ok := tableOwner[ref]
			if !ok || owner == m.seat {
				continue
			}
			ownerOrder, ownerOK := order[owner]
			if !ownerOK || ownerOrder > myOrder {
				errs = append(errs, fmt.Sprintf("%s: seat %q (order=%d) references %q owned by %q (order=%d), referenced seat must appear earlier in AllModules", m.file, m.seat, myOrder, ref, owner, ownerOrder))
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}

func hasFxImport(path string) bool {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
	if err != nil {
		return false
	}
	for _, imp := range file.Imports {
		if strings.Trim(imp.Path.Value, `"`) == "go.uber.org/fx" {
			return true
		}
	}
	return false
}
