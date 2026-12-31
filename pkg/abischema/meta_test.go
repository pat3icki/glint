package abischema

import (
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

func TestMethodMeta(t *testing.T) {
	cases := []struct {
		mutability string
		callKind   CallKind
		state      StateMutability
	}{
		{"pure", CallKindCaller, MutabilityPure},
		{"view", CallKindCaller, MutabilityView},
		{"nonpayable", CallKindTransact, MutabilityNonpayable},
		{"payable", CallKindTransact, MutabilityPayable},
		{"", CallKindTransact, MutabilityNonpayable},
	}
	for _, tc := range cases {
		t.Run(tc.mutability, func(t *testing.T) {
			m := abi.Method{StateMutability: tc.mutability}
			callKind, state := MethodMeta(m)
			if callKind != tc.callKind || state != tc.state {
				t.Errorf("MethodMeta(%q) = %q/%q, want %q/%q", tc.mutability, callKind, state, tc.callKind, tc.state)
			}
		})
	}

	t.Run("legacy constant", func(t *testing.T) {
		callKind, state := MethodMeta(abi.Method{Constant: true})
		if callKind != CallKindCaller || state != MutabilityView {
			t.Errorf("MethodMeta(Constant) = %q/%q, want caller/view", callKind, state)
		}
	})
	t.Run("legacy payable", func(t *testing.T) {
		callKind, state := MethodMeta(abi.Method{Payable: true})
		if callKind != CallKindTransact || state != MutabilityPayable {
			t.Errorf("MethodMeta(Payable) = %q/%q, want transact/payable", callKind, state)
		}
	})
}

func TestGenerateSchemas(t *testing.T) {
	raw := `[
	  {"type":"event","name":"Ping","anonymous":false,"inputs":[{"name":"who","type":"address","indexed":true}]},
	  {"type":"error","name":"Bad","inputs":[{"name":"code","type":"uint256"}]},
	  {"type":"function","name":"nextTokenId","stateMutability":"view","inputs":[],"outputs":[{"name":"","type":"uint256"}]},
	  {"type":"function","name":"pureCalc","stateMutability":"pure","inputs":[],"outputs":[{"name":"","type":"uint256"}]},
	  {"type":"function","name":"activate","stateMutability":"nonpayable","inputs":[{"name":"key","type":"string"}],"outputs":[]},
	  {"type":"function","name":"deposit","stateMutability":"payable","inputs":[],"outputs":[]}
	]`
	a := mustABI(t, raw)
	opts := Options{FlavourName: "demo"}

	methods, err := GenerateSchemas(a, MethodType, opts)
	if err != nil {
		t.Fatalf("GenerateSchemas(MethodType): %v", err)
	}
	want := map[string][2]string{
		"nextTokenId": {CallKindCaller, MutabilityView},
		"pureCalc":    {CallKindCaller, MutabilityPure},
		"activate":    {CallKindTransact, MutabilityNonpayable},
		"deposit":     {CallKindTransact, MutabilityPayable},
	}
	if len(methods) != len(want) {
		t.Fatalf("got %d method schemas, want %d", len(methods), len(want))
	}
	for _, s := range methods {
		if len(s.Data) == 0 {
			t.Errorf("schema %q has empty data", s.Name)
		}
		got := [2]string{s.CallKind, s.StateMutability}
		if got != want[s.Name] {
			t.Errorf("schema %q metadata = %v, want %v", s.Name, got, want[s.Name])
		}
	}

	for _, tc := range []struct {
		kind Type
		name string
	}{
		{EventType, "Ping"},
		{ErrorType, "Bad"},
	} {
		schemas, err := GenerateSchemas(a, tc.kind, opts)
		if err != nil {
			t.Fatalf("GenerateSchemas(%d): %v", tc.kind, err)
		}
		if len(schemas) != 1 || schemas[0].Name != tc.name {
			t.Fatalf("GenerateSchemas(%d) = %+v", tc.kind, schemas)
		}
		if schemas[0].CallKind != CallKindNone || schemas[0].StateMutability != MutabilityNone {
			t.Errorf("GenerateSchemas(%d) metadata = %q/%q, want none/none",
				tc.kind, schemas[0].CallKind, schemas[0].StateMutability)
		}
	}

	// Skipped anonymous events must not appear in the returned records.
	anon := mustABI(t, `[{"type":"event","name":"Hidden","anonymous":true,"inputs":[]},
	  {"type":"event","name":"Visible","anonymous":false,"inputs":[]}]`)
	schemas, err := GenerateSchemas(anon, EventType, Options{FlavourName: "demo", SkipAnonymous: true})
	if err != nil {
		t.Fatalf("GenerateSchemas(SkipAnonymous): %v", err)
	}
	if len(schemas) != 1 || schemas[0].Name != "Visible" {
		t.Fatalf("GenerateSchemas(SkipAnonymous) = %+v, want only Visible", schemas)
	}
}

func TestGenerateSchemasFailure(t *testing.T) {
	a := mustABI(t, `[{"type":"function","name":"f","stateMutability":"view","inputs":[],"outputs":[]}]`)
	if _, err := GenerateSchemas(a, MethodType, Options{}); err == nil || !strings.Contains(err.Error(), "FlavourName") {
		t.Fatalf("GenerateSchemas without FlavourName error = %v", err)
	}
}
