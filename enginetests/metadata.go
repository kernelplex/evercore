package evercoreenginetests

import (
	"database/sql"
	"reflect"
	"testing"

	evercore "github.com/kernelplex/evercore/base"
	"github.com/pressly/goose/v3"
)

// CheckMetadataMigration runs on a disposable database populated by RunTests.
// Restore the pre-metadata schema, then verify that the upgrade preserves an
// existing event and gives it empty metadata.
func (s *StorageEngineTestSuite) CheckMetadataMigration(t *testing.T, db *sql.DB, up func(*sql.DB) error) {
	t.Helper()
	if err := goose.DownTo(db, "sql/migrations", 20250912033000); err != nil {
		t.Fatal(err)
	}
	var id int64
	var state, ref string
	if err := db.QueryRow("SELECT id,state,reference FROM events ORDER BY id LIMIT 1").Scan(&id, &state, &ref); err != nil {
		t.Fatal(err)
	}
	if err := up(db); err != nil {
		t.Fatal(err)
	}
	events, err := s.iut.GetEventsForAggregate(nil, t.Context(), s.aggregateNoKey, 0)
	if err != nil || len(events) == 0 {
		t.Fatalf("read migrated stream: %v %v", events, err)
	}
	first := events[0]
	if first.EventID != id || first.State != state || first.Reference != ref || !reflect.DeepEqual(first.Metadata, evercore.EventMetadata{}) {
		t.Fatalf("unexpected migrated event: %+v", first)
	}
}
