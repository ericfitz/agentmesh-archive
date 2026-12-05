package store

import "context"

// Usage is what the database holds. Bytes is the enforced measure; DiskBytes
// is the physical size. Logical is true when deleting a row lowers Bytes by
// exactly its size_bytes (Postgres: the sum of size_bytes over
// postgres.MeasuredTables, which dead tuples do not inflate). It is a seam: a
// Store whose Bytes needs measuring again after a delete would report false,
// and the budget sweep then reclaims freed pages; Postgres always reports true.
type Usage struct {
	Bytes, DiskBytes int64
	Logical          bool
}

// Space reports and reclaims database space.
type Space interface {
	Usage(ctx context.Context) (Usage, error)
	// Reclaim returns freed pages to the filesystem. Postgres: nil.
	Reclaim(ctx context.Context) error
}
