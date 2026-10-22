package credentialauthority

// Durable subject pins are retired qualification state. Actual account/source
// matching belongs to the selected credential's at-use protocol observation.
// Compatibility batch fields remain readable for historical command replay.
func (a *Authority) qualifyPreparedSubject(_ *PreparedActivationBatch, p *PreparedCredential, _ map[string]SubjectPinIntent, _ map[string]bool) error {
	p.subjectQualified = true
	p.pinID, p.pinRevision = "", 0
	return nil
}
