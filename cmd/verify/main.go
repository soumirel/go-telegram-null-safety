// verify checks completeness of the generator: all structs and fields from models
// should have corresponding wrappers and getters.
package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func main() {
	modelsPath := ""
	wrapPath := ""
	if len(os.Args) > 1 {
		modelsPath = os.Args[1]
	}
	if len(os.Args) > 2 {
		wrapPath = os.Args[2]
	}
	if modelsPath == "" {
		gopath := os.Getenv("GOPATH")
		if gopath == "" {
			gopath = filepath.Join(os.Getenv("HOME"), "go")
		}
		modelsPath = filepath.Join(gopath, "pkg", "mod", "github.com", "go-telegram", "bot@v1.19.0", "models")
	}
	modelsPath = strings.TrimSuffix(modelsPath, "/")
	if wrapPath == "" {
		wrapPath = "wrap/wrap_gen.go"
	}

	structs, totalFields, err := parseModelsStructs(modelsPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing models: %v\n", err)
		os.Exit(1)
	}

	generated, err := parseGeneratedWrappers(wrapPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing generated: %v\n", err)
		os.Exit(1)
	}

	// Compare
	var missingStructs, missingGetters []string
	for name, modelFields := range structs {
		if _, ok := generated[name]; !ok {
			missingStructs = append(missingStructs, name)
			continue
		}
		for _, f := range modelFields {
			getter := "Get" + f
			if !contains(generated[name], getter) {
				missingGetters = append(missingGetters, name+"."+getter)
			}
		}
	}

	ok := true
	if len(missingStructs) > 0 {
		fmt.Printf("Missing wrapper structs (%d): %s\n", len(missingStructs), strings.Join(missingStructs, ", "))
		ok = false
	}
	if len(missingGetters) > 0 {
		fmt.Printf("Missing getters (%d): %s\n", len(missingGetters), strings.Join(missingGetters[:min(10, len(missingGetters))], ", "))
		if len(missingGetters) > 10 {
			fmt.Printf("  ... and %d more\n", len(missingGetters)-10)
		}
		ok = false
	}

	if ok {
		fmt.Printf("OK: %d structs, %d fields - all covered\n", len(structs), totalFields)
	}
	if !ok {
		os.Exit(1)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func contains(s []string, x string) bool {
	for _, v := range s {
		if v == x {
			return true
		}
	}
	return false
}

func parseGeneratedWrappers(path string) (map[string][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	result := make(map[string][]string)
	reWrapper := regexp.MustCompile(`^type (\w+)Wrapper struct`)
	reGetter := regexp.MustCompile(`^func \(w \*\w+Wrapper\) (Get\w+)\(\)`)

	var curStruct string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if m := reWrapper.FindStringSubmatch(line); m != nil {
			curStruct = strings.TrimSuffix(m[1], "Wrapper")
			if curStruct == "" {
				curStruct = m[1]
			}
			// Register wrapper even if it has no getters (empty structs)
			if _, ok := result[curStruct]; !ok {
				result[curStruct] = nil
			}
		}
		if m := reGetter.FindStringSubmatch(line); m != nil && curStruct != "" {
			result[curStruct] = append(result[curStruct], m[1])
		}
	}
	return result, scanner.Err()
}

func parseModelsStructs(modelsPath string) (map[string][]string, int, error) {
	entries, err := os.ReadDir(modelsPath)
	if err != nil {
		return nil, 0, err
	}

	fset := token.NewFileSet()
	structs := make(map[string][]string)
	totalFields := 0

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		fpath := filepath.Join(modelsPath, e.Name())
		f, err := parser.ParseFile(fset, fpath, nil, 0)
		if err != nil {
			return nil, 0, err
		}

		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok || st.Fields == nil {
					continue
				}

				name := ts.Name.Name
				var fieldNames []string
				for _, fl := range st.Fields.List {
					for _, n := range fl.Names {
						fieldNames = append(fieldNames, n.Name)
						totalFields++
					}
					if len(fl.Names) == 0 {
						// Embedded field
						embName := typeName(fl.Type)
						if embName != "" {
							fieldNames = append(fieldNames, embName)
							totalFields++
						}
					}
				}
				structs[name] = fieldNames
			}
		}
	}
	return structs, totalFields, nil
}

func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	default:
		return ""
	}
}
