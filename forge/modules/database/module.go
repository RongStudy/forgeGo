// Package database integrates a driver- and ORM-independent SQL pool into Forge.
package database

import (
	"database/sql"

	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/modules/internal/sqlmodule"
	"github.com/RongStudy/forgeGo/toolkit/database"
)

// Config adds Forge readiness policy to the Toolkit pool configuration.
type Config = sqlmodule.Config

type module = sqlmodule.Module

// Module owns one SQL pool for its configuration section. Use New or NewNamed.
type Module struct{ *module }

// New constructs an unopened module that uses the supplied SQL pool opener.
func New(open database.OpenFunc) *Module { return &Module{sqlmodule.New(open, nil)} }

// NewNamed constructs an independent pool for the database_<connection> section.
// The connection name must be nonempty and use lowercase letters, digits or underscores.
func NewNamed(connection string, open database.OpenFunc) *Module {
	return &Module{sqlmodule.NewNamed(connection, open, nil)}
}

// Get returns the native App-owned pool, including when the GORM adapter is used.
// Callers must not close it.
func Get(a *forge.App) (*sql.DB, error) { return sqlmodule.SQLDB(a) }

// GetNamed returns the App-owned SQL pool for a named SQL or GORM module.
func GetNamed(a *forge.App, connection string) (*sql.DB, error) {
	return sqlmodule.NamedSQLDB(a, connection)
}
