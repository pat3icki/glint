// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
)

func TestMemoryStoreDefensiveCopies(t *testing.T) {
	m := NewMemoryStore()

	row := ABISchema{
		FlavourName: "flav",
		Type:        "event",
		Name:        "Foo",
		Data:        json.RawMessage(`{"v":1}`),
	}
	m.PutABISchemas([]ABISchema{row})

	// Mutating the caller's slice must not alter the cached copy.
	row.Data[5] = '9'
	got, ok := m.GetABISchema(ABISchemaKey{FlavourName: "flav", Type: "event", Name: "Foo"})
	if !ok {
		t.Fatal("GetABISchema miss")
	}
	if string(got) != `{"v":1}` {
		t.Fatalf("cached data mutated through input: %s", got)
	}

	// Mutating the returned slice must not alter the cached copy.
	got[5] = '8'
	got2, ok := m.GetABISchema(ABISchemaKey{FlavourName: "flav", Type: "event", Name: "Foo"})
	if !ok {
		t.Fatal("GetABISchema miss")
	}
	if string(got2) != `{"v":1}` {
		t.Fatalf("cached data mutated through output: %s", got2)
	}

}

func TestMemoryStorePutDoesNotMarkGroupComplete(t *testing.T) {
	m := NewMemoryStore()
	m.PutABISchemas([]ABISchema{{
		FlavourName: "flav",
		Type:        "event",
		Name:        "A",
		Data:        json.RawMessage(`{"a":1}`),
	}})
	if _, ok := m.GetABISchemas("flav", "event"); ok {
		t.Fatal("GetABISchemas reported complete group after PutABISchemas")
	}
}

func TestMemoryStoreReplaceAndList(t *testing.T) {
	m := NewMemoryStore()
	m.PutABISchemas([]ABISchema{
		{FlavourName: "flav", Type: "event", Name: "Old", Data: json.RawMessage(`{"old":true}`)},
		{FlavourName: "flav", Type: "function", Name: "Fn", Data: json.RawMessage(`{"fn":true}`), CallKind: "caller", StateMutability: "view"},
		{FlavourName: "other", Type: "event", Name: "Keep", Data: json.RawMessage(`{"keep":true}`)},
	})

	m.ReplaceABISchemas("flav", "event", []ABISchema{
		{FlavourName: "flav", Type: "event", Name: "Zed", Data: json.RawMessage(`{"z":1}`)},
		{FlavourName: "flav", Type: "event", Name: "Alpha", Data: json.RawMessage(`{"a":1}`)},
	})

	rows, ok := m.GetABISchemas("flav", "event")
	if !ok {
		t.Fatal("GetABISchemas miss after Replace")
	}
	if len(rows) != 2 || rows[0].Name != "Alpha" || rows[1].Name != "Zed" {
		t.Fatalf("rows = %+v, want Alpha then Zed", rows)
	}
	if _, ok := m.GetABISchema(ABISchemaKey{FlavourName: "flav", Type: "event", Name: "Old"}); ok {
		t.Fatal("old row remained after Replace")
	}
	fnKey := ABISchemaKey{FlavourName: "flav", Type: "function", Name: "Fn"}
	if _, ok := m.GetABISchema(fnKey); !ok {
		t.Fatal("unrelated type was removed by Replace")
	}
	txn := m.memDB().Txn(false)
	raw, err := txn.First(abiSchemasTable, idIndex, schemaRecordKey(fnKey))
	if err != nil || raw == nil {
		t.Fatalf("cached function record missing: %v", err)
	}
	rec := raw.(*abiSchemaRecord)
	if rec.CallKind != "caller" || rec.StateMutability != "view" {
		t.Fatalf("unrelated type metadata lost by Replace: %+v", rec)
	}
	txn.Abort()
	if _, ok := m.GetABISchema(ABISchemaKey{FlavourName: "other", Type: "event", Name: "Keep"}); !ok {
		t.Fatal("unrelated flavour was removed by Replace")
	}
}

func TestMemoryStoreInvalidate(t *testing.T) {
	m := NewMemoryStore()
	m.ReplaceABISchemas("flav", "event", []ABISchema{
		{FlavourName: "flav", Type: "event", Name: "A", Data: json.RawMessage(`{}`)},
	})
	m.ReplaceABISchemas("flav", "function", []ABISchema{
		{FlavourName: "flav", Type: "function", Name: "B", Data: json.RawMessage(`{}`)},
	})
	m.ReplaceABISchemas("other", "event", []ABISchema{
		{FlavourName: "other", Type: "event", Name: "C", Data: json.RawMessage(`{}`)},
	})

	m.InvalidateABISchemas("flav", "event")
	if _, ok := m.GetABISchemas("flav", "event"); ok {
		t.Fatal("event group still cached after invalidation")
	}
	if _, ok := m.GetABISchemas("flav", "function"); !ok {
		t.Fatal("function group was invalidated")
	}

	m.InvalidateABISchemas("flav", "")
	if _, ok := m.GetABISchemas("flav", "function"); ok {
		t.Fatal("flavour groups still cached after wildcard invalidation")
	}
	if _, ok := m.GetABISchemas("other", "event"); !ok {
		t.Fatal("other flavour was invalidated")
	}

	m.Clear()
	if _, ok := m.GetABISchemas("other", "event"); ok {
		t.Fatal("cache not cleared")
	}
}

func TestMemoryStoreConcurrentAccess(t *testing.T) {
	m := NewMemoryStore()
	var wg sync.WaitGroup

	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				name := fmt.Sprintf("Event%d", i%5)
				row := ABISchema{
					FlavourName: "flav",
					Type:        "event",
					Name:        name,
					Data:        json.RawMessage(fmt.Sprintf(`{"g":%d,"i":%d}`, g, i)),
				}
				switch i % 4 {
				case 0:
					m.PutABISchemas([]ABISchema{row})
				case 1:
					m.ReplaceABISchemas("flav", "event", []ABISchema{row})
				case 2:
					_, _ = m.GetABISchema(row.key())
					_, _ = m.GetABISchemas("flav", "event")
				case 3:
					if i%8 == 3 {
						m.InvalidateABISchemas("flav", "event")
					} else {
						rows, _ := m.GetABISchemas("flav", "event")
						for _, r := range rows {
							_ = cloneRaw(r.Data)
						}
					}
				}
			}
		}(g)
	}
	wg.Wait()

	// A zero-value MemoryStore must also be usable.
	var zero MemoryStore
	zero.PutABISchemas([]ABISchema{{FlavourName: "f", Type: "error", Name: "E", Data: json.RawMessage(`{}`)}})
	if _, ok := zero.GetABISchema(ABISchemaKey{FlavourName: "f", Type: "error", Name: "E"}); !ok {
		t.Fatal("zero-value MemoryStore Get failed")
	}
}
