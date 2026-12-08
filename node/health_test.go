package node

import (
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"altbase.io/go-altbase/common"
	"altbase.io/go-altbase/core/types"
	"altbase.io/go-altbase/internal/altbaseapi"
)

type localHealthBackend struct {
	altbaseapi.Backend
	block *types.WorkObject
}

func (backend localHealthBackend) CurrentBlock() *types.WorkObject {
	return backend.block
}

func TestHealthWithoutReferenceNodes(t *testing.T) {
	block := types.EmptyWorkObject(common.ZONE_CTX)
	block.SetNumber(big.NewInt(42), common.ZONE_CTX)
	health := &HealthServer{config: &Config{}, zoneBackend: localHealthBackend{block: block}}
	reply := httptest.NewRecorder()
	health.handleHealth(reply, httptest.NewRequest(http.MethodGet, "/health", nil))

	var result struct {
		Healthy       bool
		LocalBlockNum uint64
	}
	if err := json.Unmarshal(reply.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if reply.Code != http.StatusOK || !result.Healthy || result.LocalBlockNum != 42 {
		t.Fatalf("expected healthy Altbase node at block 42, got %d: %s", reply.Code, reply.Body.String())
	}
}
