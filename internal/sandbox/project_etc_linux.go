package sandbox

import (
	"path/filepath"
	"slices"
)

// systemSignInPlaces are the places of systemSignIns, and where a place is a
// link, also what it leads to. A folder the person added stays open.
func systemSignInPlaces(added []string) []string {
	var out []string
	for _, place := range systemSignIns {
		out = append(out, place.path)
	}
	for _, path := range out {
		if real, err := filepath.EvalSymlinks(path); err == nil && !belowAny(out, real) {
			out = append(out, real)
		}
	}
	return slices.DeleteFunc(out, func(path string) bool {
		return slices.ContainsFunc(added, func(folder string) bool { return within(path, folder) })
	})
}

func isSystemSignIn(path string) bool {
	return slices.ContainsFunc(systemSignIns, func(place struct{ path, holds string }) bool { return place.path == path })
}

// systemSignIns are the places among the installed programs and in /etc that
// hold sign-ins or keys, each with what it holds. A Project command sees /etc
// without them. Most are closed to an ordinary user already; many people open
// them for their own tools.
var systemSignIns = []struct{ path, holds string }{
	{"/etc/shadow", "password hashes"},
	{"/etc/shadow-", "password hashes"},
	{"/etc/gshadow", "password hashes"},
	{"/etc/gshadow-", "password hashes"},
	{"/etc/security/opasswd", "old password hashes"},
	{"/etc/krb5.keytab", "Kerberos keys"},
	{"/etc/sssd", "directory service passwords"},
	{"/etc/openldap", "directory service passwords"},
	{"/etc/ldap", "directory service passwords"},
	{"/etc/ldap.conf", "directory service passwords"},
	{"/etc/credstore", "systemd credentials"},
	{"/etc/credstore.encrypted", "systemd credentials"},

	{"/etc/environment", "machine-wide variables, where API keys are kept"},
	{"/etc/environment.d", "machine-wide variables, where API keys are kept"},
	{"/etc/profile.d", "machine-wide variables, where API keys are kept"},
	{"/etc/security/pam_env.conf", "machine-wide variables, where API keys are kept"},

	{"/etc/ssl/private", "private TLS keys"},
	{"/etc/pki/tls/private", "private TLS keys"},
	{"/etc/pki/consumer", "subscription keys"},
	{"/etc/pki/entitlement", "subscription keys"},
	{"/etc/letsencrypt", "private TLS keys"},
	{"/etc/ssh", "host keys"},

	{"/etc/NetworkManager", "Wi-Fi and VPN passwords"},
	{"/etc/netplan", "Wi-Fi passwords"},
	{"/etc/wpa_supplicant", "Wi-Fi passwords"},
	{"/etc/ppp", "dial-in and VPN passwords"},
	{"/etc/wireguard", "VPN keys"},
	{"/etc/openvpn", "VPN keys"},
	{"/etc/ipsec.d", "VPN keys"},
	{"/etc/ipsec.secrets", "VPN passwords"},
	{"/etc/swanctl", "VPN keys"},

	{"/etc/docker", "registry sign-ins and TLS keys"},
	{"/etc/containers/auth.json", "registry sign-ins"},
	{"/etc/kubernetes", "cluster keys"},
	{"/etc/rancher", "cluster keys"},

	{"/etc/apt/auth.conf", "package repository passwords"},
	{"/etc/apt/auth.conf.d", "package repository passwords"},
	{"/etc/yum.repos.d", "package repository passwords"},
	{"/etc/gitconfig", "git settings, which can hold sign-in tokens"},
	{"/etc/npmrc", "npm tokens"},
	{"/usr/etc/npmrc", "npm tokens"},
	{"/usr/local/etc/npmrc", "npm tokens"},
	{"/etc/pip.conf", "package index addresses, which can hold a password"},
	{"/etc/maven/settings.xml", "Maven repository passwords"},
	{"/etc/curlrc", "proxy and site passwords"},
	{"/etc/wgetrc", "proxy and site passwords"},

	{"/etc/boto.cfg", "cloud keys"},
	{"/etc/s3cfg", "cloud keys"},
	{"/etc/passwd-s3fs", "cloud keys"},
	{"/etc/rclone.conf", "cloud keys"},
	{"/etc/fstab", "passwords of network drives"},
	{"/etc/samba", "passwords of network drives"},
	{"/etc/my.cnf", "database passwords"},
	{"/etc/my.cnf.d", "database passwords"},
	{"/etc/mysql", "database passwords"},
	{"/etc/odbc.ini", "database passwords"},
	{"/etc/msmtprc", "mail passwords"},
	{"/etc/ssmtp", "mail passwords"},
	{"/etc/exim4", "mail passwords"},
	{"/etc/postfix", "mail passwords"},
}
