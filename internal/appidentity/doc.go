// Package appidentity reads and sets how Windows identifies the Gormlin
// process and its top-level window: the package identity a launcher can hand
// down, and the AppUserModelID the taskbar groups buttons by. Gormlin is an
// unpackaged desktop app, so any package identity it finds is inherited from
// whatever started it. Other platforms have no such identity; the package has
// no API there.
package appidentity
