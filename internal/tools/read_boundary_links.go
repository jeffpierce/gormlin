package tools

import "os"

// ReadPathHardLinkUnproven is a file with several names (hard links) that
// could not be shown not to be a credential file.
const ReadPathHardLinkUnproven = "hard_link_unproven"

const hardLinkUnprovenWords = " has other names (hard links) that could not be checked against the credential locations"

// confirmNotCredentialLink refuses an open file that is also a file in a
// credential location: a hard link there has an ordinary path here, so only
// the file's identity tells. A file with one name costs one metadata read;
// having several names (package caches do) is not by itself a reason to
// refuse. A comparison that cannot be completed is a refusal with its cause.
func (b *ReadBoundary) confirmNotCredentialLink(file *os.File, raw string, verdict ReadVerdict) (ReadVerdict, bool) {
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		return verdict, true
	}
	class := ""
	if err == nil {
		class, err = b.credentialLinkClass(file)
	}
	if err != nil {
		return ReadVerdict{Path: verdict.Path, PathClass: ReadPathHardLinkUnproven, Rule: ReadRuleCredential,
			Cause:  "the opened file's hard links were not all compared with the credential locations: " + err.Error(),
			Reason: readRefusalPrefix + "no credential locations, and " + quoted(raw) + hardLinkUnprovenWords}, false
	}
	if class == "" {
		return verdict, true
	}
	return ReadVerdict{Path: verdict.Path, PathClass: class, Rule: ReadRuleCredential,
		Cause: "the opened file is a hard link to a file inside a credential location (" + class + ")",
		Reason: readRefusalPrefix + "no credential locations, and " + quoted(raw) + " is a hard link to a file inside one (" +
			credentialClassWords(class) + ")"}, false
}
