package sdk

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Os tipos de TypeScript e de Python saem dos structs em Go, com os mesmos comentários: os três lados não
// têm como divergir. Para atualizar depois de mudar o contrato: UPDATE=1 go test ./sdk

type field struct {
	name, doc string
	typ       ast.Expr
	optional  bool
}

type decl struct {
	pkg, name, doc string
	embeds         []string
	fields         []field
	values         []string // para um conjunto fechado de textos
}

// contract lista os pacotes na ordem em que os tipos dependem uns dos outros.
var contract = []string{"verdict", "timeline", "report", "api"}

// O mesmo nome existe em dois pacotes, ou só faz sentido dentro do dele.
var renamed = map[string]string{"verdict.Status": "Verdict", "report.Run": "Attempt"}

// Tipos internos, que não aparecem no JSON.
var internal = []string{"verdict.Result", "timeline.Timeline", "api.Received", "api.Started", "api.Error"}

func publicName(pkg, name string) string {
	if n := renamed[pkg+"."+name]; n != "" {
		return n
	}
	return name
}

func text(groups ...*ast.CommentGroup) string {
	for _, g := range groups {
		if g != nil {
			return strings.Join(strings.Fields(g.Text()), " ")
		}
	}
	return ""
}

func declarations(t *testing.T) (out []decl) {
	t.Helper()
	for _, pkg := range contract {
		files, _ := filepath.Glob("../internal/" + pkg + "/*.go")
		values := map[string][]string{}
		start := len(out)
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range file.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok {
					continue
				}
				for _, spec := range g.Specs {
					switch s := spec.(type) {
					case *ast.ValueSpec:
						if typ, ok := s.Type.(*ast.Ident); ok && g.Tok == token.CONST {
							v, err := strconv.Unquote(s.Values[0].(*ast.BasicLit).Value)
							if err != nil {
								t.Fatal(err)
							}
							values[typ.Name] = append(values[typ.Name], v)
						}
					case *ast.TypeSpec:
						if !s.Name.IsExported() || slices.Contains(internal, pkg+"."+s.Name.Name) {
							continue
						}
						// O comentário de um tipo em Go começa pelo nome dele, que aqui pode ser outro.
						doc := strings.TrimPrefix(text(s.Doc, g.Doc), s.Name.Name)
						x := decl{pkg: pkg, name: s.Name.Name, doc: publicName(pkg, s.Name.Name) + doc}
						if body, ok := s.Type.(*ast.StructType); ok {
							x.read(body)
						}
						out = append(out, x)
					}
				}
			}
		}
		for i := start; i < len(out); i++ {
			out[i].values = values[out[i].name]
		}
	}
	return out
}

func (d *decl) read(body *ast.StructType) {
	for _, f := range body.Fields.List {
		if len(f.Names) == 0 {
			d.embeds = append(d.embeds, publicName(d.pkg, f.Type.(*ast.Ident).Name))
			continue
		}
		raw, _ := strconv.Unquote(f.Tag.Value)
		name, options, _ := strings.Cut(reflect.StructTag(raw).Get("json"), ",")
		d.fields = append(d.fields, field{name, text(f.Doc, f.Comment), f.Type, strings.HasPrefix(options, "omit")})
	}
}

type language struct {
	basic      map[string]string
	list, dict string
}

func (l language) typeOf(pkg string, e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		if s := l.basic[x.Name]; s != "" {
			return s
		}
		return publicName(pkg, x.Name)
	case *ast.StarExpr:
		return l.typeOf(pkg, x.X)
	case *ast.ArrayType:
		return fmt.Sprintf(l.list, l.typeOf(pkg, x.Elt))
	case *ast.MapType:
		return fmt.Sprintf(l.dict, l.typeOf(pkg, x.Value))
	case *ast.SelectorExpr:
		if from := x.X.(*ast.Ident).Name; from != "time" {
			return publicName(from, x.Sel.Name)
		}
		return l.basic["string"]
	}
	panic(fmt.Sprintf("tipo sem tradução: %T", e))
}

const origin = "Gerado por sdk/types_test.go a partir dos tipos em Go. Para atualizar: UPDATE=1 go test ./sdk"

func typescript(list []decl) string {
	l := language{map[string]string{"string": "string", "bool": "boolean", "int": "number", "int64": "number"}, "%s[]", "Record<string, %s>"}
	var b strings.Builder
	fmt.Fprintf(&b, "// %s\n", origin)
	for _, d := range list {
		name := publicName(d.pkg, d.name)
		b.WriteString("\n")
		fmt.Fprintf(&b, "/** %s */\n", d.doc)
		if d.values != nil {
			fmt.Fprintf(&b, "export type %s = '%s';\n", name, strings.Join(d.values, "' | '"))
			continue
		}
		extends := ""
		if d.embeds != nil {
			extends = " extends " + strings.Join(d.embeds, ", ")
		}
		fmt.Fprintf(&b, "export interface %s%s {\n", name, extends)
		for _, f := range d.fields {
			if f.doc != "" {
				fmt.Fprintf(&b, "  /** %s */\n", f.doc)
			}
			mark := ""
			if f.optional {
				mark = "?"
			}
			fmt.Fprintf(&b, "  %s%s: %s;\n", f.name, mark, l.typeOf(d.pkg, f.typ))
		}
		b.WriteString("}\n")
	}
	return b.String()
}

func python(list []decl) string {
	l := language{map[string]string{"string": "str", "bool": "bool", "int": "int", "int64": "int"}, "List[%s]", "Dict[str, %s]"}
	var b strings.Builder
	fmt.Fprintf(&b, `"""Tipos do relatório e da API do servidor. As chaves são as do JSON.

%s
"""

from __future__ import annotations

from typing import TYPE_CHECKING, Dict, List, Literal, TypedDict

if TYPE_CHECKING:
    from typing_extensions import NotRequired
`, origin)
	for _, d := range list {
		name := publicName(d.pkg, d.name)
		if d.values != nil {
			fmt.Fprintf(&b, "\n#: %s\n%s = Literal[\"%s\"]\n", d.doc, name, strings.Join(d.values, `", "`))
			continue
		}
		base := "TypedDict"
		if d.embeds != nil {
			base = strings.Join(d.embeds, ", ")
		}
		fmt.Fprintf(&b, "\n\nclass %s(%s):\n    \"\"\"%s\"\"\"\n\n", name, base, d.doc)
		for _, f := range d.fields {
			if f.doc != "" {
				fmt.Fprintf(&b, "    #: %s\n", f.doc)
			}
			typ := l.typeOf(d.pkg, f.typ)
			if f.optional {
				typ = "NotRequired[" + typ + "]"
			}
			fmt.Fprintf(&b, "    %s: %s\n", f.name, typ)
		}
	}
	return b.String()
}

func TestTypesFollowTheContract(t *testing.T) {
	list := declarations(t)
	for path, want := range map[string]string{"node/types.d.ts": typescript(list), "python/releaselab/types.py": python(list)} {
		if os.Getenv("UPDATE") != "" {
			write(t, path, want)
		}
		if raw, _ := os.ReadFile(path); string(raw) != want {
			t.Errorf("%s não acompanha os tipos em Go; rode UPDATE=1 go test ./sdk", path)
		}
	}
}
