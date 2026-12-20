package main

import (
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	hostName     = "studio.champ.raptor"
	chromeOrigin = "chrome-extension://pbcapdppolfjlapgkhdmkibgebpikcpi/"
	firefoxAddon = "raptor@champ-studio"
	browserWait  = 2 * time.Minute
)

//go:embed extensions/*/*.json extensions/*.js
var extensionFiles embed.FS

type browserLink struct {
	Type    string    `json:"type,omitempty"`
	ID      string    `json:"id"`
	URL     string    `json:"url"`
	URLs    []string  `json:"urls,omitempty"`
	Name    string    `json:"name"`
	Expires time.Time `json:"expires"`
}

type browserDecision struct {
	Accepted bool `json:"accepted"`
	Ready    bool `json:"ready,omitempty"`
}

func desktopNames(root string) (mutex, event *uint16) {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(root)))))
	name := "Raptor"
	if filepath.Base(root) == "MDN" {
		name = "MDN"
	}
	mutex, _ = windows.UTF16PtrFromString(`Local\` + name + " Instance " + key)
	event, _ = windows.UTF16PtrFromString(`Local\` + name + " Show " + key)
	return mutex, event
}

func browserPaths(root, id string) (request, result string) {
	folder := filepath.Join(root, "Browser Requests")
	return filepath.Join(folder, id+".request"), filepath.Join(folder, id+".result")
}

func nativeMessage(root string, input io.Reader) (browserDecision, error) {
	var length uint32
	if err := binary.Read(input, binary.LittleEndian, &length); err != nil {
		return browserDecision{}, err
	}
	if length == 0 || length > 1<<20 {
		return browserDecision{}, errors.New("Invalid browser message size")
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(input, data); err != nil {
		return browserDecision{}, err
	}
	var link browserLink
	if err := json.Unmarshal(data, &link); err != nil {
		return browserDecision{}, err
	}
	if link.Type == "ping" {
		return browserDecision{Ready: true}, nil
	}
	if len(link.URLs) > 100 {
		return browserDecision{}, errors.New("Select at most 100 links at a time")
	}
	if len(link.URLs) == 0 {
		link.URLs = []string{link.URL}
	}
	for _, raw := range link.URLs {
		address, err := url.ParseRequestURI(raw)
		if err != nil || address.Hostname() == "" || address.User != nil || len(raw) > 16384 || linkPattern.FindString(raw) != raw ||
			(address.Scheme != "http" && address.Scheme != "https") {
			return browserDecision{}, errors.New("Raptor supports direct HTTP and HTTPS links")
		}
	}
	link.URL = link.URLs[0]
	link.ID, link.Expires = newID(), time.Now().Add(browserWait)
	if len(link.Name) > 1024 {
		link.Name = ""
	}
	if link.Name == "" {
		address, _ := url.ParseRequestURI(link.URL)
		link.Name = nameFromURL(address)
	}
	request, result := browserPaths(root, link.ID)
	if err := os.MkdirAll(filepath.Dir(request), 0700); err != nil {
		return browserDecision{}, err
	}
	if err := writeJSON(request, link); err != nil {
		return browserDecision{}, err
	}
	defer os.Remove(request)
	defer os.Remove(result)
	if err := showRaptor(root); err != nil {
		return browserDecision{}, err
	}
	for time.Now().Before(link.Expires.Add(time.Second)) {
		var decision browserDecision
		if readJSON(result, &decision) == nil {
			return decision, nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return browserDecision{}, nil
}

func showRaptor(root string) error {
	mutexName, eventName := desktopNames(root)
	if instance, err := windows.OpenMutex(windows.SYNCHRONIZE, false, mutexName); err == nil {
		windows.CloseHandle(instance)
		event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, eventName)
		if err == nil {
			defer windows.CloseHandle(event)
			title, _ := windows.UTF16PtrFromString(appTitle)
			hwnd, _, _ := desktopUser.NewProc("FindWindowW").Call(0, uintptr(unsafe.Pointer(title)))
			if hwnd != 0 {
				var pid uint32
				desktopUser.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
				if pid != 0 {
					desktopUser.NewProc("AllowSetForegroundWindow").Call(uintptr(pid))
				}
			}
			return windows.SetEvent(event)
		}
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	for _, flag := range []uint32{windows.CREATE_BREAKAWAY_FROM_JOB, 0} {
		process := exec.Command(path)
		process.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flag | windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
		if err = process.Start(); err == nil {
			return process.Process.Release()
		}
	}
	return err
}

func runNativeHost(root string) {
	decision, err := nativeMessage(root, os.Stdin)
	response := struct {
		browserDecision
		Error string `json:"error,omitempty"`
	}{browserDecision: decision}
	if err != nil {
		response.Error = err.Error()
	}
	data, _ := json.Marshal(response)
	if binary.Write(os.Stdout, binary.LittleEndian, uint32(len(data))) == nil {
		_, _ = os.Stdout.Write(data)
	}
}

func (manager *Manager) nextBrowserLink() *browserLink {
	folder := filepath.Join(filepath.Dir(manager.path), "Browser Requests")
	entries, _ := os.ReadDir(folder)
	var next *browserLink
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".request") {
			continue
		}
		var link browserLink
		if readJSON(filepath.Join(folder, entry.Name()), &link) != nil || entry.Name() != link.ID+".request" || !validBrowserID(link.ID) {
			continue
		}
		request, result := browserPaths(filepath.Dir(manager.path), link.ID)
		if time.Now().After(link.Expires.Add(10 * time.Second)) {
			_ = os.Remove(request)
			_ = os.Remove(result)
			continue
		}
		if time.Now().Before(link.Expires) && (next == nil || link.Expires.Before(next.Expires)) {
			if _, err := os.Stat(result); os.IsNotExist(err) {
				next = &link
			}
		}
	}
	return next
}

func validBrowserID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}

func (manager *Manager) decideBrowserLink(id, queue, choice string) error {
	if !validBrowserID(id) || (choice != "now" && choice != "later" && choice != "cancel") {
		return errors.New("Invalid browser download choice")
	}
	manager.browserMu.Lock()
	defer manager.browserMu.Unlock()
	request, result := browserPaths(filepath.Dir(manager.path), id)
	var link browserLink
	if readJSON(request, &link) != nil || link.ID != id || !time.Now().Before(link.Expires) {
		return errors.New("The browser request has expired")
	}
	if _, err := os.Stat(result); !os.IsNotExist(err) {
		return err
	}
	accepted := choice != "cancel"
	if accepted {
		urls := link.URLs
		if len(urls) == 0 {
			urls = []string{link.URL}
		}
		added, err := manager.add(strings.Join(urls, "\n"), queue, "", len(urls) > 1, "", choice)
		if err != nil {
			return err
		}
		if added.Added == 0 {
			return errors.New("These links are already in the selected queue")
		}
	}
	return writeJSON(result, browserDecision{Accepted: accepted})
}

type extensionSetup struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Opened  bool   `json:"opened"`
	Copied  bool   `json:"copied"`
}

func (manager *Manager) installExtension(browser string) (extensionSetup, error) {
	if browser != "chrome" && browser != "firefox" {
		return extensionSetup{}, errors.New("Unsupported browser")
	}
	root := filepath.Join(filepath.Dir(manager.path), "Browser Extensions")
	folder := filepath.Join(root, browser)
	if err := os.MkdirAll(folder, 0700); err != nil {
		return extensionSetup{}, err
	}
	for file, source := range map[string]string{"manifest.json": "extensions/" + browser + "/manifest.json", "background.js": "extensions/background.js", "selection.js": "extensions/selection.js"} {
		data, err := extensionFiles.ReadFile(source)
		if err != nil {
			return extensionSetup{}, err
		}
		if err := os.WriteFile(filepath.Join(folder, file), data, 0600); err != nil {
			return extensionSetup{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "logo.png"), logo, 0600); err != nil {
		return extensionSetup{}, err
	}
	if err := registerBrowserHost(root, browser); err != nil {
		return extensionSetup{}, err
	}
	setup := extensionSetup{Path: folder}
	if err := readJSON(filepath.Join(folder, "manifest.json"), &setup); err != nil {
		return extensionSetup{}, err
	}
	if browser == "firefox" {
		setup.Path = filepath.Join(folder, "manifest.json")
	}
	setup.Copied = copyWindowsText(manager.desktop.hwnd, setup.Path) == nil
	setup.Opened = openExtensionPage(browser)
	return setup, nil
}

func registerBrowserHost(root, browser string) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}
	manifest := map[string]any{"name": hostName, "description": appTitle, "type": "stdio", "path": path}
	keyPath := `SOFTWARE\Google\Chrome\NativeMessagingHosts\` + hostName
	if browser == "chrome" {
		manifest["allowed_origins"] = []string{chromeOrigin}
	} else {
		keyPath = `SOFTWARE\Mozilla\NativeMessagingHosts\` + hostName
		manifest["allowed_extensions"] = []string{firefoxAddon}
	}
	hostFile := filepath.Join(root, browser+"-host.json")
	if err := writeJSON(hostFile, manifest); err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue("", hostFile)
}

func refreshBrowserHosts(profile string) {
	root := filepath.Join(profile, "Browser Extensions")
	for _, browser := range []string{"chrome", "firefox"} {
		if _, err := os.Stat(filepath.Join(root, browser+"-host.json")); err == nil {
			_ = registerBrowserHost(root, browser)
		}
	}
}

func openExtensionPage(browser string) bool {
	executable, page := "chrome.exe", "chrome://extensions/"
	location := filepath.Join("Google", "Chrome", "Application", executable)
	if browser == "firefox" {
		executable, page = "firefox.exe", "about:debugging#/runtime/this-firefox"
		location = filepath.Join("Mozilla Firefox", executable)
	}
	if openWindowsItem(executable, page) == nil {
		return true
	}
	for _, dir := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		if root := os.Getenv(dir); root != "" && openWindowsItem(filepath.Join(root, location), page) == nil {
			return true
		}
	}
	return false
}
