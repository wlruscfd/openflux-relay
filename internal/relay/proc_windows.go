//go:build windows

package relay

import "os"

func terminateProcess(p *os.Process) error {
	return p.Kill()
}
