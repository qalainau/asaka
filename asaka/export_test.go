package asaka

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
