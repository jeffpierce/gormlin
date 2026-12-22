package sandbox

func projectRuntimeMounts() []projectMount {
	return append(runtimeMounts([]string{
		"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/lib", "/usr/libexec", "/usr/include",
		"/System/Library", "/Library/Apple/usr", "/Library/Developer/CommandLineTools",
		"/Applications/Xcode.app/Contents/Developer",
		"/usr/local/bin", "/usr/local/lib", "/usr/local/include", "/usr/local/go", "/usr/local/Cellar",
		"/opt/homebrew/bin", "/opt/homebrew/lib", "/opt/homebrew/opt", "/opt/homebrew/Cellar",
		"/usr/share/git-core", "/usr/share/locale", "/usr/share/terminfo", "/usr/share/zoneinfo",
		"/etc/hosts", "/etc/localtime", "/etc/paths", "/etc/paths.d", "/etc/resolv.conf", "/etc/ssl/cert.pem",
	}), projectGoMounts()...)
}
