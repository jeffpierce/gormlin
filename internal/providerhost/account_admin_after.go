package providerhost

import (
	"context"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// afterApplied runs the effects that must follow a committed Remove: unlinking
// this profile's key reference, erasing the Codex sign-in folder Gormlin created (it
// holds a live ChatGPT login), and retiring the source rows so no later scan
// treats them as held. A failure is logged and reported as a notice, never by
// un-applying the committed change.
func (a *AccountAdmin) afterApplied(ctx context.Context, request seam.ProviderAccountUpdate, plan accountUpdatePlan, out *seam.ProviderAccountUpdateReply) {
	ctx = context.WithoutCancel(ctx)
	unlinked, notUnlinked := 0, 0
	for _, item := range plan.removed {
		if item.eraseSIWC {
			if a.resources.SIWC == nil || a.resources.SIWC.Remove(ctx, item.sourceID) != nil {
				out.Notices = append(out.Notices, seam.AccountNoticeSignInNotErased)
				a.log.Warn("ChatGPT session removal failed", "module", "credential", "command_id", request.CommandID,
					"account_id", request.AccountID, "effect", "the removed account's protected session may remain on disk")
			} else {
				out.Notices = append(out.Notices, seam.AccountNoticeSignInErased)
			}
		}
		if item.erasePasted && a.resources.ProtectedMaterial != nil {
			if err := a.resources.ProtectedMaterial.DeleteAPIKey(ctx, item.sourceID); err != nil {
				notUnlinked++
				a.log.Warn("removed account key reference could not be unlinked", "effect", "the removed account still has a saved key reference; protected versions are retained for copied profiles and backups", "module", "credential", "receipt", true, "command_id", request.CommandID,
					"account_id", request.AccountID, "source_id", item.sourceID, "cause", "material_delete_failed")
			} else {
				unlinked++
				a.log.Info("removed account key reference unlinked", "effect", "this profile no longer references the key; protected versions may remain for copied profiles and backups", "module", "credential", "receipt", true, "command_id", request.CommandID,
					"account_id", request.AccountID, "source_id", item.sourceID)
			}
		}
		if item.signInHome != "" {
			out.SignInLocation = item.signInHome
			out.Notices = append(out.Notices, a.eraseCodexSignIn(request, item))
		}
		if item.keptSignIn != "" {
			out.SignInLocation = item.keptSignIn
			out.Notices = append(out.Notices, seam.AccountNoticeSignInKept)
			a.log.Info("removed account codex sign-in kept: it is the Codex CLI's own home", "module", "credential", "receipt", true,
				"command_id", request.CommandID, "account_id", request.AccountID, "source_id", item.sourceID, "sign_in_home", item.keptSignIn)
		}
		a.retireRemovedSource(ctx, request, item)
		a.resources.forgetCodexLogin(item.sourceID)
	}
	if unlinked > 0 {
		out.Notices = append(out.Notices, seam.AccountNoticeMaterialUnlinked)
	}
	if notUnlinked > 0 {
		out.Notices = append(out.Notices, seam.AccountNoticeMaterialNotErased)
	}
}

// eraseCodexSignIn deletes the per-account Codex sign-in folder. A codex
// refresh or a process that is still closing can hold the file briefly, so
// it retries a few times before reporting the folder as left behind.
func (a *AccountAdmin) eraseCodexSignIn(request seam.ProviderAccountUpdate, item removedSource) seam.ProviderAccountNotice {
	var err error
	for attempt := 1; attempt <= 5; attempt++ {
		if err = os.RemoveAll(item.signInHome); err == nil {
			a.log.Info("removed account codex sign-in erased", "module", "credential", "receipt", true, "command_id", request.CommandID,
				"account_id", request.AccountID, "source_id", item.sourceID, "sign_in_home", item.signInHome, "attempt", attempt)
			return seam.AccountNoticeSignInErased
		}
		time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
	}
	a.log.Warn("removed account codex sign-in could not be erased", "effect", "the removed account's Codex sign-in files stay on disk until deleted by hand", "module", "credential", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "source_id", item.sourceID, "sign_in_home", item.signInHome, "cause", "remove_failed", "error", boundedDetail(err))
	return seam.AccountNoticeSignInNotErased
}

// retireRemovedSource retires the removed account's source row against the
// active configuration revision, rebasing if another change lands first.
func (a *AccountAdmin) retireRemovedSource(ctx context.Context, request seam.ProviderAccountUpdate, item removedSource) {
	var last error
	for attempt := 1; attempt <= 3; attempt++ {
		snapshot, err := a.config.Read(ctx)
		if err != nil {
			last = err
			continue
		}
		receipt, err := a.resources.Credentials.RetireSource(ctx, credentialauthority.RetireSourceRequest{CommandID: string(seam.NewOpaqueID()),
			ConfigRevision: seam.ConfigRevisionInt(int64(snapshot.Revision)), SourceID: item.sourceID, AccountID: item.accountID, Reason: "account_removed"})
		if err == nil {
			a.log.Info("removed account credential source retired", "module", "credential", "receipt", true, "command_id", request.CommandID,
				"account_id", request.AccountID, "source_id", item.sourceID, "credential_receipt_id", receipt.ReceiptID, "outcome", receipt.Outcome,
				"config_revision", snapshot.Revision)
			return
		}
		last = err
	}
	// The graph no longer references the source, so duplicate checks already
	// ignore it; only the stored source stays marked enabled.
	a.log.Warn("removed account credential source could not be retired", "effect", "the removed account's credential source stays marked enabled in the store", "module", "credential", "receipt", true, "command_id", request.CommandID,
		"account_id", request.AccountID, "source_id", item.sourceID, "cause", boundedCause(last))
}
