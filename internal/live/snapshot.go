package live

import (
	"strings"
	"time"
)

type Snapshot struct {
	Streams      []Stream
	StreamsByTag map[string][]int
	ObservedAt   time.Time
}

func NewSnapshot(streams []Stream, observedAt time.Time) *Snapshot {
	ordered := OrderAndDeduplicate(streams)
	byTag := make(map[string][]int)
	for i, s := range ordered {
		for _, tag := range s.Tags {
			key := NormalizeSearch(tag)
			byTag[key] = append(byTag[key], i)
		}
	}
	return &Snapshot{
		Streams:      ordered,
		StreamsByTag: byTag,
		ObservedAt:   observedAt,
	}
}

func (s *Snapshot) Search(platform *Platform, tag, query string) []Stream {
	if s == nil {
		return nil
	}
	var normalizedQuery string
	if strings.TrimSpace(query) != "" {
		normalizedQuery = NormalizeSearch(query)
	}

	var indices []int
	if strings.TrimSpace(tag) != "" {
		key := NormalizeSearch(tag)
		idxList, ok := s.StreamsByTag[key]
		if !ok {
			return nil
		}
		indices = idxList
	}

	var out []Stream
	if indices != nil {
		for _, idx := range indices {
			st := s.Streams[idx]
			if platform != nil && st.Platform != *platform {
				continue
			}
			if normalizedQuery != "" && !st.MatchesQuery(normalizedQuery) {
				continue
			}
			out = append(out, st)
		}
		return out
	}

	for _, st := range s.Streams {
		if platform != nil && st.Platform != *platform {
			continue
		}
		if normalizedQuery != "" && !st.MatchesQuery(normalizedQuery) {
			continue
		}
		out = append(out, st)
	}
	return out
}
