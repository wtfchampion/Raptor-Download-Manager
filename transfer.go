package main

import (
	"cmp"
	"slices"
)

type Segment struct {
	Start    int64 `json:"start"`
	End      int64 `json:"end"`
	Received int64 `json:"received"`
}

type Transfer struct {
	Chunk    int64     `json:"chunk"`
	Parts    int64     `json:"parts"`
	Parallel int       `json:"parallel"`
	Complete []Segment `json:"complete"`
	Active   []Segment `json:"active"`
}

type transferTracker struct {
	Transfer
	active map[int64]Segment
}

func (tracker *transferTracker) snapshot() Transfer {
	result := tracker.Transfer
	result.Complete = slices.Clone(tracker.Complete)
	result.Active = make([]Segment, 0, len(tracker.active))
	for _, segment := range tracker.active {
		result.Active = append(result.Active, segment)
	}
	slices.SortFunc(result.Active, func(first, second Segment) int { return cmp.Compare(first.Start, second.Start) })
	return result
}

func (tracker *transferTracker) addComplete(segment Segment) {
	offset, _ := slices.BinarySearchFunc(tracker.Complete, segment.Start, func(entry Segment, start int64) int {
		return cmp.Compare(entry.Start, start)
	})
	after := offset
	if offset > 0 && tracker.Complete[offset-1].End >= segment.Start {
		offset--
		segment.Start = tracker.Complete[offset].Start
		segment.End = max(segment.End, tracker.Complete[offset].End)
	}
	for after < len(tracker.Complete) && tracker.Complete[after].Start <= segment.End {
		segment.End = max(segment.End, tracker.Complete[after].End)
		after++
	}
	segment.Received = segment.End - segment.Start
	tracker.Complete = slices.Replace(tracker.Complete, offset, after, segment)
}
