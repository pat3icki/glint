package abischema

import (
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	jsonschema "github.com/pat3icki/glint/pkg/blockchain/schema"
)

const errorABI = `[
  {"type":"error","name":"InsufficientBalance","inputs":[
    {"name":"available","type":"uint256"},
    {"name":"required","type":"uint256"}
  ]},
  {"type":"error","name":"NotOwner","inputs":[
    {"name":"caller","type":"address"}
  ]},
  {"type":"error","name":"Paused","inputs":[]},
  {"type":"error","name":"Unnamed","inputs":[
    {"name":"","type":"bytes4"}
  ]}
]`

func TestGenerateErrorType(t *testing.T) {
	schemas, err := Generate(mustABI(t, errorABI), ErrorType, Options{FlavourName: "demo"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(schemas) != 4 {
		t.Fatalf("got %d schemas, want 4", len(schemas))
	}

	doc := decodeDoc(t, schemas["InsufficientBalance"])
	if doc["$schema"] != schemaURI || doc["$id"] != "demo/error/insufficient_balance" {
		t.Errorf("schema/id = %v, %v", doc["$schema"], doc["$id"])
	}
	if doc["title"] != "InsufficientBalance error data" {
		t.Errorf("title = %v", doc["title"])
	}
	if doc["type"] != "object" || doc["additionalProperties"] != false {
		t.Errorf("type/additionalProperties = %v, %v", doc["type"], doc["additionalProperties"])
	}
	props, ok := doc["properties"].(map[string]any)
	if !ok || len(props) != 2 {
		t.Fatalf("properties = %v, want 2 entries", doc["properties"])
	}
	if got := props["available"].(map[string]any)["pattern"]; got != patternUint {
		t.Errorf("available pattern = %v, want %s", got, patternUint)
	}
	if req, _ := doc["required"].([]any); len(req) != 2 {
		t.Errorf("required = %v, want both inputs", doc["required"])
	}
}

func TestGenerateErrorTypeValidates(t *testing.T) {
	schemas, err := Generate(mustABI(t, errorABI), ErrorType, Options{FlavourName: "demo"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	tests := []struct {
		name   string
		schema string
		data   string
		ok     bool
	}{
		{"valid object", "InsufficientBalance", `{"available":"5","required":"10"}`, true},
		{"missing field", "InsufficientBalance", `{"available":"5"}`, false},
		{"extra field", "InsufficientBalance", `{"available":"5","required":"10","x":"1"}`, false},
		{"uint not decimal", "InsufficientBalance", `{"available":"0x5","required":"10"}`, false},
		{"bad address", "NotOwner", `{"caller":"nope"}`, false},
		{"no inputs", "Paused", `{}`, true},
		{"positional array rejected", "NotOwner", `["0x0000000000000000000000000000000000000001"]`, false},
		{"unnamed input gets arg0", "Unnamed", `{"arg0":"0x01020304"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := jsonschema.Compile(schemas[tt.schema])
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			err = s.Validate([]byte(tt.data))
			if tt.ok && err != nil {
				t.Errorf("Validate: %v", err)
			}
			if !tt.ok && err == nil {
				t.Error("Validate succeeded, want error")
			}
		})
	}
}

func TestGenerateErrorTypeOverrides(t *testing.T) {
	schemas, err := Generate(mustABI(t, errorABI), ErrorType, Options{
		FlavourName: "demo",
		Overrides: map[string]EventOverride{
			"NotOwner": {Title: "Caller is not the owner", Properties: map[string]string{"caller": "Offending account"}},
		},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	doc := decodeDoc(t, schemas["NotOwner"])
	if doc["title"] != "Caller is not the owner" {
		t.Errorf("title = %v", doc["title"])
	}
	if got := doc["properties"].(map[string]any)["caller"].(map[string]any)["description"]; got != "Offending account" {
		t.Errorf("description = %v", got)
	}

	_, err = Generate(mustABI(t, errorABI), ErrorType, Options{
		FlavourName: "demo",
		Overrides:   map[string]EventOverride{"Nope": {Title: "x"}},
	})
	if err == nil || !strings.Contains(err.Error(), "override for unknown error") {
		t.Errorf("error = %v, want unknown error override", err)
	}
}

func TestGenerateErrorTypeNoErrors(t *testing.T) {
	_, err := Generate(&abi.ABI{Errors: map[string]abi.Error{}}, ErrorType, Options{FlavourName: "demo"})
	if err == nil || !strings.Contains(err.Error(), "contains no errors") {
		t.Errorf("error = %v, want %q", err, "contains no errors")
	}
}

func TestGenerateErrorTypeDuplicateID(t *testing.T) {
	// snakeCase collapses both names to the same $id.
	a := &abi.ABI{Errors: map[string]abi.Error{
		"FooBar":  abi.NewError("FooBar", nil),
		"Foo_Bar": abi.NewError("Foo_Bar", nil),
	}}
	_, err := Generate(a, ErrorType, Options{FlavourName: "demo"})
	if err == nil || !strings.Contains(err.Error(), "produce the same $id") {
		t.Errorf("error = %v, want duplicate $id error", err)
	}
}
