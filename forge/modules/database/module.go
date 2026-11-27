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

// Module owns one SQL pool for the database configuration section. Use New.
type Module struct{ *module }

// New constructs an unopened module that uses the supplied SQL pool opener.
func New(open database.OpenFunc) *Module { return &Module{sqlmodule.New(open, nil)} }

// Get returns the native App-owned pool, including when the GORM adapter is used.
// Callers must not close it.
func Get(a *forge.App) (*sql.DB, error) { return sqlmodule.SQLDB(a) }
