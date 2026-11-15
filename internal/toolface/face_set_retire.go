package toolface

import "github.com/jeffpierce/gormlin/internal/seam"

// Release removed IDs before binding replacements: the set must not mistake
// its own retiring listener for an external address conflict.
func (s *FaceSet) retireRemovedLocked(faces []seam.FaceConfig, revision uint64) {
	desired := make(map[string]bool, len(faces))
	for _, face := range faces {
		desired[face.ID] = true
	}
	for id, runtime := range s.faces {
		if desired[id] {
			continue
		}
		address := runtime.State().Address
		runtime.Close()
		delete(s.faces, id)
		s.log.Info("tool face removed", seam.LogKeyModule, string(seam.ModulePalaceToolFace),
			"receipt", true, "face_id", id, "address", address, "config_revision", revision)
	}
}
