package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var version = "1.24.11"

var (
	//go:embed ui/index.html
	page string
	//go:embed ui/style.css
	styles string
	//go:embed ui/app.js
	clientScript string
	//go:embed ui/logo.png
	logo []byte
)

const appTitle = "Raptor Download Manager"
const releasesAPI = "https://api.github.com/repos/wtfchampion/Raptor-Download-Manager/releases/latest"
const webViewHTMLBudget = 1 << 20

type command struct {
	Action   string       `json:"action"`
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Input    string       `json:"input"`
	Queue    string       `json:"queue"`
	IDs      []string     `json:"ids"`
	Settings Settings     `json:"settings"`
	Options  QueueOptions `json:"options"`
	Adapter  string       `json:"adapter"`
	Batch    bool         `json:"batch"`
}

func (manager *Manager) call(query command) (any, error) {
	switch {
	case query.Action == "state":
		state := manager.snapshot()
		state.Browser = manager.nextBrowserLink()
		return state, nil
	case query.Action == "rates":
		return manager.liveRates(), nil
	case query.Action == "add":
		return manager.add(query.Input, query.Queue, query.Adapter, query.Batch, query.Name, "")
	case query.Action == "browser:decide":
		return nil, manager.decideBrowserLink(query.ID, query.Queue, query.Name)
	case query.Action == "extensions:setup":
		return manager.installExtension(query.Name)
	case query.Action == "quit":
		time.AfterFunc(250*time.Millisecond, manager.desktop.quit)
		return nil, nil
	case query.Action == "preview":
		return previewLinks(query.Input)
	case query.Action == "queue:options":
		return nil, manager.queueOptions(query.ID, query.Options)
	case strings.HasPrefix(query.Action, "queue:"):
		return nil, manager.queueAction(strings.TrimPrefix(query.Action, "queue:"), query.ID, query.Name)
	case strings.HasPrefix(query.Action, "job:"):
		return nil, manager.jobAction(strings.TrimPrefix(query.Action, "job:"), query.IDs, query.Queue, query.Adapter)
	case query.Action == "settings":
		return nil, manager.settings(query.Settings)
	case query.Action == "checkInternet":
		manager.checkInternet()
		return nil, nil
	case query.Action == "identifyISPs":
		manager.identifyISPs()
		return nil, nil
	case query.Action == "checkUpdates":
		return checkForUpdates()
	case query.Action == "openFolder":
		manager.mu.Lock()
		folder := manager.destinationLocked(query.Queue)
		reveal := ""
		if job := manager.jobLocked(query.ID); job != nil {
			folder = manager.jobDestinationLocked(*job)
			reveal = job.Path
		}
		manager.mu.Unlock()
		if reveal != "" {
			return nil, revealInExplorer(reveal)
		}
		if err := os.MkdirAll(folder, 0755); err != nil {
			return nil, err
		}
		return nil, openInWindows(folder)
	case query.Action == "about:telegram":
		return nil, openInWindows("https://t.me/Champ_Studio")
	case query.Action == "about:github":
		return nil, openInWindows("https://github.com/wtfchampion")
	case query.Action == "about:github:netrois":
		return nil, openInWindows("https://github.com/Netrois")
	}
	return nil, errors.New("Unknown action")
}

func checkForUpdates() (map[string]string, error) {
	request, err := http.NewRequest(http.MethodGet, releasesAPI, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "Raptor-Download-Manager")
	response, err := (&http.Client{Timeout: 8 * time.Second}).Do(request)
	if err != nil {
		return nil, errors.New("Could not reach GitHub")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub returned HTTP %d", response.StatusCode)
	}
	var release map[string]any
	if err := json.NewDecoder(response.Body).Decode(&release); err != nil {
		return nil, errors.New("GitHub returned an invalid release response")
	}
	tag, _ := release["tag_name"].(string)
	url, _ := release["html_url"].(string)
	if tag == "" {
		return nil, errors.New("GitHub has no published release yet")
	}
	return map[string]string{"version": strings.TrimPrefix(tag, "v"), "url": url}, nil
}

func main() {
	runtime.LockOSThread()
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version)
		return
	}
	root := os.Getenv("LOCALAPPDATA")
	if root == "" {
		var err error
		root, err = os.UserConfigDir()
		if err != nil {
			messageBox(err.Error())
			return
		}
	}
	studio := filepath.Join(root, "Champ Studio")
	root = filepath.Join(studio, "Raptor Download Manager")
	legacy := filepath.Join(studio, "MDN")
	if _, err := os.Stat(legacy); err == nil {
		if _, newErr := os.Stat(root); errors.Is(newErr, os.ErrNotExist) {
			_ = os.Rename(legacy, root)
		}
	}
	if len(os.Args) >= 2 && (os.Args[1] == chromeOrigin || os.Args[1] == strings.TrimSuffix(chromeOrigin, "/") || len(os.Args) == 3 && os.Args[2] == firefoxAddon) {
		runNativeHost(root)
		return
	}
	refreshBrowserHosts(root)
	mutexName, eventName := desktopNames(root)
	event, err := windows.CreateEvent(nil, 0, 0, eventName)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		messageBox(err.Error())
		return
	}
	defer windows.CloseHandle(event)
	existing, mutexErr := windows.CreateMutex(nil, false, mutexName)
	if errors.Is(mutexErr, windows.ERROR_ALREADY_EXISTS) {
		if existing != 0 {
			windows.CloseHandle(existing)
		}
		_ = windows.SetEvent(event)
		return
	}
	if mutexErr != nil {
		messageBox(mutexErr.Error())
		return
	}
	defer windows.CloseHandle(existing)

	manager, err := newManager(root)
	if err != nil {
		messageBox(err.Error())
		return
	}
	defer manager.stop()

	content := strings.Replace(page, "/* RAPTOR_STYLES */", styles, 1)
	content = strings.Replace(content, "/* RAPTOR_SCRIPT */", clientScript, 1)
	content = strings.Replace(content, "RAPTOR_LOGO_DATA", base64.StdEncoding.EncodeToString(logo), 1)
	if os.Getenv("RAPTOR_UI_ADDRESS_FILE") == "" && len(content) < webViewHTMLBudget && hasWebView() {
		window := webview2.NewWithOptions(webview2.WebViewOptions{DataPath: filepath.Join(root, "WebView"), AutoFocus: true, WindowOptions: webview2.WindowOptions{Title: "Starting Raptor…", Width: 1240, Height: 800, IconId: 1}})
		if window != nil {
			defer window.Destroy()
			desktop, err := newDesktop(uintptr(window.Window()), nil)
			if err != nil {
				messageBox(err.Error())
				return
			}
			manager.desktop = desktop
			desktop.customizeFrame()
			defer desktop.watch(event)()
			window.SetSize(840, 590, webview2.HintMin)
			err = window.Bind("raptorNative", func(query command) (any, error) {
				if query.Action == "frame" {
					desktop.frameAction(query.Name)
					return nil, nil
				}
				if query.Action == "chooseFolder" {
					return chooseFolder(window.Window()), nil
				}
				if query.Action == "clipboard" {
					return clipboardText(window.Window()), nil
				}
				return manager.call(query)
			})
			if err != nil {
				messageBox(err.Error())
				return
			}
			window.SetHtml(content)
			window.SetTitle(appTitle)
			window.Run()
			return
		}
	}
	if err := serveApp(content, manager, root, event); err != nil {
		messageBox(err.Error())
	}
}

func hasWebView() bool {
	client := `SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, config := range []struct {
		key   registry.Key
		flags uint32
	}{
		{registry.LOCAL_MACHINE, registry.WOW64_32KEY},
		{registry.LOCAL_MACHINE, registry.WOW64_64KEY},
		{registry.CURRENT_USER, 0},
	} {
		key, err := registry.OpenKey(config.key, client, registry.QUERY_VALUE|config.flags)
		if err != nil {
			continue
		}
		value, _, err := key.GetStringValue("pv")
		key.Close()
		if err == nil && value != "" && value != "0.0.0.0" {
			return true
		}
	}
	return false
}

func messageBox(message string) {
	caption, _ := windows.UTF16PtrFromString(appTitle)
	content, _ := windows.UTF16PtrFromString(strings.ReplaceAll(message, "\x00", ""))
	_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(content)), uintptr(unsafe.Pointer(caption)), 0x40)
}

type browseInfo struct {
	Owner    uintptr
	Root     uintptr
	Display  *uint16
	Title    *uint16
	Flags    uint32
	Callback uintptr
	Param    uintptr
	Image    int32
}

func clipboardText(owner unsafe.Pointer) string {
	user := windows.NewLazySystemDLL("user32.dll")
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	opened, _, _ := user.NewProc("OpenClipboard").Call(uintptr(owner))
	if opened == 0 {
		return ""
	}
	defer user.NewProc("CloseClipboard").Call()
	handle, _, _ := user.NewProc("GetClipboardData").Call(13)
	if handle == 0 {
		return ""
	}
	size, _, _ := kernel.NewProc("GlobalSize").Call(handle)
	if size < 2 || size > 8_000_002 {
		return ""
	}
	data, _, _ := kernel.NewProc("GlobalLock").Call(handle)
	if data == 0 {
		return ""
	}
	defer kernel.NewProc("GlobalUnlock").Call(handle)
	contents := make([]uint16, size/2)
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), data, (*byte)(unsafe.Pointer(&contents[0])), size&^1, nil); err != nil {
		return ""
	}
	return windows.UTF16ToString(contents)
}

func copyWindowsText(owner uintptr, value string) error {
	data, err := windows.UTF16FromString(value)
	if err != nil {
		return err
	}
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	size := uintptr(len(data) * 2)
	memory, _, allocErr := kernel.NewProc("GlobalAlloc").Call(2, size)
	if memory == 0 {
		return allocErr
	}
	defer func() {
		if memory != 0 {
			kernel.NewProc("GlobalFree").Call(memory)
		}
	}()
	address, _, lockErr := kernel.NewProc("GlobalLock").Call(memory)
	if address == 0 {
		return lockErr
	}
	err = windows.WriteProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&data[0])), size, nil)
	kernel.NewProc("GlobalUnlock").Call(memory)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if opened, _, err := desktopUser.NewProc("OpenClipboard").Call(owner); opened == 0 {
		return err
	}
	defer desktopUser.NewProc("CloseClipboard").Call()
	if emptied, _, err := desktopUser.NewProc("EmptyClipboard").Call(); emptied == 0 {
		return err
	}
	if copied, _, err := desktopUser.NewProc("SetClipboardData").Call(13, memory); copied == 0 {
		return err
	}
	memory = 0
	return nil
}

func chooseFolder(owner unsafe.Pointer) string {
	var display [260]uint16
	title, _ := windows.UTF16PtrFromString("Choose the default download folder")
	params := browseInfo{Owner: uintptr(owner), Display: &display[0], Title: title, Flags: 0x41}
	shell := windows.NewLazySystemDLL("shell32.dll")
	folder, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&params)))
	if folder == 0 {
		return ""
	}
	defer windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree").Call(folder)
	var path [260]uint16
	success, _, _ := shell.NewProc("SHGetPathFromIDListW").Call(folder, uintptr(unsafe.Pointer(&path[0])))
	if success == 0 {
		return ""
	}
	return windows.UTF16ToString(path[:])
}

func setStartWithWindows(enabled bool) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, `SoftwareMicrosoftWindowsCurrentVersionRun`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !enabled {
		_ = key.DeleteValue("Raptor Download Manager")
		return nil
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	return key.SetStringValue("Raptor Download Manager", `"`+path+`"`)
}

func requestShutdown(force bool) {
	args := []string{"/s", "/t", "0"}
	if force {
		args = append(args, "/f")
	}
	_ = exec.Command("shutdown.exe", args...).Start()
}

func revealInExplorer(path string) error {
	return exec.Command("explorer.exe", "/select,"+path).Start()
}

func serveApp(content string, manager *Manager, root string, event windows.Handle) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	host := listener.Addr().String()
	origin := "http://" + host
	entry := "/" + newID() + "/"
	server := &http.Server{ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	server.Handler = http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Host != host || (request.Header.Get("Origin") != "" && request.Header.Get("Origin") != origin) {
			http.Error(writer, "Forbidden", http.StatusForbidden)
			return
		}
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		switch {
		case request.Method == "GET" && request.URL.Path == entry:
			writer.Header().Set("Content-Type", "text/html; charset=utf-8")
			writer.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
			_, _ = io.WriteString(writer, content)
		case request.Method == "POST" && request.URL.Path == entry+"api" && request.Header.Get("Origin") == origin && request.Header.Get("Content-Type") == "application/json":
			var query command
			body, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, 12*1024*1024))
			if err == nil {
				err = json.NewDecoder(bytes.NewReader(body)).Decode(&query)
			}
			var result any
			if err == nil {
				result, err = manager.call(query)
			}
			writer.Header().Set("Content-Type", "application/json")
			if err != nil {
				writer.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
			} else {
				_ = json.NewEncoder(writer).Encode(result)
			}
		default:
			http.NotFound(writer, request)
		}
	})
	desktop, err := newDesktop(0, func() {
		if err := launchBrowserWindow(origin+entry, root); err != nil {
			messageBox(err.Error())
		}
	})
	if err != nil {
		return err
	}
	manager.desktop = desktop
	defer desktop.watch(event)()
	defer server.Close()
	go func() { _ = server.Serve(listener) }()
	desktop.open()
	runDesktop()
	return nil
}

func launchBrowserWindow(address, root string) error {
	if target := os.Getenv("RAPTOR_UI_ADDRESS_FILE"); target != "" {
		return os.WriteFile(target, []byte(address), 0600)
	}
	var candidates []string
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
		if base != "" {
			candidates = append(candidates, filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"))
		}
	}
	for _, executable := range candidates {
		if info, err := os.Stat(executable); err == nil && !info.IsDir() {
			process := exec.Command(executable, "--app="+address, "--no-first-run", "--no-default-browser-check", "--user-data-dir="+filepath.Join(root, "Browser"))
			if err := process.Start(); err == nil {
				go func() { _ = process.Wait() }()
				return nil
			}
		}
	}
	return openInWindows(address)
}
