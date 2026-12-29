//go:build integration

package evercoresqlite_test

import (
	"database/sql"
	"testing"

	"github.com/kernelplex/evercore/enginetests"
	"github.com/kernelplex/evercore/evercoresqlite"
	"github.com/kernelplex/evercore/integrationtests"
	_ "modernc.org/sqlite"
)

func TestSqliteDatastore(t *testing.T) {

	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		panic(err)
	}
	defer db.Close()
	evercoresqlite.MigrateUp(db)

	iut := evercoresqlite.NewSqliteStorageEngine(db)
	testSuite := evercoreenginetests.NewStorageEngineTestSuite(iut)
	testSuite.RunTests(t)
	t.Run("Metadata migration preserves historical events", func(t *testing.T) {
		testSuite.CheckMetadataMigration(t, db, evercoresqlite.MigrateUp)
	})
}

func TestSqliteDatasotreEventStoreIntegrationTests(t *testing.T) {
	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		panic(err)
	}
	defer db.Close()
	evercoresqlite.MigrateUp(db)

	iut := evercoresqlite.NewSqliteStorageEngine(db)
	testSuite := integrationtests.NewIntegrationTestSuite(iut)
	testSuite.RunTests(t)
}

func TestNewSqliteStorageEngineWithConnection(t *testing.T) {
	_, err := evercoresqlite.NewSqliteStorageEngineWithConnection("file::memory:?cache=shared")
	if err != nil {
		t.Errorf("NewSqliteStorageEngineWithConnection failed: %s", err)
	}
}
