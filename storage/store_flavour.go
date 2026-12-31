// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage/internal/queries"
)

type flavourService struct{ client *Store }

func (s *flavourService) Register(ctx context.Context, p blockchain.Plugin) error {
	return s.client.registerFlavour(ctx, p)
}

func (s *flavourService) Get(ctx context.Context, flavourName string) (*FlavourDetails, error) {
	return s.client.getFlavour(ctx, flavourName)
}

func (s *flavourService) GetByContractAddress(ctx context.Context, network, contractAddress string) (*FlavourDetails, error) {
	return s.client.getFlavourByContractAddress(ctx, network, contractAddress)
}

func (s *flavourService) List(ctx context.Context) ([]FlavourDetails, error) {
	return s.client.listFlavours(ctx)
}

func (s *flavourService) UpdateABISchemas(ctx context.Context, schemas []ABISchema) error {
	return s.client.updateABISchemas(ctx, schemas)
}

func (s *flavourService) GetABISchema(ctx context.Context, key ABISchemaKey) (json.RawMessage, error) {
	return s.client.getABISchema(ctx, key)
}

func (s *flavourService) ListABISchemas(ctx context.Context, flavour, typ string) ([]ABISchema, error) {
	return s.client.listABISchemas(ctx, flavour, typ)
}

func (s *flavourService) ListABISchemasByFlavour(ctx context.Context, flavour string) ([]ABISchema, error) {
	return s.client.listABISchemasByFlavour(ctx, flavour)
}

func (s *Store) getFlavour(ctx context.Context, flavourName string) (*FlavourDetails, error) {
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
	if flavourName == "" {
		return nil, errors.New("storage: flavour name is required")
	}
	row, err := s.q.GetFlavourByName(ctx, flavourName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("storage: flavour %q: %w", flavourName, ErrFlavourNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: get flavour %q: %w", flavourName, err)
	}
	return flavourDetailsFromRow(row.ID, row.FlavourName, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID), nil
}

func (s *Store) getFlavourByContractAddress(ctx context.Context, network, contractAddress string) (*FlavourDetails, error) {
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
	network = strings.TrimSpace(network)
	contractAddress = strings.ToLower(strings.TrimSpace(contractAddress))
	if network == "" {
		return nil, errors.New("storage: network is required")
	}
	if contractAddress == "" {
		return nil, errors.New("storage: contract address is required")
	}
	row, err := s.q.GetFlavourByContractAddress(ctx, queries.GetFlavourByContractAddressParams{
		EvmNetwork:         network,
		EvmContractAddress: contractAddress,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("storage: flavour for %s/%s: %w", network, contractAddress, ErrFlavourNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: get flavour by contract %s/%s: %w", network, contractAddress, err)
	}
	return flavourDetailsFromRow(row.ID, row.FlavourName, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID), nil
}

func (s *Store) listFlavours(ctx context.Context) ([]FlavourDetails, error) {
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
	rows, err := s.q.ListFlavours(ctx)
	if err != nil {
		return nil, fmt.Errorf("storage: list flavours: %w", err)
	}
	out := make([]FlavourDetails, 0, len(rows))
	for _, row := range rows {
		out = append(out, *flavourDetailsFromRow(row.ID, row.FlavourName, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID))
	}
	return out, nil
}

func flavourDetailsFromRow(id, flavourName, name, description string, abi, configSchema []byte, schemaVersion int32, isActive bool, network string, chainID int64) *FlavourDetails {
	return &FlavourDetails{
		FlavourID:     id,
		FlavourName:   flavourName,
		DisplayName:   name,
		Description:   description,
		ABI:           json.RawMessage(cloneRaw(json.RawMessage(abi))),
		ConfigSchema:  json.RawMessage(cloneRaw(json.RawMessage(configSchema))),
		SchemaVersion: schemaVersion,
		IsActive:      isActive,
		Network:       network,
		ChainID:       uint64(chainID),
	}
}

// registerFlavour idempotently upserts a flavour and its event/entity type
// metadata. It is safe to call at every startup.
func (s *Store) registerFlavour(ctx context.Context, p blockchain.Plugin) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
	if p == nil {
		return errors.New("storage: nil plugin")
	}
	if p.FlavourName() == "" {
		return errors.New("storage: plugin FlavourName must not be empty")
	}
	if s.tx == nil {
		return s.withTxLocked(ctx, func(tx *Store) error {
			return tx.registerFlavourLocked(ctx, p)
		})
	}
	return s.registerFlavourLocked(ctx, p)
}

func (s *Store) registerFlavourLocked(ctx context.Context, p blockchain.Plugin) error {

	flavourName := p.FlavourName()
	flavourID := uuid.NewString()

	abiJSON, err := json.Marshal(p.ABI())
	if err != nil {
		return fmt.Errorf("storage: RegisterFlavour marshal abi: %w", err)
	}
	cfgRaw := p.ConfigSchema()
	if len(cfgRaw) == 0 {
		cfgRaw = json.RawMessage(`{}`)
	}
	cfgJSON, err := json.Marshal(cfgRaw)
	if err != nil {
		return fmt.Errorf("storage: RegisterFlavour marshal config schema: %w", err)
	}

	flavourID, err = s.q.UpsertFlavour(ctx, queries.UpsertFlavourParams{
		ID:            flavourID,
		FlavourName:   flavourName,
		DisplayName:   p.DisplayName(),
		Description:   pgtype.Text{String: p.Description(), Valid: p.Description() != ""},
		Abi:           json.RawMessage(abiJSON),
		ConfigSchema:  json.RawMessage(cfgJSON),
		SchemaVersion: int32(p.SchemaVersion()),
		Network:       p.Network(),
		ChainID:       int64(p.ChainID()),
	})
	if err != nil {
		return fmt.Errorf("storage: RegisterFlavour upsert flavour: %w", err)
	}

	for _, et := range p.EventTypes() {
		dataSchema := et.DataSchema
		if len(dataSchema) == 0 {
			dataSchema = json.RawMessage(`{}`)
		}
		if err := s.q.UpsertEventType(ctx, queries.UpsertEventTypeParams{
			FlavourID:     flavourID,
			EventType:     et.Name,
			Category:      et.Category,
			Topic0:        et.Topic0,
			AbiFragment:   string(et.ABIFragment),
			DataSchema:    json.RawMessage(dataSchema),
			SchemaVersion: int32(et.SchemaVersion),
		}); err != nil {
			return fmt.Errorf("storage: RegisterFlavour upsert event_type %s: %w", et.Name, err)
		}
	}

	for _, ent := range p.EntityTypes() {
		stateSchema := ent.StateSchema
		if len(stateSchema) == 0 {
			stateSchema = json.RawMessage(`{}`)
		}
		if err := s.q.UpsertEntityType(ctx, queries.UpsertEntityTypeParams{
			FlavourID:     flavourID,
			EntityType:    ent.Name,
			Description:   pgtype.Text{String: ent.Description, Valid: ent.Description != ""},
			StateSchema:   json.RawMessage(stateSchema),
			SchemaVersion: int32(ent.SchemaVersion),
		}); err != nil {
			return fmt.Errorf("storage: RegisterFlavour upsert entity_type %s: %w", ent.Name, err)
		}
	}

	s.queueInvalidateABISchemas(flavourName, "")
	s.shared.log.Info("storage: registered flavour", "flavour_name", flavourName, "flavour_id", flavourID)
	return nil
}

// UpdateABISchemas validates and upserts the supplied ABI schemas atomically.
func (s *Store) updateABISchemas(ctx context.Context, schemas []ABISchema) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
	for i := range schemas {
		normalizeABISchemaExecutionMeta(&schemas[i])
		if err := validateABISchema(schemas[i]); err != nil {
			return fmt.Errorf("storage: UpdateABISchemas[%d]: %w", i, err)
		}
	}
	if len(schemas) == 0 {
		return nil
	}
	if s.tx == nil {
		return s.withTxLocked(ctx, func(tx *Store) error {
			return tx.updateABISchemasLocked(ctx, schemas)
		})
	}
	return s.updateABISchemasLocked(ctx, schemas)
}

func (s *Store) updateABISchemasLocked(ctx context.Context, schemas []ABISchema) error {

	affected := make(map[abiSchemaGroup]struct{})
	for _, schema := range schemas {
		if err := s.q.UpsertABISchema(ctx, queries.UpsertABISchemaParams{
			Flavour:         schema.FlavourName,
			Type:            schema.Type,
			Name:            schema.Name,
			Data:            cloneRaw(schema.Data),
			CallKind:        schema.CallKind,
			StateMutability: schema.StateMutability,
		}); err != nil {
			return fmt.Errorf("storage: UpdateABISchemas %s/%s/%s: %w",
				schema.FlavourName, schema.Type, schema.Name, err)
		}
		affected[abiSchemaGroup{flavour: schema.FlavourName, typ: schema.Type}] = struct{}{}
	}
	for group := range affected {
		s.queueInvalidateABISchemas(group.flavour, group.typ)
	}
	return nil
}

// GetABISchema returns one ABI schema, using the cache as a read-through layer.
func (s *Store) getABISchema(ctx context.Context, key ABISchemaKey) (json.RawMessage, error) {
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
	useCache := s.shared.cache != nil && s.tx == nil
	if useCache {
		if data, ok := s.shared.cache.GetABISchema(key); ok {
			return data, nil
		}
	}
	var gen uint64
	if useCache {
		gen = s.cacheGeneration()
	}
	row, err := s.q.GetABISchema(ctx, queries.GetABISchemaParams{
		Flavour: key.FlavourName,
		Type:    key.Type,
		Name:    key.Name,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrABISchemaNotFound
		}
		return nil, fmt.Errorf("storage: GetABISchema: %w", err)
	}
	out := cloneRaw(row.Data)
	if useCache {
		s.putCachedABISchemaIfCurrent(gen, ABISchema{
			FlavourName:     key.FlavourName,
			Type:            key.Type,
			Name:            key.Name,
			Data:            out,
			CallKind:        row.CallKind,
			StateMutability: row.StateMutability,
		})
	}
	return out, nil
}

// ListABISchemas returns all schemas for a flavour/type group.
func (s *Store) listABISchemas(ctx context.Context, flavour, typ string) ([]ABISchema, error) {
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
	if flavour == "" {
		return nil, errors.New("storage: abi schema flavour name is required")
	}
	if !validABISchemaType(typ) {
		return nil, fmt.Errorf("storage: invalid abi schema type %q (want event, function or error)", typ)
	}
	useCache := s.shared.cache != nil && s.tx == nil
	if useCache {
		if rows, ok := s.shared.cache.GetABISchemas(flavour, typ); ok {
			return rows, nil
		}
	}
	var gen uint64
	if useCache {
		gen = s.cacheGeneration()
	}
	rows, err := s.q.ListABISchemas(ctx, queries.ListABISchemasParams{
		Flavour: flavour,
		Type:    typ,
	})
	if err != nil {
		return nil, fmt.Errorf("storage: ListABISchemas: %w", err)
	}
	out := make([]ABISchema, 0, len(rows))
	for _, row := range rows {
		out = append(out, ABISchema{
			FlavourName:     row.Flavour,
			Type:            row.Type,
			Name:            row.Name,
			Data:            cloneRaw(row.Data),
			CallKind:        row.CallKind,
			StateMutability: row.StateMutability,
		})
	}
	if useCache {
		s.replaceCachedABISchemasIfCurrent(gen, flavour, typ, out)
	}
	return out, nil
}

// ListABISchemasByFlavour returns all ABI schemas for a flavour across all types.
func (s *Store) listABISchemasByFlavour(ctx context.Context, flavour string) ([]ABISchema, error) {
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
	if flavour == "" {
		return nil, errors.New("storage: abi schema flavour name is required")
	}
	rows, err := s.q.ListABISchemasByFlavour(ctx, flavour)
	if err != nil {
		return nil, fmt.Errorf("storage: ListABISchemasByFlavour: %w", err)
	}
	out := make([]ABISchema, 0, len(rows))
	for _, row := range rows {
		out = append(out, ABISchema{
			FlavourName:     row.Flavour,
			Type:            row.Type,
			Name:            row.Name,
			Data:            cloneRaw(row.Data),
			CallKind:        row.CallKind,
			StateMutability: row.StateMutability,
		})
	}
	return out, nil
}
