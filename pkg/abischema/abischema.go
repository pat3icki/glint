package abischema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

const schemaURI = "https://json-schema.org/draft/2020-12/schema"

// Type selects which part of an ABI Generate turns into schemas. The three
// values mirror the three ABI members go-ethereum exposes as abi.ABI.Events,
// abi.ABI.Methods and abi.ABI.Errors.
type Type uint8

const (
	// EventType generates one schema per event, describing the decoded Data
	// object of a log that arrived from the chain.
	EventType Type = iota

	// MethodType generates one schema per ABI method, describing the params
	// accepted by Registry.Call: either a positional array or an object keyed
	// by ABI input name. (The JSON ABI calls these members "function"; the
	// generated $id keeps that segment.)
	MethodType

	// ErrorType generates one schema per custom error, describing the decoded
	// arguments of revert data: an object keyed by ABI input name. The
	// built-in Error(string) and Panic(uint256) reverts are not part of a
	// contract ABI and are not covered.
	ErrorType
)

// subject is the noun used in error messages and schema titles.
func (t Type) subject() string {
	switch t {
	case EventType:
		return "event"
	case MethodType:
		return "function"
	case ErrorType:
		return "error"
	}
	return "unknown"
}

// Generate builds one JSON Schema per event, method or error, keyed by its ABI
// name. Each value is compact JSON with sorted keys.
func Generate(a *abi.ABI, kind Type, opts Options) (map[string]json.RawMessage, error) {
	if a == nil {
		return nil, errors.New("abischema: nil ABI")
	}
	flavour := strings.TrimSpace(opts.FlavourName)
	if flavour == "" {
		return nil, errors.New("abischema: Options.FlavourName is required")
	}
	if opts.SchemaVersion < 0 {
		return nil, fmt.Errorf("abischema: invalid SchemaVersion %d (must be >= 0; 0 defaults to 1)", opts.SchemaVersion)
	}

	names, err := abiNames(a, kind)
	if err != nil {
		return nil, err
	}
	sort.Strings(names)

	subject := kind.subject()
	docs := make(map[string]map[string]any, len(names))
	idOwner := make(map[string]string, len(names))

	for _, name := range names {
		doc, skip, err := buildSchema(a, kind, flavour, name, opts)
		if err != nil {
			return nil, fmt.Errorf("abischema: %s %q: %w", subject, name, err)
		}
		if skip {
			continue
		}

		id := doc["$id"].(string)
		if other, ok := idOwner[id]; ok {
			return nil, fmt.Errorf("abischema: %ss %q and %q produce the same $id %q", subject, other, name, id)
		}
		idOwner[id] = name

		docs[name] = doc
	}

	if len(docs) == 0 {
		return nil, fmt.Errorf("abischema: no %ss left to generate after skipping anonymous events", subject)
	}

	// Apply overrides before checking and validating, so hooks observe the
	// exact schemas that will be returned.
	if err := applyOverrides(docs, kind.subject(), opts.Overrides); err != nil {
		return nil, err
	}

	out := make(map[string]json.RawMessage, len(docs))
	for _, name := range names {
		doc, ok := docs[name]
		if !ok { // skipped anonymous event
			continue
		}
		raw, err := encodeJSON(doc)
		if err != nil {
			return nil, fmt.Errorf("abischema: %s %q: %w", subject, name, err)
		}
		if err := sanityCheck(raw); err != nil {
			return nil, fmt.Errorf("abischema: %s %q: %w", subject, name, err)
		}
		if opts.Validate != nil {
			if err := opts.Validate(name, raw); err != nil {
				return nil, fmt.Errorf("abischema: %s %q failed validation: %w", subject, name, err)
			}
		}
		out[name] = raw
	}
	return out, nil
}

// abiNames returns the unsorted names of the ABI members that kind selects.
// A kind whose member set is empty is an error, so a flavour never silently
// generates nothing.
func abiNames(a *abi.ABI, kind Type) ([]string, error) {
	switch kind {
	case EventType:
		if len(a.Events) == 0 {
			return nil, errors.New("abischema: ABI contains no events")
		}
		return mapKeys(a.Events), nil
	case MethodType:
		if len(a.Methods) == 0 {
			return nil, errors.New("abischema: ABI contains no functions")
		}
		return mapKeys(a.Methods), nil
	case ErrorType:
		if len(a.Errors) == 0 {
			return nil, errors.New("abischema: ABI contains no errors")
		}
		return mapKeys(a.Errors), nil
	}
	return nil, fmt.Errorf("abischema: unknown schema type %d", kind)
}

func mapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// buildSchema produces the schema document for one ABI member. skip is true
// when the member is deliberately left out (anonymous events with
// SkipAnonymous).
func buildSchema(a *abi.ABI, kind Type, flavour, name string, opts Options) (doc map[string]any, skip bool, err error) {
	switch kind {
	case EventType:
		ev := a.Events[name]
		// abi.JSON renames overloads (Name, Name0, ...) and keeps the
		// original name in RawName.
		if ev.RawName != "" && ev.RawName != name {
			return nil, false, fmt.Errorf("event is an overload of %q; overloaded events are not supported", ev.RawName)
		}
		if ev.Anonymous {
			if opts.SkipAnonymous {
				return nil, true, nil
			}
			return nil, false, errors.New("event is anonymous and cannot be matched by topic0 (set SkipAnonymous to skip)")
		}
		doc, err = eventSchema(flavour, name, ev)
	case MethodType:
		m := a.Methods[name]
		if m.RawName != "" && m.RawName != name {
			return nil, false, fmt.Errorf("function is an overload of %q; overloaded functions are not supported", m.RawName)
		}
		doc, err = functionSchema(flavour, name, m)
	case ErrorType:
		// Solidity does not allow overloaded errors and abi.JSON does not
		// rename them, so there is no RawName to check.
		doc, err = errorSchema(flavour, name, a.Errors[name])
	}
	return doc, false, err
}

// errorSchema describes the decoded arguments of a custom error as an object
// keyed by ABI input name, the same shape as an event's Data object.
func errorSchema(flavour, name string, e abi.Error) (map[string]any, error) {
	props, required, err := inputProperties(e.Inputs)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"$schema":              schemaURI,
		"$id":                  flavour + "/error/" + snakeCase(name),
		"title":                name + " error data",
		"type":                 "object",
		"required":             required,
		"additionalProperties": false,
		"properties":           props,
	}, nil
}

func eventSchema(flavour, name string, ev abi.Event) (map[string]any, error) {
	props, required, err := inputProperties(ev.Inputs)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"$schema":              schemaURI,
		"$id":                  flavour + "/event/" + snakeCase(name),
		"title":                name + " event data",
		"type":                 "object",
		"required":             required,
		"additionalProperties": false,
		"properties":           props,
	}, nil
}

// functionSchema describes the params accepted by Registry.Call. Call accepts
// a positional array, or an object keyed by ABI input name when every input
// has a unique name, so those forms are listed under anyOf.
func functionSchema(flavour, name string, m abi.Method) (map[string]any, error) {
	items := make([]any, 0, len(m.Inputs))
	props := make(map[string]any, len(m.Inputs))
	required := make([]string, 0, len(m.Inputs))
	seen := make(map[string]struct{}, len(m.Inputs))
	named := true

	for _, in := range m.Inputs {
		s, err := inputSchema(in)
		if err != nil {
			return nil, fmt.Errorf("input %q: %w", in.Name, err)
		}
		items = append(items, s)

		if !named {
			continue
		}
		if in.Name == "" {
			named = false // unnamed inputs can only be passed positionally
			continue
		}
		if _, dup := seen[in.Name]; dup {
			named = false
			continue
		}
		seen[in.Name] = struct{}{}
		props[in.Name] = s
		required = append(required, in.Name)
	}

	array := map[string]any{
		"type":     "array",
		"minItems": len(m.Inputs),
		"maxItems": len(m.Inputs),
	}
	// Draft 2020-12 requires prefixItems to be non-empty. With no inputs,
	// minItems/maxItems of zero already restrict the array to [].
	if len(items) > 0 {
		array["prefixItems"] = items
	}
	variants := []any{array}
	if named {
		variants = append(variants, map[string]any{
			"type":                 "object",
			"required":             required,
			"additionalProperties": false,
			"properties":           props,
		})
	}

	return map[string]any{
		"$schema": schemaURI,
		"$id":     flavour + "/function/" + snakeCase(name),
		"title":   name + " call params",
		"anyOf":   variants,
	}, nil
}

// inputProperties builds the named-argument view of a set of ABI inputs.
func inputProperties(inputs abi.Arguments) (map[string]any, []string, error) {
	props := make(map[string]any, len(inputs))
	required := make([]string, 0, len(inputs))

	// abi.JSON fills empty input names with arg0, arg1, ...
	for i, in := range inputs {
		if in.Name == "" {
			return nil, nil, fmt.Errorf("input %d has no name", i)
		}
		if _, dup := props[in.Name]; dup {
			return nil, nil, fmt.Errorf("duplicate input name %q", in.Name)
		}
		s, err := inputSchema(in)
		if err != nil {
			return nil, nil, fmt.Errorf("input %q: %w", in.Name, err)
		}
		props[in.Name] = s
		required = append(required, in.Name)
	}
	return props, required, nil
}

func applyOverrides(docs map[string]map[string]any, subject string, overrides map[string]EventOverride) error {
	names := make([]string, 0, len(overrides))
	for name := range overrides {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		ov := overrides[name]
		doc, ok := docs[name]
		if !ok {
			return fmt.Errorf("abischema: override for unknown %s %q", subject, name)
		}
		if ov.Title != "" {
			doc["title"] = ov.Title
		}
		if ov.Description != "" {
			doc["description"] = ov.Description
		}
		props, ok := schemaProperties(doc)
		if !ok {
			return fmt.Errorf("abischema: schema %q has no properties to override", name)
		}

		propNames := make([]string, 0, len(ov.Properties))
		for p := range ov.Properties {
			propNames = append(propNames, p)
		}
		sort.Strings(propNames)

		for _, p := range propNames {
			prop, ok := props[p].(map[string]any)
			if !ok {
				return fmt.Errorf("abischema: override for unknown property %q of %s %q", p, subject, name)
			}
			prop["description"] = ov.Properties[p]
		}
	}
	return nil
}

// schemaProperties finds the named-argument object in a generated schema.
// Event schemas carry it at the top level; function schemas put it inside
// anyOf so Call can accept a positional array as well.
func schemaProperties(doc map[string]any) (map[string]any, bool) {
	if props, ok := doc["properties"].(map[string]any); ok {
		return props, true
	}
	variants, ok := doc["anyOf"].([]any)
	if !ok {
		return nil, false
	}
	for _, v := range variants {
		variant, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if props, ok := variant["properties"].(map[string]any); ok {
			return props, true
		}
	}
	return nil, false
}

// sanityCheck is the built-in check: valid JSON with $schema, $id and either
// a type or a non-empty composition keyword (function schemas use anyOf).
func sanityCheck(raw []byte) error {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("generated schema is not valid JSON: %w", err)
	}
	for _, key := range []string{"$schema", "$id"} {
		s, ok := m[key].(string)
		if !ok || s == "" {
			return fmt.Errorf("generated schema is missing %q", key)
		}
	}
	if s, ok := m["type"].(string); ok && s != "" {
		return nil
	}
	for _, key := range []string{"anyOf", "oneOf", "allOf"} {
		if variants, ok := m[key].([]any); ok && len(variants) > 0 {
			return nil
		}
	}
	return fmt.Errorf("generated schema is missing %q", "type")
}

// encodeJSON produces compact JSON with sorted map keys and no HTML escaping.
func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// canonical decodes raw JSON preserving numbers exactly, so re-encoding
// yields sorted keys.
func canonical(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after JSON value")
	}
	return v, nil
}

// Marshal renders schemas as one JSON document: two-space indentation,
// sorted keys, no HTML escaping, exactly one trailing newline.
func Marshal(schemas map[string]json.RawMessage) ([]byte, error) {
	doc := make(map[string]any, len(schemas))
	for name, raw := range schemas {
		v, err := canonical(raw)
		if err != nil {
			return nil, fmt.Errorf("abischema: schema for %q: %w", name, err)
		}
		doc[name] = v
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil // Encode appends exactly one newline.
}

func render(a *abi.ABI, kind Type, opts Options) ([]byte, error) {
	schemas, err := Generate(a, kind, opts)
	if err != nil {
		return nil, err
	}
	return Marshal(schemas)
}

// WriteFile generates the schemas and atomically writes them to outPath
// (temp file in the target directory, sync, rename). Parent directories are
// created as needed.
func WriteFile(a *abi.ABI, kind Type, opts Options, outPath string) (err error) {
	data, err := render(a, kind, opts)
	if err != nil {
		return err
	}

	dir := filepath.Dir(outPath)
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("abischema: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".abischema-*.tmp")
	if err != nil {
		return fmt.Errorf("abischema: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	if _, err = tmp.Write(data); err != nil {
		return fmt.Errorf("abischema: write %s: %w", tmpName, err)
	}
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("abischema: sync %s: %w", tmpName, err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("abischema: close %s: %w", tmpName, err)
	}
	if err = os.Chmod(tmpName, 0o644); err != nil {
		return fmt.Errorf("abischema: chmod %s: %w", tmpName, err)
	}
	if err = os.Rename(tmpName, outPath); err != nil {
		return fmt.Errorf("abischema: rename to %s: %w", outPath, err)
	}
	return nil
}

// Check generates in memory and compares with the file at outPath. A missing
// or stale file yields an error that includes the first differing lines.
func Check(a *abi.ABI, kind Type, opts Options, outPath string) error {
	want, err := render(a, kind, opts)
	if err != nil {
		return err
	}
	got, err := os.ReadFile(outPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("abischema: %s is missing; run the generate target", outPath)
		}
		return fmt.Errorf("abischema: read %s: %w", outPath, err)
	}
	if bytes.Equal(want, got) {
		return nil
	}
	return fmt.Errorf("abischema: %s is stale; run the generate target\n%s", outPath, firstDiff(want, got))
}

func firstDiff(want, got []byte) string {
	wl := strings.Split(string(want), "\n")
	gl := strings.Split(string(got), "\n")

	n := len(wl)
	if len(gl) < n {
		n = len(gl)
	}
	i := 0
	for i < n && wl[i] == gl[i] {
		i++
	}

	at := func(lines []string, idx int) string {
		if idx < len(lines) {
			return lines[idx]
		}
		return "<end of file>"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "first difference at line %d:\n", i+1)
	for k := 0; k < 3; k++ {
		w, g := at(wl, i+k), at(gl, i+k)
		if w == g {
			continue
		}
		fmt.Fprintf(&b, "  generated: %s\n  on disk:   %s\n", w, g)
	}
	return b.String()
}
