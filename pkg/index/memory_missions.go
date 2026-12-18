package index

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/divergedev/converge/pkg/auth"
)

func (s *MemoryStore) redactOneMissionLocked(missionID string, now time.Time) int64 {
	var rows int64
	if m, ok := s.missions[missionID]; ok {
		m.Title = "[redacted]"
		m.WaitingOn = ""
		m.ContentRedacted = true
		m.UpdatedAt = now
		s.missions[missionID] = m
		rows++
	}
	for id, src := range s.missionSources[missionID] {
		src.CanonicalURI = "[redacted]"
		src.Title = "[redacted]"
		src.SanitizedSummary = "[redacted]"
		s.missionSources[missionID][id] = src
		rows++
	}
	for ver, sp := range s.missionSpecs[missionID] {
		sp.SpecJSON = []byte("{}")
		s.missionSpecs[missionID][ver] = sp
		rows++
	}
	msgs := s.missionMsgs[missionID]
	for i := range msgs {
		msgs[i].BodyMarkdown = "[redacted]"
		msgs[i].StructuredCardJSON = nil
		rows++
	}
	s.missionMsgs[missionID] = msgs
	for id, th := range s.reviewThreads[missionID] {
		th.AnchorRef = "[redacted]"
		th.Body = "[redacted]"
		s.reviewThreads[missionID][id] = th
		rows++
	}
	return rows
}

// UpsertMission inserts or updates a mission header record in memory.
func (s *MemoryStore) UpsertMission(_ context.Context, rec MissionRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec = normalizeMissionRecord(rec, s.now())
	if existing, ok := s.missions[rec.MissionID]; ok {
		if rec.CreatedAt.IsZero() || (!existing.CreatedAt.IsZero() && existing.CreatedAt.Before(rec.CreatedAt)) {
			rec.CreatedAt = existing.CreatedAt
		}
		if rec.ContentExpiresAt == nil && existing.ContentExpiresAt != nil {
			t := *existing.ContentExpiresAt
			rec.ContentExpiresAt = &t
		}
		if existing.ContentRedacted {
			rec.ContentRedacted = true
			rec.Title = "[redacted]"
			rec.WaitingOn = ""
		}
	}
	rec.TargetRepos = slices.Clone(rec.TargetRepos)
	s.missions[rec.MissionID] = rec
	return nil
}

// GetMission returns a mission record if visible under scope, else ErrNotFound.
func (s *MemoryStore) GetMission(_ context.Context, scope auth.ReadScope, missionID string) (MissionRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.missions[strings.TrimSpace(missionID)]
	if !ok || !ScopeAllowsMission(scope, rec) {
		return MissionRecord{}, ErrNotFound
	}
	rec.TargetRepos = slices.Clone(rec.TargetRepos)
	return rec, nil
}

// ListMissions lists scoped missions matching filter ordered by UpdatedAt DESC.
func (s *MemoryStore) ListMissions(_ context.Context, scope auth.ReadScope, filter ListMissionsFilter) (ListMissionsPage, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var matched []MissionRecord
	for _, rec := range s.missions {
		if !ScopeAllowsMission(scope, rec) || !matchesMissionFilter(rec, filter) {
			continue
		}
		rec.TargetRepos = slices.Clone(rec.TargetRepos)
		matched = append(matched, rec)
	}
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].UpdatedAt.Equal(matched[j].UpdatedAt) {
			return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
		}
		return matched[i].MissionID > matched[j].MissionID
	})
	total := len(matched)
	offset := parsePageOffset(filter.PageToken)
	limit := effectivePageSize(filter.PageSize)
	if offset >= total {
		return ListMissionsPage{Missions: nil, TotalCount: total}, nil
	}
	end := min(offset+limit, total)
	var next string
	if end < total {
		next = fmt.Sprintf("%d", end)
	}
	return ListMissionsPage{
		Missions:      matched[offset:end],
		NextPageToken: next,
		TotalCount:    total,
	}, nil
}

func matchesMissionFilter(rec MissionRecord, filter ListMissionsFilter) bool {
	if len(filter.States) > 0 {
		ok := false
		for _, st := range filter.States {
			if strings.EqualFold(rec.State, strings.TrimSpace(st)) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if strings.TrimSpace(filter.Team) != "" && !strings.EqualFold(rec.Team, strings.TrimSpace(filter.Team)) {
		return false
	}
	if strings.TrimSpace(filter.TenantID) != "" && !strings.EqualFold(rec.TenantID, strings.TrimSpace(filter.TenantID)) {
		return false
	}
	if strings.TrimSpace(filter.DataRegion) != "" && !strings.EqualFold(rec.DataRegion, strings.TrimSpace(filter.DataRegion)) {
		return false
	}
	if strings.TrimSpace(filter.Lane) != "" && rec.Lane != strings.TrimSpace(filter.Lane) {
		return false
	}
	return true
}

// UpsertMissionSource stores or updates an attached source snapshot for a mission.
func (s *MemoryStore) UpsertMissionSource(_ context.Context, src MissionSourceRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	src.MissionID = strings.TrimSpace(src.MissionID)
	m, ok := s.missions[src.MissionID]
	if !ok {
		return ErrNotFound
	}
	if m.ContentRedacted {
		return ErrContentRedacted
	}
	for otherID, byID := range s.missionSources {
		if otherID != src.MissionID {
			if _, exists := byID[src.ID]; exists {
				return ErrConflict
			}
		}
	}
	if src.FetchedAt.IsZero() {
		src.FetchedAt = s.now()
	}
	if s.missionSources[src.MissionID] == nil {
		s.missionSources[src.MissionID] = make(map[string]MissionSourceRecord)
	}
	s.missionSources[src.MissionID][src.ID] = src
	return nil
}

// ListMissionSources returns attached sources if mission is readable under scope.
func (s *MemoryStore) ListMissionSources(_ context.Context, scope auth.ReadScope, missionID string) ([]MissionSourceRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.missions[strings.TrimSpace(missionID)]
	if !ok || !ScopeAllowsMission(scope, m) {
		return nil, ErrNotFound
	}
	out := make([]MissionSourceRecord, 0, len(s.missionSources[m.MissionID]))
	for _, src := range s.missionSources[m.MissionID] {
		out = append(out, src)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].FetchedAt.Equal(out[j].FetchedAt) {
			return out[i].FetchedAt.Before(out[j].FetchedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// SaveSpecVersion records an immutable/updatable spec version snapshot for a mission.
func (s *MemoryStore) SaveSpecVersion(_ context.Context, spec MissionSpecVersionRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec.MissionID = strings.TrimSpace(spec.MissionID)
	m, ok := s.missions[spec.MissionID]
	if !ok {
		return ErrNotFound
	}
	if m.ContentRedacted {
		return ErrContentRedacted
	}
	if len(spec.SpecJSON) == 0 {
		spec.SpecJSON = []byte("{}")
	}
	spec.SpecJSON = slices.Clone(spec.SpecJSON)
	if s.missionSpecs[spec.MissionID] == nil {
		s.missionSpecs[spec.MissionID] = make(map[int32]MissionSpecVersionRecord)
	}
	s.missionSpecs[spec.MissionID][spec.Version] = spec
	return nil
}

// ListSpecVersions lists spec versions for a scoped mission ordered by Version ASC.
func (s *MemoryStore) ListSpecVersions(_ context.Context, scope auth.ReadScope, missionID string) ([]MissionSpecVersionRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.missions[strings.TrimSpace(missionID)]
	if !ok || !ScopeAllowsMission(scope, m) {
		return nil, ErrNotFound
	}
	out := make([]MissionSpecVersionRecord, 0, len(s.missionSpecs[m.MissionID]))
	for _, sp := range s.missionSpecs[m.MissionID] {
		sp.SpecJSON = slices.Clone(sp.SpecJSON)
		out = append(out, sp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// AppendMissionMessage appends a monotonically sequenced message to the mission timeline.
func (s *MemoryStore) AppendMissionMessage(_ context.Context, msg MissionMessageRecord) (MissionMessageRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	msg.MissionID = strings.TrimSpace(msg.MissionID)
	m, ok := s.missions[msg.MissionID]
	if !ok {
		return MissionMessageRecord{}, ErrNotFound
	}
	if m.ContentRedacted {
		return MissionMessageRecord{}, ErrContentRedacted
	}
	existing := s.missionMsgs[msg.MissionID]
	var nextSeq int64 = 1
	if n := len(existing); n > 0 {
		nextSeq = existing[n-1].Seq + 1
	}
	msg.Seq = nextSeq
	if strings.TrimSpace(msg.ID) == "" {
		msg.ID = fmt.Sprintf("%s-msg-%d", msg.MissionID, nextSeq)
	}
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = s.now()
	}
	msg.StructuredCardJSON = slices.Clone(msg.StructuredCardJSON)
	s.missionMsgs[msg.MissionID] = append(existing, msg)
	return msg, nil
}

// ListMissionMessages returns mission timeline messages with seq > afterSeq if visible under scope.
func (s *MemoryStore) ListMissionMessages(_ context.Context, scope auth.ReadScope, missionID string, afterSeq int64, limit int) ([]MissionMessageRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.missions[strings.TrimSpace(missionID)]
	if !ok || !ScopeAllowsMission(scope, m) {
		return nil, ErrNotFound
	}
	limit = effectivePageSize(limit)
	var out []MissionMessageRecord
	for _, msg := range s.missionMsgs[m.MissionID] {
		if msg.Seq <= afterSeq {
			continue
		}
		msg.StructuredCardJSON = slices.Clone(msg.StructuredCardJSON)
		out = append(out, msg)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// UpsertReviewThread saves or updates an anchored review thread on a mission.
func (s *MemoryStore) UpsertReviewThread(_ context.Context, thread ReviewThreadRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	thread.MissionID = strings.TrimSpace(thread.MissionID)
	m, ok := s.missions[thread.MissionID]
	if !ok {
		return ErrNotFound
	}
	if m.ContentRedacted {
		return ErrContentRedacted
	}
	for otherID, byID := range s.reviewThreads {
		if otherID != thread.MissionID {
			if _, exists := byID[thread.ID]; exists {
				return ErrConflict
			}
		}
	}
	if thread.CreatedAt.IsZero() {
		thread.CreatedAt = s.now()
	}
	if strings.TrimSpace(thread.Status) == "" {
		thread.Status = "open"
	}
	if s.reviewThreads[thread.MissionID] == nil {
		s.reviewThreads[thread.MissionID] = make(map[string]ReviewThreadRecord)
	}
	s.reviewThreads[thread.MissionID][thread.ID] = thread
	return nil
}

// ListReviewThreads returns review threads for a mission readable under scope.
func (s *MemoryStore) ListReviewThreads(_ context.Context, scope auth.ReadScope, missionID string) ([]ReviewThreadRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.missions[strings.TrimSpace(missionID)]
	if !ok || !ScopeAllowsMission(scope, m) {
		return nil, ErrNotFound
	}
	out := make([]ReviewThreadRecord, 0, len(s.reviewThreads[m.MissionID]))
	for _, th := range s.reviewThreads[m.MissionID] {
		out = append(out, th)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// SaveTemplate inserts or updates a Converge Studio mission starter template.
func (s *MemoryStore) SaveTemplate(_ context.Context, tpl MissionTemplateRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tpl.ID = strings.TrimSpace(tpl.ID)
	if tpl.UpdatedAt.IsZero() {
		tpl.UpdatedAt = s.now()
	}
	tpl.TargetRepos = slices.Clone(tpl.TargetRepos)
	s.templates[tpl.ID] = tpl
	return nil
}

// ListTemplates returns all saved mission templates sorted by Name ASC.
func (s *MemoryStore) ListTemplates(_ context.Context) ([]MissionTemplateRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]MissionTemplateRecord, 0, len(s.templates))
	for _, tpl := range s.templates {
		tpl.TargetRepos = slices.Clone(tpl.TargetRepos)
		out = append(out, tpl)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
