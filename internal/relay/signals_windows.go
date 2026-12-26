//go:build windows

package relay

import "os"

func ShutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
