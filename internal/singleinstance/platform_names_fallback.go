//go:build !darwin && !linux

package singleinstance

func platformNamesFor(string) (Names, bool) { return Names{}, false }
