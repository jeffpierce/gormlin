# Design fonts

Unmodified Inter 400/500/600/700 and JetBrains Mono 400/500 font files from the
Google Fonts CSS endpoint requested verbatim by the supplied C2 sample:

https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500&display=swap

Retrieved September 20, 2026. The endpoint supplied Inter v20 and JetBrains Mono
v24 TrueType files. `src/tokens/fonts.css` bundles these through Vite; rendering
does not depend on a runtime CDN connection or locally installed fonts.

Both families use SIL Open Font License 1.1. Full licenses ship at
`public/licenses/fonts/Inter-OFL.txt` and `JetBrainsMono-OFL.txt`, copied from:

- https://raw.githubusercontent.com/google/fonts/main/ofl/inter/OFL.txt
- https://raw.githubusercontent.com/google/fonts/main/ofl/jetbrainsmono/OFL.txt
