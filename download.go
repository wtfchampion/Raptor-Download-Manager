package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const megabyte = 1024 * 1024

type connection struct {
	client *http.Client
	id     string
}

type resumeState struct {
	Key       string          `json:"key"`
	Validator string          `json:"validator"`
	Size      int64           `json:"size"`
	Chunk     int64           `json:"chunk"`
	Complete  map[int64]bool  `json:"complete"`
	Partial   map[int64]int64 `json:"partial,omitempty"`
}

func (manager *Manager) partialPath(job Job) string {
	folder := job.TempFolder
	if folder == "" {
		folder = filepath.Join(filepath.Dir(manager.path), "temp")
	}
	legacy := filepath.Join(folder, ".mdn-"+job.ID+".part")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return filepath.Join(folder, ".raptor-"+job.ID+".part")
}

func (manager *Manager) migratePartial(job Job, target string) error {
	if job.Folder == "" {
		return nil
	}
	legacy := filepath.Join(job.Folder, ".mdn-"+job.ID+".part")
	if _, err := os.Stat(legacy); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	if _, err := os.Stat(legacy + ".json"); err == nil {
		if err := renameNew(legacy+".json", target+".json"); err != nil {
			return err
		}
	}
	if err := renameNew(legacy, target); err != nil {
		_ = renameNew(target+".json", legacy+".json")
		return err
	}
	return nil
}

func (manager *Manager) download(ctx context.Context, job Job, active *activeJob, proxy ProxySettings) (string, error) {
	if err := os.MkdirAll(job.Folder, 0755); err != nil {
		return "", err
	}
	previous := manager.partialPath(job)
	if err := os.MkdirAll(filepath.Dir(previous), 0700); err != nil {
		return "", err
	}
	if err := manager.migratePartial(job, previous); err != nil {
		return "", err
	}
	routes, err := routedClients(active.routes, proxy)
	if err != nil {
		return "", err
	}
	defer func() {
		for _, route := range routes {
			route.client.CloseIdleConnections()
		}
	}()
	manifest := previous + ".json"
	var probe *http.Response
	var routeIndex int
	for index, route := range routes {
		probe, err = request(ctx, route, job.URL, "bytes=0-0", "")
		if err == nil && (probe.StatusCode == 200 || probe.StatusCode == 206 || probe.StatusCode == 416) {
			routeIndex = index
			break
		}
		if err == nil {
			err = responseError(probe)
			probe.Body.Close()
			probe = nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	if probe == nil {
		return "", err
	}
	if unexpectedHTML(probe, job.Name) {
		probe.Body.Close()
		return "", errors.New("The server returned an HTML error page instead of the requested file")
	}

	filename := job.Name
	if _, attrs, parseErr := mime.ParseMediaType(probe.Header.Get("Content-Disposition")); parseErr == nil && attrs["filename"] != "" {
		filename = cleanFilename(attrs["filename"])
	} else if probe.Request != nil {
		filename = nameFromURL(probe.Request.URL)
	}
	var parallel bool
	var reason string
	var state resumeState
	if probe.StatusCode == http.StatusPartialContent {
		start, end, total, ok := contentRange(probe.Header.Get("Content-Range"))
		if ok && start == 0 && end == 0 && identityResponse(probe) {
			state.Key, state.Validator, state.Size = representation(probe)
			state.Size = total
			parallel = state.Key != "" && total > 0
		}
		if !parallel {
			reason = "Single connection · no safe resume validator"
		}
	} else {
		reason = "Single connection · server does not support ranges"
	}
	if !parallel {
		if probe.StatusCode != http.StatusOK || !identityResponse(probe) {
			probe.Body.Close()
			probe = nil
			for offset := range routes {
				index := (routeIndex + offset) % len(routes)
				probe, err = request(ctx, routes[index], job.URL, "", "")
				if err == nil && probe.StatusCode == http.StatusOK && identityResponse(probe) {
					routeIndex = index
					break
				}
				if err == nil {
					if probe.StatusCode == http.StatusOK {
						err = errors.New("The server sent an unsupported content encoding")
					} else {
						err = responseError(probe)
					}
					probe.Body.Close()
					probe = nil
				}
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
			}
			if probe == nil {
				return "", err
			}
		}
		if probe != nil && unexpectedHTML(probe, job.Name) {
			probe.Body.Close()
			return "", errors.New("The server returned an HTML error page instead of the requested file")
		}
		defer probe.Body.Close()
		if disposition := probe.Header.Get("Content-Disposition"); disposition != "" {
			if _, attrs, parseErr := mime.ParseMediaType(disposition); parseErr == nil && attrs["filename"] != "" {
				filename = cleanFilename(attrs["filename"])
			}
		}
		_ = os.Remove(manifest)
		manager.progress(job.ID, 0, probe.ContentLength, filename, reason, probe.Request.URL.String(), nil)
		if err := manager.stream(ctx, probe.Body, previous, job.ID, routes[routeIndex].id, probe.ContentLength); err != nil {
			return "", err
		}
	} else {
		source := probe.Request.URL.String()
		probe.Body.Close()
		targetParts := int64(max(1, active.segmentLimit.Load())) * 2
		state.Chunk = max(int64(256*1024), min(int64(8*megabyte), (state.Size-1)/targetParts+1))
		state.Complete = make(map[int64]bool)
		var saved resumeState
		if readJSON(manifest, &saved) == nil && saved.Key == state.Key && saved.Validator == state.Validator && saved.Size == state.Size && saved.Chunk >= 64*1024 && saved.Chunk <= 8*megabyte && saved.Complete != nil {
			if info, statErr := os.Stat(previous); statErr == nil && info.Size() == state.Size {
				state = saved
			}
		}
		if err := manager.segmented(ctx, job, routes, previous, manifest, filename, source, active, state); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	output, err := publishFile(previous, job.Folder, filename)
	if err != nil {
		return "", err
	}
	_ = os.Remove(manifest)
	return output, nil
}

func publishFile(part, folder, filename string) (string, error) {
	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filename, ext)
	for index := 0; index < 10000; index++ {
		name := filename
		if index > 0 {
			name = fmt.Sprintf("%s (%d)%s", base, index, ext)
		}
		path := filepath.Join(folder, name)
		if err := renameNew(part, path); err == nil {
			return path, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("Too many files with this name")
}

func unexpectedHTML(response *http.Response, filename string) bool {
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if contentType != "text/html" && contentType != "application/xhtml+xml" {
		return false
	}
	extension := strings.ToLower(filepath.Ext(filename))
	return extension != ".html" && extension != ".htm" && extension != ".xhtml"
}

func (manager *Manager) stream(ctx context.Context, body io.Reader, path, id, adapter string, expected int64) (err error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()
	buffer := make([]byte, 32*1024)
	var offset int64
	for {
		count, readErr := body.Read(buffer)
		if count > 0 {
			if err := manager.limit.wait(ctx, count); err != nil {
				return err
			}
			if err := writeAt(file, buffer[:count], offset); err != nil {
				return err
			}
			offset += int64(count)
			manager.increment(id, adapter, 0, count)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if expected >= 0 && offset != expected {
		return io.ErrUnexpectedEOF
	}
	return file.Sync()
}

func (manager *Manager) segmented(ctx context.Context, job Job, routes []connection, path, manifest, filename, source string, active *activeJob, state resumeState) (err error) {
	if len(state.Complete) == 0 && len(state.Partial) == 0 {
		if err := os.Remove(manifest); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()
	if err := file.Truncate(state.Size); err != nil {
		return err
	}
	count := (state.Size-1)/state.Chunk + 1
	if state.Partial == nil {
		state.Partial = make(map[int64]int64)
	}
	partial := make(map[int64]int64, len(state.Partial))
	tracker := &transferTracker{Transfer: Transfer{Parts: count, Chunk: state.Chunk}, active: make(map[int64]Segment)}
	var done int64
	existing := make(map[int64]bool, len(state.Complete))
	for index, present := range state.Complete {
		if err := ctx.Err(); err != nil {
			return err
		}
		if present && index >= 0 && index < count {
			existing[index] = true
			begin := index * state.Chunk
			length := min(state.Chunk, state.Size-begin)
			done += length
			tracker.addComplete(Segment{Start: begin, End: begin + length})
		}
	}
	for index, received := range state.Partial {
		if index >= 0 && index < count && !existing[index] && received > 0 && received < min(state.Chunk, state.Size-index*state.Chunk) {
			partial[index] = received
			done += received
			begin := index * state.Chunk
			tracker.addComplete(Segment{Start: begin, End: begin + received})
		} else {
			delete(state.Partial, index)
		}
	}
	tracker.Parallel = int(min(count-int64(len(existing)), int64(active.segmentLimit.Load())))
	detail := fmt.Sprintf("Segmented download · up to %d parallel", tracker.Parallel)
	if len(routes) > 1 {
		detail = fmt.Sprintf("Up to %d parallel · %d adapters", tracker.Parallel, len(routes))
	}
	manager.progress(job.ID, done, state.Size, filename, detail, source, tracker)
	if tracker.Parallel == 0 {
		return file.Sync()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var cursor atomic.Int64
	var workers sync.WaitGroup
	var lock sync.Mutex
	var firstErr error
	changes := 0
	lastCheckpoint := time.Now()
	checkpoint := func() error {
		if err := file.Sync(); err != nil {
			return err
		}
		if err := writeJSON(manifest, &state); err != nil {
			return err
		}
		changes = 0
		lastCheckpoint = time.Now()
		return nil
	}
	for start := 0; start < int(min(32, count-int64(len(existing)))); start++ {
		workers.Add(1)
		go func(start int) {
			defer workers.Done()
			primary := routes[start%len(routes)].dedicated()
			defer primary.client.CloseIdleConnections()
			buffer := make([]byte, 32*1024)
			for ctx.Err() == nil {
				if cursor.Load() >= count {
					return
				}
				if start >= int(active.segmentLimit.Load()) {
					select {
					case <-ctx.Done():
						return
					case <-time.After(100 * time.Millisecond):
						continue
					}
				}
				index := cursor.Add(1) - 1
				if index >= count {
					return
				}
				if existing[index] {
					continue
				}
				begin := index * state.Chunk
				end := begin + min(state.Chunk, state.Size-begin)
				offset := begin + partial[index]
				var chunkErr error
				for retry := 0; retry < max(5, len(routes)); retry++ {
					if ctx.Err() != nil {
						return
					}
					route := routes[(start+retry)%len(routes)]
					if route.id == primary.id {
						route = primary
					}
					manager.updateSegment(job.ID, offset, end, "start")
					written, fetchErr := manager.fetchRange(ctx, job, route, file, buffer, state, offset, end-1, func(received int64) error {
						if offset+received >= end {
							return nil
						}
						lock.Lock()
						defer lock.Unlock()
						state.Partial[index] = offset + received - begin
						changes++
						if time.Since(lastCheckpoint) >= time.Second {
							return checkpoint()
						}
						return nil
					})
					chunkErr = fetchErr
					if chunkErr == nil {
						manager.updateSegment(job.ID, offset, end, "complete")
						break
					}
					if written > 0 && offset+written < end {
						manager.updateSegment(job.ID, offset, offset+written, "complete")
						offset += written
						lock.Lock()
						state.Partial[index] = offset - begin
						changes++
						if time.Since(lastCheckpoint) >= time.Second {
							if err := checkpoint(); err != nil && firstErr == nil {
								firstErr = err
								cancel()
							}
						}
						lock.Unlock()
					} else {
						manager.updateSegment(job.ID, offset, end, "retry")
					}
					if !retryable(chunkErr) {
						break
					}
					if retry+1 < max(5, len(routes)) {
						select {
						case <-ctx.Done():
							return
						case <-time.After(time.Duration(retry+1) * 250 * time.Millisecond):
						}
					}
				}
				lock.Lock()
				if chunkErr == nil {
					state.Complete[index] = true
					delete(state.Partial, index)
					changes++
					if time.Since(lastCheckpoint) >= time.Second {
						chunkErr = checkpoint()
					}
				}
				if chunkErr != nil && firstErr == nil {
					firstErr = chunkErr
					cancel()
				}
				lock.Unlock()
				if chunkErr != nil {
					return
				}
			}
		}(start)
	}
	workers.Wait()
	if changes != 0 {
		if checkpointErr := checkpoint(); checkpointErr != nil && firstErr == nil {
			firstErr = checkpointErr
		}
	}
	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return file.Sync()
}

func (route connection) dedicated() connection {
	client := *route.client
	client.Transport = route.client.Transport.(*http.Transport).Clone()
	route.client = &client
	return route
}

func (manager *Manager) fetchRange(ctx context.Context, job Job, route connection, file *os.File, buffer []byte, state resumeState, begin, end int64, record func(int64) error) (int64, error) {
	value := fmt.Sprintf("bytes=%d-%d", begin, end)
	reply, err := request(ctx, route, job.URL, value, state.Validator)
	if err != nil {
		return 0, err
	}
	defer reply.Body.Close()
	if reply.StatusCode == http.StatusOK || reply.StatusCode == http.StatusPreconditionFailed || reply.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return 0, errors.New("File changed or the server rejected range requests. Resume to check the file again.")
	}
	if reply.StatusCode != http.StatusPartialContent {
		return 0, responseError(reply)
	}
	gotStart, gotEnd, gotTotal, ok := contentRange(reply.Header.Get("Content-Range"))
	length := end - begin + 1
	if !ok || begin != gotStart || end != gotEnd || state.Size != gotTotal || !identityResponse(reply) ||
		(reply.ContentLength >= 0 && reply.ContentLength != length) {
		return 0, errors.New("The server returned an invalid byte range")
	}
	if value := reply.Header.Get(state.Key); value != "" && value != state.Validator {
		return 0, errors.New("The download source changed between connections")
	}
	var written int64
	for written < length {
		piece := buffer[:min(int64(len(buffer)), length-written)]
		count, readErr := reply.Body.Read(piece)
		if count > 0 {
			if err := manager.limit.wait(ctx, count); err != nil {
				return written, err
			}
			if err := writeAt(file, piece[:count], begin+written); err != nil {
				return written, err
			}
			written += int64(count)
			manager.increment(job.ID, route.id, begin, count)
			if err := record(written); err != nil {
				return written, err
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				if written == length {
					return written, nil
				}
				return written, io.ErrUnexpectedEOF
			}
			return written, readErr
		}
	}
	var extra [1]byte
	count, err := io.ReadFull(reply.Body, extra[:])
	if count != 0 || err != io.EOF {
		if err != nil && count == 0 {
			return written, err
		}
		return written, errors.New("The server returned too many bytes for the requested range")
	}
	return written, nil
}

func contentRange(raw string) (start, end, size int64, ok bool) {
	if !strings.HasPrefix(raw, "bytes ") {
		return
	}
	span, sizeText, slash := strings.Cut(strings.TrimPrefix(raw, "bytes "), "/")
	startText, endText, dash := strings.Cut(span, "-")
	if !slash || !dash {
		return
	}
	start, first := strconv.ParseInt(startText, 10, 64)
	end, second := strconv.ParseInt(endText, 10, 64)
	size, third := strconv.ParseInt(sizeText, 10, 64)
	return start, end, size, first == nil && second == nil && third == nil && start >= 0 && end >= start && size > end
}

func representation(reply *http.Response) (string, string, int64) {
	tag := strings.TrimSpace(reply.Header.Get("ETag"))
	if len(tag) >= 2 && strings.HasPrefix(tag, "\"") && strings.HasSuffix(tag, "\"") {
		return "ETag", tag, 0
	}
	modified := reply.Header.Get("Last-Modified")
	last, first := http.ParseTime(modified)
	date, second := http.ParseTime(reply.Header.Get("Date"))
	if first == nil && second == nil && date.Sub(last) >= time.Minute {
		return "Last-Modified", modified, 0
	}
	return "", "", 0
}

func identityResponse(reply *http.Response) bool {
	encoding := reply.Header.Get("Content-Encoding")
	return encoding == "" || strings.EqualFold(encoding, "identity")
}

func responseError(response *http.Response) error {
	return httpDownloadError{response.StatusCode, response.Status}
}

type httpDownloadError struct {
	code   int
	status string
}

func (err httpDownloadError) Error() string { return "Server returned HTTP " + err.status }

func retryable(err error) bool {
	var response httpDownloadError
	if errors.As(err, &response) {
		return response.code == 408 || response.code == 429 || response.code >= 500
	}
	var network net.Error
	var urlError *url.Error
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) || errors.As(err, &network) || errors.As(err, &urlError)
}

type timedBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (body *timedBody) Read(buffer []byte) (int, error) {
	timer := time.AfterFunc(35*time.Second, body.cancel)
	defer timer.Stop()
	return body.ReadCloser.Read(buffer)
}

func (body *timedBody) Close() error { body.cancel(); return body.ReadCloser.Close() }

func request(ctx context.Context, route connection, url, byteRange, validator string) (*http.Response, error) {
	child, cancel := context.WithCancel(ctx)
	request, err := http.NewRequestWithContext(child, http.MethodGet, url, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	request.Header.Set("User-Agent", "RaptorDownloadManager/"+version+" (Windows)")
	request.Header.Set("Accept-Encoding", "identity")
	if byteRange != "" {
		request.Header.Set("Range", byteRange)
	}
	if validator != "" {
		request.Header.Set("If-Range", validator)
	}
	response, err := route.client.Do(request)
	if err != nil {
		cancel()
		return nil, err
	}
	response.Body = &timedBody{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}
