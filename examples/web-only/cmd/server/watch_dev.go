//go:build dev

package main

import (
	"github.com/RongStudy/forgeGo/forge"
	"github.com/RongStudy/forgeGo/forge/dev"
)

func configureWatch(app *forge.App) error {
	if !app.Settings().ConfigWatch {
		return nil
	}
	return dev.Enable(app, dev.WatchOptions{})
}
