// Package mysql is the opt-in Forge adapter for MySQL with GORM.
package mysql

import (
	"context"
	"database/sql"

	"github.com/RongStudy/forgeGo/forge"
	gormmodule "github.com/RongStudy/forgeGo/forge/modules/gorm"
	mysqlpool "github.com/RongStudy/forgeGo/toolkit/database/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type module = gormmodule.Module

// Module is the GORM module with MySQL-specific DSN validation.
type Module struct{ *module }

// New constructs an unopened GORM/MySQL module. Use the gorm package's getters.
func New() *Module {
	return &Module{gormmodule.New(mysqlpool.OpenPool, dialector)}
}

// NewNamed constructs an unopened, named MySQL pool with strict DSN validation.
func NewNamed(connection string) *Module {
	return &Module{gormmodule.NewNamed(connection, mysqlpool.OpenPool, dialector)}
}

func dialector(_ context.Context, pool *sql.DB) gorm.Dialector {
	return mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true})
}

type mysqlConfig struct{ gormmodule.Config }

func (c mysqlConfig) Validate() error {
	if err := c.Config.Validate(); err != nil {
		return err
	}
	return mysqlpool.ValidateDSN(c.Config.Config)
}

// ConfigSpec validates MySQL's DSN during configuration load.
func (m *Module) ConfigSpec() forge.ConfigSpec {
	spec := m.module.ConfigSpec()
	spec.Schema = mysqlConfig{}
	return spec
}
