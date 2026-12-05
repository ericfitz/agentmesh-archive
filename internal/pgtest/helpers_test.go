package pgtest

import (
	"context"

	"github.com/ericfitz/agentmesh/internal/store"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
)

func postgresOptions() postgres.Options { return postgres.Options{} }

func openPlain(dsn string) (store.Store, error) {
	return postgres.Open(context.Background(), dsn, postgres.Options{})
}
