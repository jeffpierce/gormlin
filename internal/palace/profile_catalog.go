package palace

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var palaceProfileToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// InitializePalaceProfiles imports the configuration projection once into the
// existing native catalog. An initialized empty list is distinct from a legacy
// catalog that has not yet been migrated.
func (s *Store) InitializePalaceProfiles(ctx context.Context, profiles []seam.PalaceProfile) (bool, error) {
	if s == nil {
		return false, errors.New("palace: profile catalog unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return false, err
	}
	if err := validatePalaceProfiles(profiles); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.palaceProfilesReady {
		return false, nil
	}
	previous, previousRevision := s.palaceProfiles, s.palaceProfileRevision
	s.palaceProfiles = seam.ClonePalaceProfiles(profiles)
	s.palaceProfileRevision = 1
	s.palaceProfilesReady = true
	if err := s.saveCatalogLocked(); err != nil {
		s.palaceProfiles, s.palaceProfileRevision, s.palaceProfilesReady = previous, previousRevision, false
		return false, err
	}
	return true, nil
}

// ReplacePalaceProfiles atomically replaces the routing registry in the same
// catalog file that owns database names and crosslinks. Unchanged lists retain
// their revision; a failed flush restores the in-memory authority.
func (s *Store) ReplacePalaceProfiles(ctx context.Context, profiles []seam.PalaceProfile) (uint64, error) {
	if s == nil {
		return 0, errors.New("palace: profile catalog unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return 0, err
	}
	if err := validatePalaceProfiles(profiles); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.palaceProfilesReady && !seam.PalaceProfilesChanged(s.palaceProfiles, profiles) {
		return s.palaceProfileRevision, nil
	}
	previous, previousRevision, previousReady := s.palaceProfiles, s.palaceProfileRevision, s.palaceProfilesReady
	if previousRevision == math.MaxUint64 {
		return 0, errors.New("palace: profile catalog revision exhausted")
	}
	s.palaceProfiles = seam.ClonePalaceProfiles(profiles)
	s.palaceProfileRevision++
	s.palaceProfilesReady = true
	if err := s.saveCatalogLocked(); err != nil {
		s.palaceProfiles, s.palaceProfileRevision, s.palaceProfilesReady = previous, previousRevision, previousReady
		return 0, err
	}
	return s.palaceProfileRevision, nil
}

// ReadPalaceProfiles returns a detached view of the current native routing
// registry. The bool distinguishes an unmigrated legacy catalog from a real
// empty registry.
func (s *Store) ReadPalaceProfiles(ctx context.Context) ([]seam.PalaceProfile, uint64, bool, error) {
	if s == nil {
		return nil, 0, false, errors.New("palace: profile catalog unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return nil, 0, false, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return seam.ClonePalaceProfiles(s.palaceProfiles), s.palaceProfileRevision, s.palaceProfilesReady, nil
}

// PalaceProfiles adapts the native catalog to bootstrap's injected profile
// source. It is read per call, so profile edits affect the next bootstrap.
func (s *Store) PalaceProfiles(ctx context.Context) (ProfileRegistry, uint64, error) {
	profiles, revision, ready, err := s.ReadPalaceProfiles(ctx)
	if err != nil {
		return nil, 0, err
	}
	if !ready {
		return nil, 0, errors.New("palace: profile catalog has not been initialized")
	}
	registry := make(ProfileRegistry, len(profiles))
	for _, profile := range profiles {
		route := ScopeProfile{}
		if profile.Roles != nil {
			route = ScopeProfile{Personal: profile.Roles.Personal, Shared: profile.Roles.Shared, About: profile.Roles.About,
				Project: profile.Roles.Project, Sessions: profile.Roles.Sessions, Handoff: profile.Roles.Handoff, RolesConfigured: true}
		}
		registry[profile.Name] = route
	}
	return registry, revision, nil
}

func validatePalaceProfiles(profiles []seam.PalaceProfile) error {
	if len(profiles) > seam.PalaceProfileMaxProfiles {
		return fmt.Errorf("palace.profiles names %d profiles; at most %d are stored", len(profiles), seam.PalaceProfileMaxProfiles)
	}
	seen := make(map[string]struct{}, len(profiles))
	for _, profile := range profiles {
		if strings.TrimSpace(profile.Name) == "" || strings.TrimSpace(profile.Name) != profile.Name ||
			len(profile.Name) > 128 || strings.ContainsAny(profile.Name, "\r\n\x00") {
			return errors.New("palace.profiles contains an invalid profile name")
		}
		if _, ok := seen[profile.Name]; ok {
			return fmt.Errorf("palace.profiles names profile %q twice", profile.Name)
		}
		seen[profile.Name] = struct{}{}
		if len(profile.Databases) > seam.PalaceProfileMaxDatabases {
			return fmt.Errorf("palace.profiles profile %q names too many databases", profile.Name)
		}
		databases := make(map[string]struct{}, len(profile.Databases))
		for _, database := range profile.Databases {
			if strings.TrimSpace(database) == "" || strings.TrimSpace(database) != database || strings.ContainsAny(database, `/\\:`+"\r\n\x00") {
				return fmt.Errorf("palace.profiles profile %q contains an invalid database name", profile.Name)
			}
			if _, ok := databases[database]; ok {
				return fmt.Errorf("palace.profiles profile %q names database %q twice", profile.Name, database)
			}
			databases[database] = struct{}{}
		}
		if profile.Roles != nil {
			for _, name := range []string{profile.Roles.Personal, profile.Roles.Shared, profile.Roles.About,
				profile.Roles.Project, profile.Roles.Sessions, profile.Roles.Handoff} {
				if name != "" && !palaceProfileToken.MatchString(name) {
					return fmt.Errorf("palace.profiles profile %q has an invalid role database name", profile.Name)
				}
			}
		}
	}
	return nil
}
