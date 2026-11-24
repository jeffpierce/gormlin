package teams

import (
	"errors"
	"fmt"
)

var (
	errAdmissionWriteUncertain = errors.New("teams: admission write unresolved until restart")
	errAdmissionUnproven       = errors.New("teams: retained rows do not prove complete admission")
)

func (s *Store) commitAdmissionLocked(d *dest, rows []transcriptLine, appendRows func(string, []transcriptLine) (bool, error)) error {
	if d.admissionWriteErr != nil {
		return d.admissionWriteErr
	}
	message := rows[0]
	if err := s.validateAdmissionRows(message, rows[1:]); err != nil {
		return err
	}
	uncertain, err := appendRows(d.file, rows)
	if err != nil {
		if !uncertain {
			return fmt.Errorf("teams: persist admission in %s: %w", d.file, err)
		}
		// Some or all of the rows may survive. Fence live replay until a cold
		// read can check the retained count. No wake was submitted.
		failure := fmt.Errorf("%w: %s: %w", errAdmissionWriteUncertain, d.file, err)
		d.admissionWriteErr = failure
		if message.CommandID != "" {
			if s.uncertainCommands == nil {
				s.uncertainCommands = make(map[string]error)
			}
			s.uncertainCommands[message.CommandID] = failure
		}
		s.log.Warn("teams.admission_write_uncertain", "command_id", message.CommandID, "message_id", message.MessageID,
			"path", d.file, "deliveries", message.InitialDeliveryCount, "cause", err.Error(),
			"effect", "transcript writes and command replay fenced until restart; no wake queued")
		return failure
	}
	s.dirty = true
	for _, row := range rows {
		if err := s.apply(d, row); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) validateAdmissionRows(message transcriptLine, deliveries []transcriptLine) error {
	if message.Kind != lineMessage || message.MessageID == "" || s.msgs[message.MessageID] != nil ||
		len(deliveries) == 0 || message.InitialDeliveryCount != len(deliveries) {
		return fmt.Errorf("teams: invalid admission rows for message %q", message.MessageID)
	}
	seen := make(map[string]bool, len(deliveries))
	for _, row := range deliveries {
		if row.Kind != lineDelivery || row.MessageID != message.MessageID || row.DeliveryID == "" ||
			seen[row.DeliveryID] || s.dels[row.DeliveryID] != nil ||
			(row.State != string(DeliveryPending) && row.State != string(DeliveryFailed)) {
			return fmt.Errorf("teams: invalid initial delivery %q for message %q", row.DeliveryID, message.MessageID)
		}
		seen[row.DeliveryID] = true
	}
	return nil
}
