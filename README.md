# go-telegram-null-safety

Repo is generated with AI

A library of null-safety wrappers over the [github.com/go-telegram/bot/models](https://github.com/go-telegram/bot) package. It provides null-safety getters for accessing struct fields, eliminating the need to manually check pointers for nil before dereferencing.

**[Документация на русском](README.ru.md)**

---

## Project Purpose

In `models`, optional fields are implemented via pointers (`*T`): a field is absent when its pointer is `nil`. Direct access to such fields requires explicit checks:

```go
var text string
if update != nil && update.Message != nil {
    text = update.Message.Text
}
```

This project generates wrappers for each struct, with null-safety getters (`GetFieldName()`) created automatically. Each getter returns the zero value when the wrapper receiver or the underlying field is `nil`:

```go
text := wrap.Update(update).GetMessage().GetText()  // "" when nil
firstName := wrap.Update(update).GetMessage().GetFrom().GetFirstName()
```

Chained calls do not panic on any `nil` in the chain.

---

## Generator Principles

### Input Data

The generator parses the `models` package source code using `go/ast` (without full type-checking) and extracts:

- **Struct declarations** (`type X struct { ... }`) from all `.go` files in the package, excluding `*_test.go`
- For each struct: **name** and **field list** (name and type)

### Field Classification

Each field is classified as follows:

| Property | Description | Getter behavior |
|----------|-------------|-----------------|
| `*T` (pointer to struct) | Optional nested value | Returns `*TWrapper`; when `nil` — `T(nil)` |
| `T` (struct value) | Required nested value | Returns `*TWrapper` via address of field |
| `*bool`, `*string`, `*int`, etc. | Optional primitive | Dereferences; when `nil` — zero value of primitive |
| `[]T` | Slice | Returns slice as-is; when `nil` — `nil` |
| `map[K]V` | Map | Returns map as-is; when `nil` — `nil` |
| `interface{}`, `any`, interfaces | Interface types | Returns as-is; when `nil` — `nil` |
| Primitives (`int`, `string`, `bool`, etc.) | Built-in types | Returns field value |

Types that are structs are identified heuristically: `ast.Ident` and `ast.SelectorExpr` are treated as structs if they are not in the built-in type set.

### Hardcoded Types

Some types are handled via built-in lists:

- **Interfaces** (`interfaceTypes`): `ReplyMarkup`, `InputMessageContent`, `InputFile` — zero value: `nil`
- **Int type aliases** (`intTypeAliases`): `MaybeInaccessibleMessageType`, `InputFileType` — zero value: `0`
- **String type aliases**: types with suffix `Type` or `ParseMode` — zero value: `""`

### What the Generator Relies On

1. Struct declarations in `type X struct { ... }`
2. Field names and types from AST (via `exprToString`)
3. Pointer vs value distinction for structs
4. Type presence in the known struct set (for wrapping)

### Changes in `models` That May Break the Generator

- **New interfaces** — add them to `interfaceTypes`, otherwise an invalid zero return may be generated (e.g. `models.X{}` instead of `nil`)
- **New int type aliases** — add them to `intTypeAliases`, otherwise `models.X("")` may be generated instead of `0`
- **Types from other packages** — identified by `.` in the type name (`io.Reader`, etc.)
- **Struct names** — the generator assumes unique type names within the package

---

## Working with the Generators

### Generate

Generates wrappers from the `models` package.

```bash
go run ./cmd/generate -models <path> -output <file>
```

**Arguments:**

- `-models` — path to the `models` package:
  - Import path: `github.com/go-telegram/bot/models` (path resolved via `go list -m`)
  - Absolute path to the package directory
- `-output` — path to the output `.go` file

**Examples:**

```bash
# Via import path
go run ./cmd/generate -models github.com/go-telegram/bot/models -output ./wrap/wrap_gen.go

# Via go generate (invoked from wrap/doc.go)
go generate ./wrap/...
```

### Verify

Checks that every struct and field from `models` has a corresponding wrapper and null-safety getters in the generated code.

```bash
go run ./cmd/verify [path-to-models] [path-to-wrap_gen.go]
```

**Arguments (optional):**

- 1 — path to the `models` package; default — `$GOPATH/pkg/mod/.../models`
- 2 — path to `wrap_gen.go`; default — `wrap/wrap_gen.go`

**Output:** `OK` when everything matches; otherwise a list of missing wrappers and getters.

---

## Generator Subtleties and Limitations

### Slices and Maps

For slices and maps, getters return the value as-is, without wrapping elements. Types like `[]*Message` remain `[]*models.Message`, not `[]*MessageWrapper`.

### Empty Structs

Empty structs (`struct{}`) still get a wrapper and constructor, since they may be used as optional field types (e.g. `*ForumTopicClosed`).

### Nested Types from Other Packages

Structs declared in other packages (e.g. `pkg.T`) are represented as `ast.SelectorExpr` when parsing `models`. The element type is extracted without considering the package name.

### Zero Value for Type Aliases

For type aliases not listed explicitly, heuristics apply:

- Suffix `Type` or `TypeType` — treated as string alias, zero value: `""`
- Otherwise — `models.X{}`

This does not work for int aliases and interfaces; they must be added to the corresponding lists.

### Traversal Order

Structs are processed in alphabetical order by name. Names are deduplicated (repeated declarations use the last one).

---

## Project Structure

- `wrap/` — generated package with null-safety wrappers
- `cmd/generate/` — wrapper generator
- `cmd/verify/` — tool to verify generation completeness
- `example/` — usage example
