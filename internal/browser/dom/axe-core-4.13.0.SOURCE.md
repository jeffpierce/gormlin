# Bundled axe-core browser build

- Package: `axe-core@4.13.0` from `https://registry.npmjs.org/axe-core/-/axe-core-4.13.0.tgz`
- Bundled file: `package/axe.min.js`, copied byte-for-byte to `axe-core-4.13.0.min.js`
- SHA-256: `c24f097bd2f451d4f933e8bc7d8d539f8672a2ebcb5cc9f9f3eec8ca9470a0c1`
- License: MPL 2.0; original `LICENSE` and `LICENSE-3RD-PARTY.txt` are alongside the bundle.
- Source and documentation: `https://github.com/dequelabs/axe-core/tree/v4.13.0`

The Go `embed` directive includes this asset in the packaged Gormlin binary.
The browser audit invokes it through the pinned local CEF renderer IPC path;
runtime loading never contacts the registry, GitHub, or a CDN.

## Maintained local patch (AXE-R360-001)

The original upstream checksum above identifies the unpatched input. The embedded build advances contenteditable inheritance from each current ancestor, recognizes plaintext-only and case-insensitive enumerated tokens. It no longer repeats the original candidate parent.

Patched SHA-256: 6d351ad4b851e6b8d049589ccbb00ae50dcd2fc913bbf4de1c0e173f507ed867
