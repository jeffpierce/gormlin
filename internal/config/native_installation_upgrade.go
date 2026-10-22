package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Upgrade only the active desired configuration by appending a new revision.
// Previously accepted configurations and every process/command receipt remain
// byte-for-byte historical records, including their original exact paths.
func upgradeNativeInstallationsTx(ctx context.Context, tx *ledger.WriteTx, previous Snapshot) (Snapshot, error) {
	if previous.Config.Providers == nil {
		return previous, nil
	}
	next := cloneSnapshot(previous)
	routes, err := normalizeCurrentInstallations(&next.Config)
	if err != nil {
		return Snapshot{}, err
	}
	if len(routes) == 0 {
		return previous, nil
	}
	if previous.Revision >= uint64(^uint64(0)>>1) {
		return Snapshot{}, configError(seam.CodeConfigInvalid, "revision_exhausted", "The settings revision cannot advance.")
	}
	next.Revision++
	if err := insertRevisionTx(ctx, tx, next); err != nil {
		return Snapshot{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE configuration_active SET revision=? WHERE singleton=1 AND revision=?`, next.Revision, previous.Revision); err != nil {
		return Snapshot{}, err
	}
	commandID := fmt.Sprintf("native-installation-upgrade-%d", previous.Revision)
	metadata, err := json.Marshal(struct {
		Routes []string `json:"routes"`
	}{routes})
	if err != nil {
		return Snapshot{}, err
	}
	digest := sha256.Sum256(metadata)
	result := next.Revision
	receipt := seam.ConfigApplyReceipt{CommandID: seam.OpaqueID(commandID), ReceiptID: seam.NewOpaqueID(),
		ExpectedRevision: previous.Revision, ObservedRevision: previous.Revision, ResultingRevision: &result,
		Outcome: "applied", Message: "Native provider installations now follow installed updates. Historical process paths are unchanged.",
		CreatedAt: time.Now().UTC(), ConsumerErrors: []string{}}
	raw, err := json.Marshal(receipt)
	if err != nil {
		return Snapshot{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO configuration_actions(command_id,request_digest,source,endpoint_json,expected_revision,observed_revision,resulting_revision,outcome,receipt_id,receipt_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		commandID, hex.EncodeToString(digest[:]), "native.installation-upgrade", string(metadata), fmt.Sprint(previous.Revision), previous.Revision,
		next.Revision, "applied", receipt.ReceiptID, string(raw), receipt.CreatedAt.Format(time.RFC3339Nano))
	return next, err
}

func normalizeCurrentInstallations(cfg *Config) ([]string, error) {
	var routes []string
	if cfg.Providers == nil {
		return routes, nil
	}
	for index := range cfg.Providers.Desired.Routes {
		route := &cfg.Providers.Desired.Routes[index]
		if route.TypeID != providerconfig.RouteTypeOpenAISubscriptionAppServer {
			continue
		}
		var settings providerconfig.ProcessSettings
		if err := json.Unmarshal(route.Settings, &settings); err != nil {
			return nil, err
		}
		if settings.Executable == "" {
			continue
		}
		upgraded, err := providerconfig.NormalizeProcessInstallation(route.Settings)
		if err != nil {
			return nil, err
		}
		route.Settings = upgraded
		routes = append(routes, route.ID)
	}
	return routes, nil
}
