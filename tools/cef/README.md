# CEF pin maintenance

`pin.json` is the single checked-in source for the selected CEF/Chromium/API
versions, official per-platform minimal archives, archive hashes and sizes,
and the exact CEF LICENSE/CREDITS bytes used by packaging. Fetchers, builds and
package manifests consume this metadata. Compile SDKs are staged side by side
in the platform user cache under the exact artifact name. Older SDKs remain
available there; changing the pin does not overwrite or require deleting them.
Build wrappers pass the selected SDK include directory and an archive-SHA-256
compile-cache salt.

Use these commands from the repository root:

```sh
node tools/cef/pin.mjs report
node tools/cef/pin.mjs review
node tools/cef/pin.mjs sdk-cache-path windows-x64
node tools/cef/pin.mjs verify-sdk windows-x64 "<path printed above>"
node tools/cef/pin.mjs verify-archive windows-x64 /path/to/cef-archive.tar.bz2
```

`review` reads the official CEF build index and Google Chrome desktop stable
release page. It only reports recognized artifact names and bulletin details;
it does not infer that a Chrome CVE applies to CEF or that an available CEF
build is supported. The maintainer must record applicability/disposition for
the pinned Chromium line from the upstream release material and CEF changes.
`pin.json` deliberately keeps the current advisory review open.

An SDK fetch verifies the archive SHA-1, SHA-256 and byte count, then validates
the extracted artifact marker, archive-SHA-256 marker, `CEF_API_VERSION_LAST`,
and authentic notice hashes before promoting the SDK into its immutable
artifact-keyed cache. Existing or linked entries are preserved and rejected;
the selected SDK is passed directly to CGO without replacing a shared logical
path. A data-derived `-D` flag changes the Go build-cache key when the archive
pin changes. Runtime output remains staged beside the selected product output.

Changing the metadata is not a qualification decision. A future milestone
must retain the accepted ADR-0004 A4-01 gate and run the actual product trusted
input qualification on the new Chrome-bootstrap line, along with the other
platform/package/operator acceptance required by the product plan. Fetch,
compile, package, or this report command never clears that gate. Current state:
CEF 154 / Chromium 154.0.8037.98 / API 15400 is an engineering pin with A4-01
`not-qualified` and advisory applicability `open`.
