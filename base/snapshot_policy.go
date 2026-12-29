package evercore

import (
	"fmt"
	"strings"
)

// SnapshotPolicy overrides aggregate defaults. Frequency zero disables automatic
// snapshots. Version zero uses the original, unversioned storage format.
type SnapshotPolicy struct {
	Frequency int64
	Version   uint64
}

// SetSnapshotPolicy configures the store before use. Bump Version when the
// snapshot schema changes. Historical events must remain available for replay.
func (s *EventStore) SetSnapshotPolicy(policy SnapshotPolicy) {
	if policy.Frequency < 0 {
		panic("evercore: snapshot frequency cannot be negative")
	}
	s.snapshots = &policy
}

func (s *EventStore) snapshotFrequency(agg Aggregate) int64 {
	if s.snapshots != nil {
		return s.snapshots.Frequency
	}
	return agg.GetSnapshotFrequency()
}

// Snapshot state is opaque text. Keep the version outside the application's
// payload so custom (including non-JSON) snapshots round-trip unchanged.
const snapshotPrefix = "evercore:snapshot:"

func (p *SnapshotPolicy) encode(state string) string {
	return fmt.Sprintf("%s%d\n%s", snapshotPrefix, p.Version, state)
}

func (p *SnapshotPolicy) restore(snapshot *Snapshot) *Snapshot {
	if snapshot == nil {
		return nil
	}
	if p == nil || p.Version == 0 {
		if strings.HasPrefix(snapshot.State, snapshotPrefix) {
			return nil
		}
		return snapshot
	}
	state, ok := strings.CutPrefix(snapshot.State, p.encode(""))
	if !ok {
		return nil
	}
	restored := *snapshot
	restored.State = state
	return &restored
}
