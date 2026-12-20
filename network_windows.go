package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Adapter struct {
	ISPInfo
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Gateway   bool     `json:"gateway"`
	Internet  string   `json:"internet"`
	Speed     int64    `json:"speed"`
	Traffic   int64    `json:"traffic"`
	index4    uint32
	index6    uint32
}

func listAdapters() []Adapter {
	indices := map[string]Adapter{}
	size := uint32(16 * 1024)
	for attempt := 0; attempt < 3 && size > 0 && size < 4*1024*1024; attempt++ {
		buffer := make([]byte, size)
		head := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0x80, 0, head, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			break
		}
		for record := head; record != nil; record = record.Next {
			name := windows.UTF16PtrToString(record.FriendlyName)
			indices[name] = Adapter{index4: record.IfIndex, index6: record.Ipv6IfIndex, Gateway: record.FirstGatewayAddress != nil}
		}
		break
	}
	devices, _ := net.Interfaces()
	results := make([]Adapter, 0)
	for _, device := range devices {
		if device.Flags&net.FlagUp == 0 || device.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := device.Addrs()
		if err != nil {
			continue
		}
		entry, found := indices[device.Name]
		if !found {
			entry.index4, entry.index6 = uint32(device.Index), uint32(device.Index)
		}
		entry.ID, entry.Name = device.Name+"|"+device.HardwareAddr.String(), device.Name
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && !ip.IsUnspecified() && !ip.IsLoopback() && !ip.IsMulticast() && (ip.To4() != nil || !ip.IsLinkLocalUnicast()) {
				entry.Addresses = append(entry.Addresses, ip.String())
			}
		}
		if len(entry.Addresses) > 0 {
			results = append(results, entry)
		}
	}
	slices.SortFunc(results, func(first, second Adapter) int {
		if first.Gateway != second.Gateway {
			if first.Gateway {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(first.Name), strings.ToLower(second.Name))
	})
	return results
}

func makeClient(adapter *Adapter) *http.Client {
	mode := "system"
	if adapter != nil {
		mode = "direct"
	}
	return makeProxyClient(adapter, mode, nil)
}

func makeProxyClient(adapter *Adapter, mode string, proxy *url.URL) *http.Client {
	dialer := &net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		DialContext: dialer.DialContext, ForceAttemptHTTP2: true, DisableCompression: true,
		MaxIdleConns: 24, MaxIdleConnsPerHost: 12, IdleConnTimeout: 45 * time.Second,
		TLSHandshakeTimeout: 12 * time.Second, ResponseHeaderTimeout: 20 * time.Second,
		MaxResponseHeaderBytes: 1 << 20,
	}
	if mode == "system" {
		transport.Proxy = systemProxy
	}
	if mode == "socks5" {
		transport.Proxy = http.ProxyURL(proxy)
	}
	if adapter != nil {
		dialer.ControlContext = func(_ context.Context, network, _ string, conn syscall.RawConn) error {
			var socketErr error
			err := conn.Control(func(handle uintptr) {
				switch network {
				case "tcp4":
					if adapter.index4 == 0 {
						socketErr = errors.New("Adapter does not support IPv4")
						return
					}
					socketErr = syscall.SetsockoptInt(syscall.Handle(handle), syscall.IPPROTO_IP, 31, int(bits.ReverseBytes32(adapter.index4)))
				case "tcp6":
					if adapter.index6 == 0 {
						socketErr = errors.New("Adapter does not support IPv6")
						return
					}
					socketErr = syscall.SetsockoptInt(syscall.Handle(handle), syscall.IPPROTO_IPV6, 31, int(adapter.index6))
				}
			})
			if err != nil {
				return err
			}
			return socketErr
		}
	}
	return &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 10 {
			return errors.New("Too many server redirects")
		}
		if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
			return errors.New("Unsupported redirect protocol")
		}
		if req.URL.User != nil {
			return errors.New("Redirects with embedded credentials are not supported")
		}
		return nil
	}}
}

func routedClients(selected []string, policy ProxySettings) ([]connection, error) {
	var proxy *url.URL
	if policy.Mode == "socks5" {
		var err error
		proxy, err = socksURL(policy.Address)
		if err != nil {
			return nil, err
		}
	}
	var result []connection
	if len(selected) != 0 {
		devices := listAdapters()
		for _, device := range devices {
			if adapterSelected(devices, device, selected) {
				result = append(result, connection{client: makeProxyClient(&device, policy.Mode, proxy), id: device.ID})
			}
		}
	}
	if len(result) == 0 {
		result = append(result, connection{client: makeProxyClient(nil, policy.Mode, proxy)})
	}
	return result, nil
}

func matchAdapter(devices []Adapter, id string) string {
	if slices.ContainsFunc(devices, func(device Adapter) bool { return device.ID == id }) {
		return id
	}
	name, mac, valid := strings.Cut(id, "|")
	if !valid {
		return id
	}
	match := ""
	for _, device := range devices {
		_, current, _ := strings.Cut(device.ID, "|")
		if mac != "" && strings.EqualFold(mac, current) {
			if match != "" {
				return id
			}
			match = device.ID
		}
	}
	if match != "" {
		return match
	}
	for _, device := range devices {
		if strings.EqualFold(name, device.Name) {
			return device.ID
		}
	}
	return id
}

func adapterSelected(devices []Adapter, device Adapter, selected []string) bool {
	return slices.ContainsFunc(selected, func(id string) bool { return matchAdapter(devices, id) == device.ID })
}

func routeSignature(devices []Adapter, selected []string) string {
	if len(selected) == 0 {
		return ""
	}
	parts := slices.Clone(selected)
	for _, device := range devices {
		if adapterSelected(devices, device, selected) {
			parts = append(parts, fmt.Sprintf("%s:%d:%d:%s", device.ID, device.index4, device.index6, strings.Join(device.Addresses, ",")))
		}
	}
	return strings.Join(parts, "\n")
}

func (manager *Manager) watchNetwork() {
	timer := time.NewTicker(3 * time.Second)
	defer timer.Stop()
	for range timer.C {
		found := listAdapters()
		manager.mu.Lock()
		if manager.closing {
			manager.mu.Unlock()
			return
		}
		if !slices.EqualFunc(manager.adapters, found, sameAdapter) {
			clear(manager.probes)
			for _, previous := range manager.adapters {
				if !slices.ContainsFunc(found, func(adapter Adapter) bool { return sameAdapter(previous, adapter) }) {
					delete(manager.isp, previous.ID)
				}
			}
		}
		manager.adapters = found
		manager.dispatchLocked(time.Now())
		manager.mu.Unlock()
	}
}

func (manager *Manager) refreshAdapters() {
	found := listAdapters()
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if slices.EqualFunc(manager.adapters, found, sameAdapter) {
		return
	}
	clear(manager.probes)
	for _, previous := range manager.adapters {
		if !slices.ContainsFunc(found, func(adapter Adapter) bool { return sameAdapter(previous, adapter) }) {
			delete(manager.isp, previous.ID)
		}
	}
	manager.adapters = found
	manager.dispatchLocked(time.Now())
}

func sameAdapter(first, second Adapter) bool {
	return first.ID == second.ID && first.Gateway == second.Gateway &&
		first.index4 == second.index4 && first.index6 == second.index6 && slices.Equal(first.Addresses, second.Addresses)
}

func (manager *Manager) checkInternet() {
	manager.mu.Lock()
	if manager.probing {
		manager.mu.Unlock()
		return
	}
	manager.probing = true
	devices := slices.Clone(manager.adapters)
	for _, device := range devices {
		manager.probes[device.ID] = "Checking…"
	}
	manager.mu.Unlock()
	go func() {
		var operations sync.WaitGroup
		for _, device := range devices {
			operations.Add(1)
			go func(device Adapter) {
				defer operations.Done()
				status := "No internet response"
				ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
				defer cancel()
				client := makeClient(&device)
				defer client.CloseIdleConnections()
				reply, err := request(ctx, connection{client: client, id: device.ID}, "http://www.msftconnecttest.com/connecttest.txt", "", "")
				if err == nil {
					content, readErr := io.ReadAll(io.LimitReader(reply.Body, 128))
					reply.Body.Close()
					if readErr == nil && reply.StatusCode == 200 && strings.TrimSpace(string(content)) == "Microsoft Connect Test" {
						status = "Internet verified"
					}
				}
				manager.mu.Lock()
				manager.probes[device.ID] = status
				manager.mu.Unlock()
			}(device)
		}
		operations.Wait()
		manager.mu.Lock()
		manager.probing = false
		manager.mu.Unlock()
	}()
}

func windowsDownloads() string {
	path, _ := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
	return path
}

func diskUsage(path string) (used, total int64) {
	if path == "" {
		return 0, 0
	}
	root := filepath.VolumeName(path) + "\\"
	if root == "\\" {
		root = path
	}
	free, capacity := uint64(0), uint64(0)
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, 0
	}
	if err := windows.GetDiskFreeSpaceEx(name, &free, &capacity, nil); err != nil {
		return 0, 0
	}
	return int64(capacity - free), int64(capacity)
}

func renameNew(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH|windows.MOVEFILE_COPY_ALLOWED); err != nil {
		return &os.LinkError{Op: "rename", Old: source, New: target, Err: err}
	}
	return nil
}

func openInWindows(path string) error {
	return openWindowsItem(path, "")
}

func openWindowsItem(path, args string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	target, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var params *uint16
	if args != "" {
		params, err = windows.UTF16PtrFromString(args)
		if err != nil {
			return err
		}
	}
	result, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), uintptr(unsafe.Pointer(params)), 0, 1)
	if result <= 32 {
		return fmt.Errorf("Windows could not open this item (error %d)", result)
	}
	return nil
}
