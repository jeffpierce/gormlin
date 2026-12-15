package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/nativealert"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// giveUp runs when the owner never released the profile within the budget. The
// person is told in a native message, with the owner's pid; the owner is ended
// only if the person presses Yes, and only if the pid is still a Gormlin
// process. Nothing here kills silently.
func (d *takeoverDeps) giveUp(ctx context.Context, mode takeoverMode, started time.Time, ownerPID uint32, cause string) (*singleinstance.Holder, bool, error) {
	if mode.unattended {
		d.log.Warn(mode.prefix+".gave_up", "module", "singleinstance", "receipt", true, "cause", cause,
			"elapsed_ms", d.now().Sub(started).Milliseconds(), "owner_pid", ownerPID,
			"effect", "timed_launch_exited_without_prompt_or_ending_owner")
		return nil, false, fmt.Errorf("timed launch could not acquire the profile within %s: %s", takeoverWaitBudget, cause)
	}
	source := "forward_greeting"
	if ownerPID == 0 {
		if pid, err := d.probe(2 * time.Second); pid != 0 {
			ownerPID, source = pid, "pipe_probe"
		} else if err != nil {
			d.log.Info(mode.prefix+".owner_probe_failed", "module", "singleinstance", "cause", err.Error())
		}
	}
	if ownerPID == 0 {
		ownerPID, source = d.markerPID(), "exit_marker"
	}
	image, identified := "", false
	if ownerPID != 0 {
		image, identified = d.image(ownerPID)
		identified = identified && looksLikeGormlin(image)
	}
	elapsedMs := d.now().Sub(started).Milliseconds()
	d.log.Warn(mode.prefix+".gave_up", "module", "singleinstance", "receipt", true, "cause", cause, "elapsed_ms", elapsedMs,
		"owner_pid", ownerPID, "owner_pid_source", source, "owner_image", image, "owner_identified", identified,
		"effect", "new_gormlin_not_started_person_is_asked_whether_to_end_the_running_one")

	seconds := int(takeoverWaitBudget / time.Second)
	what := "The new Gormlin could not start because the running Gormlin"
	if !mode.restart {
		what = "Gormlin could not open because the running Gormlin"
	}
	if !identified {
		body := fmt.Sprintf("%s did not exit within %d seconds and is still holding your profile. I could not identify its process, so I cannot end it for you. End Gormlin from your system's task manager, then start Gormlin again.", what, seconds)
		if ownerPID != 0 {
			body = fmt.Sprintf("%s (process %d) did not exit within %d seconds and is still holding your profile, but that process no longer looks like Gormlin, so I will not end it. If Gormlin is still on screen, close it from your system's task manager, then start Gormlin again.", what, ownerPID, seconds)
		}
		return nil, false, d.tell(mode, body)
	}
	body := fmt.Sprintf("%s (process %d) did not exit within %d seconds and is still holding your profile.\n\nChoose Yes to end process %d and start Gormlin. Work it was still finishing is picked up as interrupted on the next start. Choose No to leave it running.", what, ownerPID, seconds, ownerPID)
	alert := nativealert.Alert{Title: "Gormlin did not exit", Body: body}
	d.log.Info(mode.prefix+".end_prompt_shown", "module", "singleinstance", "receipt", true, "owner_pid", ownerPID)
	yes, err := d.confirm(alert)
	switch {
	case errors.Is(err, nativealert.ErrConfirmUnsupported):
		manual := fmt.Sprintf("%s (process %d) did not exit within %d seconds and is still holding your profile. End process %d yourself (it is a Gormlin process), then start Gormlin again.", what, ownerPID, seconds, ownerPID)
		return nil, false, d.tell(mode, manual)
	case err != nil:
		d.log.Warn(mode.prefix+".end_prompt_failed", "module", "singleinstance", "receipt", true, "owner_pid", ownerPID,
			"effect", "person_was_not_asked_and_the_running_gormlin_is_left_alone", "cause", err.Error())
		return nil, false, fmt.Errorf("the running Gormlin (process %d) did not exit and the question could not be shown: %w", ownerPID, err)
	case !yes:
		d.log.Info(mode.prefix+".end_declined", "module", "singleinstance", "receipt", true, "owner_pid", ownerPID,
			"decision", "leave_the_running_gormlin_alone")
		return nil, false, fmt.Errorf("%w: process %d left running at the person's choice", errTakeoverHandled, ownerPID)
	}
	if image2, ok := d.image(ownerPID); !ok || !looksLikeGormlin(image2) {
		d.log.Info(mode.prefix+".owner_already_gone", "module", "singleinstance", "owner_pid", ownerPID, "image", image2, "process_present", ok)
	} else if err := d.endProcess(ownerPID); err != nil {
		d.log.Warn(mode.prefix+".end_failed", "module", "singleinstance", "receipt", true, "owner_pid", ownerPID,
			"effect", "running_gormlin_still_holds_the_profile", "cause", err.Error())
		return nil, false, d.tell(mode, fmt.Sprintf("Gormlin could not end process %d: %v. End it yourself from your system's task manager, then start Gormlin again.", ownerPID, err))
	} else {
		d.log.Info(mode.prefix+".owner_ended", "module", "singleinstance", "receipt", true, "owner_pid", ownerPID,
			"decision", "ended_at_the_persons_request", "elapsed_ms", d.now().Sub(started).Milliseconds())
	}
	graceEnds := d.now().Add(takeoverEndGrace)
	for {
		holder, err := d.acquire()
		if err != nil {
			return nil, false, fmt.Errorf("claim profile instance after ending the owner: %w", err)
		}
		if holder.Primary() {
			d.log.Info(mode.prefix+".profile_acquired", "module", "singleinstance", "receipt", true, "root_key", holder.Names().Key,
				"after_end", true, "owner_pid", ownerPID, "elapsed_ms", d.now().Sub(started).Milliseconds())
			return holder, false, nil
		}
		_ = holder.Close()
		if !d.now().Before(graceEnds) {
			d.log.Warn(mode.prefix+".profile_still_held", "module", "singleinstance", "receipt", true, "owner_pid", ownerPID,
				"effect", "new_gormlin_not_started", "waited_ms", takeoverEndGrace.Milliseconds())
			return nil, false, d.tell(mode, fmt.Sprintf("Process %d was ended but the profile is still held after %d seconds. Close any other Gormlin window or process, then start Gormlin again.", ownerPID, int(takeoverEndGrace/time.Second)))
		}
		if err := d.wait(ctx, 100*time.Millisecond); err != nil {
			return nil, false, err
		}
	}
}

// tell shows a plain native message. The returned error is errTakeoverHandled
// when the person saw it (failBoot then adds nothing); otherwise it carries the
// real reason the message could not be shown.
func (d *takeoverDeps) tell(mode takeoverMode, body string) error {
	if err := d.alert(nativealert.Alert{Title: "Gormlin did not exit", Body: body}); err != nil {
		d.log.Warn(mode.prefix+".message_unavailable", "module", "singleinstance", "receipt", true,
			"effect", "person_not_told_in_a_window_boot_failure_alert_will_try", "cause", err.Error())
		return fmt.Errorf("%s", body)
	}
	d.log.Info(mode.prefix+".message_shown", "module", "singleinstance", "receipt", true)
	return fmt.Errorf("%w: %s", errTakeoverHandled, body)
}
