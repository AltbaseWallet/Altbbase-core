package protocol

import (
	"github.com/libp2p/go-libp2p/core/protocol"
)

const (
	// ProtocolVersion is the upstream stream ID used by inherited network profiles.
	ProtocolVersion        protocol.ID = "/quai/1.0.0"
	AltbaseProtocolVersion protocol.ID = "/altbase/1.0.0"

	ClientVersion protocol.ID = "/quai/1.0.0"

	// Block height before which the prior major release will be tolerated
	//
	// For example, if the current protocol version is `altbase/9.1.2`, and
	// `ProtocolGraceHeight` is 10000000, then peers running any `altbase/9.X.X`
	// protocol version will still be tolerated. After the grace period is over,
	// peers running a protocol less than `altbase/9.0.0` will not be tolerated.
	//
	// Note, in this example, peers below `altbase/8.0.0` are not tolerated even
	// during the grace period.
	ProtocolGraceHeight uint64 = 40000
)

func LocalProtocolVersion(node AltbaseP2PNode) protocol.ID {
	if network, ok := node.(interface{ StreamProtocol() protocol.ID }); ok {
		return network.StreamProtocol()
	}
	return ProtocolVersion
}
