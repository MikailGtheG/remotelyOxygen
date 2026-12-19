//go:build !windows && !oxyfake

package main

import "github.com/MikailGtheG/remotelyOxygen/internal/web"

func attachVirtual(*web.Options, string) {}
