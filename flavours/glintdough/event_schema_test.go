// SPDX-License-Identifier: MIT

package glintdough

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	jsonschema "github.com/pat3icki/glint/pkg/blockchain/schema"
)

func TestGenerateEventSchema(t *testing.T) {
	p := New()
	a := p.ABI()

	generated, err := GenerateEventSchema(&a)
	if err != nil {
		t.Fatalf("GenerateEventSchema: %v", err)
	}
	if len(generated) != len(a.Events) {
		t.Errorf("generated %d schemas, ABI has %d events", len(generated), len(a.Events))
	}

	wired := make(map[string]json.RawMessage)
	for _, et := range p.EventTypes() {
		wired[et.Name] = et.DataSchema
	}
	for name := range a.Events {
		if _, ok := generated[name]; !ok {
			t.Errorf("ABI event %q has no generated schema", name)
		}
	}
	for name, raw := range generated {
		if _, err := jsonschema.Compile(raw); err != nil {
			t.Errorf("schema %q does not compile: %v", name, err)
		}
		var doc struct {
			ID string `json:"$id"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal %q schema: %v", name, err)
		}
		if !strings.HasPrefix(doc.ID, flavourKey+"/event/") {
			t.Errorf("%q $id = %q, want %q prefix", name, doc.ID, flavourKey+"/event/")
		}
	}
	for name, raw := range wired {
		if !reflect.DeepEqual(raw, generated[name]) {
			t.Errorf("EventTypes schema for %q differs from generated schema", name)
		}
	}
}

func TestGenerateExternalFunctionSchema(t *testing.T) {
	p := New()
	a := p.ABI()

	generated, err := GenerateExternalFunctionSchema(&a)
	if err != nil {
		t.Fatalf("GenerateExternalFunctionSchema: %v", err)
	}
	if len(generated) != len(a.Methods) {
		t.Errorf("generated %d schemas, ABI has %d functions", len(generated), len(a.Methods))
	}
	for name := range a.Methods {
		raw := p.FunctionSchema(name)
		if !reflect.DeepEqual(raw, generated[name]) {
			t.Errorf("plugin schema for %q differs from generated schema", name)
		}
		if _, err := jsonschema.Compile(raw); err != nil {
			t.Errorf("schema %q does not compile: %v", name, err)
		}
		var doc struct {
			ID string `json:"$id"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal %q schema: %v", name, err)
		}
		if !strings.HasPrefix(doc.ID, flavourKey+"/function/") {
			t.Errorf("%q $id = %q, want %q prefix", name, doc.ID, flavourKey+"/function/")
		}
	}
	if p.FunctionSchema("notAnAbiMethod") != nil {
		t.Error("unknown method returned a schema")
	}
}

func TestExternalFunctionSchemaValidatesCallParams(t *testing.T) {
	p := New()
	compiled, err := jsonschema.Compile(p.FunctionSchema("balanceOf"))
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	account := "0x0000000000000000000000000000000000000001"

	for _, params := range []any{
		[]any{account, "7"},
		map[string]any{"account": account, "id": "7"},
		json.RawMessage(`["` + account + `","7"]`),
	} {
		if err := compiled.Validate(params); err != nil {
			t.Errorf("valid params %v rejected: %v", params, err)
		}
	}
	for _, params := range []any{
		[]any{"not-an-address", "7"},
		[]any{account, 7}, // wide integers are decimal strings
		map[string]any{"account": account},
	} {
		if err := compiled.Validate(params); err == nil {
			t.Errorf("invalid params %v accepted", params)
		}
	}
}

func TestGeneratedSchemaUsesABINamesAndOverrides(t *testing.T) {
	p := New()
	a := p.ABI()
	generated, err := GenerateEventSchema(&a)
	if err != nil {
		t.Fatalf("GenerateEventSchema: %v", err)
	}

	var doc struct {
		Required map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(generated["TokenAdded"], &doc); err != nil {
		t.Fatalf("unmarshal TokenAdded schema: %v", err)
	}
	for _, name := range []string{"key", "smartContract", "symbol", "decimals"} {
		if _, ok := doc.Required[name]; !ok {
			t.Errorf("TokenAdded schema has no %q property", name)
		}
	}

	var smartContract struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(doc.Required["smartContract"], &smartContract); err != nil {
		t.Fatalf("unmarshal smartContract property: %v", err)
	}
	if want := "ERC-20 contract address (indexed)"; smartContract.Description != want {
		t.Errorf("smartContract description = %q, want %q", smartContract.Description, want)
	}
}
