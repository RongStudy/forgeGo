//go:build !dev

package main

import "github.com/RongStudy/forgeGo/forge"

func configureWatch(*forge.App) error { return nil }
