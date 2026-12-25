//go:build !windows

package processwatch

import (
	"context"
	"fmt"
)

func startPlatformMonitor(context.Context, func(Event), func(error)) (func(), error) {
	return nil, fmt.Errorf("进程生命周期监控目前仅支持 Windows")
}
