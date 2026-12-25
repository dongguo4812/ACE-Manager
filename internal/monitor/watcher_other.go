//go:build !windows

package monitor

import "fmt"

func Watch() error { return fmt.Errorf("process event monitoring is supported on Windows only") }
