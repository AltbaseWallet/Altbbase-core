package protocol

import (
	"testing"

	libp2pprotocol "github.com/libp2p/go-libp2p/core/protocol"
	"github.com/stretchr/testify/require"
)

type altbaseProtocolTestNode struct{ AltbaseP2PNode }

func (altbaseProtocolTestNode) StreamProtocol() libp2pprotocol.ID { return AltbaseProtocolVersion }

func TestAltbaseStreamProtocolRejectsUpstream(t *testing.T) {
	node := altbaseProtocolTestNode{}
	require.True(t, isPeerVersionCompatible(AltbaseProtocolVersion, node))
	require.False(t, isPeerVersionCompatible(ProtocolVersion, node))
	require.False(t, isPeerVersionCompatible(AltbaseProtocolVersion, nil))
}
