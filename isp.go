package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

type ISPInfo struct {
	PublicIP  string `json:"publicIP,omitempty"`
	ISP       string `json:"isp,omitempty"`
	ISPStatus string `json:"ispStatus,omitempty"`
}

func (manager *Manager) identifyISPs() {
	manager.mu.Lock()
	if manager.lookingUpISP || manager.closing || len(manager.adapters) == 0 {
		manager.mu.Unlock()
		return
	}
	manager.lookingUpISP = true
	devices := slices.Clone(manager.adapters)
	for _, device := range devices {
		manager.isp[device.ID] = ISPInfo{ISPStatus: "Looking up…"}
	}
	manager.mu.Unlock()
	go func() {
		var pending sync.WaitGroup
		for _, device := range devices {
			pending.Add(1)
			go func(device Adapter) {
				defer pending.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				client := makeClient(&device)
				defer client.CloseIdleConnections()
				client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
				info := identifyISP(ctx, connection{client: client, id: device.ID})
				manager.mu.Lock()
				if slices.ContainsFunc(manager.adapters, func(current Adapter) bool { return sameAdapter(device, current) }) {
					manager.isp[device.ID] = info
				}
				manager.mu.Unlock()
			}(device)
		}
		pending.Wait()
		manager.mu.Lock()
		manager.lookingUpISP = false
		manager.mu.Unlock()
	}()
}

func getLookup(ctx context.Context, route connection, address string) ([]byte, error) {
	reply, err := request(ctx, route, address, "", "")
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		return nil, responseError(reply)
	}
	return io.ReadAll(io.LimitReader(reply.Body, 64*1024))
}

func identifyISP(ctx context.Context, route connection) ISPInfo {
	data, err := getLookup(ctx, route, "https://www.cloudflare.com/cdn-cgi/trace")
	if err != nil {
		return ISPInfo{ISPStatus: "Public IP unavailable"}
	}
	var address netip.Addr
	for _, line := range strings.Split(string(data), "\n") {
		if value, found := strings.CutPrefix(line, "ip="); found {
			address, _ = netip.ParseAddr(strings.TrimSpace(value))
			break
		}
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.Zone() != "" {
		return ISPInfo{ISPStatus: "Public IP unavailable"}
	}
	result := ISPInfo{PublicIP: address.String(), ISPStatus: "Provider unavailable"}
	data, err = getLookup(ctx, route, "https://stat.ripe.net/data/prefix-overview/data.json?resource="+url.QueryEscape(result.PublicIP))
	if err != nil {
		return result
	}
	var response struct {
		Data struct {
			ASNs []struct {
				ASN    int    `json:"asn"`
				Holder string `json:"holder"`
			} `json:"asns"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &response) != nil {
		return result
	}
	holders := make([]string, 0, 2)
	for _, network := range response.Data.ASNs {
		if network.ASN <= 0 {
			continue
		}
		holder := strings.TrimSpace(network.Holder)
		if holder == "" {
			holder = "Unknown provider"
		}
		holders = append(holders, fmt.Sprintf("%s (AS%d)", holder, network.ASN))
		if len(holders) == 2 {
			break
		}
	}
	if len(holders) > 0 {
		result.ISP, result.ISPStatus = strings.Join(holders, " / "), ""
	}
	return result
}
