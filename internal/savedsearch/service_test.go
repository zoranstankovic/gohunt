package savedsearch_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/zoranstankovic/gohunt/internal/jobsource/arbeitsagentur"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
)

type memoryStore struct {
	items  map[string]savedsearch.SavedSearch
	order  []string
	nextID int
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		items: make(map[string]savedsearch.SavedSearch),
	}
}

func (m *memoryStore) Create(_ context.Context, userID string, rec savedsearch.CreateRecord) (savedsearch.SavedSearch, error) {
	m.nextID++
	now := time.Now().UTC()
	var nextSync *time.Time
	if rec.NextSyncAt != nil {
		t := rec.NextSyncAt.UTC()
		nextSync = &t
	}
	s := savedsearch.SavedSearch{
		ID:                  fmt.Sprintf("ss-%d", m.nextID),
		UserID:              userID,
		Name:                rec.Name,
		Source:              rec.Source,
		QueryWas:            rec.QueryWas,
		QueryWo:             rec.QueryWo,
		RadiusKm:            rec.RadiusKm,
		IncludeTempAgency:   rec.IncludeTempAgency,
		SyncIntervalMinutes: rec.SyncIntervalMinutes,
		Enabled:             rec.Enabled,
		NextSyncAt:          nextSync,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	m.items[s.ID] = s
	m.order = append([]string{s.ID}, m.order...)
	return s, nil
}

func (m *memoryStore) GetByID(_ context.Context, userID, id string) (savedsearch.SavedSearch, error) {
	s, ok := m.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	return s, nil
}

func (m *memoryStore) ListByUser(_ context.Context, userID string) ([]savedsearch.SavedSearch, error) {
	var out []savedsearch.SavedSearch
	for _, id := range m.order {
		if s, ok := m.items[id]; ok && s.UserID == userID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memoryStore) Update(_ context.Context, userID, id string, rec savedsearch.UpdateRecord) (savedsearch.SavedSearch, error) {
	s, ok := m.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	s.Name = rec.Name
	s.QueryWas = rec.QueryWas
	s.QueryWo = rec.QueryWo
	s.RadiusKm = rec.RadiusKm
	s.IncludeTempAgency = rec.IncludeTempAgency
	s.SyncIntervalMinutes = rec.SyncIntervalMinutes
	s.Enabled = rec.Enabled
	if !s.Enabled {
		s.NextSyncAt = nil
	} else if s.NextSyncAt == nil {
		now := time.Now().UTC()
		s.NextSyncAt = &now
	}
	s.UpdatedAt = time.Now().UTC()
	m.items[id] = s
	return s, nil
}

func (m *memoryStore) ToggleEnabled(_ context.Context, userID, id string) (savedsearch.SavedSearch, error) {
	s, ok := m.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.SavedSearch{}, savedsearch.ErrNotFound
	}
	s.Enabled = !s.Enabled
	if s.Enabled {
		now := time.Now().UTC()
		s.NextSyncAt = &now
	} else {
		s.NextSyncAt = nil
	}
	s.UpdatedAt = time.Now().UTC()
	m.items[id] = s
	return s, nil
}

func (m *memoryStore) Delete(_ context.Context, userID, id string) error {
	s, ok := m.items[id]
	if !ok || s.UserID != userID {
		return savedsearch.ErrNotFound
	}
	delete(m.items, id)
	return nil
}

func TestService_CreateAppliesDefaultsAndValidates(t *testing.T) {
	ctx := context.Background()
	svc := savedsearch.NewService(newMemoryStore())

	created, err := svc.Create(ctx, "user-1", savedsearch.Input{
		Name:              "  Go Backend Berlin  ",
		QueryWas:          "  Go Backend  ",
		QueryWo:           "  Berlin  ",
		RadiusKm:          25,
		IncludeTempAgency: false,
		Enabled:           true,
	})
	if err != nil {
		t.Fatalf("Create returned unexpected error: %v", err)
	}
	if created.Name != "Go Backend Berlin" {
		t.Errorf("expected trimmed Name, got %q", created.Name)
	}
	if created.Source != arbeitsagentur.SourceName {
		t.Errorf("expected default source %q, got %q", arbeitsagentur.SourceName, created.Source)
	}
	if created.SyncIntervalMinutes != savedsearch.DefaultSyncIntervalMinutes {
		t.Errorf("expected default interval %d, got %d", savedsearch.DefaultSyncIntervalMinutes, created.SyncIntervalMinutes)
	}
	if created.NextSyncAt == nil {
		t.Error("expected NextSyncAt to be set for enabled Saved Search")
	}

	// Disabled search starts with nil NextSyncAt
	disabled, err := svc.Create(ctx, "user-1", savedsearch.Input{
		Name:                "Paused Munich",
		QueryWo:             "München",
		SyncIntervalMinutes: 60,
		Enabled:             false,
	})
	if err != nil {
		t.Fatalf("Create disabled returned unexpected error: %v", err)
	}
	if disabled.NextSyncAt != nil {
		t.Errorf("expected nil NextSyncAt for disabled search, got %v", disabled.NextSyncAt)
	}

	tests := []struct {
		name    string
		input   savedsearch.Input
		wantErr error
	}{
		{
			name:    "empty name",
			input:   savedsearch.Input{Name: "   ", QueryWas: "Go"},
			wantErr: savedsearch.ErrInvalidName,
		},
		{
			name:    "both query_was and query_wo empty",
			input:   savedsearch.Input{Name: "Empty criteria"},
			wantErr: savedsearch.ErrInvalidCriteria,
		},
		{
			name:    "unsupported source",
			input:   savedsearch.Input{Name: "Bad source", Source: "unknown", QueryWas: "Go"},
			wantErr: savedsearch.ErrInvalidSource,
		},
		{
			name:    "negative radius",
			input:   savedsearch.Input{Name: "Bad radius", QueryWas: "Go", RadiusKm: -10},
			wantErr: savedsearch.ErrInvalidRadius,
		},
		{
			name:    "interval below minimum",
			input:   savedsearch.Input{Name: "Too frequent", QueryWas: "Go", SyncIntervalMinutes: 5},
			wantErr: savedsearch.ErrInvalidInterval,
		},
		{
			name:    "interval above maximum",
			input:   savedsearch.Input{Name: "Too slow", QueryWas: "Go", SyncIntervalMinutes: 99999},
			wantErr: savedsearch.ErrInvalidInterval,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Create(ctx, "user-1", tc.input)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("expected error %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestService_UpdateToggleDeleteAndPerUserIsolation(t *testing.T) {
	ctx := context.Background()
	svc := savedsearch.NewService(newMemoryStore())

	s1, err := svc.Create(ctx, "alice", savedsearch.Input{
		Name:                "Go Berlin",
		QueryWas:            "Go",
		QueryWo:             "Berlin",
		RadiusKm:            25,
		IncludeTempAgency:   true,
		SyncIntervalMinutes: 60,
		Enabled:             true,
	})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}

	// Update validates input and persists changes
	if _, err := svc.Update(ctx, "alice", s1.ID, savedsearch.Input{Name: "", QueryWas: "Go"}); !errors.Is(err, savedsearch.ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName on blank update, got %v", err)
	}

	updated, err := svc.Update(ctx, "alice", s1.ID, savedsearch.Input{
		Name:                "Senior Go Berlin",
		QueryWas:            "Senior Go",
		QueryWo:             "Berlin",
		RadiusKm:            50,
		IncludeTempAgency:   false,
		SyncIntervalMinutes: 180,
		Enabled:             true,
	})
	if err != nil {
		t.Fatalf("update s1: %v", err)
	}
	if updated.Name != "Senior Go Berlin" || updated.RadiusKm != 50 || updated.IncludeTempAgency || updated.SyncIntervalMinutes != 180 {
		t.Errorf("unexpected updated search: %+v", updated)
	}

	// Toggle disables and clears NextSyncAt, then re-enables and sets NextSyncAt
	toggledOff, err := svc.ToggleEnabled(ctx, "alice", s1.ID)
	if err != nil {
		t.Fatalf("toggle off: %v", err)
	}
	if toggledOff.Enabled || toggledOff.NextSyncAt != nil {
		t.Errorf("expected disabled search with nil NextSyncAt, got enabled=%v next=%v", toggledOff.Enabled, toggledOff.NextSyncAt)
	}

	toggledOn, err := svc.ToggleEnabled(ctx, "alice", s1.ID)
	if err != nil {
		t.Fatalf("toggle on: %v", err)
	}
	if !toggledOn.Enabled || toggledOn.NextSyncAt == nil {
		t.Errorf("expected enabled search with non-nil NextSyncAt, got enabled=%v next=%v", toggledOn.Enabled, toggledOn.NextSyncAt)
	}

	// Per-User isolation: Bob cannot Get, Update, Toggle, List, or Delete Alice's search
	if _, err := svc.Get(ctx, "bob", s1.ID); !errors.Is(err, savedsearch.ErrNotFound) {
		t.Errorf("expected ErrNotFound when bob gets alice's search, got %v", err)
	}
	if _, err := svc.Update(ctx, "bob", s1.ID, savedsearch.Input{Name: "Hijack", QueryWas: "Go", SyncIntervalMinutes: 60}); !errors.Is(err, savedsearch.ErrNotFound) {
		t.Errorf("expected ErrNotFound when bob updates alice's search, got %v", err)
	}
	if _, err := svc.ToggleEnabled(ctx, "bob", s1.ID); !errors.Is(err, savedsearch.ErrNotFound) {
		t.Errorf("expected ErrNotFound when bob toggles alice's search, got %v", err)
	}
	if err := svc.Delete(ctx, "bob", s1.ID); !errors.Is(err, savedsearch.ErrNotFound) {
		t.Errorf("expected ErrNotFound when bob deletes alice's search, got %v", err)
	}
	bobList, err := svc.List(ctx, "bob")
	if err != nil || len(bobList) != 0 {
		t.Errorf("expected empty list for bob, got %d (err=%v)", len(bobList), err)
	}

	// Alice deletes her search
	if err := svc.Delete(ctx, "alice", s1.ID); err != nil {
		t.Fatalf("alice delete s1: %v", err)
	}
	if _, err := svc.Get(ctx, "alice", s1.ID); !errors.Is(err, savedsearch.ErrNotFound) {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}
