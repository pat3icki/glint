// SPDX-License-Identifier: MIT

package glintdough

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/pat3icki/glint/pkg/abischema"
	jsonschema "github.com/pat3icki/glint/pkg/blockchain/schema"
)

func TestGenerateEventSchema(t *testing.T) {
	p := New(nil)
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
		if !strings.HasPrefix(doc.ID, flavourName+"/event/") {
			t.Errorf("%q $id = %q, want %q prefix", name, doc.ID, flavourName+"/event/")
		}
	}
	for name, raw := range wired {
		if !reflect.DeepEqual(raw, generated[name]) {
			t.Errorf("EventTypes schema for %q differs from generated schema", name)
		}
	}
}

func TestGenerateMethodSchema(t *testing.T) {
	p := New(nil)
	a := p.ABI()

	generated, err := GenerateMethodSchema(&a)
	if err != nil {
		t.Fatalf("GenerateMethodSchema: %v", err)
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
		if !strings.HasPrefix(doc.ID, flavourName+"/function/") {
			t.Errorf("%q $id = %q, want %q prefix", name, doc.ID, flavourName+"/function/")
		}
	}
	if p.FunctionSchema("notAnAbiMethod") != nil {
		t.Error("unknown method returned a schema")
	}
}

func TestABISchemasExecutionMetadata(t *testing.T) {
	p := New(nil)
	a := p.ABI()
	schemas := p.ABISchemas()
	if len(schemas) == 0 {
		t.Fatal("plugin returned no ABI schemas")
	}
	seen := make(map[string]bool)
	for _, s := range schemas {
		key := s.Type + "/" + s.Name
		if seen[key] {
			t.Errorf("duplicate ABI schema %q", key)
		}
		seen[key] = true
		wantKind, wantMut := abischema.CallKindNone, abischema.MutabilityNone
		if s.Type == "function" {
			wantKind, wantMut = abischema.MethodMeta(a.Methods[s.Name])
		}
		if s.CallKind != wantKind || s.StateMutability != wantMut {
			t.Errorf("ABI schema %q metadata = %q/%q, want %q/%q",
				key, s.CallKind, s.StateMutability, wantKind, wantMut)
		}
	}
	for name, want := range map[string][2]string{
		"nextTokenId":             {abischema.CallKindCaller, abischema.MutabilityView},
		"MINTER_ROLE":             {abischema.CallKindCaller, abischema.MutabilityView},
		"activateCollateralToken": {abischema.CallKindTransact, abischema.MutabilityNonpayable},
	} {
		found := false
		for _, s := range schemas {
			if s.Type == "function" && s.Name == name {
				found = true
				if s.CallKind != want[0] || s.StateMutability != want[1] {
					t.Errorf("function %q metadata = %q/%q, want %q/%q",
						name, s.CallKind, s.StateMutability, want[0], want[1])
				}
			}
		}
		if !found {
			t.Errorf("no function ABI schema for %q", name)
		}
	}
}

func TestExternalFunctionSchemaValidatesCallParams(t *testing.T) {
	p := New(nil)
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
	p := New(nil)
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
