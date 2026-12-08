package stratum

import (
	"strings"
	"testing"

	"altbase.io/go-altbase/log"
)

func TestWorkerLookupIgnoresAddressCase(t *testing.T) {
	stats := NewPoolStats(log.Global)
	address := "0x005A28C7d41Be0e5249EDbBCB9219Ca763700364"
	stats.WorkerConnected(address, "cpu", "kawpow")

	workers := stats.GetWorkersForAddress(strings.ToLower(address))
	if len(workers) != 1 || workers[0].Address != address || !workers[0].IsConnected {
		t.Fatalf("expected the connected worker at %s, got %+v", address, workers)
	}
}
