// SPDX-License-Identifier: MIT

// Package schema embeds the SQLite schema so that a Store can initialise
// itself without depending on files being present next to the binary.
package schema

import _ "embed"

// SQL is the idempotent SQLite DDL for the whole Glint database.
//
//go:embed sqlite.sql
var SQL string
