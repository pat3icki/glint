package abischema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	jsonschema "github.com/pat3icki/glint/pkg/blockchain/schema"
)

const callABI = `[
  {"type":"function","name":"balanceOf","stateMutability":"view","inputs":[
    {"name":"account","type":"address"},
    {"name":"id","type":"uint256"}
  ],"outputs":[{"name":"","type":"uint256"}]},
  {"type":"function","name":"exists","stateMutability":"view","inputs":[
    {"name":"key","type":"string"}
  ],"outputs":[{"name":"","type":"bool"}]},
  {"type":"function","name":"supportsInterface","stateMutability":"view","inputs":[
    {"name":"interfaceId","type":"bytes4"}
  ],"outputs":[{"name":"","type":"bool"}]},
  {"type":"function","name":"paused","stateMutability":"view","inputs":[],
   "outputs":[{"name":"","type":"bool"}]}
]`

func TestGenerateExternalFunctions(t *testing.T) {
	schemas, err := Generate(mustABI(t, callABI), ExternalFunctionType, Options{Flavour: "demo"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(schemas) != 4 {
		t.Fatalf("got %d schemas, want 4", len(schemas))
	}

	doc := decodeDoc(t, schemas["balanceOf"])
	if doc["$schema"] != schemaURI || doc["$id"] != "demo/function/balance_of" {
		t.Errorf("schema/id = %v, %v", doc["$schema"], doc["$id"])
	}
	if doc["title"] != "balanceOf call params" {
		t.Errorf("title = %v", doc["title"])
	}

	variants, ok := doc["anyOf"].([]any)
	if !ok || len(variants) != 2 {
		t.Fatalf("anyOf = %T %v, want two variants", doc["anyOf"], doc["anyOf"])
	}
	array, ok := variants[0].(map[string]any)
	if !ok || array["type"] != "array" || array["minItems"] != float64(2) || array["maxItems"] != float64(2) {
		t.Fatalf("array variant = %v", variants[0])
	}
	items, ok := array["prefixItems"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("prefixItems = %T %v", array["prefixItems"], array["prefixItems"])
	}
	if got := items[0].(map[string]any)["pattern"]; got != patternAddress {
		t.Errorf("account pattern = %v, want %s", got, patternAddress)
	}
	if got := items[1].(map[string]any)["type"]; got != "string" {
		t.Errorf("id type = %v, want string", got)
	}

	object, ok := variants[1].(map[string]any)
	if !ok || object["type"] != "object" {
		t.Fatalf("object variant = %v", variants[1])
	}
	if want := []any{"account", "id"}; !reflect.DeepEqual(object["required"], want) {
		t.Errorf("required = %v, want %v", object["required"], want)
	}

	for name, raw := range schemas {
		if _, err := jsonschema.Compile(raw); err != nil {
			t.Errorf("schema %q does not compile: %v", name, err)
		}
	}
}

func TestExternalFunctionSchemaValidatesCallParams(t *testing.T) {
	schemas, err := Generate(mustABI(t, callABI), ExternalFunctionType, Options{Flavour: "demo"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	compiled, err := jsonschema.Compile(schemas["balanceOf"])
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	valid := []any{
		[]any{"0x0000000000000000000000000000000000000001", "7"},
		map[string]any{"account": "0x0000000000000000000000000000000000000001", "id": "7"},
	}
	for _, params := range valid {
		if err := compiled.Validate(params); err != nil {
			t.Errorf("valid params %v rejected: %v", params, err)
		}
	}

	invalid := []any{
		[]any{"not-an-address", "7"},
		[]any{"0x0000000000000000000000000000000000000001"},
		map[string]any{"account": "0x0000000000000000000000000000000000000001"},
		map[string]any{"account": "0x0000000000000000000000000000000000000001", "id": "7", "extra": true},
	}
	for _, params := range invalid {
		if err := compiled.Validate(params); err == nil {
			t.Errorf("invalid params %v accepted", params)
		}
	}
}

func TestExternalFunctionOverridesAndValidation(t *testing.T) {
	called := 0
	opts := Options{
		Flavour: "demo",
		Overrides: map[string]EventOverride{
			"exists": {
				Title:       "Check key registration",
				Description: "Calls exists(string)",
				Properties:  map[string]string{"key": "Collateral token key"},
			},
		},
		Validate: func(name string, raw json.RawMessage) error {
			called++
			if name != "exists" {
				return nil
			}
			doc := decodeDoc(t, raw)
			if doc["title"] != "Check key registration" || doc["description"] != "Calls exists(string)" {
				t.Errorf("callback saw title/description %v, %v", doc["title"], doc["description"])
			}
			variants := doc["anyOf"].([]any)
			object := variants[1].(map[string]any)
			props := object["properties"].(map[string]any)
			if got := props["key"].(map[string]any)["description"]; got != "Collateral token key" {
				t.Errorf("callback saw key.description = %v", got)
			}
			return nil
		},
	}
	schemas, err := Generate(mustABI(t, callABI), ExternalFunctionType, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if called != 4 {
		t.Errorf("Validate called %d times, want 4", called)
	}
	if _, err := jsonschema.Compile(schemas["exists"]); err != nil {
		t.Errorf("overridden schema does not compile: %v", err)
	}
}

func TestExternalFunctionUnnamedInputsUsePositionalForm(t *testing.T) {
	a := mustABI(t, `[{"type":"function","name":"f","stateMutability":"view","inputs":[
	  {"type":"uint256"},{"name":"x","type":"address"}
	],"outputs":[]}]`)
	schemas, err := Generate(a, ExternalFunctionType, Options{Flavour: "demo"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	doc := decodeDoc(t, schemas["f"])
	variants := doc["anyOf"].([]any)
	if len(variants) != 1 {
		t.Fatalf("got %d variants, want only the positional array", len(variants))
	}
	if _, err := jsonschema.Compile(schemas["f"]); err != nil {
		t.Errorf("schema does not compile: %v", err)
	}
}

func TestGenerateExternalFunctionErrors(t *testing.T) {
	tests := []struct {
		name string
		a    *abi.ABI
		kind Type
		want string
	}{
		{
			name: "no functions",
			a:    &abi.ABI{Methods: map[string]abi.Method{}},
			kind: ExternalFunctionType,
			want: "contains no functions",
		},
		{
			name: "unknown type",
			a:    mustABI(t, callABI),
			kind: Type(99),
			want: "unknown schema type 99",
		},
		{
			name: "overloaded function",
			a: &abi.ABI{Methods: map[string]abi.Method{
				"Foo":  abi.NewMethod("Foo", "Foo", abi.Function, "view", true, false, nil, nil),
				"Foo0": abi.NewMethod("Foo0", "Foo", abi.Function, "view", true, false, nil, nil),
			}},
			kind: ExternalFunctionType,
			want: "overloaded functions are not supported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Generate(tt.a, tt.kind, Options{Flavour: "demo"})
			if err == nil {
				t.Fatal("Generate succeeded, want error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want substring %q", err, tt.want)
			}
		})
	}
}
