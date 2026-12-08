package abischema

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

const (
	patternAddress = "^0x[0-9a-f]{40}$"
	patternHash    = "^0x[0-9a-f]{64}$"
	patternBytes   = "^0x([0-9a-f]{2})*$"
	patternUint    = "^(0|[1-9][0-9]*)$"
	patternInt     = "^-?(0|[1-9][0-9]*)$"
)

// inputSchema returns the schema (including description) for one event input.
func inputSchema(in abi.Argument) (map[string]any, error) {
	t := in.Type

	var (
		s   map[string]any
		err error
	)
	if in.Indexed && hashedWhenIndexed(&t) {
		// Only the keccak256 hash is stored in the topic.
		s = map[string]any{"type": "string", "pattern": patternHash}
	} else {
		s, err = typeSchema(&t)
		if err != nil {
			return nil, err
		}
	}

	if d := describeInput(&t, in.Indexed); d != "" {
		s["description"] = d
	}
	return s, nil
}

// hashedWhenIndexed reports whether an indexed input of this type is stored
// in the topic as a keccak256 hash instead of the value.
func hashedWhenIndexed(t *abi.Type) bool {
	switch t.T {
	case abi.StringTy, abi.BytesTy, abi.SliceTy, abi.ArrayTy, abi.TupleTy:
		return true
	}
	return false
}

// typeSchema maps an ABI type to a JSON Schema fragment.
func typeSchema(t *abi.Type) (map[string]any, error) {
	switch t.T {
	case abi.BoolTy:
		return map[string]any{"type": "boolean"}, nil

	case abi.StringTy:
		return map[string]any{"type": "string"}, nil

	case abi.AddressTy:
		return map[string]any{"type": "string", "pattern": patternAddress}, nil

	case abi.BytesTy:
		return map[string]any{"type": "string", "pattern": patternBytes}, nil

	case abi.FixedBytesTy:
		if t.Size < 1 || t.Size > 32 {
			return nil, fmt.Errorf("invalid fixed bytes size %d", t.Size)
		}
		return map[string]any{
			"type":    "string",
			"pattern": fmt.Sprintf("^0x[0-9a-f]{%d}$", 2*t.Size),
		}, nil

	case abi.UintTy:
		return uintSchema(t.Size)

	case abi.IntTy:
		return intSchema(t.Size)

	case abi.SliceTy:
		if t.Elem == nil {
			return nil, fmt.Errorf("slice type %s has no element type", t.String())
		}
		items, err := typeSchema(t.Elem)
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": "array", "items": items}, nil

	case abi.ArrayTy:
		if t.Elem == nil {
			return nil, fmt.Errorf("array type %s has no element type", t.String())
		}
		items, err := typeSchema(t.Elem)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"type":     "array",
			"items":    items,
			"minItems": t.Size,
			"maxItems": t.Size,
		}, nil

	case abi.TupleTy:
		return tupleSchema(t)
	}

	return nil, fmt.Errorf("unsupported ABI type %q", t.String())
}

func checkIntSize(size int) error {
	if size < 8 || size > 256 || size%8 != 0 {
		return fmt.Errorf("invalid integer width %d", size)
	}
	return nil
}

// uintSchema follows go-ethereum's Go-type split: narrow widths are native
// JSON integers, wide ones are decimal strings (*big.Int is stringified).
func uintSchema(size int) (map[string]any, error) {
	if err := checkIntSize(size); err != nil {
		return nil, err
	}
	switch {
	case size <= 32:
		return map[string]any{
			"type":    "integer",
			"minimum": 0,
			"maximum": uint64(1)<<uint(size) - 1,
		}, nil
	case size <= 64:
		return map[string]any{
			"type":    "integer",
			"minimum": 0,
			"maximum": uint64(math.MaxUint64),
		}, nil
	default:
		return map[string]any{"type": "string", "pattern": patternUint}, nil
	}
}

func intSchema(size int) (map[string]any, error) {
	if err := checkIntSize(size); err != nil {
		return nil, err
	}
	switch {
	case size <= 32:
		return map[string]any{
			"type":    "integer",
			"minimum": -(int64(1) << uint(size-1)),
			"maximum": int64(1)<<uint(size-1) - 1,
		}, nil
	case size <= 64:
		return map[string]any{
			"type":    "integer",
			"minimum": int64(math.MinInt64),
			"maximum": int64(math.MaxInt64),
		}, nil
	default:
		return map[string]any{"type": "string", "pattern": patternInt}, nil
	}
}

func tupleSchema(t *abi.Type) (map[string]any, error) {
	if len(t.TupleElems) != len(t.TupleRawNames) {
		return nil, fmt.Errorf("tuple has %d elements but %d names",
			len(t.TupleElems), len(t.TupleRawNames))
	}
	props := make(map[string]any, len(t.TupleElems))
	required := make([]string, 0, len(t.TupleElems))
	for i, el := range t.TupleElems {
		name := t.TupleRawNames[i]
		if name == "" {
			return nil, fmt.Errorf("tuple component %d has no name", i)
		}
		if _, dup := props[name]; dup {
			return nil, fmt.Errorf("duplicate tuple component name %q", name)
		}
		s, err := typeSchema(el)
		if err != nil {
			return nil, fmt.Errorf("tuple component %q: %w", name, err)
		}
		props[name] = s
		required = append(required, name)
	}
	return map[string]any{
		"type":                 "object",
		"required":             required,
		"additionalProperties": false,
		"properties":           props,
	}, nil
}

// describeInput builds the generated property description.
func describeInput(t *abi.Type, indexed bool) string {
	var parts []string

	if indexed && hashedWhenIndexed(t) {
		parts = append(parts, "keccak256 hash of the value as 0x-prefixed lowercase hex.")
	} else {
		inner := t
		for (inner.T == abi.SliceTy || inner.T == abi.ArrayTy) && inner.Elem != nil {
			inner = inner.Elem
		}
		switch inner.T {
		case abi.AddressTy:
			parts = append(parts, "Address as 0x-prefixed lowercase hex.")
		case abi.UintTy, abi.IntTy:
			if inner.Size > 64 {
				parts = append(parts, "Integer as a decimal string.")
			}
		}
	}

	switch {
	case indexed && len(parts) == 0:
		return "Indexed input, recovered from topic"
	case indexed:
		return strings.Join(parts, " ") + " (indexed, recovered from topic)"
	default:
		return strings.Join(parts, " ")
	}
}

// snakeCase converts CamelCase event names to snake_case.
// TokenAdded -> token_added, ERC20Transfer -> erc20_transfer.
func snakeCase(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) && i > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if prev != '_' && (unicode.IsLower(prev) || unicode.IsDigit(prev) ||
				(unicode.IsUpper(prev) && nextLower)) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
