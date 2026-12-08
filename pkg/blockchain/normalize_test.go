// SPDX-License-Identifier: MIT

package blockchain

import (
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestNormalizeParams(t *testing.T) {
	cases := []struct {
		name   string
		params any
		want   any
	}{
		{"nil", nil, []any{}},
		{"nil raw", json.RawMessage(nil), []any{}},
		{"blank raw", json.RawMessage("  "), []any{}},
		{"null raw", json.RawMessage("null"), []any{}},
		{"empty bytes", []byte{}, []any{}},
		{"raw array", json.RawMessage(`["a", 7]`), []any{"a", json.Number("7")}},
		{"raw object", json.RawMessage(`{"k":"v"}`), map[string]any{"k": "v"}},
		{"bytes are raw json", []byte(`["a"]`), []any{"a"}},
		{"native slice passes through", []any{"a", 7}, []any{"a", 7}},
		{"native map passes through", map[string]any{"k": 7}, map[string]any{"k": 7}},
		{"big.Int is marshalled", []any{big.NewInt(42)}, []any{json.Number("42")}},
		{
			"address is marshalled",
			[]any{common.HexToAddress("0x0000000000000000000000000000000000000002")},
			[]any{"0x0000000000000000000000000000000000000002"},
		},
		{"typed slice is marshalled", []string{"a", "b"}, []any{"a", "b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeParams(tc.params)
			if err != nil {
				t.Fatalf("normalizeParams: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestNormalizeParamsErrors(t *testing.T) {
	cases := []struct {
		name   string
		params any
	}{
		{"malformed", json.RawMessage(`[`)},
		{"trailing data", json.RawMessage(`["a"] ["b"]`)},
		{"trailing garbage", json.RawMessage(`["a"] x`)},
		{"unmarshalable", func() {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := normalizeParams(tc.params); !errors.Is(err, ErrInvalidCallArgs) {
				t.Fatalf("error = %v, want ErrInvalidCallArgs", err)
			}
		})
	}
}

// uint256 values must survive normalisation exactly (no float64 rounding).
func TestNormalizeParamsKeepsLargeIntegersExact(t *testing.T) {
	max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))

	for name, params := range map[string]any{
		"raw json":    json.RawMessage(`[` + max.String() + `]`),
		"big.Int":     []any{max},
		"json.Number": []any{json.Number(max.String())},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := normalizeParams(params)
			if err != nil {
				t.Fatalf("normalizeParams: %v", err)
			}
			n, ok := got.([]any)[0].(json.Number)
			if !ok || n.String() != max.String() {
				t.Errorf("got %#v, want json.Number(%s)", got.([]any)[0], max)
			}
		})
	}
}

func TestIsJSONNative(t *testing.T) {
	yes := []any{nil, true, "s", json.Number("1"), 1.5, 3, uint8(3), []any{"a", map[string]any{"k": []any{1}}}}
	no := []any{big.NewInt(1), common.Address{}, []byte{1}, []string{"a"}, struct{}{}, []any{big.NewInt(1)}, map[string]any{"k": big.NewInt(1)}, float32(1)}
	for _, v := range yes {
		if !IsJSONNative(v) {
			t.Errorf("IsJSONNative(%#v) = false, want true", v)
		}
	}
	for _, v := range no {
		if IsJSONNative(v) {
			t.Errorf("IsJSONNative(%#v) = true, want false", v)
		}
	}
}
