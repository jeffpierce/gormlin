package palacememory

import (
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (p request) editList() []seam.PalaceMemoryEdit { return p.Edits }

func validateEditRequest(p *request) error {
	if err := validateCommand(p); err != nil {
		return err
	}
	if *p.MemoryID <= 0 {
		return invalidCause("memory_id must be positive for edit", "edit_memory_id_required")
	}
	if len(p.editList()) == 0 {
		return invalid("edits must contain at least one edit")
	}
	for i, edit := range p.editList() {
		if edit.Search == "" || !utf8.ValidString(edit.Search) || len([]byte(edit.Search)) > seam.PalaceMemoryMaxContentBytes || (edit.Replace != nil && (!utf8.ValidString(*edit.Replace) || len([]byte(*edit.Replace)) > seam.PalaceMemoryMaxContentBytes)) {
			return invalid(fmt.Sprintf("edit %d search or replace is invalid", i+1))
		}
	}
	return nil
}

func validateCopyForwardRequest(p *request) error {
	if p.EditsRaw != nil {
		return invalidCause("copy_forward does not accept edits; use edit on the new memory", "copy_forward_edits_unsupported")
	}
	if err := validateCommand(p); err != nil {
		return err
	}
	if *p.MemoryID <= 0 {
		return invalidCause("memory_id must be positive for copy_forward", "copy_forward_memory_id_required")
	}
	return nil
}

func requestMemoryID(p request) int64 {
	if p.MemoryID == nil {
		return 0
	}
	return *p.MemoryID
}
