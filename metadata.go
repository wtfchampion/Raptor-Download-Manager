package main

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type LinkPreview struct {
	URL  string `json:"url"`
	Site string `json:"site"`
}

func previewLinks(input string) ([]LinkPreview, error) {
	if len(input) > 4_000_000 {
		return nil, errors.New("The link list is too large (4 MB maximum)")
	}
	links := linkPattern.FindAllString(input, 5001)
	if len(links) > 5000 {
		return nil, errors.New("Add at most 5,000 links at a time")
	}
	result := make([]LinkPreview, 0, len(links))
	seen := make(map[string]bool, len(links))
	for _, raw := range links {
		raw = strings.TrimRight(raw, ">,\"")
		if len(raw) > 16384 {
			continue
		}
		address, err := url.Parse(raw)
		if err != nil || address.Hostname() == "" || address.User != nil ||
			(address.Scheme != "http" && address.Scheme != "https") {
			continue
		}
		address.Fragment, address.RawFragment = "", ""
		raw = address.String()
		if seen[raw] {
			continue
		}
		seen[raw] = true
		result = append(result, LinkPreview{URL: raw, Site: cleanFilename(strings.ToLower(address.Hostname()))})
	}
	if len(result) == 0 {
		return nil, errors.New("Paste at least one valid HTTP or HTTPS link")
	}
	return result, nil
}

func (manager *Manager) probeAdded(jobs []Job) {
	var workers sync.WaitGroup
	for worker := 0; worker < min(cap(manager.metadata), len(jobs)); worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := worker; index < len(jobs); index += min(cap(manager.metadata), len(jobs)) {
				select {
				case manager.metadata <- struct{}{}:
				case <-manager.stopSchedule:
					return
				}
				manager.probeJob(jobs[index])
				<-manager.metadata
			}
		}()
	}
	workers.Wait()
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if !manager.closing {
		_ = manager.saveLocked()
	}
}

func (manager *Manager) probeJob(job Job) {
	manager.mu.Lock()
	current := manager.jobLocked(job.ID)
	if manager.closing || current == nil || current.Total >= 0 || manager.running[job.ID] != nil {
		manager.mu.Unlock()
		return
	}
	routes := manager.routesFor(*current, time.Now())
	policy := manager.proxyForLocked(current.Queue)
	manager.mu.Unlock()
	clients, err := routedClients(routes, policy)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	for _, route := range clients {
		defer route.client.CloseIdleConnections()
	}
	for _, route := range clients {
		for _, method := range []string{http.MethodHead, http.MethodGet} {
			req, err := http.NewRequestWithContext(ctx, method, job.URL, nil)
			if err != nil {
				return
			}
			req.Header.Set("User-Agent", "RaptorDownloadManager/"+version+" (Windows)")
			req.Header.Set("Accept-Encoding", "identity")
			if method == http.MethodGet {
				req.Header.Set("Range", "bytes=0-0")
			}
			reply, err := route.client.Do(req)
			if err != nil {
				continue
			}
			reply.Body.Close()
			if !identityResponse(reply) {
				continue
			}
			total := int64(-1)
			switch reply.StatusCode {
			case http.StatusOK:
				total = reply.ContentLength
			case http.StatusPartialContent:
				if start, end, size, ok := contentRange(reply.Header.Get("Content-Range")); ok && start == 0 && end == 0 {
					total = size
				}
			}
			if total < 0 {
				continue
			}
			name := nameFromURL(reply.Request.URL)
			if _, attrs, err := mime.ParseMediaType(reply.Header.Get("Content-Disposition")); err == nil && attrs["filename"] != "" {
				name = cleanFilename(attrs["filename"])
			}
			manager.mu.Lock()
			if current := manager.jobLocked(job.ID); !manager.closing && current != nil && current.Total < 0 && current.Queue == job.Queue && current.Adapter == job.Adapter && manager.running[job.ID] == nil {
				current.Total, current.Name, current.Source = total, name, reply.Request.URL.String()
			}
			manager.mu.Unlock()
			return
		}
	}
}
