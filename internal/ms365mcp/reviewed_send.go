package ms365mcp

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/mcpclient"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// These are tools/list input schemas from the integrity-pinned stdio release,
// collected in org mode without a signed-in account. Never bless a schema
// obtained from the installed server on the fly.
//
//go:embed testdata/send-mail.json testdata/create-calendar-event.json
var reviewedSchemas embed.FS

// Upgrading the install pin requires reviewing behavior as well as re-capturing
// schemas. Identical input schemas do not prove identical connector effects.
const reviewedSendVersion = "0.182.2"

var errSendNotReviewed = errors.New("Microsoft 365 exact approval is unavailable for this connector version, account, or tool schema. Nothing was sent.")
var errSendDetails = errors.New("This Microsoft 365 action needs explicit addresses and complete supported content for one-time approval. Nothing was sent.")

type sendAccount struct{ ID, Username string }

func ReviewedSendRoutes(dataRoot string) []mcpclient.ReviewedSendRoute {
	l := NewLayout(dataRoot)
	return []mcpclient.ReviewedSendRoute{
		reviewedPresetSend(l, "send-mail", l.probeSendAccount),
		reviewedPresetSend(l, "create-calendar-event", l.probeSendAccount),
	}
}

func reviewedPresetSend(l Layout, tool string, probe func(context.Context, seam.MCPServerConfig) (sendAccount, error)) mcpclient.ReviewedSendRoute {
	raw, _ := reviewedSchemas.ReadFile("testdata/" + tool + ".json")
	return mcpclient.ReviewedSendRoute{
		Server: ServerName, Tool: tool, ServerVersion: reviewedSendVersion, InputSchemaSHA256: mcpclient.ReviewedSendSchemaDigest(raw), RequireProof: true, MatchLaunchAliases: true,
		Applies: func(args json.RawMessage) bool { return tool != "create-calendar-event" || couldInvite(args) },
		MatchesConfig: func(cfg seam.MCPServerConfig) bool {
			return cfg.Transport == seam.MCPTransportStdio && len(cfg.Arguments) != 0 &&
				reviewedPathEqual(cfg.Arguments[0], l.Entry())
		},
		Bind: func(ctx context.Context, cfg seam.MCPServerConfig, args json.RawMessage) (mcpclient.ReviewedSendBinding, error) {
			recipients, content, err := describeSend(tool, args)
			if err != nil {
				return mcpclient.ReviewedSendBinding{}, mcpclient.RefuseReviewedSend("send_details_unsupported", err)
			}
			account, err := probe(ctx, cfg)
			if err != nil {
				return mcpclient.ReviewedSendBinding{}, err
			}
			var payload map[string]json.RawMessage
			if json.Unmarshal(args, &payload) != nil {
				return mcpclient.ReviewedSendBinding{}, errSendDetails
			}
			from := ""
			if tool == "send-mail" {
				from = requestedFromMailbox(payload["body"])
			}
			// 0.182.2 registers a loose Zod object and its executor takes an exact
			// MSAL homeAccountId from params.account, even in single-account mode.
			// The actual request cannot fall back to the server's default account.
			payload["account"], _ = json.Marshal(account.ID)
			// The upstream confirm field is only a request flag. Never accept it
			// as approval evidence. It is sent only after Gormlin's prompt.
			payload["confirm"] = json.RawMessage("true")
			frozen, err := json.Marshal(payload)
			if err != nil {
				return mcpclient.ReviewedSendBinding{}, errSendDetails
			}
			delete(payload, "includeHeaders")
			delete(payload, "excludeResponse")
			effectOnly, err := json.Marshal(payload)
			if err != nil {
				return mcpclient.ReviewedSendBinding{}, errSendDetails
			}
			return mcpclient.ReviewedSendBinding{Account: account.Username, From: from, Arguments: frozen, EffectArguments: effectOnly, Recipients: recipients,
				Content: content, Recheck: func(c context.Context) error {
					now, err := probe(c, cfg)
					if err != nil {
						return err
					}
					if now != account {
						return refusedSendProbe("probe_account_changed")
					}
					return nil
				}}, nil
		},
	}
}

// reviewedPathEqual compares existing canonical paths. No current-directory
// guess is permitted for a command the session may launch from elsewhere.
func reviewedPathEqual(a, b string) bool {
	if !filepath.IsAbs(a) || !filepath.IsAbs(b) {
		return false
	}
	a, err := filepath.EvalSymlinks(a)
	if err != nil {
		return false
	}
	b, err = filepath.EvalSymlinks(b)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func refusedSendProbe(cause string) error {
	return mcpclient.RefuseReviewedSend(cause, errSendNotReviewed)
}

func (l Layout) probeSendAccount(ctx context.Context, cfg seam.MCPServerConfig) (sendAccount, error) {
	if installed, ok := l.installedVersion(); !ok || installed != reviewedSendVersion {
		return sendAccount{}, refusedSendProbe("probe_install_not_reviewed")
	}
	if cfg.Transport != seam.MCPTransportStdio || len(cfg.Arguments) == 0 ||
		!reviewedPathEqual(cfg.Arguments[0], l.Entry()) || !slices.Equal(cfg.Arguments[1:], scopeArgs()) {
		return sendAccount{}, refusedSendProbe("probe_entry_or_flags_not_reviewed")
	}
	if !reviewedPathEqual(cfg.WorkingDirectory, l.Root) {
		return sendAccount{}, refusedSendProbe("probe_workdir_not_reviewed")
	}
	if len(cfg.EnvironmentFrom) != 0 || cfg.Sandbox != nil {
		return sendAccount{}, refusedSendProbe("probe_launcher_overridden")
	}
	// Do not trust a same-name connector or a customized launch environment
	// as the preset. The reviewed path has neither alternate auth nor signoffs.
	settings, err := l.readSettings()
	if err != nil || !settings.configured() || !reviewedSendEnvEqual(l.serverEnv(settings), cfg.Environment) {
		return sendAccount{}, refusedSendProbe("probe_environment_not_reviewed")
	}
	if _, err := os.Lstat(filepath.Join(l.Root, ".env")); !os.IsNotExist(err) {
		return sendAccount{}, refusedSendProbe("probe_dotenv_not_reviewed")
	}
	for _, name := range []string{"MS365_MCP_CLOUD_TYPE", "NODE_OPTIONS", "NODE_PATH", "MS365_MCP_MESSAGE_SIGNOFF_PREFIX", "MS365_MCP_MESSAGE_SIGNOFF_SUFFIX",
		"MS365_MCP_CLIENT_SECRET", "MS365_MCP_EXPECTED_USERNAME", "MS365_MCP_EXPECTED_HOME_ACCOUNT_ID"} {
		if os.Getenv(name) != "" {
			return sendAccount{}, refusedSendProbe("probe_host_environment_overridden")
		}
	}
	node, err := exec.LookPath("node")
	if err != nil || !reviewedPathEqual(node, cfg.Command) {
		return sendAccount{}, refusedSendProbe("probe_node_not_reviewed")
	}
	if _, err := os.Stat(l.TokenCache()); err != nil {
		if os.IsNotExist(err) {
			return sendAccount{}, refusedSendProbe("probe_token_cache_missing")
		}
		return sendAccount{}, refusedSendProbe("probe_token_cache_unavailable")
	}
	c, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()
	res := runChild(c, l.Root, node, append(append([]string{l.Entry()}, scopeArgs()...), "--list-accounts"), helperEnv(envList(cfg.Environment)...))
	switch {
	case errors.Is(c.Err(), context.DeadlineExceeded):
		return sendAccount{}, refusedSendProbe("probe_timed_out")
	case errors.Is(c.Err(), context.Canceled):
		return sendAccount{}, refusedSendProbe("probe_cancelled")
	case res.err != nil:
		return sendAccount{}, refusedSendProbe("probe_start_failed")
	case res.truncated:
		return sendAccount{}, refusedSendProbe("probe_capture_limit")
	case res.exit != 0:
		return sendAccount{}, refusedSendProbe("probe_nonzero_exit")
	}
	return decodeSendAccount(res.stdout)
}

func reviewedSendEnvEqual(expected, actual map[string]string) bool {
	if len(expected) != len(actual) {
		return false
	}
	for key, want := range expected {
		got, found := actual[key]
		if !found {
			return false
		}
		if key == "MS365_MCP_TOKEN_CACHE_PATH" || key == "MS365_MCP_SELECTED_ACCOUNT_PATH" {
			// Either file can legitimately be absent (the selected-account file
			// is optional), so compare its canonical parent and filename.
			a, b := filepath.Base(got), filepath.Base(want)
			if !reviewedPathEqual(filepath.Dir(got), filepath.Dir(want)) ||
				!(a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)) {
				return false
			}
			if _, err := os.Lstat(got); !os.IsNotExist(err) && !reviewedPathEqual(got, want) {
				return false
			}
		} else if got != want {
			return false
		}
	}
	return true
}

func parseSendAccount(raw string) (sendAccount, bool) {
	account, err := decodeSendAccount(raw)
	return account, err == nil
}

func decodeSendAccount(raw string) (sendAccount, error) {
	var report struct {
		Accounts []struct {
			ID       string
			Username string
			Selected bool
		}
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	var extra any
	if decoder.Decode(&report) != nil || decoder.Decode(&extra) != io.EOF || report.Accounts == nil {
		return sendAccount{}, refusedSendProbe("probe_report_invalid")
	}
	if len(report.Accounts) == 0 {
		return sendAccount{}, refusedSendProbe("probe_no_account")
	}
	var picked sendAccount
	seenIDs := make(map[string]bool, len(report.Accounts))
	for _, row := range report.Accounts {
		if !validHomeAccountID(row.ID) || !literalEmail(row.Username) {
			return sendAccount{}, refusedSendProbe("probe_account_invalid")
		}
		// The connector resolves a username before a homeAccountId. Requiring
		// all usernames to be mailbox addresses (and an ID not to contain @)
		// prevents the approved ID from matching a different username.
		if seenIDs[row.ID] {
			return sendAccount{}, refusedSendProbe("probe_account_id_ambiguous")
		}
		seenIDs[row.ID] = true
		if len(report.Accounts) > 1 && !row.Selected {
			continue
		}
		if picked.ID != "" {
			return sendAccount{}, refusedSendProbe("probe_selection_ambiguous")
		}
		picked = sendAccount{ID: row.ID, Username: row.Username}
	}
	if picked.ID == "" {
		return sendAccount{}, refusedSendProbe("probe_selection_missing")
	}
	return picked, nil
}

// MSAL home-account IDs are opaque identifiers, not user-name selectors.
func validHomeAccountID(id string) bool {
	if id == "" || len(id) > 200 {
		return false
	}
	for _, ch := range id {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '.' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}
