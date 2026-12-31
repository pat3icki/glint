package abischema

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	schema "github.com/pat3icki/glint/pkg/blockchain/schema"
)

const pingABI = `[
  {"type":"event","name":"Ping","anonymous":false,"inputs":[
    {"name":"who","type":"address","indexed":true},
    {"name":"amount","type":"uint256","indexed":false},
    {"name":"ok","type":"bool","indexed":false}
  ]}
]`

func mustABI(t *testing.T, raw string) *abi.ABI {
	t.Helper()
	a, err := abi.JSON(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("abi.JSON: %v", err)
	}
	return &a
}

func mustType(t *testing.T, typ string) *abi.Type {
	t.Helper()
	tt, err := abi.NewType(typ, typ, nil)
	if err != nil {
		t.Fatalf("abi.NewType(%q): %v", typ, err)
	}
	return &tt
}

func decodeDoc(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	return doc
}

func TestGenerateBasic(t *testing.T) {
	schemas, err := Generate(mustABI(t, pingABI), EventType, Options{FlavourName: "demo"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(schemas) != 1 {
		t.Fatalf("got %d schemas, want 1", len(schemas))
	}
	doc := decodeDoc(t, schemas["Ping"])

	if doc["$schema"] != schemaURI || doc["$id"] != "demo/event/ping" {
		t.Errorf("schema/id = %v, %v", doc["$schema"], doc["$id"])
	}
	if doc["title"] != "Ping event data" || doc["type"] != "object" {
		t.Errorf("title/type = %v, %v", doc["title"], doc["type"])
	}
	if doc["additionalProperties"] != false {
		t.Errorf("additionalProperties = %v, want false", doc["additionalProperties"])
	}
	if want := []any{"who", "amount", "ok"}; !reflect.DeepEqual(doc["required"], want) {
		t.Errorf("required = %v, want %v", doc["required"], want)
	}

	props, ok := doc["properties"].(map[string]any)
	if !ok {
		t.Fatalf("properties has type %T", doc["properties"])
	}
	if got := props["who"].(map[string]any)["pattern"]; got != patternAddress {
		t.Errorf("who.pattern = %v, want %s", got, patternAddress)
	}
	if got := props["amount"].(map[string]any)["type"]; got != "string" {
		t.Errorf("amount.type = %v, want string", got)
	}
	if got := props["ok"].(map[string]any)["type"]; got != "boolean" {
		t.Errorf("ok.type = %v, want boolean", got)
	}
	if desc, _ := props["who"].(map[string]any)["description"].(string); !strings.Contains(desc, "indexed") {
		t.Errorf("who.description = %q, want an indexed note", desc)
	}
}

func TestGenerateAppliesOverridesBeforeValidation(t *testing.T) {
	called := 0
	opts := Options{
		FlavourName: "demo",
		Overrides: map[string]EventOverride{
			"Ping": {
				Title:       "Custom title",
				Description: "Custom description",
				Properties:  map[string]string{"amount": "How much"},
			},
		},
		Validate: func(name string, raw json.RawMessage) error {
			called++
			if name != "Ping" {
				t.Errorf("callback name = %q", name)
			}
			doc := decodeDoc(t, raw)
			if doc["title"] != "Custom title" || doc["description"] != "Custom description" {
				t.Errorf("callback saw title/description %v, %v", doc["title"], doc["description"])
			}
			props := doc["properties"].(map[string]any)
			if got := props["amount"].(map[string]any)["description"]; got != "How much" {
				t.Errorf("callback saw amount.description = %v", got)
			}
			return nil
		},
	}
	schemas, err := Generate(mustABI(t, pingABI), EventType, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if called != 1 {
		t.Errorf("Validate called %d times, want 1", called)
	}
	doc := decodeDoc(t, schemas["Ping"])
	if doc["title"] != "Custom title" {
		t.Errorf("title = %v", doc["title"])
	}
}

func TestGenerateValidateError(t *testing.T) {
	want := errors.New("rejected")
	opts := Options{
		FlavourName: "demo",
		Validate:    func(string, json.RawMessage) error { return want },
	}
	_, err := Generate(mustABI(t, pingABI), EventType, opts)
	if !errors.Is(err, want) {
		t.Fatalf("Generate error = %v, want %v", err, want)
	}
	if !strings.Contains(err.Error(), `event "Ping"`) {
		t.Errorf("error = %q, want event context", err)
	}
}

func TestGenerateErrors(t *testing.T) {
	addr := mustType(t, "address")
	ping := mustABI(t, pingABI)
	named := func(name string, inputs abi.Arguments) abi.Event {
		return abi.NewEvent(name, name, false, inputs)
	}

	tests := []struct {
		name string
		a    *abi.ABI
		opts Options
		want string
	}{
		{
			name: "nil ABI",
			want: "nil ABI",
		},
		{
			name: "missing flavour",
			a:    ping,
			want: "FlavourName is required",
		},
		{
			name: "negative schema version",
			a:    ping,
			opts: Options{FlavourName: "demo", SchemaVersion: -1},
			want: "invalid SchemaVersion -1",
		},
		{
			name: "no events",
			a:    &abi.ABI{Events: map[string]abi.Event{}},
			opts: Options{FlavourName: "demo"},
			want: "contains no events",
		},
		{
			name: "anonymous event",
			a:    &abi.ABI{Events: map[string]abi.Event{"Anon": abi.NewEvent("Anon", "Anon", true, nil)}},
			opts: Options{FlavourName: "demo"},
			want: "is anonymous",
		},
		{
			name: "all events skipped",
			a:    &abi.ABI{Events: map[string]abi.Event{"Anon": abi.NewEvent("Anon", "Anon", true, nil)}},
			opts: Options{FlavourName: "demo", SkipAnonymous: true},
			want: "no events left",
		},
		{
			name: "overloaded event",
			a: &abi.ABI{Events: map[string]abi.Event{
				"Foo":  named("Foo", nil),
				"Foo0": abi.NewEvent("Foo0", "Foo", false, nil),
			}},
			opts: Options{FlavourName: "demo"},
			want: "overloaded events are not supported",
		},
		{
			name: "unnamed input",
			a: &abi.ABI{Events: map[string]abi.Event{
				"Bad": {Name: "Bad", RawName: "Bad", Inputs: abi.Arguments{{Type: *addr}}},
			}},
			opts: Options{FlavourName: "demo"},
			want: "input 0 has no name",
		},
		{
			name: "duplicate input",
			a: &abi.ABI{Events: map[string]abi.Event{
				"Bad": {Name: "Bad", RawName: "Bad", Inputs: abi.Arguments{
					{Name: "x", Type: *addr}, {Name: "x", Type: *addr},
				}},
			}},
			opts: Options{FlavourName: "demo"},
			want: `duplicate input name "x"`,
		},
		{
			name: "unknown override event",
			a:    ping,
			opts: Options{FlavourName: "demo", Overrides: map[string]EventOverride{
				"Missing": {Title: "x"},
			}},
			want: "override for unknown event",
		},
		{
			name: "unknown override property",
			a:    ping,
			opts: Options{FlavourName: "demo", Overrides: map[string]EventOverride{
				"Ping": {Properties: map[string]string{"missing": "x"}},
			}},
			want: "override for unknown property",
		},
		{
			name: "duplicate $id",
			a: &abi.ABI{Events: map[string]abi.Event{
				"FooBar":  named("FooBar", nil),
				"Foo_Bar": named("Foo_Bar", nil),
			}},
			opts: Options{FlavourName: "demo"},
			want: "produce the same $id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Generate(tt.a, EventType, tt.opts)
			if err == nil {
				t.Fatal("Generate succeeded, want error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want substring %q", err, tt.want)
			}
		})
	}
}

func TestMarshalDeterministicAndValidSchemas(t *testing.T) {
	opts := Options{FlavourName: "demo"}
	a := mustABI(t, pingABI)

	first, err := Generate(a, EventType, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := Generate(a, EventType, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("Generate is not deterministic")
	}

	raw, err := Marshal(first)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	again, err := Marshal(first)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Equal(raw, again) {
		t.Error("Marshal is not deterministic")
	}
	if !bytes.HasSuffix(raw, []byte("\n")) || bytes.HasSuffix(raw, []byte("\n\n")) {
		t.Errorf("output must end with exactly one newline: %q", raw[len(raw)-4:])
	}

	var bundle map[string]json.RawMessage
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("unmarshal bundle: %v", err)
	}
	if len(bundle) != 1 {
		t.Fatalf("bundle has %d entries, want 1", len(bundle))
	}
	for name, doc := range bundle {
		if _, err := schema.Compile(doc); err != nil {
			t.Errorf("schema %q does not compile: %v", name, err)
		}
	}
}

func TestMarshalDoesNotEscapeHTML(t *testing.T) {
	title := "<ping> & friends"
	schemas, err := Generate(mustABI(t, pingABI), EventType, Options{
		FlavourName: "demo",
		Overrides:   map[string]EventOverride{"Ping": {Title: title}},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	raw, err := Marshal(schemas)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Contains(raw, []byte(title)) {
		t.Errorf("output does not contain the literal title: %s", raw)
	}
	if bytes.Contains(raw, []byte(`\u003c`)) {
		t.Errorf("output contains escaped HTML: %s", raw)
	}
}

func TestWriteFileAndCheck(t *testing.T) {
	a := mustABI(t, pingABI)
	opts := Options{FlavourName: "demo"}
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "schemas.json")

	if err := WriteFile(a, EventType, opts, path); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	schemas, err := Generate(a, EventType, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	want, err := Marshal(schemas)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Error("written file differs from Marshal output")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want 644", info.Mode().Perm())
	}
	if err := Check(a, EventType, opts, path); err != nil {
		t.Fatalf("Check: %v", err)
	}

	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := Check(a, EventType, opts, path); err == nil || !strings.Contains(err.Error(), "is stale") {
		t.Errorf("Check error = %v, want stale error", err)
	} else if !strings.Contains(err.Error(), "first difference at line") {
		t.Errorf("Check error = %v, want a diff", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := Check(a, EventType, opts, path); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Errorf("Check error = %v, want missing error", err)
	}

	matches, err := filepath.Glob(filepath.Join(dir, "nested", ".abischema-*.tmp"))
	if err != nil {
		t.Fatalf("Glob: %v", err)
	}
	if len(matches) != 0 {
		t.Errorf("leftover temp files: %v", matches)
	}
}
