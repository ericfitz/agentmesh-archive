package signingkeys_test

import (
	"os"
	"testing"

	"github.com/ericfitz/agentmesh/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Run(m)) }
