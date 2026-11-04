package main

// secureCaptureWholeWindow is false on macOS: each secure page has its own
// NSWindow with NSWindowSharingNone (shim_mac_page_window_darwin.m), so a
// screen share shows Gormlin with only the secure page blank (Jeff 2026-11-04,
// jeff:185: "Mac per-tab, Windows later").
const secureCaptureWholeWindow = false
