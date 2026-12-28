// SPDX-License-Identifier: MIT

package storage_test

import (
	"github.com/pat3icki/glint/pkg/blockchain/ingest"
	"github.com/pat3icki/glint/storage"
)

// storage.IngestService must satisfy the consumer-owned interface used by ingest.
var _ ingest.Store = (storage.IngestService)(nil)
