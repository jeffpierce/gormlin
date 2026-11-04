//go:build !darwin

package main

// secureCaptureWholeWindow is true off macOS: Windows excludes only top-level
// windows from capture (SetWindowDisplayAffinity fails on a child window), so
// the whole Gormlin window is excluded while a secure tab is on stage; per-tab
// exclusion on Windows is after 1.0 (Jeff 2026-11-04, jeff:185). Linux reports
// the exclusion unsupported.
const secureCaptureWholeWindow = true
