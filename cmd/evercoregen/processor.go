package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
)

func processFile(filePath, moduleName string) (*LocatedDirectives, error) {
	result := NewLocatedDirectives()
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, filePath, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	docs := map[*ast.CommentGroup]*ast.TypeSpec{}
	for _, decl := range file.Decls {
		g, ok := decl.(*ast.GenDecl)
		if !ok || g.Tok != token.TYPE {
			continue
		}
		for _, spec := range g.Specs {
			t := spec.(*ast.TypeSpec)
			if t.Doc != nil {
				docs[t.Doc] = t
			}
			if len(g.Specs) == 1 && g.Doc != nil {
				docs[g.Doc] = t
			}
		}
	}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if !strings.HasPrefix(comment.Text, "//") {
				continue
			}
			prefix, raw, found := strings.Cut(strings.TrimSpace(comment.Text[2:]), ":")
			if !found || strings.TrimSpace(prefix) != "evercore" {
				continue
			}
			line := fs.Position(comment.Pos()).Line
			kind := strings.TrimSpace(raw)
			if err := validateDirective(kind, filePath, line); err != nil {
				return nil, err
			}
			spec := docs[group]
			if spec == nil || !spec.Name.IsExported() || spec.TypeParams != nil || file.Name.Name == "main" {
				return nil, fmt.Errorf("%s:%d: evercore directive requires an exported, non-generic struct in an importable package", filePath, line)
			}
			if _, ok := spec.Type.(*ast.StructType); !ok {
				return nil, fmt.Errorf("%s:%d: expected struct", filePath, line)
			}
			d := Directive{Type: DirectiveType(kind), Struct: spec.Name.Name, FilePath: filePath, Package: filepath.ToSlash(filepath.Join(moduleName, filepath.Dir(filePath))), PackageName: file.Name.Name, Line: line}
			if err := result.add(d); err != nil {
				return nil, err
			}
		}
	}
	return &result, nil
}

func (l *LocatedDirectives) add(d Directive) error {
	target := l.Events
	if d.Type == DirectiveAggregate {
		target = l.Aggregates
	} else if d.Type == DirectiveStateEvent {
		target = l.StateEvents
	}
	old, exists := target[d.Struct]
	if !exists && d.Type == DirectiveEvent {
		old, exists = l.StateEvents[d.Struct]
	}
	if !exists && d.Type == DirectiveStateEvent {
		old, exists = l.Events[d.Struct]
	}
	if exists {
		return fmt.Errorf("%s:%d: duplicate %s (previously %s:%d)", d.FilePath, d.Line, d.Struct, old.FilePath, old.Line)
	}
	target[d.Struct] = d
	return nil
}
