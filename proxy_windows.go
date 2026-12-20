package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type ProxySettings struct {
	Mode    string   `json:"mode"`
	Address string   `json:"address,omitempty"`
	Queues  []string `json:"queues,omitempty"`
}

func socksURL(address string) (*url.URL, error) {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "socks5://" + address
	}
	proxy, err := url.Parse(address)
	if err != nil || proxy.Scheme != "socks5" || proxy.Hostname() == "" || proxy.Port() == "" || proxy.Path != "" || proxy.RawQuery != "" || proxy.Fragment != "" {
		return nil, errors.New("Enter a SOCKS5 server as host:port or socks5://user:password@host:port")
	}
	if port, err := strconv.Atoi(proxy.Port()); err != nil || port < 1 || port > 65535 {
		return nil, errors.New("SOCKS5 port must be between 1 and 65535")
	}
	return proxy, nil
}

func (proxy ProxySettings) validate() error {
	if !slices.Contains([]string{"", "direct", "system", "socks5"}, proxy.Mode) {
		return errors.New("Invalid proxy mode")
	}
	if proxy.Mode == "socks5" || proxy.Address != "" {
		_, err := socksURL(proxy.Address)
		return err
	}
	return nil
}

func (manager *Manager) proxyForLocked(queueID string) ProxySettings {
	proxy := manager.data.Settings.Proxy
	if proxy.Mode == "" {
		proxy.Mode = "system"
	}
	if proxy.Mode == "socks5" && len(proxy.Queues) > 0 && !slices.Contains(proxy.Queues, queueID) {
		proxy.Mode = "direct"
	}
	if queue := manager.queueLocked(queueID); queue != nil && queue.Proxy != "" {
		proxy.Mode = queue.Proxy
	}
	if proxy.Mode != "socks5" {
		proxy.Address = ""
	}
	proxy.Queues = nil
	return proxy
}

func sameProxy(first, second ProxySettings) bool {
	return first.Mode == second.Mode && first.Address == second.Address
}

var winHTTP = windows.NewLazySystemDLL("winhttp.dll")
var freeProxyString = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")

type ieProxyConfig struct {
	autoDetect             uint32
	autoURL, proxy, bypass *uint16
}

type autoProxyOptions struct {
	flags, detect            uint32
	autoURL                  *uint16
	reserved                 uintptr
	reservedFlags, autoLogon uint32
}

type winProxyInfo struct {
	access        uint32
	proxy, bypass *uint16
}

func systemProxy(request *http.Request) (*url.URL, error) {
	var config ieProxyConfig
	ok, _, _ := winHTTP.NewProc("WinHttpGetIEProxyConfigForCurrentUser").Call(uintptr(unsafe.Pointer(&config)))
	if ok == 0 {
		return http.ProxyFromEnvironment(request)
	}
	defer releaseProxyStrings(config.autoURL, config.proxy, config.bypass)
	if config.autoURL != nil || config.autoDetect != 0 {
		handle, _, _ := winHTTP.NewProc("WinHttpOpen").Call(0, 1, 0, 0, 0)
		if handle != 0 {
			defer winHTTP.NewProc("WinHttpCloseHandle").Call(handle)
			options := autoProxyOptions{autoURL: config.autoURL}
			if config.autoURL != nil {
				options.flags |= 2
			}
			if config.autoDetect != 0 {
				options.flags |= 1
				options.detect = 3
			}
			var info winProxyInfo
			address := windows.StringToUTF16Ptr(request.URL.String())
			found, _, proxyErr := winHTTP.NewProc("WinHttpGetProxyForUrl").Call(handle, uintptr(unsafe.Pointer(address)), uintptr(unsafe.Pointer(&options)), uintptr(unsafe.Pointer(&info)))
			defer releaseProxyStrings(info.proxy, info.bypass)
			if found != 0 {
				return configuredProxy(request.URL, windows.UTF16PtrToString(info.proxy), windows.UTF16PtrToString(info.bypass))
			}
			if config.autoURL != nil && config.proxy == nil {
				return nil, fmt.Errorf("Windows proxy configuration: %w", proxyErr)
			}
		}
	}
	if config.proxy != nil {
		return configuredProxy(request.URL, windows.UTF16PtrToString(config.proxy), windows.UTF16PtrToString(config.bypass))
	}
	return http.ProxyFromEnvironment(request)
}

func releaseProxyStrings(values ...*uint16) {
	for _, value := range values {
		if value != nil {
			freeProxyString.Call(uintptr(unsafe.Pointer(value)))
		}
	}
}

func configuredProxy(target *url.URL, servers, bypass string) (*url.URL, error) {
	host := strings.ToLower(target.Hostname())
	fields := func(char rune) bool { return char == ';' || char == ' ' || char == ',' }
	for _, entry := range strings.FieldsFunc(strings.ToLower(bypass), fields) {
		hostMatch, _ := path.Match(entry, host)
		portMatch, _ := path.Match(entry, strings.ToLower(target.Host))
		if hostMatch || portMatch || (entry == "<local>" && !strings.Contains(host, ".")) {
			return nil, nil
		}
	}
	address := ""
	for _, entry := range strings.FieldsFunc(servers, fields) {
		if protocol, server, mapped := strings.Cut(entry, "="); mapped {
			if strings.EqualFold(protocol, target.Scheme) {
				address = server
				break
			}
		} else if address == "" {
			address = entry
		}
	}
	if address == "" || strings.EqualFold(address, "DIRECT") {
		return nil, nil
	}
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	return url.Parse(address)
}
