# Bundled axe-core browser build

- Package: `axe-core@4.13.0` from `https://registry.npmjs.org/axe-core/-/axe-core-4.13.0.tgz`
- Bundled file: `package/axe.min.js`, copied byte-for-byte to `axe-core-4.13.0.min.js`
- SHA-256: `c24f097bd2f451d4f933e8bc7d8d539f8672a2ebcb5cc9f9f3eec8ca9470a0c1`
- License: MPL 2.0; original `LICENSE` and `LICENSE-3RD-PARTY.txt` are alongside the bundle.
- Source and documentation: `https://github.com/dequelabs/axe-core/tree/v4.13.0`

The Go `embed` directive includes this asset in the packaged Gormlin binary.
The browser audit invokes it through the pinned local CEF renderer IPC path;
runtime loading never contacts the registry, GitHub, or a CDN.
