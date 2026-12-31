// SPDX-License-Identifier: MIT

package tests

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/pat3icki/glint/flavours/glintdough"
)

// Fixture is the GlintDough-specific view of a LiveFixture. New tests should
// prefer DeployFlavour / ForEachFlavour so they work for every flavour.
type Fixture struct {
	*LiveFixture
	Deployer *glintdough.Deployer
	Plugin   *glintdough.GlintDoughPlugin
}

// ResetDatabase drops the live-test tables so migrations can be re-applied
// from scratch. It does not touch Anvil state.
func ResetDatabase(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, postgresDSN())
	if err != nil {
		return fmt.Errorf("tests: connect postgres for reset: %w", err)
	}
	defer conn.Close(ctx)

	for _, stmt := range []string{
		`DROP SCHEMA IF EXISTS blockchain CASCADE`,
		`DROP TABLE IF EXISTS public.issuers CASCADE`,
		`DROP TABLE IF EXISTS public.schema_migrations CASCADE`,
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("tests: reset database (%s): %w", stmt, err)
		}
	}
	return nil
}

// DeployFixture resets PostgreSQL and deploys a fresh GlintDough fixture via
// DeployFlavour(GlintdoughFlavour()).
func DeployFixture(ctx context.Context) (*Fixture, error) {
	f, err := DeployFlavour(ctx, GlintdoughFlavour())
	if err != nil {
		return nil, err
	}
	d, ok := f.Deployer.(*glintdough.Deployer)
	if !ok {
		_ = f.Close()
		return nil, fmt.Errorf("tests: glintdough deployer has type %T", f.Deployer)
	}
	p, ok := f.Plugin.(*glintdough.GlintDoughPlugin)
	if !ok {
		_ = f.Close()
		return nil, fmt.Errorf("tests: glintdough plugin has type %T", f.Plugin)
	}
	return &Fixture{LiveFixture: f, Deployer: d, Plugin: p}, nil
}
