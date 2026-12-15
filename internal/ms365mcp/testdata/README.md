The JSON fixtures are the complete input schemas from `tools/list` for the
locked Softeria 0.182.2 stdio server under `--org-mode` with an empty, isolated
account cache. They were captured after npm verified the committed lockfile;
no authentication or Graph calls are needed to refresh the fixtures. A new
connector version must be reviewed for how it binds the sender and rewrites
arguments, even if the schemas compare equal. The host normalizes JSON object
ordering only; it does not accept the live schema as the baseline.

The pinned server's Graph executor accepts an internally supplied MSAL account
ID via its loose tool argument object even when an account selector is not
advertised. The offline witness used the actual package's MCP tool handlers
with fake authentication and a mock Graph client, and checked the selected
ID and exact payload for both POST operations. This is not an authenticated
Microsoft 365 delivery witness.
