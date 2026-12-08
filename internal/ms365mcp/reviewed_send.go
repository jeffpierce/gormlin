package ms365mcp

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

func reviewedPresetSend(l Layout, tool string, probe func(context.Context, seam.MCPServerConfig) (sendAccount, bool)) mcpclient.ReviewedSendRoute {
	raw, _ := reviewedSchemas.ReadFile("testdata/" + tool + ".json")
	return mcpclient.ReviewedSendRoute{
		Server: ServerName, Tool: tool, ServerVersion: reviewedSendVersion, InputSchemaSHA256: mcpclient.ReviewedSendSchemaDigest(raw),
		Applies: func(args json.RawMessage) bool { return tool != "create-calendar-event" || couldInvite(args) },
		MatchesConfig: func(cfg seam.MCPServerConfig) bool {
			return cfg.Transport == seam.MCPTransportStdio && len(cfg.Arguments) != 0 &&
				filepath.Clean(cfg.Arguments[0]) == filepath.Clean(l.Entry())
		},
		Bind: func(ctx context.Context, cfg seam.MCPServerConfig, args json.RawMessage) (mcpclient.ReviewedSendBinding, error) {
			recipients, content, err := describeSend(tool, args)
			if err != nil {
				return mcpclient.ReviewedSendBinding{}, err
			}
			account, ok := probe(ctx, cfg)
			if !ok {
				return mcpclient.ReviewedSendBinding{}, errSendNotReviewed
			}
			var payload map[string]json.RawMessage
			if json.Unmarshal(args, &payload) != nil {
				return mcpclient.ReviewedSendBinding{}, errSendDetails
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
			return mcpclient.ReviewedSendBinding{Account: account.Username, Arguments: frozen, Recipients: recipients,
				Content: content, Recheck: func(c context.Context) error {
					if now, ok := probe(c, cfg); !ok || now != account {
						return errSendNotReviewed
					}
					return nil
				}}, nil
		},
	}
}

func (l Layout) probeSendAccount(ctx context.Context, cfg seam.MCPServerConfig) (sendAccount, bool) {
	if installed, ok := l.installedVersion(); !ok || installed != reviewedSendVersion {
		return sendAccount{}, false
	}
	if !slices.Equal(cfg.Arguments, append([]string{l.Entry()}, scopeArgs()...)) ||
		cfg.WorkingDirectory != l.Root || len(cfg.EnvironmentFrom) != 0 || cfg.Sandbox != nil {
		return sendAccount{}, false
	}
	// Do not trust a same-name connector or a customized launch environment
	// as the preset. The reviewed path has neither alternate auth nor signoffs.
	settings := Settings{TenantID: cfg.Environment["MS365_MCP_TENANT_ID"], ClientID: cfg.Environment["MS365_MCP_CLIENT_ID"]}
	if !reflect.DeepEqual(l.serverEnv(settings), cfg.Environment) || !settings.configured() {
		return sendAccount{}, false
	}
	if _, err := os.Stat(filepath.Join(l.Root, ".env")); !os.IsNotExist(err) {
		return sendAccount{}, false
	}
	for _, name := range []string{"MS365_MCP_CLOUD_TYPE", "NODE_OPTIONS", "NODE_PATH", "MS365_MCP_MESSAGE_SIGNOFF_PREFIX", "MS365_MCP_MESSAGE_SIGNOFF_SUFFIX",
		"MS365_MCP_CLIENT_SECRET", "MS365_MCP_EXPECTED_USERNAME", "MS365_MCP_EXPECTED_HOME_ACCOUNT_ID"} {
		if os.Getenv(name) != "" {
			return sendAccount{}, false
		}
	}
	node, err := exec.LookPath("node")
	if err != nil || node != cfg.Command {
		return sendAccount{}, false
	}
	if _, err := os.Stat(l.TokenCache()); err != nil {
		return sendAccount{}, false
	}
	c, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()
	res := runChild(c, l.Root, node, append(append([]string{l.Entry()}, scopeArgs()...), "--list-accounts"), helperEnv(envList(cfg.Environment)...))
	if res.err != nil || res.exit != 0 || res.truncated {
		return sendAccount{}, false
	}
	return parseSendAccount(res.stdout)
}

func parseSendAccount(raw string) (sendAccount, bool) {
	var report struct {
		Accounts []struct {
			ID       string
			Username string
			Selected bool
		}
	}
	if json.NewDecoder(strings.NewReader(raw)).Decode(&report) != nil || len(report.Accounts) == 0 {
		return sendAccount{}, false
	}
	var picked sendAccount
	for _, row := range report.Accounts {
		if len(report.Accounts) > 1 && !row.Selected {
			continue
		}
		if picked.ID != "" || !validHomeAccountID(row.ID) ||
			!literalEmail(row.Username) {
			return sendAccount{}, false
		}
		picked = sendAccount{ID: row.ID, Username: row.Username}
	}
	return picked, picked.ID != ""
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
