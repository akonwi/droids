package droids_test

import (
	"testing"

	"github.com/akonwi/droids"
	"github.com/akonwi/droids/droidstest"
)

func TestMemoryStoreContract(t *testing.T) {
	droidstest.RunStoreContract(t, func(*testing.T) droids.Store {
		return droids.NewMemoryStore()
	})
}
