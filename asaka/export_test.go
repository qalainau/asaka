package asaka

import (
	"context"

	"go.laravel.com/db"
)

// CleanupQueuedCSV is cleanupQueuedCSV for the tests of the package asaka_test.
var CleanupQueuedCSV = cleanupQueuedCSV

// SubscribeNotifications listens on the process-wide hub that SendToDatabase publishes to.
func SubscribeNotifications(recipient string) (<-chan Notification, func()) {
	return defaultNotificationHub.subscribe(recipient)
}

// PackageMigrations are the migrations that asaka.Package adds.
var PackageMigrations = packageMigrations

// RecordSavedEvent is what the panel publishes after a successful save.
type RecordSavedEvent = recordEvent

// SubscribeRecordSaved listens for the saves of one record of one tenant.
func SubscribeRecordSaved(resource, key string, tenant any) (<-chan recordEvent, func()) {
	return defaultRecordHub.subscribe(resource, key, tenant, tenant != nil)
}

// HashRow and SameCell are the version and the cell comparison of the stale check.
var (
	HashRow  = hashRow
	SameCell = sameCell
)

// KindOfColumn is what the group aggregates know of a column: 0 unknown, 1 number, 2 text, 3 other.
func (p *Panel) KindOfColumn(ctx context.Context, conn *db.DB, res *Resource, col string) int {
	return int(p.kindOfColumn(ctx, conn, res, col))
}

// ColumnKindCached says whether the group aggregates remember an answer for the column.
func (p *Panel) ColumnKindCached(table, col string) bool {
	_, ok := p.columnKinds.Load(table + "\x00" + col)
	return ok
}
