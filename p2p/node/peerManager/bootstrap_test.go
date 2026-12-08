package peerManager

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/stretchr/testify/require"
)

func TestAltbaseBootstrapPeerDiscovery(t *testing.T) {
	_, publicKey, err := crypto.GenerateEd25519Key(rand.Reader)
	require.NoError(t, err)
	id, err := peer.IDFromPublicKey(publicKey)
	require.NoError(t, err)
	local := "/ip4/127.0.0.1/tcp/4002/p2p/" + id.String()
	direct, domains, err := parseBootstrapPeers([]string{
		"/dnsaddr/altbase01-srv-dev.altbase.io", "/dnsaddr/altrsrv.altbase.io", local,
	})
	require.NoError(t, err)
	require.Len(t, direct, 1)
	require.Equal(t, id, direct[0].ID)
	require.Equal(t, []string{"altbase01-srv-dev.altbase.io", "altrsrv.altbase.io"}, domains)

	resolved := resolveBootstrapDNS(context.Background(), domains, func(_ context.Context, domain string) ([]string, error) {
		if domain == "_dnsaddr.altbase01-srv-dev.altbase.io" {
			return nil, errors.New("record not published")
		}
		require.Equal(t, "_dnsaddr.altrsrv.altbase.io", domain)
		return []string{
			"unrelated txt record",
			"dnsaddr=/dns4/altrsrv.altbase.io/tcp/4002",
			"dnsaddr=/dns4/altrsrv.altbase.io/tcp/4002/p2p/" + id.String(),
		}, nil
	})
	require.Len(t, resolved, 1)
	require.Equal(t, id, resolved[0].ID)
	require.Len(t, resolved[0].Addrs, 1)
	require.Equal(t, "/dns4/altrsrv.altbase.io/tcp/4002", resolved[0].Addrs[0].String())
	_, _, err = parseBootstrapPeers([]string{"/ip4/127.0.0.1/tcp/4002"})
	require.Error(t, err)
}
