//go:build !oxyfake

package main

import (
	"net/http"
	"time"

	"github.com/MikailGtheG/remotelyOxygen/internal/web"
)

func testHooks(*web.Options) {}

func oidcHTTPClient() *http.Client { return &http.Client{Timeout: 10 * time.Second} }
