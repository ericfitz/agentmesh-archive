// Package conformance holds the Store and Bus conformance suites, in the
// subpackages store and bus. Each suite runs every case against Postgres, the only
// engine of the Store (ADR 0030), so an unreachable engine fails them.
//
// make test excludes this tree (it needs Postgres); make test-conformance runs
// it, and make verify runs both.
package conformance
