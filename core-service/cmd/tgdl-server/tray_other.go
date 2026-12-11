//go:build !windows

package main

import (
	"context"
	"errors"
)

const trayAvailable = false

var errTrayUnsupported = errors.New(errTrayUnsupportedText)

func startTray(context.Context, trayControls) (func(), error) { return nil, errTrayUnsupported }

func autostartEnabled() bool { return false }

func setAutostart(bool) error { return errTrayUnsupported }

func hideOwnConsole() {}
