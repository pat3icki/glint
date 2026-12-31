package abischema

import (
	"encoding/json"
	"sort"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

// CallKind classifies how a function ABI item is meant to be executed.
// It is "none" for event and error schemas, which are not callable.
type CallKind = string

const (
	CallKindNone     CallKind = "none"
	CallKindCaller   CallKind = "caller"   // pure or view: read-only eth_call
	CallKindTransact CallKind = "transact" // nonpayable or payable: signed transaction
)

// StateMutability mirrors abi.Method.StateMutability for function schemas.
// It is "none" for event and error schemas.
type StateMutability = string

const (
	MutabilityNone       StateMutability = "none"
	MutabilityPure       StateMutability = "pure"
	MutabilityView       StateMutability = "view"
	MutabilityNonpayable StateMutability = "nonpayable"
	MutabilityPayable    StateMutability = "payable"
)

// Schema pairs one generated JSON Schema document with the execution metadata
// derived from its ABI item. CallKind and StateMutability are "none" for events
// and errors; function schemas always carry a concrete CallKind and
// StateMutability.
type Schema struct {
	Name            string
	Data            json.RawMessage
	CallKind        CallKind
	StateMutability StateMutability
}

// MethodMeta derives CallKind and StateMutability from an ABI method. Public
// state-variable getters land here as view methods, so they are Caller.
func MethodMeta(m abi.Method) (CallKind, StateMutability) {
	switch m.StateMutability {
	case "pure":
		return CallKindCaller, MutabilityPure
	case "view":
		return CallKindCaller, MutabilityView
	case "payable":
		return CallKindTransact, MutabilityPayable
	case "nonpayable":
		return CallKindTransact, MutabilityNonpayable
	}
	// Legacy ABIs can omit stateMutability and rely on Constant/Payable.
	if m.Payable {
		return CallKindTransact, MutabilityPayable
	}
	if m.Constant {
		return CallKindCaller, MutabilityView
	}
	return CallKindTransact, MutabilityNonpayable
}

// GenerateSchemas generates the same schemas as Generate, together with the
// execution metadata for each ABI item. Results are ordered by ABI name and
// exclude skipped anonymous events.
func GenerateSchemas(a *abi.ABI, kind Type, opts Options) ([]Schema, error) {
	docs, err := Generate(a, kind, opts)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(docs))
	for name := range docs {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]Schema, 0, len(names))
	for _, name := range names {
		s := Schema{
			Name:            name,
			Data:            docs[name],
			CallKind:        CallKindNone,
			StateMutability: MutabilityNone,
		}
		if kind == MethodType {
			s.CallKind, s.StateMutability = MethodMeta(a.Methods[name])
		}
		out = append(out, s)
	}
	return out, nil
}
