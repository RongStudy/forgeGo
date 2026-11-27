// Package mysql supplies an explicit MySQL pool opener for the database toolkit.
package mysql

import (
	"context"
	"database/sql"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/database"
	driver "github.com/go-sql-driver/mysql"
)

// ValidateDSN validates the MySQL connection settings without opening a pool.
func ValidateDSN(cfg database.Config) error {
	if !cfg.Enabled {
		return nil
	}
	_, err := parseDSN(cfg.DSN)
	return err
}

// OpenPool is the MySQL implementation of database.OpenFunc. Use it with
// database.Open to apply common pool settings and manage startup and cleanup.
func OpenPool(ctx context.Context, cfg database.Config) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return nil, database.ErrDisabled
	}
	dsn, err := connectionConfig(cfg)
	if err != nil {
		return nil, err
	}
	connector, err := driver.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

func parseDSN(dsn string) (*driver.Config, error) {
	if dsn == "" {
		return nil, &config.FieldError{Field: "dsn", Reason: "is required for MySQL"}
	}
	parsed, err := driver.ParseDSN(dsn)
	if err != nil {
		return nil, &config.FieldError{Field: "dsn", Reason: "must be a valid MySQL DSN"}
	}
	return parsed, nil
}

func connectionConfig(cfg database.Config) (*driver.Config, error) {
	dsn, err := parseDSN(cfg.DSN)
	if err != nil {
		return nil, err
	}
	// Do not turn the dial timeout into a timeout for query reads/writes.
	if dsn.Timeout == 0 {
		timeout, err := time.ParseDuration(cfg.ConnectTimeout)
		if err != nil || timeout <= 0 {
			return nil, &config.FieldError{Field: "connect_timeout", Reason: "must be a valid positive duration"}
		}
		dsn.Timeout = timeout
	}
	return dsn, nil
}
