// SPDX-License-Identifier: MIT

package glintdough

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"

	"github.com/pat3icki/glint/pkg/blockchain"
)

// EncodeCaller implements blockchain.Plugin. It only encodes method and params
// into ABI calldata; executing the eth_call is exclusively the blockchain
// package's job. The returned bytes are the 4-byte selector followed by packed
// inputs.
func (p *GlintDoughPlugin) EncodeCaller(method string, params any) ([]byte, error) {
	p.mu.RLock()
	contractABI := p.abi
	p.mu.RUnlock()

	abiMethod, ok := contractABI.Methods[method]
	if !ok {
		return nil, fmt.Errorf("%w: %s", blockchain.ErrUnknownMethod, method)
	}

	values, err := argsFromParams(abiMethod, method, params)
	if err != nil {
		return nil, err
	}
	input, err := abiMethod.Inputs.Pack(values...)
	if err != nil {
		return nil, invalidArg(method, "inputs", err)
	}

	calldata := make([]byte, 0, len(abiMethod.ID)+len(input))
	calldata = append(calldata, abiMethod.ID[:]...)
	return append(calldata, input...), nil
}

// EncodeTransact implements blockchain.Plugin. Transaction calldata uses the
// same ABI encoding as a read call; signing and submission happen outside the
// plugin.
func (p *GlintDoughPlugin) EncodeTransact(method string, params any) ([]byte, error) {
	return p.EncodeCaller(method, params)
}

// argsFromParams turns params into positional ABI values. Registry.Call hands
// plugins params in canonical form (see blockchain.IsJSONNative): those are
// converted directly with no JSON round trip. Anything else, such as typed Go
// values from a direct EncodeCaller call, takes the JSON path as before.
func argsFromParams(m abi.Method, methodName string, params any) ([]any, error) {
	switch v := params.(type) {
	case nil:
		return argsFromGeneric(m, methodName, []any{})
	case []any, map[string]any:
		if blockchain.IsJSONNative(v) {
			return argsFromGeneric(m, methodName, v)
		}
	}
	raw, err := paramsJSON(methodName, params)
	if err != nil {
		return nil, err
	}
	return decodeCallArgs(m, methodName, raw)
}

// paramsJSON accepts either raw JSON or any Go value that can be marshalled
// to a JSON array (positional) or object (keyed by ABI input name).
func paramsJSON(method string, params any) (json.RawMessage, error) {
	if params == nil {
		return json.RawMessage("[]"), nil
	}
	switch v := params.(type) {
	case json.RawMessage:
		return v, nil
	case []byte:
		return json.RawMessage(v), nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, invalidArg(method, "params", err)
	}
	return raw, nil
}

// decodeCallArgs converts JSON arguments into Go values acceptable to
// abi.Arguments.Pack. Both positional arrays and objects keyed by ABI input
// name are accepted.
func decodeCallArgs(method abi.Method, methodName string, raw json.RawMessage) ([]any, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = []byte("[]")
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return nil, invalidArg(methodName, "json", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, invalidArg(methodName, "json", fmt.Errorf("unexpected trailing data"))
	}

	return argsFromGeneric(method, methodName, parsed)
}

// argsFromGeneric converts a JSON-shaped value (positional []any or
// map[string]any keyed by ABI input name) into abi.Arguments.Pack values.
func argsFromGeneric(method abi.Method, methodName string, parsed any) ([]any, error) {
	values := make([]any, len(method.Inputs))
	switch v := parsed.(type) {
	case []any:
		if len(v) != len(method.Inputs) {
			return nil, invalidArg(methodName, "count", fmt.Errorf("got %d values for %d inputs", len(v), len(method.Inputs)))
		}
		for i, input := range method.Inputs {
			value, err := coerceABIType(input.Type, v[i])
			if err != nil {
				return nil, invalidArg(methodName, input.Name, err)
			}
			values[i] = value
		}
	case map[string]any:
		for i, input := range method.Inputs {
			item, ok := v[input.Name]
			if !ok {
				return nil, invalidArg(methodName, input.Name, fmt.Errorf("missing argument"))
			}
			value, err := coerceABIType(input.Type, item)
			if err != nil {
				return nil, invalidArg(methodName, input.Name, err)
			}
			values[i] = value
		}
	default:
		return nil, invalidArg(methodName, "json", fmt.Errorf("expected an array or object"))
	}
	return values, nil
}

func invalidArg(method, path string, err error) error {
	if path == "" {
		path = "argument"
	}
	return fmt.Errorf("%w: %s %s: %w", blockchain.ErrInvalidCallArgs, method, path, err)
}

// coerceABIType turns a JSON-decoded value into the Go type expected by
// go-ethereum's ABI packer for t.
func coerceABIType(t abi.Type, raw any) (any, error) {
	switch t.T {
	case abi.IntTy, abi.UintTy:
		n, err := decimalToBigInt(raw)
		if err != nil {
			return nil, err
		}
		target := t.GetType()
		switch target.Kind() {
		case reflect.Pointer: // *big.Int for 256-bit values
			return n, nil
		case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			if !n.IsUint64() || target.OverflowUint(n.Uint64()) {
				return nil, fmt.Errorf("%s out of range for %s", n, t)
			}
			return reflect.ValueOf(n.Uint64()).Convert(target).Interface(), nil
		default: // signed integer types
			if !n.IsInt64() || target.OverflowInt(n.Int64()) {
				return nil, fmt.Errorf("%s out of range for %s", n, t)
			}
			return reflect.ValueOf(n.Int64()).Convert(target).Interface(), nil
		}

	case abi.BoolTy:
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("expected bool, got %T", raw)
		}
		return b, nil

	case abi.StringTy:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", raw)
		}
		return s, nil

	case abi.AddressTy:
		s, ok := raw.(string)
		if !ok || !common.IsHexAddress(s) {
			return nil, fmt.Errorf("expected 0x-prefixed address, got %v", raw)
		}
		return common.HexToAddress(s), nil

	case abi.BytesTy:
		return hexBytes(raw)

	case abi.FixedBytesTy:
		b, err := hexBytes(raw)
		if err != nil {
			return nil, err
		}
		if len(b) != t.Size {
			return nil, fmt.Errorf("expected %d bytes, got %d", t.Size, len(b))
		}
		out := reflect.New(t.GetType()).Elem()
		reflect.Copy(out, reflect.ValueOf(b))
		return out.Interface(), nil

	case abi.ArrayTy, abi.SliceTy:
		items, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("expected array, got %T", raw)
		}
		if t.T == abi.ArrayTy && len(items) != t.Size {
			return nil, fmt.Errorf("expected %d elements, got %d", t.Size, len(items))
		}
		out := reflect.MakeSlice(reflect.SliceOf(t.Elem.GetType()), len(items), len(items))
		for i, item := range items {
			value, err := coerceABIType(*t.Elem, item)
			if err != nil {
				return nil, fmt.Errorf("element %d: %w", i, err)
			}
			out.Index(i).Set(reflect.ValueOf(value))
		}
		if t.T == abi.ArrayTy {
			array := reflect.New(t.GetType()).Elem()
			reflect.Copy(array, out)
			return array.Interface(), nil
		}
		return out.Interface(), nil

	case abi.TupleTy:
		out := reflect.New(t.TupleType).Elem()
		switch v := raw.(type) {
		case []any:
			if len(v) != len(t.TupleElems) {
				return nil, fmt.Errorf("expected %d tuple fields, got %d", len(t.TupleElems), len(v))
			}
			for i, item := range v {
				value, err := coerceABIType(*t.TupleElems[i], item)
				if err != nil {
					return nil, fmt.Errorf("tuple field %s: %w", t.TupleRawNames[i], err)
				}
				out.Field(i).Set(reflect.ValueOf(value))
			}
		case map[string]any:
			for i, elem := range t.TupleElems {
				item, ok := v[t.TupleRawNames[i]]
				if !ok {
					return nil, fmt.Errorf("missing tuple field %s", t.TupleRawNames[i])
				}
				value, err := coerceABIType(*elem, item)
				if err != nil {
					return nil, fmt.Errorf("tuple field %s: %w", t.TupleRawNames[i], err)
				}
				out.Field(i).Set(reflect.ValueOf(value))
			}
		default:
			return nil, fmt.Errorf("expected tuple array or object, got %T", raw)
		}
		return out.Interface(), nil
	}

	return nil, fmt.Errorf("unsupported ABI type %s", t)
}

func decimalToBigInt(raw any) (*big.Int, error) {
	switch v := raw.(type) {
	case json.Number:
		if n, ok := new(big.Int).SetString(string(v), 10); ok {
			return n, nil
		}
	case string:
		base := 10
		s := v
		if strings.HasPrefix(strings.ToLower(s), "0x") {
			base, s = 16, s[2:]
		}
		if n, ok := new(big.Int).SetString(s, base); ok {
			return n, nil
		}
	case *big.Int:
		if v != nil {
			return v, nil
		}
	case int:
		return big.NewInt(int64(v)), nil
	case int8:
		return big.NewInt(int64(v)), nil
	case int16:
		return big.NewInt(int64(v)), nil
	case int32:
		return big.NewInt(int64(v)), nil
	case int64:
		return big.NewInt(v), nil
	case uint:
		return new(big.Int).SetUint64(uint64(v)), nil
	case uint8:
		return new(big.Int).SetUint64(uint64(v)), nil
	case uint16:
		return new(big.Int).SetUint64(uint64(v)), nil
	case uint32:
		return new(big.Int).SetUint64(uint64(v)), nil
	case uint64:
		return new(big.Int).SetUint64(v), nil
	case float64:
		if !math.IsInf(v, 0) && !math.IsNaN(v) && math.Trunc(v) == v {
			n, accuracy := new(big.Float).SetFloat64(v).Int(nil)
			if accuracy == big.Exact {
				return n, nil
			}
		}
	}
	return nil, fmt.Errorf("expected decimal integer, got %v", raw)
}

func hexBytes(raw any) ([]byte, error) {
	s, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("expected hex string, got %T", raw)
	}
	if s != "" && !strings.HasPrefix(strings.ToLower(s), "0x") {
		return nil, fmt.Errorf("expected 0x-prefixed hex string")
	}
	return common.FromHex(s), nil
}
