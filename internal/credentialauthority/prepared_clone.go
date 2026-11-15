package credentialauthority

func clonePreparedForApply(p *PreparedCredential, owner *Authority) *PreparedCredential {
	return &PreparedCredential{
		authority:             owner,
		plan:                  p.plan,
		sourceBefore:          p.sourceBefore,
		sourceAfter:           p.sourceAfter,
		sourceBeforeExists:    p.sourceBeforeExists,
		referenceBefore:       p.referenceBefore,
		referenceAfter:        p.referenceAfter,
		referenceBeforeExists: p.referenceBeforeExists,
		grantBefore:           p.grantBefore,
		grantAfter:            p.grantAfter,
		grantBeforeExists:     p.grantBeforeExists,
		selected:              p.selected,
		observed:              p.observed,
		bindingHandle:         p.bindingHandle,
		qualification:         p.qualification,
		fingerprint:           p.fingerprint,
		keyID:                 p.keyID,
		generation:            p.generation,
		resolverRevision:      p.resolverRevision,
		insertGeneration:      p.insertGeneration,
		receipt:               p.receipt,
		state:                 p.state,
		subjectQualified:      p.subjectQualified,
		subjectApplied:        p.subjectApplied,
		pinID:                 p.pinID,
		pinRevision:           p.pinRevision,
		subjectMode:           p.subjectMode,
		subjectPinBefore:      p.subjectPinBefore,
		subjectPinBeforeFound: p.subjectPinBeforeFound,
		subjectPinBeforeRead:  p.subjectPinBeforeRead,
	}
}

func cloneGenerations(src map[string]map[int64]generationRow) map[string]map[int64]generationRow {
	out := make(map[string]map[int64]generationRow, len(src))
	for ref, rows := range src {
		copyRows := make(map[int64]generationRow, len(rows))
		for n, row := range rows {
			copyRows[n] = row
		}
		out[ref] = copyRows
	}
	return out
}
