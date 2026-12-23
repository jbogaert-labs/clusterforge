package store

import "time"

// SetMigrateLockTimes shortens the waiting of migrations in a test.
func SetMigrateLockTimes(timeout, retry time.Duration) (restore func()) {
	t, r := migrateLockTimeout, migrateLockRetry
	migrateLockTimeout, migrateLockRetry = timeout, retry
	return func() { migrateLockTimeout, migrateLockRetry = t, r }
}
