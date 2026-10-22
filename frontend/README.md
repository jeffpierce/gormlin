# Gormlin frontend

This is the React frontend for Gormlin. `tools/build.ps1` embeds its bundle in
the CEF-owned shell via `internal/assets/dist`.

Wave-2 bridge join: src/bridge/{schemas,transport,sequence,client}.ts are one
stack now — schemas.ts mirrors internal/bridge/envelope.go, transport.ts
speaks the shell's string envelope over chrome.webview, client.ts is the
typed request/reply client, and src/diagnostic/DiagnosticView.tsx drives it.
The view's four probe buttons (transcript, snapshot, unknown schema, flood)
also fire automatically on mount when the page URL carries `?autorun=1`,
which the host sets under `gormlin --diag-autorun` (diagnostics only).

`src/shell/Layout.tsx` owns the visible shell. Its one conversation controller
(`useConversationControllers`) supplies the Chat transcript, selected
account/route/model and send operation. Diagnostic autorun uses that same
controller. The browser view has its own CEF request context inside the same
top-level CEF window.

Layout rules:

- Every code file stays at or below 300 lines.
- One shared semantic token system lives in src/tokens/.
- One shared state vocabulary in src/state-vocab/.
- Primitives live in src/primitives/.

## Scaffold receipt

Versions observed in the frontend workspace:

- Node: v24.19.0
- npm: 11.17.0
- React: 18.3.1
- React DOM: 18.3.1
- Vite: 6.0.7
- TypeScript: 5.7.3

Command: npm install
Exit code: 0

Exact output tail:

    added 67 packages, and audited 68 packages in 7s

    7 packages are looking for funding
      run `npm fund` for details

    2 vulnerabilities (1 moderate, 1 high)

    To address all issues, run:
      `npm audit fix --force`

    Run `npm audit` for details.
    npm warn allow-scripts 1 package has install scripts not yet covered by allowScripts:
    npm warn allow-scripts   esbuild@0.24.2 (postinstall: node install.js)
    npm warn allow-scripts
    npm warn allow-scripts Run npm approve-scripts --allow-scripts-pending to review, or npm approve-scripts <pkg> to allow.

Command: npm run build
Exit code: 0

Exact output tail:

    > gormlin-frontend@0.0.0 build
    > vite build

    vite v6.0.7 building for production...
    transforming...
    ✓ 26 modules transformed.
    rendering chunks...
    computing gzip size...
    dist/index.html                  0.32 kB │ gzip:  0.23 kB
    dist/assets/index-CoSBINf2.js  143.28 kB │ gzip: 46.11 kB
    ✓ built in 278ms

Command: npx tsc --noEmit
Exit code: 0

Exact output tail: no stdout or stderr.

No holds. npm install reported the audit count shown above; no audit fix was run.
