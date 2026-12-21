//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"net/http"
	"syscall"

	"github.com/MikailGtheG/remotelyOxygen/internal/helper"
	"github.com/MikailGtheG/remotelyOxygen/internal/helperui"
)

func isAddrInUse(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e) && e == 10048 // WSAEADDRINUSE
}

func init() {
	approve = helperui.Approve
	runUI = func(s *helper.Server, srv *http.Server) {
		helperui.Run(s, srv, listener)
	}
}
