package common

import "os"

// ConfigureSQLitePathFromEnv shares normal startup's precise SQLite DSN
// configuration without parsing server flags or starting other resources.
func ConfigureSQLitePathFromEnv() {
	if path := os.Getenv("SQLITE_PATH"); path != "" {
		SQLitePath = sqliteDSN(path)
	}
}
