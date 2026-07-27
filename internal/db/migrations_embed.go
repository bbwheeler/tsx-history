package db

import _ "embed"

//go:embed migrations/0001_init.sql
var initSchemaSQL string

// InitSchemaSQL returns the embedded schema-creation SQL, run once at
// service startup (see Repository.Migrate).
func InitSchemaSQL() string {
	return initSchemaSQL
}
