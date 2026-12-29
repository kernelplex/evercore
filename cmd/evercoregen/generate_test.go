package main

import (
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
	"text/template"
)

func TestTemplatesParse(t *testing.T) {
	tests := []struct {
		name     string
		template string
	}{
		{"main template", "templates/targetcode.tmpl"},
		{"events template", "templates/events.tmpl"},
		{"aggregates template", "templates/aggregates.tmpl"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := template.ParseFS(templateFiles, tt.template)
			if err != nil {
				t.Errorf("Failed to parse template %s: %v", tt.template, err)
			}
		})
	}
}

func TestGenerateRegistry(t *testing.T) {
	t.Chdir(t.TempDir())
	source := `package domain
// evercore:aggregate
type Account struct{}
type (
 // evercore:state-event
 // Opened starts an account.
 Opened struct{}
 // evercore:event
 Closed struct{}
)
var ignored = "// evercore:event"
`
	if err := os.WriteFile("model.go", []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	found, err := processFile("model.go", "example.com/domain")
	if err != nil {
		t.Fatal(err)
	}
	if err := GenerateCode(OutputData{LocatedDirectives: *found, Config: OutputConfig{OutputPkg: "generated", OutputDir: "."}}); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile("generated.go")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "generated.go", code, 0); err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"RegisterAggregate[pkg0.Account](r)", "RegisterStateEvent[pkg0.Opened](r)", "RegisterEvent[pkg0.Closed](r)"} {
		if !strings.Contains(string(code), call) {
			t.Errorf("missing %s", call)
		}
	}
	if strings.Contains(string(code), "func init()") {
		t.Error("unexpected global registration")
	}
	if err := found.add(Directive{Type: DirectiveEvent, Struct: "Opened"}); err == nil {
		t.Error("accepted duplicate event name")
	}
}
