// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/hashicorp/go-memdb"
)

const (
	abiSchemasTable      = "abi_schemas"
	abiSchemaGroupsTable = "abi_schema_groups"

	idIndex      = "id"
	groupIndex   = "group"
	flavourIndex = "flavour"
)

type abiSchemaGroup struct {
	flavour string
	typ     string
}

type abiSchemaRecord struct {
	Key             string
	GroupKey        string
	FlavourName     string
	Type            string
	Name            string
	Data            json.RawMessage
	CallKind        string
	StateMutability string
}

type abiSchemaGroupRecord struct {
	Key         string
	FlavourName string
}

// abiSchemaDBSchema describes the go-memdb tables and indexes backing
// MemoryStore. Keys are length-prefixed so component boundaries cannot collide.
var abiSchemaDBSchema = &memdb.DBSchema{
	Tables: map[string]*memdb.TableSchema{
		abiSchemasTable: {
			Name: abiSchemasTable,
			Indexes: map[string]*memdb.IndexSchema{
				idIndex: {
					Name:    idIndex,
					Unique:  true,
					Indexer: &memdb.StringFieldIndex{Field: "Key"},
				},
				groupIndex: {
					Name:    groupIndex,
					Unique:  false,
					Indexer: &memdb.StringFieldIndex{Field: "GroupKey"},
				},
				flavourIndex: {
					Name:    flavourIndex,
					Unique:  false,
					Indexer: &memdb.StringFieldIndex{Field: "FlavourName"},
				},
			},
		},
		abiSchemaGroupsTable: {
			Name: abiSchemaGroupsTable,
			Indexes: map[string]*memdb.IndexSchema{
				idIndex: {
					Name:    idIndex,
					Unique:  true,
					Indexer: &memdb.StringFieldIndex{Field: "Key"},
				},
				flavourIndex: {
					Name:    flavourIndex,
					Unique:  false,
					Indexer: &memdb.StringFieldIndex{Field: "FlavourName"},
				},
			},
		},
	},
}

// MemoryStore is a concurrency-safe in-memory cache owned by Store, backed by
// hashicorp/go-memdb. A zero value is ready for use.
type MemoryStore struct {
	initMu sync.Mutex
	db     *memdb.MemDB
}

// NewMemoryStore returns an empty in-memory cache.
func NewMemoryStore() *MemoryStore {
	m := &MemoryStore{}
	_ = m.memDB()
	return m
}

func (m *MemoryStore) memDB() *memdb.MemDB {
	m.initMu.Lock()
	defer m.initMu.Unlock()
	if m.db == nil {
		db, err := memdb.NewMemDB(abiSchemaDBSchema)
		if err != nil {
			panic(fmt.Sprintf("storage: initialize MemoryStore schema: %v", err))
		}
		m.db = db
	}
	return m.db
}

func schemaRecordKey(k ABISchemaKey) string {
	return fmt.Sprintf("%d:%s%d:%s%s", len(k.FlavourName), k.FlavourName, len(k.Type), k.Type, k.Name)
}

func schemaGroupKey(flavour, typ string) string {
	return fmt.Sprintf("%d:%s%d:%s", len(flavour), flavour, len(typ), typ)
}

func newSchemaRecord(row ABISchema) *abiSchemaRecord {
	key := ABISchemaKey{FlavourName: row.FlavourName, Type: row.Type, Name: row.Name}
	return &abiSchemaRecord{
		Key:             schemaRecordKey(key),
		GroupKey:        schemaGroupKey(row.FlavourName, row.Type),
		FlavourName:     row.FlavourName,
		Type:            row.Type,
		Name:            row.Name,
		Data:            cloneRaw(row.Data),
		CallKind:        row.CallKind,
		StateMutability: row.StateMutability,
	}
}

// GetABISchema returns a copy of a cached schema. The bool is false on a miss.
func (m *MemoryStore) GetABISchema(key ABISchemaKey) (json.RawMessage, bool) {
	txn := m.memDB().Txn(false)
	defer txn.Abort()

	raw, err := txn.First(abiSchemasTable, idIndex, schemaRecordKey(key))
	if err != nil || raw == nil {
		return nil, false
	}
	rec, ok := raw.(*abiSchemaRecord)
	if !ok {
		return nil, false
	}
	return cloneRaw(rec.Data), true
}

// GetABISchemas returns a copy of a cached, complete (flavour, type) group.
func (m *MemoryStore) GetABISchemas(flavour, typ string) ([]ABISchema, bool) {
	txn := m.memDB().Txn(false)
	defer txn.Abort()

	groupKey := schemaGroupKey(flavour, typ)
	rawGroup, err := txn.First(abiSchemaGroupsTable, idIndex, groupKey)
	if err != nil || rawGroup == nil {
		return nil, false
	}

	it, err := txn.Get(abiSchemasTable, groupIndex, groupKey)
	if err != nil {
		return nil, false
	}
	rows := make([]ABISchema, 0)
	for raw := it.Next(); raw != nil; raw = it.Next() {
		rec, ok := raw.(*abiSchemaRecord)
		if !ok {
			continue
		}
		rows = append(rows, ABISchema{
			FlavourName:     rec.FlavourName,
			Type:            rec.Type,
			Name:            rec.Name,
			Data:            cloneRaw(rec.Data),
			CallKind:        rec.CallKind,
			StateMutability: rec.StateMutability,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows, true
}

// PutABISchemas caches individual schema rows without assuming the full group
// has been loaded.
func (m *MemoryStore) PutABISchemas(rows []ABISchema) {
	if len(rows) == 0 {
		return
	}
	txn := m.memDB().Txn(true)
	defer txn.Abort()

	for _, row := range rows {
		if err := txn.Insert(abiSchemasTable, newSchemaRecord(row)); err != nil {
			return
		}
	}
	txn.Commit()
}

// ReplaceABISchemas replaces the cached contents of one (flavour, type) group
// and marks that group as complete.
func (m *MemoryStore) ReplaceABISchemas(flavour, typ string, rows []ABISchema) {
	txn := m.memDB().Txn(true)
	defer txn.Abort()

	groupKey := schemaGroupKey(flavour, typ)
	if err := deleteSchemaGroup(txn, groupKey); err != nil {
		return
	}
	for _, row := range rows {
		if err := txn.Insert(abiSchemasTable, newSchemaRecord(row)); err != nil {
			return
		}
	}
	if err := txn.Insert(abiSchemaGroupsTable, &abiSchemaGroupRecord{
		Key:         groupKey,
		FlavourName: flavour,
	}); err != nil {
		return
	}
	txn.Commit()
}

// InvalidateABISchemas drops cached entries for a flavour/type pair. An empty
// typ invalidates every schema type for the flavour.
func (m *MemoryStore) InvalidateABISchemas(flavour, typ string) {
	txn := m.memDB().Txn(true)
	defer txn.Abort()

	if typ == "" {
		if err := deleteByIndex(txn, abiSchemasTable, flavourIndex, flavour); err != nil {
			return
		}
		if err := deleteByIndex(txn, abiSchemaGroupsTable, flavourIndex, flavour); err != nil {
			return
		}
		txn.Commit()
		return
	}

	groupKey := schemaGroupKey(flavour, typ)
	if err := deleteSchemaGroup(txn, groupKey); err != nil {
		return
	}
	if err := deleteByIndex(txn, abiSchemaGroupsTable, idIndex, groupKey); err != nil {
		return
	}
	txn.Commit()
}

func deleteSchemaGroup(txn *memdb.Txn, groupKey string) error {
	return deleteByIndex(txn, abiSchemasTable, groupIndex, groupKey)
}

func deleteByIndex(txn *memdb.Txn, table, index, key string) error {
	it, err := txn.Get(table, index, key)
	if err != nil {
		return err
	}
	var objs []interface{}
	for raw := it.Next(); raw != nil; raw = it.Next() {
		objs = append(objs, raw)
	}
	for _, obj := range objs {
		if err := txn.Delete(table, obj); err != nil {
			return err
		}
	}
	return nil
}

func deleteAll(txn *memdb.Txn, table string) error {
	it, err := txn.Get(table, idIndex)
	if err != nil {
		return err
	}
	var objs []interface{}
	for raw := it.Next(); raw != nil; raw = it.Next() {
		objs = append(objs, raw)
	}
	for _, obj := range objs {
		if err := txn.Delete(table, obj); err != nil {
			return err
		}
	}
	return nil
}

// Clear removes all cached entries.
func (m *MemoryStore) Clear() {
	txn := m.memDB().Txn(true)
	defer txn.Abort()

	for _, table := range []string{abiSchemasTable, abiSchemaGroupsTable} {
		if err := deleteAll(txn, table); err != nil {
			return
		}
	}
	txn.Commit()
}
