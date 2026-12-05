package asaka

// CleanupQueuedCSV is cleanupQueuedCSV for the tests of the package asaka_test.
var CleanupQueuedCSV = cleanupQueuedCSV

// SubscribeNotifications listens on the process-wide hub that SendToDatabase publishes to.
func SubscribeNotifications(recipient string) (<-chan Notification, func()) {
	return defaultNotificationHub.subscribe(recipient)
}

// PackageMigrations are the migrations that asaka.Package adds.
var PackageMigrations = packageMigrations
