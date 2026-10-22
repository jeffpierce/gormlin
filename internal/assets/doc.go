// Package assets embeds the built frontend bundle and serves it to the shell
// surface from inside the packaged binary. Its contract is that the running
// executable is self-contained — F01's exit state requires the exact packaged
// host to open the composer, so no asset may be read from a developer's source
// tree, a sibling repository, or the network at runtime. It serves bytes and
// content types only: it holds no operator state, mints no identity, and makes
// no decision an authority could observe.
//
// Debug module name: seam.ModuleAssets. Implements no seam interface.
package assets
