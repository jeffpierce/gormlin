package sandbox

import "strings"

// Seatbelt matches resolved paths. Place protected locations after the read
// and write grants so a credential inside any granted root remains denied.
func sbplProfile(l launchSpec) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	if l.project != nil {
		b.WriteString("(deny file-read* file-map-executable)\n(allow file-read* file-map-executable ")
		for _, root := range l.writeRoots() {
			b.WriteString("(subpath " + sbplQuote(root) + ") ")
		}
		for _, mount := range l.project.readOnly {
			b.WriteString("(subpath " + sbplQuote(mount.real) + ") ")
		}
		b.WriteString("(literal \"/dev/null\") (literal \"/dev/zero\") (literal \"/dev/tty\") " +
			"(literal \"/dev/random\") (literal \"/dev/urandom\") (regex #\"^/dev/fd/\"))\n")
	}
	if !l.full {
		b.WriteString("(deny file-write*)\n(allow file-write* ")
		for _, p := range l.writeRoots() {
			b.WriteString("(subpath " + sbplQuote(p) + ") ")
		}
		b.WriteString("(literal \"/dev/null\") (literal \"/dev/zero\") (literal \"/dev/tty\") (regex #\"^/dev/fd/\"))\n")
	}
	if l.project != nil {
		for _, deny := range l.project.denied {
			b.WriteString("(deny file-read* file-write* file-map-executable (subpath " + sbplQuote(deny.Path) + "))\n")
		}
		// The keychain answers over mach, whatever the files say. trustd stays:
		// it checks certificates and hands out no secrets.
		b.WriteString("(deny mach-lookup (global-name \"com.apple.SecurityServer\") (global-name \"com.apple.secd\") (global-name \"com.apple.securityd.xpc\"))\n")
		// Agents listen on unix sockets. A command keeps those it can make
		// itself, name lookup and the system log.
		b.WriteString("(deny network-outbound (remote unix-socket))\n(allow network-outbound ")
		for _, root := range l.writeRoots() {
			b.WriteString("(remote unix-socket (subpath " + sbplQuote(root) + ")) ")
		}
		b.WriteString("(literal \"/private/var/run/mDNSResponder\") (literal \"/private/var/run/syslog\"))\n")
	} else {
		for _, m := range l.masked {
			b.WriteString("(deny file-read* file-write* (subpath " + sbplQuote(m) + "))\n")
		}
	}
	return b.String()
}

func sbplQuote(p string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(p) + "\""
}
