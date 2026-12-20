package main

import "time"

type DayStats struct {
	Bytes   int64   `json:"bytes"`
	Seconds float64 `json:"seconds"`
}

func (manager *Manager) sampleHistoryLocked(now time.Time) {
	if manager.historyTick.IsZero() {
		manager.historyTick = now
	}
	elapsed := now.Sub(manager.historyTick).Seconds()
	if elapsed < 1 && !manager.closing {
		return
	}
	manager.historyTick = now
	if manager.historyBytes == 0 {
		return
	}
	date := now.Format("2006-01-02")
	stats := manager.data.History[date]
	stats.Bytes += manager.historyBytes
	stats.Seconds += max(.01, elapsed)
	manager.data.History[date] = stats
	manager.historyBytes = 0
	cutoff := now.AddDate(0, 0, -365).Format("2006-01-02")
	for key := range manager.data.History {
		if key < cutoff {
			delete(manager.data.History, key)
		}
	}
	if !manager.closing && now.Sub(manager.historySaved) >= 15*time.Second && manager.saveLocked() == nil {
		manager.historySaved = now
	}
}
