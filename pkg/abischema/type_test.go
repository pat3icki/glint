package abischema

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

func TestTypeSchema(t *testing.T) {
	uint8Schema := map[string]any{"type": "integer", "minimum": 0, "maximum": uint64(255)}
	uintString := map[string]any{"type": "string", "pattern": patternUint}

	tests := []struct {
		name       string
		typ        string
		components []abi.ArgumentMarshaling
		want       map[string]any
	}{
		{"bool", "bool", nil, map[string]any{"type": "boolean"}},
		{"string", "string", nil, map[string]any{"type": "string"}},
		{"address", "address", nil, map[string]any{"type": "string", "pattern": patternAddress}},
		{"bytes", "bytes", nil, map[string]any{"type": "string", "pattern": patternBytes}},
		{"bytes32", "bytes32", nil, map[string]any{"type": "string", "pattern": "^0x[0-9a-f]{64}$"}},
		{"uint8", "uint8", nil, uint8Schema},
		{"uint32", "uint32", nil, map[string]any{
			"type": "integer", "minimum": 0, "maximum": uint64(math.MaxUint32),
		}},
		{"uint64", "uint64", nil, map[string]any{
			"type": "integer", "minimum": 0, "maximum": uint64(math.MaxUint64),
		}},
		{"uint128", "uint128", nil, uintString},
		{"int8", "int8", nil, map[string]any{
			"type": "integer", "minimum": int64(-128), "maximum": int64(127),
		}},
		{"int64", "int64", nil, map[string]any{
			"type": "integer", "minimum": int64(math.MinInt64), "maximum": int64(math.MaxInt64),
		}},
		{"int128", "int128", nil, map[string]any{"type": "string", "pattern": patternInt}},
		{"uint8 slice", "uint8[]", nil, map[string]any{"type": "array", "items": uint8Schema}},
		{"uint8 array", "uint8[2]", nil, map[string]any{
			"type": "array", "items": uint8Schema, "minItems": 2, "maxItems": 2,
		}},
		{"uint256 slice", "uint256[]", nil, map[string]any{"type": "array", "items": uintString}},
		{"tuple", "tuple", []abi.ArgumentMarshaling{
			{Name: "a", Type: "uint8"}, {Name: "b", Type: "string"},
		}, map[string]any{
			"type":                 "object",
			"required":             []string{"a", "b"},
			"additionalProperties": false,
			"properties": map[string]any{
				"a": uint8Schema,
				"b": map[string]any{"type": "string"},
			},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typ, err := abi.NewType(tt.typ, tt.typ, tt.components)
			if err != nil {
				t.Fatalf("abi.NewType: %v", err)
			}
			got, err := typeSchema(&typ)
			if err != nil {
				t.Fatalf("typeSchema: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("typeSchema(%s) = %v, want %v", tt.typ, got, tt.want)
			}
		})
	}
}

func TestTypeSchemaErrors(t *testing.T) {
	tests := []struct {
		name string
		typ  abi.Type
		want string
	}{
		{"invalid uint width", abi.Type{T: abi.UintTy, Size: 7}, "invalid integer width 7"},
		{"invalid int width", abi.Type{T: abi.IntTy, Size: 264}, "invalid integer width 264"},
		{"slice without element", abi.Type{T: abi.SliceTy}, "has no element type"},
		{"array without element", abi.Type{T: abi.ArrayTy, Size: 2}, "has no element type"},
		{"invalid fixed bytes", abi.Type{T: abi.FixedBytesTy, Size: 33}, "invalid fixed bytes size 33"},
		{"unsupported type", abi.Type{T: abi.FunctionTy}, "unsupported ABI type"},
		{"unnamed tuple component", abi.Type{
			T: abi.TupleTy, TupleElems: []*abi.Type{{T: abi.BoolTy}}, TupleRawNames: []string{""},
		}, "tuple component 0 has no name"},
		{"tuple name mismatch", abi.Type{
			T: abi.TupleTy, TupleElems: []*abi.Type{{T: abi.BoolTy}}, TupleRawNames: nil,
		}, "tuple has 1 elements but 0 names"},
		{"duplicate tuple component", abi.Type{
			T:             abi.TupleTy,
			TupleElems:    []*abi.Type{{T: abi.BoolTy}, {T: abi.BoolTy}},
			TupleRawNames: []string{"x", "x"},
		}, `duplicate tuple component name "x"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := typeSchema(&tt.typ)
			if err == nil {
				t.Fatal("typeSchema succeeded, want error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want substring %q", err, tt.want)
			}
		})
	}
}

func TestInputSchemaIndexed(t *testing.T) {
	tests := []struct {
		name     string
		typ      string
		pattern  string
		wantNote string
	}{
		{"indexed bytes", "bytes", patternHash, "keccak256 hash"},
		{"indexed string", "string", patternHash, "keccak256 hash"},
		{"indexed array", "uint256[]", patternHash, "keccak256 hash"},
		{"indexed address", "address", patternAddress, "Address as"},
		{"indexed uint256", "uint256", patternUint, "Integer as a decimal string"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typ := mustType(t, tt.typ)
			s, err := inputSchema(abi.Argument{Name: "x", Type: *typ, Indexed: true})
			if err != nil {
				t.Fatalf("inputSchema: %v", err)
			}
			if s["pattern"] != tt.pattern {
				t.Errorf("pattern = %v, want %s", s["pattern"], tt.pattern)
			}
			desc, _ := s["description"].(string)
			if !strings.Contains(desc, tt.wantNote) || !strings.Contains(desc, "indexed") {
				t.Errorf("description = %q, want %q and indexed note", desc, tt.wantNote)
			}
		})
	}
}

func TestSnakeCase(t *testing.T) {
	tests := map[string]string{
		"Ping":                "ping",
		"TokenAdded":          "token_added",
		"VouchersMintedBatch": "vouchers_minted_batch",
		"URI":                 "uri",
		"ERC20Transfer":       "erc20_transfer",
		"IPFSHash":            "ipfs_hash",
		"Foo_Bar":             "foo_bar",
	}
	for in, want := range tests {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}
