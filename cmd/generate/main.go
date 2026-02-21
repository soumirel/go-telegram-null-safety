package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	modelsPath := flag.String("models", "", "Path to github.com/go-telegram/bot/models package")
	output := flag.String("output", "", "Output file path")
	flag.Parse()

	if *modelsPath == "" || *output == "" {
		fmt.Fprintln(os.Stderr, "Usage: go run main.go -models <path-to-models> -output <output.go>")
		os.Exit(1)
	}

	// If models path is a module import path, resolve it via go list
	path := *modelsPath
	if strings.Contains(path, "github.com/") && !filepath.IsAbs(path) && !strings.HasPrefix(path, ".") {
		path = resolveModulePath(path)
	}

	structs, err := parseModels(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing models: %v\n", err)
		os.Exit(1)
	}

	code := generateWrappers(structs, path)
	if err := os.WriteFile(*output, []byte(code), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error writing output: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Generated %s with %d wrapper types\n", *output, len(structs))
}

func resolveModulePath(importPath string) string {
	// Use go list to find module directory
	// e.g. github.com/go-telegram/bot/models -> module github.com/go-telegram/bot, subdir models
	parts := strings.Split(importPath, "/")
	if len(parts) < 3 {
		return importPath
	}
	// Find "models" in path to get module root
	modulePath := importPath
	subpath := ""
	if idx := strings.Index(importPath, "/models"); idx > 0 {
		modulePath = importPath[:idx]
		subpath = "models"
	}
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", modulePath)
	cmd.Env = append(os.Environ(), "GO111MODULE=on")
	out, err := cmd.Output()
	if err != nil {
		return importPath
	}
	modDir := strings.TrimSpace(string(out))
	if subpath != "" {
		fullPath := filepath.Join(modDir, subpath)
		if info, err := os.Stat(fullPath); err == nil && info.IsDir() {
			return fullPath
		}
	}
	return modDir
}

type StructField struct {
	Name string
	Type string // Go type expression
	// Resolved info
	IsPointer   bool   // *T
	IsSlice     bool   // []T
	IsMap       bool   // map[K]V
	IsBasic     bool   // int, string, bool, etc.
	IsStruct    bool   // T (value struct)
	ElementType string // For *T -> T, []T -> T
	IsInterface bool
	IsChan      bool
	NeedWrapper bool // Generate Get* returning wrapper
}

type StructInfo struct {
	Name   string
	Fields []StructField
}

func parseModels(modelsPath string) ([]StructInfo, error) {
	info, err := os.Stat(modelsPath)
	if err != nil {
		return nil, fmt.Errorf("models path: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("models path must be a directory")
	}

	entries, err := os.ReadDir(modelsPath)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	var structs []StructInfo
	knownStructs := make(map[string]bool)

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		fpath := filepath.Join(modelsPath, e.Name())
		f, err := parser.ParseFile(fset, fpath, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", fpath, err)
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
				if !ok {
					continue
				}
				name := ts.Name.Name
				// Skip interfaces, type aliases that aren't structs
				if st.Fields == nil {
					continue
				}

				fields := parseFields(st.Fields)
				// Include empty structs too - they may be referenced as *ForumTopicClosed etc.
				if len(fields) == 0 {
					// Empty struct - add to structs so we have wrapper, constructor for nil
					knownStructs[name] = true
					structs = append(structs, StructInfo{Name: name, Fields: nil})
					continue
				}

				// Check if struct has any wrapper-worthy fields
				hasWrappable := false
				for _, f := range fields {
					if f.NeedWrapper || f.IsPointer || f.IsStruct {
						hasWrappable = true
						break
					}
				}
				if !hasWrappable && !knownStructs[name] {
					// Still include for consistency - might be referenced
				}

				knownStructs[name] = true
				structs = append(structs, StructInfo{Name: name, Fields: fields})
			}
		}
	}

	// Deduplicate by name (structs can be declared in multiple files in different packages - we have one package)
	byName := make(map[string]StructInfo)
	for _, s := range structs {
		byName[s.Name] = s
	}
	structs = nil
	for _, s := range byName {
		structs = append(structs, s)
	}
	sort.Slice(structs, func(i, j int) bool { return structs[i].Name < structs[j].Name })
	return structs, nil
}

func parseFields(fl *ast.FieldList) []StructField {
	if fl == nil {
		return nil
	}
	var fields []StructField
	for _, f := range fl.List {
		typeStr := exprToString(f.Type)
		sf := StructField{
			Name: "",
			Type: typeStr,
		}
		if len(f.Names) > 0 {
			sf.Name = f.Names[0].Name
		} else {
			// Embedded field - use type name
			sf.Name = typeNameFromExpr(f.Type)
			if sf.Name == "" {
				continue
			}
		}

		// Analyze type
		switch t := f.Type.(type) {
		case *ast.StarExpr:
			sf.IsPointer = true
			sf.ElementType = exprToString(t.X)
			sf.NeedWrapper = isStructType(t.X)
		case *ast.ArrayType:
			sf.IsSlice = true
			sf.ElementType = exprToString(t.Elt)
			sf.NeedWrapper = false // slices return as-is
		case *ast.MapType:
			sf.IsMap = true
			sf.NeedWrapper = false
		case *ast.Ident:
			if builtinTypes[t.Name] {
				sf.IsBasic = true
			} else {
				sf.IsStruct = true
				sf.NeedWrapper = true
				sf.ElementType = t.Name
			}
		case *ast.SelectorExpr:
			sf.IsStruct = true
			sf.NeedWrapper = true
			sf.ElementType = exprToString(t)
		case *ast.InterfaceType:
			sf.IsInterface = true
			sf.NeedWrapper = false
		case *ast.ChanType:
			sf.IsChan = true
		default:
			sf.IsBasic = true
		}
		fields = append(fields, sf)
	}
	return fields
}

func exprToString(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + exprToString(t.X)
	case *ast.SelectorExpr:
		return exprToString(t.X) + "." + t.Sel.Name
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + exprToString(t.Elt)
		}
		return "[" + exprToString(t.Len) + "]" + exprToString(t.Elt)
	case *ast.MapType:
		return "map[" + exprToString(t.Key) + "]" + exprToString(t.Value)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.ChanType:
		return "chan " + exprToString(t.Value)
	default:
		return "interface{}"
	}
}

func typeNameFromExpr(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return typeNameFromExpr(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	default:
		return ""
	}
}

func isStructType(e ast.Expr) bool {
	switch e.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		return true
	default:
		return false
	}
}

func generateWrappers(structs []StructInfo, _ string) string {
	var b strings.Builder
	b.WriteString("// Code generated by go-telegram-null-safety. DO NOT EDIT.\n\n")
	b.WriteString("package wrap\n\n")

	// Build set of all struct names for wrapper lookup
	structNames := make(map[string]bool)
	for _, s := range structs {
		structNames[s.Name] = true
	}

	// Collect external package imports (io, etc.)
	imports := map[string]bool{"github.com/go-telegram/bot/models": true}
	collectImports := func(t string) {
		t = strings.TrimPrefix(t, "[]")
		t = strings.TrimPrefix(t, "*")
		if idx := strings.Index(t, "."); idx > 0 {
			pkg := t[:idx]
			if pkg != "models" && !builtinTypes[pkg] {
				imports[pkg] = true
			}
		}
	}
	for _, s := range structs {
		for _, f := range s.Fields {
			collectImports(f.Type)
		}
	}
	// Write imports (sorted for deterministic output)
	importList := make([]string, 0, len(imports))
	for imp := range imports {
		importList = append(importList, imp)
	}
	sort.Strings(importList)
	b.WriteString("import (\n")
	for _, imp := range importList {
		b.WriteString("\t\"" + imp + "\"\n")
	}
	b.WriteString(")\n\n")

	for _, s := range structs {
		genStructWrapper(&b, s, structNames)
	}

	return b.String()
}

func genStructWrapper(b *strings.Builder, s StructInfo, structNames map[string]bool) {
	wrapperName := s.Name + "Wrapper"

	b.WriteString("// " + wrapperName + " provides null-safe accessors for models." + s.Name + "\n")
	b.WriteString("type " + wrapperName + " struct{ inner *models." + s.Name + " }\n\n")

	// Constructor
	b.WriteString("// " + s.Name + " creates a null-safe wrapper. If u is nil, all Get* methods return zero values.\n")
	b.WriteString("func " + s.Name + "(u *models." + s.Name + ") *" + wrapperName + " {\n")
	b.WriteString("\treturn &" + wrapperName + "{inner: u}\n")
	b.WriteString("}\n\n")

	// Unwrap to get original
	b.WriteString("// Inner returns the underlying models." + s.Name + " or nil.\n")
	b.WriteString("func (w *" + wrapperName + ") Inner() *models." + s.Name + " {\n")
	b.WriteString("\tif w == nil { return nil }\n")
	b.WriteString("\treturn w.inner\n")
	b.WriteString("}\n\n")

	for _, f := range s.Fields {
		getterName := "Get" + f.Name
		b.WriteString("// " + getterName + " returns " + f.Name + ". Returns zero value if wrapper or field is nil.\n")
		b.WriteString("func (w *" + wrapperName + ") " + getterName + "() ")
		genGetterReturn(b, f, structNames)
		b.WriteString(" {\n")
		b.WriteString("\tif w == nil || w.inner == nil { ")
		genZeroReturn(b, f, structNames)
		b.WriteString(" }\n")

		// Element type without package prefix for wrapper lookup
		elemName := baseTypeName(f.ElementType)

		if f.NeedWrapper && f.IsPointer && structNames[elemName] {
			// *T -> TWrapper via constructor T(ptr)
			b.WriteString("\tif w.inner." + f.Name + " == nil { return " + elemName + "(nil) }\n")
			b.WriteString("\treturn " + elemName + "(w.inner." + f.Name + ")\n")
		} else if f.NeedWrapper && f.IsStruct && structNames[elemName] {
			// T (value) -> TWrapper via constructor T(&field)
			b.WriteString("\treturn " + elemName + "(&w.inner." + f.Name + ")\n")
		} else if f.IsPointer && structNames[elemName] {
			// *T where T is struct - return wrapper
			b.WriteString("\treturn " + elemName + "(w.inner." + f.Name + ")\n")
		} else if f.IsPointer && !structNames[elemName] {
			// *T where T is not a struct - return value (dereference), zero when nil
			if builtinTypes[elemName] {
				// *bool, *string etc - return value or zero
				b.WriteString("\tif w.inner." + f.Name + " == nil { ")
				genZeroReturn(b, f, structNames)
				b.WriteString(" }\n")
				b.WriteString("\treturn *w.inner." + f.Name + "\n")
			} else {
				// *OtherType - return as-is (pointer), nil when absent
				b.WriteString("\treturn w.inner." + f.Name + "\n")
			}
		} else if f.IsSlice || f.IsMap || f.IsInterface {
			b.WriteString("\treturn w.inner." + f.Name + "\n")
		} else {
			b.WriteString("\treturn w.inner." + f.Name + "\n")
		}
		b.WriteString("}\n\n")
	}
}

// baseTypeName returns the type name without package prefix (e.g. "models.Message" -> "Message")
func baseTypeName(t string) string {
	if idx := strings.LastIndex(t, "."); idx >= 0 {
		return t[idx+1:]
	}
	return t
}

func genGetterReturn(b *strings.Builder, f StructField, structNames map[string]bool) {
	elemName := baseTypeName(f.ElementType)
	if f.NeedWrapper && (f.IsPointer || f.IsStruct) && structNames[elemName] {
		b.WriteString("*" + elemName + "Wrapper")
		return
	}
	if f.IsPointer && structNames[elemName] {
		b.WriteString("*" + elemName + "Wrapper")
		return
	}
	// All other types need models. prefix since they come from models package
	// raw=true: don't use wrappers (for slice/map elements)
	b.WriteString(qualifiedType(f.Type, structNames, false))
}

// interfaceTypes are types that are interfaces - return nil as zero value
var interfaceTypes = map[string]bool{
	"ReplyMarkup": true, "InputMessageContent": true, "InputFile": true,
}

// intTypeAliases are type aliases for int (iota) - return 0
var intTypeAliases = map[string]bool{
	"MaybeInaccessibleMessageType": true, "InputFileType": true,
}

// builtinTypes are Go built-in types that need no models. prefix
var builtinTypes = map[string]bool{
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"float32": true, "float64": true, "string": true, "bool": true, "byte": true,
	"any": true, "interface{}": true,
}

// qualifiedType adds models. prefix to types that aren't our wrapper types or builtins.
// raw: when true (inside slice/map), don't use wrapper types - return []*models.T not []*TWrapper
func qualifiedType(t string, structNames map[string]bool, raw bool) string {
	t = strings.TrimSpace(t)
	// Types with package prefix (io.Reader, etc.) - return as-is
	if idx := strings.Index(t, "."); idx > 0 && !strings.HasPrefix(t, "[]") && !strings.HasPrefix(t, "map[") {
		return t
	}
	if strings.HasPrefix(t, "[]") {
		// Inside slice - use raw=true so we get []*models.T not []*TWrapper
		return "[]" + qualifiedType(t[2:], structNames, true)
	}
	if strings.HasPrefix(t, "map[") {
		idx := strings.Index(t, "]")
		if idx > 0 {
			return "map[" + qualifiedType(t[4:idx], structNames, true) + "]" + qualifiedType(t[idx+1:], structNames, true)
		}
	}
	if strings.HasPrefix(t, "chan ") {
		return "chan " + qualifiedType(t[5:], structNames, true)
	}
	if strings.HasPrefix(t, "*") {
		elem := baseTypeName(t[1:])
		if !raw && structNames[elem] {
			return "*" + elem + "Wrapper"
		}
		// *io.Reader etc - already qualified
		if strings.Contains(t[1:], ".") {
			return t
		}
		// *bool, *string, *int - optional primitives: return unwrapped value type
		if builtinTypes[elem] {
			return elem
		}
		return "*models." + baseTypeName(t[1:])
	}
	// Simple type - builtin or from models
	if builtinTypes[t] {
		return t
	}
	return "models." + t
}

func genZeroReturn(b *strings.Builder, f StructField, structNames map[string]bool) {
	elemName := baseTypeName(f.ElementType)
	if f.NeedWrapper && (f.IsPointer || f.IsStruct) && structNames[elemName] {
		b.WriteString("return " + elemName + "(nil)")
		return
	}
	if f.IsPointer && structNames[elemName] {
		b.WriteString("return " + elemName + "(nil)")
		return
	}
	// *bool, *string, *int etc - return zero value of the element type
	if f.IsPointer && builtinTypes[elemName] {
		switch elemName {
		case "string":
			b.WriteString("return \"\"")
		case "bool":
			b.WriteString("return false")
		case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "byte":
			b.WriteString("return 0")
		case "float32", "float64":
			b.WriteString("return 0")
		default:
			b.WriteString("return nil")
		}
		return
	}
	if f.IsSlice {
		b.WriteString("return nil")
		return
	}
	if f.IsMap {
		b.WriteString("return nil")
		return
	}
	if f.IsChan {
		b.WriteString("return nil")
		return
	}
	if f.IsInterface {
		b.WriteString("return nil")
		return
	}
	// Types from other packages (io.Reader etc.) - interfaces, return nil
	if strings.Contains(f.Type, ".") {
		b.WriteString("return nil")
		return
	}
	// any, interface{} - return nil
	if f.Type == "any" || f.Type == "interface{}" {
		b.WriteString("return nil")
		return
	}
	switch f.Type {
	case "string":
		b.WriteString("return \"\"")
	case "int", "int32", "int64":
		b.WriteString("return 0")
	case "float64", "float32":
		b.WriteString("return 0")
	case "bool":
		b.WriteString("return false")
	default:
		// *T where T is struct - return nil
		if strings.HasPrefix(f.Type, "*") {
			elem := baseTypeName(f.Type[1:])
			if structNames[elem] {
				b.WriteString("return " + elem + "(nil)")
			} else {
				b.WriteString("return nil")
			}
			return
		}
		// Use models. prefix for type aliases
		if !builtinTypes[f.Type] && !structNames[baseTypeName(f.Type)] {
			typeName := baseTypeName(f.Type)
			if interfaceTypes[typeName] {
				b.WriteString("return nil")
			} else if intTypeAliases[typeName] {
				b.WriteString("return 0")
			} else if strings.HasSuffix(f.Type, "Type") || strings.HasSuffix(f.Type, "TypeType") || typeName == "ParseMode" {
				// String type aliases - use ("")
				b.WriteString("return models." + f.Type + "(\"\")")
			} else {
				b.WriteString("return models." + f.Type + "{}")
			}
		} else {
			b.WriteString("return " + f.Type + "{}")
		}
	}
}
