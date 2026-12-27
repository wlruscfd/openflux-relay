package relay

import (
	"sync"
	"testing"
)

func TestLoopLinkStopDoesNotPanicConcurrentSend(t *testing.T) {
	for i := 0; i < 100; i++ {
		a, b := newLoopLinkPair()
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 64; j++ {
				_ = a.Send([]byte("packet"))
			}
		}()
		_ = a.Stop()
		_ = b.Stop()
		wg.Wait()
	}
}
