package evercoreenginetests

import (
	"testing"

	evercore "github.com/kernelplex/evercore/base"
)

func TestMemoryReliability(t *testing.T) {
	NewStorageEngineTestSuite(evercore.NewMemoryStorageEngine()).reliability(t)
}

func TestMemoryTypedSubscriptions(t *testing.T) {
	NewStorageEngineTestSuite(evercore.NewMemoryStorageEngine()).typedSubscriptions(t)
}

func TestMemoryUpcasting(t *testing.T) {
	NewStorageEngineTestSuite(evercore.NewMemoryStorageEngine()).upcasting(t)
}
