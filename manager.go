package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const general = "inbox"

type Queue struct {
	QueueOptions
	ID             string `json:"id"`
	Name           string `json:"name"`
	Running        bool   `json:"running"`
	SchedulePaused bool   `json:"schedulePaused,omitempty"`
}

type Job struct {
	TempFolder   string    `json:"tempFolder,omitempty"`
	ID           string    `json:"id"`
	Queue        string    `json:"queue"`
	URL          string    `json:"url"`
	Source       string    `json:"source,omitempty"`
	Adapter      string    `json:"adapter,omitempty"`
	Folder       string    `json:"folder"`
	Name         string    `json:"name"`
	Path         string    `json:"path,omitempty"`
	State        string    `json:"state"`
	Detail       string    `json:"detail,omitempty"`
	Done         int64     `json:"done"`
	Total        int64     `json:"total"`
	Speed        int64     `json:"speed"`
	AverageSpeed int64     `json:"averageSpeed,omitempty"`
	Added        time.Time `json:"added"`
	Site         string    `json:"site,omitempty"`
}

type Settings struct {
	TempFolder       string        `json:"tempFolder"`
	ShutdownAfter    int           `json:"shutdownAfter"`
	NotifyMinutes    int           `json:"notifyMinutes"`
	StartWithWindows bool          `json:"startWithWindows"`
	Folder           string        `json:"folder"`
	Theme            string        `json:"theme"`
	Accent           string        `json:"accent"`
	Density          string        `json:"density"`
	Limit            float64       `json:"limit"`
	Presets          []float64     `json:"presets"`
	Simultaneous     int           `json:"simultaneous"`
	Connections      int           `json:"connections"`
	Adapters         []string      `json:"adapters"`
	RouteRules       []RouteRule   `json:"routeRules"`
	Proxy            ProxySettings `json:"proxy"`
	ProxyFallback    ProxySettings `json:"proxyFallback"`
	ProxyAfter       int           `json:"proxyAfter"`
}

type State struct {
	Jobs     []Job               `json:"jobs"`
	Queues   []Queue             `json:"queues"`
	Settings Settings            `json:"settings"`
	History  map[string]DayStats `json:"history,omitempty"`
}

type Snapshot struct {
	State
	Browser        *browserLink           `json:"browser,omitempty"`
	Version        string                 `json:"version"`
	Network        []Adapter              `json:"network"`
	Speed          int64                  `json:"speed"`
	AggregateSpeed int64                  `json:"aggregateSpeed"`
	Warning        string                 `json:"warning,omitempty"`
	Transfers      map[string]Transfer    `json:"transfers,omitempty"`
	QueueStatus    map[string]QueueStatus `json:"queueStatus"`
	JobRoutes      map[string][]string    `json:"jobRoutes,omitempty"`
	CurrentRule    *RouteRule             `json:"currentRule,omitempty"`
	DiskUsed       int64                  `json:"diskUsed"`
	DiskTotal      int64                  `json:"diskTotal"`
}

type activeJob struct {
	cancel       context.CancelFunc
	routes       []string
	requeue      bool
	proxy        ProxySettings
	fallback     ProxySettings
	proxyAfter   int
	signature    string
	bytes        int64
	started      time.Time
	segmentLimit atomic.Int32
}

type Manager struct {
	mu            sync.Mutex
	browserMu     sync.Mutex
	desktop       *desktopWindow
	data          State
	path          string
	running       map[string]*activeJob
	rates         map[string]int64
	pending       map[string]int64
	lastRate      time.Time
	adapters      []Adapter
	probes        map[string]string
	probing       bool
	notice        string
	cursor        int
	closing       bool
	shutdownTimer *time.Timer
	lastNotify    time.Time
	limit         limiter
	workers       sync.WaitGroup
	transfers     map[string]*transferTracker
	stopSchedule  chan struct{}
	isp           map[string]ISPInfo
	lookingUpISP  bool
	manual        map[string]bool
	metadata      chan struct{}
	historyBytes  int64
	historyTick   time.Time
	historySaved  time.Time
}

func newManager(root string) (*Manager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	downloads := filepath.Join(home, "Downloads")
	if folder := windowsDownloads(); folder != "" {
		downloads = folder
	}
	manager := &Manager{
		path:    filepath.Join(root, "state.json"),
		running: make(map[string]*activeJob), rates: make(map[string]int64),
		pending: make(map[string]int64), probes: make(map[string]string),
		lastRate: time.Now(), adapters: listAdapters(), transfers: make(map[string]*transferTracker), stopSchedule: make(chan struct{}), isp: make(map[string]ISPInfo),
		manual: make(map[string]bool), metadata: make(chan struct{}, 8),
		data: State{Queues: []Queue{{ID: general, Name: "General"}},
			Settings: Settings{Folder: downloads, Theme: "dark", Accent: "#48e4b7", Density: "comfortable", Simultaneous: 3, Connections: 16}},
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if err := readJSON(manager.path, &manager.data); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("could not read %s: %w", manager.path, err)
	}
	if manager.data.History == nil {
		manager.data.History = make(map[string]DayStats)
	}
	for index := range manager.data.Queues {
		manager.data.Queues[index].Running = false
	}
	for index := range manager.data.Jobs {
		job := &manager.data.Jobs[index]
		job.Speed = 0
		if job.State == "queued" && job.Detail == "Waiting for the selected adapter" {
			job.Detail = ""
		}
		if job.State == "queued" && job.Done == 0 && job.Folder != "" {
			if _, err := os.Stat(manager.partialPath(*job)); errors.Is(err, os.ErrNotExist) {
				job.Folder = ""
			}
		}
		if job.State == "downloading" || job.State == "pausing" {
			job.State, job.Detail = "paused", "Interrupted by shutdown"
			if queue := manager.queueLocked(job.Queue); queue != nil && queue.Schedule != nil {
				job.State, job.Detail = "queued", ""
			}
		}
	}
	manager.limit.set(int64(manager.data.Settings.Limit * 1_000_000))
	go manager.watchNetwork()
	go manager.watchSchedule()
	return manager, nil
}

func (manager *Manager) saveLocked() error {
	err := writeJSON(manager.path, manager.data)
	if err != nil {
		manager.notice = "Could not save application data: " + err.Error()
	} else {
		manager.notice = ""
	}
	return err
}

func (manager *Manager) snapshot() Snapshot {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.sampleRatesLocked()
	result := Snapshot{State: manager.data, Version: version, Warning: manager.notice}
	result.History = maps.Clone(manager.data.History)
	result.Jobs = slices.Clone(manager.data.Jobs)
	result.Queues = slices.Clone(manager.data.Queues)
	result.Settings.Adapters = slices.Clone(manager.data.Settings.Adapters)
	result.Settings.Presets = slices.Clone(manager.data.Settings.Presets)
	result.Settings.RouteRules = slices.Clone(manager.data.Settings.RouteRules)
	result.Settings.Proxy.Queues = slices.Clone(manager.data.Settings.Proxy.Queues)
	for index, id := range result.Settings.Adapters {
		result.Settings.Adapters[index] = matchAdapter(manager.adapters, id)
	}
	for index := range result.Settings.RouteRules {
		rule := &result.Settings.RouteRules[index]
		rule.Adapter = matchAdapter(manager.adapters, rule.Adapter)
	}
	now := time.Now()
	result.QueueStatus = make(map[string]QueueStatus, len(result.Queues))
	result.JobRoutes = make(map[string][]string, len(manager.running))
	for _, queue := range result.Queues {
		running := queue.isRunning(now)
		result.QueueStatus[queue.ID] = QueueStatus{Running: running, Waiting: queue.Schedule != nil && !queue.SchedulePaused && !running}
	}
	for _, rule := range result.Settings.RouteRules {
		if rule.includes(now) {
			result.CurrentRule = &rule
			break
		}
	}
	result.DiskUsed, result.DiskTotal = diskUsage(manager.data.Settings.Folder)
	result.Network = slices.Clone(manager.adapters)
	result.Transfers = make(map[string]Transfer, len(manager.transfers))
	for id, tracker := range manager.transfers {
		result.Transfers[id] = tracker.snapshot()
	}
	for index := range result.Jobs {
		job := &result.Jobs[index]
		job.Adapter = matchAdapter(manager.adapters, job.Adapter)
		job.Folder = manager.jobDestinationLocked(*job)
		if active := manager.running[job.ID]; active != nil {
			status := result.QueueStatus[job.Queue]
			status.Active++
			result.QueueStatus[job.Queue] = status
			result.JobRoutes[job.ID] = slices.Clone(active.routes)
			for index, route := range result.JobRoutes[job.ID] {
				result.JobRoutes[job.ID][index] = matchAdapter(manager.adapters, route)
			}
		}
		if job.State == "downloading" {
			job.Speed = manager.rates["job:"+job.ID]
			if active := manager.running[job.ID]; active != nil && active.bytes > 0 {
				job.AverageSpeed = int64(float64(active.bytes) / max(1, now.Sub(active.started).Seconds()))
			}
			result.Speed += job.Speed
		}
	}
	for index := range result.Network {
		adapter := &result.Network[index]
		adapter.Internet = manager.probes[adapter.ID]
		adapter.ISPInfo = manager.isp[adapter.ID]
		adapter.Speed = manager.rates["net:"+adapter.ID]
		result.AggregateSpeed += adapter.Speed
	}
	return result
}

func (manager *Manager) sampleRatesLocked() {
	now := time.Now()
	elapsed := now.Sub(manager.lastRate)
	if elapsed < 95*time.Millisecond {
		return
	}
	clear(manager.rates)
	for key, count := range manager.pending {
		manager.rates[key] = int64(float64(count) / elapsed.Seconds())
	}
	clear(manager.pending)
	manager.lastRate = now
}

func (manager *Manager) liveRates() map[string]int64 {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.sampleRatesLocked()
	result := maps.Clone(manager.rates)
	for _, adapter := range manager.adapters {
		result["aggregate"] += manager.rates["net:"+adapter.ID]
	}
	for id := range manager.running {
		if job := manager.jobLocked(id); job != nil && job.State == "downloading" {
			result["total"] += manager.rates["job:"+id]
		}
	}
	return result
}

var linkPattern = regexp.MustCompile("(?i)https?://[^\\s<>\\x22\\x60]+")

type AddResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
}

func (manager *Manager) add(input, queueID, adapter string, batch bool, queueName, browserChoice string) (AddResult, error) {
	if len(adapter) > 512 {
		return AddResult{}, errors.New("Invalid adapter")
	}
	if len(input) > 4_000_000 {
		return AddResult{}, errors.New("The link list is too large (4 MB maximum)")
	}
	links := linkPattern.FindAllString(input, 5001)
	if len(links) == 0 {
		return AddResult{}, errors.New("Paste at least one HTTP or HTTPS download link")
	}
	if len(links) > 5000 {
		return AddResult{}, errors.New("Add at most 5,000 links at a time")
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	queueName = strings.TrimSpace(queueName)
	if queueName != "" {
		if err := manager.validateQueueNameLocked(queueName, ""); err != nil {
			return AddResult{}, err
		}
		queueID = newID()
	} else if manager.queueLocked(queueID) == nil {
		return AddResult{}, errors.New("Queue not found")
	}
	oldJobs := manager.data.Jobs
	seen := make(map[string]bool, len(oldJobs)+len(links))
	for _, job := range oldJobs {
		if job.Queue == queueID {
			seen[job.URL] = true
		}
	}
	result := AddResult{}
	for _, raw := range links {
		raw = strings.TrimRight(raw, ">,\"")
		if len(raw) > 16384 {
			result.Skipped++
			continue
		}
		address, err := url.Parse(raw)
		if err != nil || address.Hostname() == "" || address.User != nil || (address.Scheme != "http" && address.Scheme != "https") {
			result.Skipped++
			continue
		}
		address.Fragment = ""
		address.RawFragment = ""
		raw = address.String()
		if seen[raw] {
			result.Skipped++
			continue
		}
		seen[raw] = true
		job := Job{ID: newID(), Queue: queueID, URL: raw, Adapter: adapter, Name: nameFromURL(address), Total: -1, State: "queued", Added: time.Now()}
		if browserChoice == "later" {
			job.State = "paused"
		}
		if batch {
			job.Site = cleanFilename(strings.ToLower(address.Hostname()))
		}
		manager.data.Jobs = append(manager.data.Jobs, job)
		result.Added++
	}
	if result.Added == 0 {
		return result, nil
	}
	oldQueues := manager.data.Queues
	if queueName != "" {
		manager.data.Queues = append(oldQueues, Queue{ID: queueID, Name: queueName})
	}
	if err := manager.saveLocked(); err != nil {
		manager.data.Jobs = oldJobs
		manager.data.Queues = oldQueues
		return AddResult{}, err
	}
	added := slices.Clone(manager.data.Jobs[len(oldJobs):])
	if browserChoice == "now" {
		for _, job := range added {
			manager.manual[job.ID] = true
		}
	}
	go manager.probeAdded(added)
	manager.scheduleLocked()
	return result, nil
}

func newID() string {
	var data [16]byte
	_, _ = rand.Read(data[:])
	return hex.EncodeToString(data[:])
}

func (manager *Manager) queueLocked(id string) *Queue {
	for index := range manager.data.Queues {
		if manager.data.Queues[index].ID == id {
			return &manager.data.Queues[index]
		}
	}
	return nil
}

func (manager *Manager) jobLocked(id string) *Job {
	for index := range manager.data.Jobs {
		if manager.data.Jobs[index].ID == id {
			return &manager.data.Jobs[index]
		}
	}
	return nil
}

func (manager *Manager) destinationLocked(id string) string {
	if queue := manager.queueLocked(id); queue != nil && queue.Folder != "" {
		return queue.Folder
	}
	return manager.data.Settings.Folder
}

func (manager *Manager) jobDestinationLocked(job Job) string {
	if job.Folder != "" {
		return job.Folder
	}
	return filepath.Join(manager.destinationLocked(job.Queue), job.Site)
}

func (manager *Manager) queueOptions(id string, options QueueOptions) error {
	options.Folder = strings.Trim(strings.TrimSpace(options.Folder), "\"")
	if options.Folder != "" {
		if !filepath.IsAbs(options.Folder) {
			return errors.New("Enter a full Windows download folder path")
		}
		options.Folder = filepath.Clean(options.Folder)
		if err := os.MkdirAll(options.Folder, 0755); err != nil {
			return fmt.Errorf("Cannot use queue folder: %w", err)
		}
	}
	if options.Concurrent < 0 || options.Concurrent > 8 {
		return errors.New("Queue capacity must be 1–8 or use the global default")
	}
	if !slices.Contains([]string{"", "direct", "system", "socks5"}, options.Proxy) {
		return errors.New("Invalid queue proxy mode")
	}
	if options.Schedule != nil {
		if _, _, valid := options.Schedule.bounds(); !valid {
			return errors.New("Choose different start and end times")
		}
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	queue := manager.queueLocked(id)
	if queue == nil {
		return errors.New("Queue not found")
	}
	if options.Proxy == "socks5" {
		if _, err := socksURL(manager.data.Settings.Proxy.Address); err != nil {
			return errors.New("Set a SOCKS5 server in Settings before enabling it for this queue")
		}
	}
	old := *queue
	queue.QueueOptions = options
	if old.Schedule == nil || options.Schedule == nil {
		queue.SchedulePaused = false
		if options.Schedule != nil {
			queue.Running = false
		}
	}
	if err := manager.saveLocked(); err != nil {
		*queue = old
		return err
	}
	manager.scheduleLocked()
	return nil
}

func (manager *Manager) validateQueueNameLocked(name, exceptID string) error {
	if name == "" || len([]rune(name)) > 45 {
		return errors.New("Queue names must be 1–45 characters")
	}
	for _, other := range manager.data.Queues {
		if other.ID != exceptID && strings.EqualFold(other.Name, name) {
			return errors.New("A queue with this name already exists")
		}
	}
	return nil
}

func (manager *Manager) queueAction(action, id, name string) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	queue := manager.queueLocked(id)
	switch action {
	case "create", "rename":
		name = strings.TrimSpace(name)
		exceptID := ""
		if action == "rename" {
			exceptID = id
		}
		if err := manager.validateQueueNameLocked(name, exceptID); err != nil {
			return err
		}
		if action == "create" {
			manager.data.Queues = append(manager.data.Queues, Queue{ID: newID(), Name: name})
		} else {
			if queue == nil {
				return errors.New("Queue not found")
			}
			queue.Name = name
		}
	case "start", "stop":
		if queue == nil {
			return errors.New("Queue not found")
		}
		queue.Running = action == "start"
		if queue.Schedule != nil {
			queue.SchedulePaused = action == "stop"
		}
		for index := range manager.data.Jobs {
			job := &manager.data.Jobs[index]
			if job.Queue != id {
				continue
			}
			if action == "start" && (job.State == "paused" || job.State == "failed") {
				job.State, job.Detail = "queued", ""
			}
			if action == "stop" {
				delete(manager.manual, job.ID)
				if active := manager.running[job.ID]; active != nil {
					job.State, job.Detail = "pausing", "Queue paused"
					active.requeue = true
					active.cancel()
				}
			}
		}
	case "delete":
		if queue == nil || id == general {
			return errors.New("The General queue cannot be removed")
		}
		for index := range manager.data.Jobs {
			job := &manager.data.Jobs[index]
			if job.Queue != id {
				continue
			}
			if _, active := manager.running[job.ID]; active {
				return errors.New("Stop this queue and wait for active downloads to pause")
			}
		}
		for index := range manager.data.Jobs {
			if manager.data.Jobs[index].Queue == id {
				manager.data.Jobs[index].Queue = general
			}
		}
		manager.data.Queues = slices.DeleteFunc(manager.data.Queues, func(other Queue) bool { return other.ID == id })
	default:
		return errors.New("Unknown queue action")
	}
	err := manager.saveLocked()
	manager.scheduleLocked()
	return err
}

func (manager *Manager) pauseLocked(job *Job) {
	delete(manager.manual, job.ID)
	if active := manager.running[job.ID]; active != nil {
		job.State = "pausing"
		active.requeue = false
		active.cancel()
	} else {
		job.State = "paused"
	}
	job.Detail = ""
}

func (manager *Manager) jobAction(action string, ids []string, target, adapter string) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if action == "clear" {
		for _, job := range manager.data.Jobs {
			if (target == "" || target == job.Queue) && (job.State == "completed" || job.State == "failed") {
				ids = append(ids, job.ID)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		action = "remove"
	}
	if len(ids) == 0 {
		return errors.New("Select at least one download")
	}
	if action == "raise" || action == "lower" {
		chosen := make(map[string]bool, len(ids))
		for _, id := range ids {
			chosen[id] = true
		}
		previous := make(map[string]int)
		jobs := manager.data.Jobs
		for offset := range jobs {
			index := offset
			if action == "lower" {
				index = len(jobs) - 1 - offset
			}
			job := jobs[index]
			if other, ok := previous[job.Queue]; ok && chosen[job.ID] && !chosen[jobs[other].ID] {
				jobs[index], jobs[other] = jobs[other], jobs[index]
			}
			previous[job.Queue] = index
		}
		err := manager.saveLocked()
		manager.scheduleLocked()
		return err
	}
	if action == "move" && manager.queueLocked(target) == nil {
		return errors.New("Target queue not found")
	}
	if action == "adapter" && len(adapter) > 512 {
		return errors.New("Invalid adapter")
	}
	changed := false
	for _, id := range ids {
		job := manager.jobLocked(id)
		if job == nil {
			continue
		}
		_, active := manager.running[id]
		switch action {
		case "pause":
			if job.State == "queued" || job.State == "downloading" || job.State == "pausing" {
				manager.pauseLocked(job)
				changed = true
			}
		case "resume":
			if job.State != "completed" && (!active || job.State == "pausing") {
				if queue := manager.queueLocked(job.Queue); queue != nil && !queue.isRunning(time.Now()) {
					manager.manual[id] = true
				}
				if active {
					manager.running[id].requeue = true
					changed = true
					continue
				}
				job.State, job.Detail = "queued", ""
				changed = true
			}
		case "move":
			if job.Queue != target {
				job.Queue = target
				if active && job.State == "downloading" {
					running := manager.running[id]
					job.State, job.Detail = "pausing", "Moving to another queue"
					running.requeue = true
					running.cancel()
				}
				changed = true
			}
		case "adapter":
			if job.State != "completed" {
				job.Adapter = adapter
				if !active && job.State == "failed" {
					job.State, job.Detail = "paused", ""
				}
				changed = true
			}
		case "remove":
			if !active {
				{
					part := manager.partialPath(*job)
					for _, path := range []string{part, part + ".json"} {
						if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
							return err
						}
					}
				}
				delete(manager.manual, id)
				manager.data.Jobs = slices.DeleteFunc(manager.data.Jobs, func(other Job) bool { return other.ID == id })
				delete(manager.transfers, id)
				changed = true
			}
		default:
			return errors.New("Unknown download action")
		}
	}
	if !changed {
		return errors.New("This action is unavailable for the selected downloads")
	}
	err := manager.saveLocked()
	manager.scheduleLocked()
	return err
}

var colorPattern = regexp.MustCompile("^#[0-9a-fA-F]{6}$")

func (manager *Manager) settings(settings Settings) error {
	if err := settings.Proxy.validate(); err != nil {
		return err
	}
	if settings.ProxyFallback.Mode != "" {
		if settings.ProxyAfter < 1 || settings.ProxyAfter > 30 ||
			(settings.ProxyFallback.Mode != "system" && settings.ProxyFallback.Mode != "socks5") {
			return errors.New("Choose a fallback proxy and 1–30 failed attempts")
		}
		if err := settings.ProxyFallback.validate(); err != nil {
			return err
		}
	}
	if err := validateRouteRules(settings.RouteRules); err != nil {
		return err
	}
	if settings.Connections == 0 {
		settings.Connections = 16
	}
	if !slices.Contains([]int{4, 8, 16, 32}, settings.Connections) {
		return errors.New("Choose 4, 8, 16 or 32 connections per download")
	}
	settings.Folder = strings.Trim(strings.TrimSpace(settings.Folder), "\"")
	if !filepath.IsAbs(settings.Folder) {
		return errors.New("Enter a full Windows download folder path")
	}
	settings.Folder = filepath.Clean(settings.Folder)
	if err := os.MkdirAll(settings.Folder, 0755); err != nil {
		return fmt.Errorf("Cannot use download folder: %w", err)
	}
	settings.TempFolder = strings.Trim(strings.TrimSpace(settings.TempFolder), "\"")
	if settings.TempFolder != "" {
		if !filepath.IsAbs(settings.TempFolder) {
			return errors.New("Enter a full Windows temporary download folder path")
		}
		settings.TempFolder = filepath.Clean(settings.TempFolder)
	}
	if settings.ShutdownAfter < -1 || settings.ShutdownAfter > 1440 || settings.NotifyMinutes < 0 || settings.NotifyMinutes > 1440 {
		return errors.New("Invalid shutdown or notification interval")
	}
	if !slices.Contains([]string{"dark", "light", "system"}, settings.Theme) || !colorPattern.MatchString(settings.Accent) ||
		!slices.Contains([]string{"comfortable", "compact"}, settings.Density) || settings.Simultaneous < 1 || settings.Simultaneous > 8 {
		return errors.New("Check the theme, color, density and simultaneous download settings")
	}
	if !validLimit(settings.Limit) || len(settings.Presets) > 20 || len(settings.Adapters) > 16 {
		return errors.New("Invalid speed or adapter settings")
	}
	for _, preset := range settings.Presets {
		if preset == 0 || !validLimit(preset) {
			return errors.New("Presets must be between 0.01 and 100,000 MB/s")
		}
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	previous := manager.data.Settings
	if settings.TempFolder != "" && settings.TempFolder != previous.TempFolder {
		if err := os.MkdirAll(settings.TempFolder, 0700); err != nil {
			return fmt.Errorf("Cannot use temporary download folder: %w", err)
		}
	}
	if err := setStartWithWindows(settings.StartWithWindows); err != nil {
		return fmt.Errorf("Cannot update Windows startup setting: %w", err)
	}
	manager.data.Settings = settings
	if err := manager.saveLocked(); err != nil {
		manager.data.Settings = previous
		return err
	}
	if previous.Limit != settings.Limit {
		manager.limit.set(int64(settings.Limit * 1_000_000))
	}
	manager.scheduleLocked()
	return nil
}

func validLimit(value float64) bool {
	return !math.IsNaN(value) && (value == 0 || value >= .01 && value <= 100000)
}

func (manager *Manager) scheduleLocked() {
	manager.dispatchLocked(time.Now())
}

func (manager *Manager) dispatchLocked(now time.Time) {
	if manager.closing {
		return
	}
	manager.sampleHistoryLocked(now)
	for index := range manager.data.Queues {
		queue := &manager.data.Queues[index]
		if queue.Schedule == nil || !queue.Running {
			continue
		}
		if queue.inScheduledWindow(now) || !slices.ContainsFunc(manager.data.Jobs, func(job Job) bool {
			return job.Queue == queue.ID && (job.State == "queued" || manager.running[job.ID] != nil)
		}) {
			queue.Running = false
		}
	}
	runningByQueue := make(map[string]int, len(manager.data.Queues))
	stopping := make(map[string]bool)
	for index := range manager.data.Jobs {
		job := &manager.data.Jobs[index]
		if active := manager.running[job.ID]; active != nil {
			runningByQueue[job.Queue]++
			queue := manager.queueLocked(job.Queue)
			if job.State == "pausing" && job.Detail == "Queue paused" {
				stopping[job.Queue] = true
			}
			if queue != nil && queue.inScheduledWindow(now) {
				delete(manager.manual, job.ID)
			}
			scheduledStop := queue != nil && !queue.isRunning(now) && !manager.manual[job.ID]
			options := manager.routesFor(*job, now)
			proxy := manager.proxyForLocked(job.Queue)
			routeChanged := active.signature != routeSignature(manager.adapters, options) || !sameProxy(active.proxy, proxy)
			active.segmentLimit.Store(int32(manager.data.Settings.Connections))
			if tracker := manager.transfers[job.ID]; tracker != nil {
				tracker.Parallel = min(manager.data.Settings.Connections, int(tracker.Parts))
			}
			if job.State == "downloading" && (scheduledStop || routeChanged) {
				job.State, job.Detail = "pausing", "Switching adapters…"
				if scheduledStop {
					job.Detail = "Waiting for the queue to run"
				}
				active.requeue = true
				active.cancel()
			}
		}
	}
	for len(manager.running) < manager.data.Settings.Simultaneous && len(manager.data.Queues) > 0 {
		var next *Job
		var routes []string
		for range manager.data.Queues {
			manager.cursor %= len(manager.data.Queues)
			queue := manager.data.Queues[manager.cursor]
			manager.cursor++
			if stopping[queue.ID] || queue.Concurrent > 0 && runningByQueue[queue.ID] >= queue.Concurrent {
				continue
			}
			for index := range manager.data.Jobs {
				candidate := &manager.data.Jobs[index]
				if candidate.Queue == queue.ID && candidate.State == "queued" && (queue.isRunning(now) || manager.manual[candidate.ID]) {
					next = candidate
					routes = manager.routesFor(*candidate, now)
					break
				}
			}
			if next != nil {
				break
			}
		}
		if next == nil {
			break
		}
		ctx, cancel := context.WithCancel(context.Background())
		active := &activeJob{cancel: cancel, routes: routes, proxy: manager.proxyForLocked(next.Queue), signature: routeSignature(manager.adapters, routes), started: now}
		active.fallback = manager.data.Settings.ProxyFallback
		active.proxyAfter = manager.data.Settings.ProxyAfter
		active.segmentLimit.Store(int32(manager.data.Settings.Connections))
		manager.running[next.ID] = active
		runningByQueue[next.Queue]++
		if next.Folder == "" || next.TempFolder == "" {
			previousFolder, previousTemp := next.Folder, next.TempFolder
			if next.Folder == "" {
				next.Folder = manager.jobDestinationLocked(*next)
			}
			if next.TempFolder == "" {
				part := manager.partialPath(*next)
				next.TempFolder = filepath.Dir(part)
				if manager.data.Settings.TempFolder != "" {
					if _, err := os.Stat(part); errors.Is(err, os.ErrNotExist) {
						next.TempFolder = manager.data.Settings.TempFolder
					}
				}
			}
			if err := manager.saveLocked(); err != nil {
				delete(manager.running, next.ID)
				cancel()
				next.Folder, next.TempFolder = previousFolder, previousTemp
				return
			}
		}
		next.State, next.Detail = "downloading", "Connecting…"
		job := *next
		manager.workers.Add(1)
		go manager.run(ctx, job, active)
	}
}

func (manager *Manager) run(ctx context.Context, job Job, active *activeJob) {
	defer manager.workers.Done()
	var output string
	var err error
	proxy, maxAttempts := active.proxy, 10
	allowFallback := active.proxyAfter > 0 && active.fallback.Mode != "" && !sameProxy(proxy, active.fallback)
	if allowFallback {
		maxAttempts = active.proxyAfter + 10
	}
	for attempt := 0; attempt < maxAttempts; attempt++ {
		output, err = manager.download(ctx, job, active, proxy)
		if err == nil || ctx.Err() != nil || !retryable(err) || attempt+1 == maxAttempts {
			break
		}
		switching := allowFallback && attempt+1 == active.proxyAfter
		manager.mu.Lock()
		if current := manager.jobLocked(job.ID); current != nil && current.State == "downloading" {
			current.Detail = fmt.Sprintf("Connection interrupted · retry %d of %d", attempt+1, maxAttempts-1)
			if switching {
				current.Detail = "Switching to fallback proxy…"
			}
		}
		manager.mu.Unlock()
		if switching {
			proxy = active.fallback
			continue
		}
		manager.refreshAdapters()
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(min(30, 1<<attempt)) * time.Second):
		}
		if ctx.Err() != nil {
			break
		}
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	interrupted := ctx.Err() != nil
	active.cancel()
	delete(manager.running, job.ID)
	current := manager.jobLocked(job.ID)
	if current == nil {
		return
	}
	if err == nil {
		delete(manager.manual, job.ID)
		delete(manager.transfers, job.ID)
		current.State, current.Detail, current.Path = "completed", "", output
		current.Name = filepath.Base(output)
		current.Total = current.Done
		manager.maybeNotifyLocked(current.Name)
	} else if interrupted && (current.State == "pausing" || manager.closing) {
		queue := manager.queueLocked(current.Queue)
		if active.requeue || (manager.closing && current.State == "downloading" && queue != nil && queue.Schedule != nil) {
			current.State, current.Detail = "queued", ""
		} else {
			current.State, current.Detail = "paused", ""
		}
	} else {
		delete(manager.manual, job.ID)
		current.State, current.Detail = "failed", downloadError(err)
	}
	if saveErr := manager.saveLocked(); saveErr == nil && err == nil && !manager.closing {
		manager.maybeShutdownLocked(current.Queue)
	}
	manager.scheduleLocked()
}

func (manager *Manager) progress(id string, done, total int64, name, detail, source string, tracker *transferTracker) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if tracker == nil {
		delete(manager.transfers, id)
	} else {
		manager.transfers[id] = tracker
	}
	if job := manager.jobLocked(id); job != nil {
		job.Done, job.Total = done, total
		job.Source = source
		if name != "" {
			job.Name = name
		}
		if job.State != "pausing" {
			job.Detail = detail
		}
	}
}

func (manager *Manager) increment(id, adapter string, offset int64, bytes int) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if job := manager.jobLocked(id); job != nil {
		job.Done += int64(bytes)
	}
	if tracker := manager.transfers[id]; tracker != nil {
		span := tracker.active[offset]
		span.Received += int64(bytes)
		tracker.active[offset] = span
	}
	manager.pending["job:"+id] += int64(bytes)
	manager.historyBytes += int64(bytes)
	if active := manager.running[id]; active != nil {
		active.bytes += int64(bytes)
	}
	if adapter != "" {
		manager.pending["net:"+adapter] += int64(bytes)
		for index := range manager.adapters {
			if manager.adapters[index].ID == adapter {
				manager.adapters[index].Traffic += int64(bytes)
				break
			}
		}
	}
}

func (manager *Manager) updateSegment(id string, start, end int64, phase string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	tracker := manager.transfers[id]
	if tracker == nil {
		return
	}
	switch phase {
	case "start":
		tracker.active[start] = Segment{Start: start, End: end}
	case "complete":
		delete(tracker.active, start)
		tracker.addComplete(Segment{Start: start, End: end, Received: end - start})
	case "retry":
		if span, exists := tracker.active[start]; exists {
			if job := manager.jobLocked(id); job != nil {
				job.Done -= span.Received
			}
			delete(tracker.active, start)
		}
	}
}

func (manager *Manager) stop() {
	manager.mu.Lock()
	manager.closing = true
	if manager.shutdownTimer != nil {
		manager.shutdownTimer.Stop()
	}
	close(manager.stopSchedule)
	for _, active := range manager.running {
		active.cancel()
	}
	for index := range manager.data.Queues {
		manager.data.Queues[index].Running = false
	}
	manager.mu.Unlock()
	manager.workers.Wait()
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.sampleHistoryLocked(time.Now())
	_ = manager.saveLocked()
}

func (manager *Manager) queueReadyForShutdownLocked(id string) bool {
	queue := manager.queueLocked(id)
	if queue == nil || !queue.ShutdownOnCompletion {
		return false
	}
	hasDownloads := false
	for _, job := range manager.data.Jobs {
		if job.Queue != id {
			continue
		}
		if job.State != "completed" {
			return false
		}
		hasDownloads = true
	}
	return hasDownloads
}

func (manager *Manager) maybeShutdownLocked(queueID string) {
	if manager.queueReadyForShutdownLocked(queueID) {
		requestShutdown(false)
		return
	}
	if manager.data.Settings.ShutdownAfter == 0 || len(manager.data.Jobs) == 0 {
		return
	}
	for _, job := range manager.data.Jobs {
		if job.State != "completed" {
			return
		}
	}
	if manager.shutdownTimer != nil {
		manager.shutdownTimer.Stop()
	}
	delay := time.Duration(max(0, manager.data.Settings.ShutdownAfter)) * time.Minute
	manager.shutdownTimer = time.AfterFunc(delay, func() {
		manager.mu.Lock()
		enabled := !manager.closing && manager.data.Settings.ShutdownAfter != 0
		manager.mu.Unlock()
		if enabled {
			requestShutdown(true)
		}
	})
}

func (manager *Manager) maybeNotifyLocked(name string) {
	interval := manager.data.Settings.NotifyMinutes
	if interval == 0 || (!manager.lastNotify.IsZero() && time.Since(manager.lastNotify) < time.Duration(interval)*time.Minute) {
		return
	}
	manager.lastNotify = time.Now()
	if manager.desktop != nil {
		manager.desktop.balloon("Download completed", name)
	}
}

func nameFromURL(address *url.URL) string {
	filename := filepath.Base(strings.ReplaceAll(address.EscapedPath(), "\\", "/"))
	if unescaped, err := url.PathUnescape(filename); err == nil {
		filename = unescaped
	}
	return cleanFilename(filename)
}

func cleanFilename(value string) string {
	value = strings.Map(func(char rune) rune {
		if unicode.IsControl(char) || strings.ContainsRune("<>:\"/\\|?*", char) || char >= '\u202a' && char <= '\u202e' || char >= '\u2066' && char <= '\u2069' {
			return '_'
		}
		return char
	}, value)
	value = strings.Trim(strings.TrimSpace(value), " .")
	fileRunes := []rune(value)
	if len(fileRunes) > 110 {
		extension := []rune(filepath.Ext(value))
		if len(extension) <= 18 {
			value = string(fileRunes[:110-len(extension)]) + string(extension)
		} else {
			value = string(fileRunes[:110])
		}
	}
	if value == "" || value == "_" {
		return "download"
	}
	base := strings.ToUpper(strings.TrimSpace(strings.Split(value, ".")[0]))
	if slices.Contains([]string{"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"}, base) ||
		(strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && strings.Contains("1 2 3 4 5 6 7 8 9 ¹ ² ³", strings.TrimPrefix(strings.TrimPrefix(base, "COM"), "LPT")) && len([]rune(base)) == 4 {
		return "_" + value
	}
	return value
}

func downloadError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return "The connection ended early. Select Resume to try again."
	}
	message := err.Error()
	if len(message) > 360 {
		message = message[:360] + "…"
	}
	return message
}
