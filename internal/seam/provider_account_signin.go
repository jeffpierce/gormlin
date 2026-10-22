package seam

import "context"

// ProviderAccountSignInSchema opens the vendor's own sign-in for one enrolled
// subscription account, against the exact sign-in location that account
// reads. Today that is a Codex account: `codex login` with CODEX_HOME set to
// the account's own home.
const ProviderAccountSignInSchema = "gormlin.provider.account.signin.v1"

type ProviderAccountSignIn struct {
	CommandID OpaqueID `json:"command_id"`
	AccountID string   `json:"account_id"`
}

// ProviderAccountSignInReply asserts only that the sign-in program was
// launched where the account reads its login. It never claims a sign-in
// happened; the account's route state is that evidence.
type ProviderAccountSignInReply struct {
	SchemaVersion  string   `json:"schema_version"`
	CommandID      OpaqueID `json:"command_id"`
	AccountID      string   `json:"account_id"`
	State          string   `json:"state"`
	SignInLocation string   `json:"sign_in_location"`
	CommandLine    string   `json:"command_line"`
}

// ProviderAccountSignInLauncher owns per-account vendor sign-in launches.
type ProviderAccountSignInLauncher interface {
	LaunchAccountSignIn(context.Context, ProviderAccountSignIn, SurfaceEndpoint) (ProviderAccountSignInReply, error)
}
