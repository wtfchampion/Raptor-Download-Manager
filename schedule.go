package main

import (
	"errors"
	"strconv"
	"time"
)

const systemRoute = "@windows"

type DailyWindow struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type RouteRule struct {
	DailyWindow
	Adapter string `json:"adapter"`
}

type QueueOptions struct {
	Folder               string       `json:"folder"`
	Concurrent           int          `json:"concurrent"`
	Schedule             *DailyWindow `json:"schedule,omitempty"`
	Proxy                string       `json:"proxy,omitempty"`
	ShutdownOnCompletion bool         `json:"shutdownOnCompletion,omitempty"`
}

type QueueStatus struct {
	Running bool `json:"running"`
	Active  int  `json:"active"`
	Waiting bool `json:"waiting"`
}

func minuteOfDay(value string) (int, bool) {
	if len(value) != 5 || value[2] != ':' {
		return 0, false
	}
	for _, offset := range []int{0, 1, 3, 4} {
		if value[offset] < '0' || value[offset] > '9' {
			return 0, false
		}
	}
	hour, _ := strconv.Atoi(value[:2])
	minute, _ := strconv.Atoi(value[3:])
	return hour*60 + minute, hour < 24 && minute < 60
}

func (window DailyWindow) bounds() (int, int, bool) {
	start, startOK := minuteOfDay(window.Start)
	end, endOK := minuteOfDay(window.End)
	return start, end, startOK && endOK && start != end
}

func inside(start, end, minute int) bool {
	if start < end {
		return start <= minute && minute < end
	}
	return start <= minute || minute < end
}

func (window DailyWindow) includes(now time.Time) bool {
	start, end, valid := window.bounds()
	return valid && inside(start, end, now.Hour()*60+now.Minute())
}

func (queue Queue) isRunning(now time.Time) bool {
	return queue.Running || queue.inScheduledWindow(now)
}

func (queue Queue) inScheduledWindow(now time.Time) bool {
	return queue.Schedule != nil && !queue.SchedulePaused && queue.Schedule.includes(now)
}

func validateRouteRules(rules []RouteRule) error {
	if len(rules) > 24 {
		return errors.New("Add at most 24 daily adapter rules")
	}
	var occupied [24 * 60]bool
	for _, rule := range rules {
		start, end, valid := rule.bounds()
		if !valid {
			return errors.New("Each adapter rule needs different start and end times")
		}
		if rule.Adapter == "" || len(rule.Adapter) > 512 {
			return errors.New("Choose an adapter for each rule")
		}
		for minute := start; minute != end; minute = (minute + 1) % len(occupied) {
			if occupied[minute] {
				return errors.New("Daily adapter rules cannot overlap")
			}
			occupied[minute] = true
		}
	}
	return nil
}

func routeChoice(adapter string) []string {
	if adapter == systemRoute {
		return nil
	}
	return []string{adapter}
}

func (manager *Manager) routesFor(job Job, now time.Time) []string {
	preference := job.Adapter
	if preference == "" {
		for _, rule := range manager.data.Settings.RouteRules {
			if rule.includes(now) {
				preference = rule.Adapter
				break
			}
		}
	}
	selected := manager.data.Settings.Adapters
	if preference != "" {
		selected = routeChoice(preference)
	}
	var available []string
	for _, adapter := range manager.adapters {
		if adapterSelected(manager.adapters, adapter, selected) {
			available = append(available, adapter.ID)
		}
	}
	return available
}

func (manager *Manager) watchSchedule() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-manager.stopSchedule:
			return
		case now := <-ticker.C:
			manager.mu.Lock()
			manager.dispatchLocked(now.Local())
			manager.mu.Unlock()
		}
	}
}
