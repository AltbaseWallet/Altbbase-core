package peerManager

import (
	"context"
	"fmt"
	"strings"
	"time"

	"altbase.io/go-altbase/log"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/multiformats/go-multiaddr"
)

func parseBootstrapPeers(configured []string) ([]peer.AddrInfo, []string, error) {
	var peers []peer.AddrInfo
	var domains []string
	for _, entry := range configured {
		address, err := multiaddr.NewMultiaddr(entry)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid bootstrap address %q: %w", entry, err)
		}
		protocols := address.Protocols()
		if len(protocols) == 1 && protocols[0].Code == multiaddr.P_DNSADDR {
			domain, err := address.ValueForProtocol(multiaddr.P_DNSADDR)
			if err != nil {
				return nil, nil, err
			}
			domains = append(domains, domain)
			continue
		}
		info, err := peer.AddrInfoFromP2pAddr(address)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid bootstrap peer %q: %w", entry, err)
		}
		peers = append(peers, *info)
	}
	return peers, domains, nil
}

func resolveBootstrapDNS(ctx context.Context, domains []string, lookupTXT func(context.Context, string) ([]string, error)) []peer.AddrInfo {
	var addresses []multiaddr.Multiaddr
	for _, domain := range domains {
		lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		records, err := lookupTXT(lookupCtx, "_dnsaddr."+domain)
		cancel()
		if err != nil {
			log.Global.Debugf("bootstrap DNS lookup for %s: %v", domain, err)
			continue
		}
		for _, record := range records {
			value, ok := strings.CutPrefix(record, "dnsaddr=")
			if !ok {
				continue
			}
			address, err := multiaddr.NewMultiaddr(value)
			if err != nil {
				continue
			}
			transport, id := peer.SplitAddr(address)
			if transport != nil && id != "" {
				addresses = append(addresses, address)
			}
		}
	}
	peers, err := peer.AddrInfosFromP2pAddrs(addresses...)
	if err != nil {
		log.Global.Debugf("invalid bootstrap DNS addresses: %v", err)
	}
	return peers
}
