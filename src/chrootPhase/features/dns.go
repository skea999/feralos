package features

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
	"strings"
)

// DNS — the dns variable (ADR-023): encrypted (dnscrypt-proxy, DoH/DNSCrypt
// on 127.0.0.1:53) vs plain resolv.conf with explicit nameservers.
// ONE package when encrypted: dnscrypt-proxy from Alpine — it ships its own
// complete default config (/etc/dnscrypt-proxy/dnscrypt-proxy.toml: listen
// 127.0.0.1:53, DoH+DNSCrypt, bootstrap IPs, cache) and the OpenRC initd;
// no FeralOS config package (owner 2026-12-30: never a *-config key in
// internal_rules). The dinit unit comes from feralos-aports
// dnscrypt-proxy-dinit. Service enablement rides the internal_rules
// packageLogic key `dnscrypt-proxy: services: {"dnscrypt-proxy": "default"}`
// (applied in packages.go after the late feature append).
func DNSPackages(conf *config.Config) []string {
	if !conf.User.DNS.Encrypted {
		return nil
	}
	return []string{"dnscrypt-proxy"}
}

// SetupDNS writes the final /etc/resolv.conf and neutralizes NetworkManager
// DNS management when NM is installed (desktop only):
//   - encrypted: nameserver 127.0.0.1 (dnscrypt-proxy loopback stub)
//   - plain:     nameserver lines from dns.nameservers
//   - NM present (/etc/NetworkManager/NetworkManager.conf exists in the
//     chroot): drop-in /etc/NetworkManager/conf.d/99-feralos-dns.conf with
//     dns=none + rc-manager=unmanaged, so NM never rewrites resolv.conf on
//     DHCP renewals (applies to both modes).
//
// Called after desktops.Setup (last writer of resolv.conf).
func SetupDNS(conf *config.Config) error {
	chroot := conf.Internal.ChrootDir

	var content string
	if conf.User.DNS.Encrypted {
		content = "nameserver 127.0.0.1\n"
	} else {
		var b strings.Builder
		for _, ns := range conf.User.DNS.Nameservers {
			b.WriteString("nameserver " + strings.TrimSpace(ns) + "\n")
		}
		content = b.String()
	}
	if err := shell.WriteFile(chroot, "/etc/resolv.conf", []byte(content), 0644); err != nil {
		return fmt.Errorf("failed to write resolv.conf: %w", err)
	}
	if conf.User.DNS.Encrypted {
		fmt.Println("[INFO] DNS: encrypted via dnscrypt-proxy (resolv.conf → 127.0.0.1)")
	} else {
		fmt.Printf("[INFO] DNS: plain nameservers %s\n", strings.Join(conf.User.DNS.Nameservers, ", "))
	}

	// udhcpc (ifupdown-ng DHCP, busybox default.script): the script sources
	// /etc/udhcpc/udhcpc.conf and RESOLV_CONF=no disables its resolv.conf
	// rewrite — without it every DHCP boot/renew overwrites the installer's
	// resolv.conf with DHCP-provided nameservers (verified in the harness:
	// 10.0.2.3 came back after install on both modes). Applies to all
	// installs; overwrites the commented busybox template.
	udhcpcConf := "# Written by FeralOS installer (ADR-023): DHCP must not\n" +
		"# overwrite /etc/resolv.conf — the installer owns DNS.\n" +
		"RESOLV_CONF=no\n"
	if err := shell.WriteFile(chroot, "/etc/udhcpc/udhcpc.conf", []byte(udhcpcConf), 0644); err != nil {
		return fmt.Errorf("failed to write udhcpc.conf: %w", err)
	}

	// NetworkManager present (desktop): the installer owns resolv.conf —
	// NM must not manage/rewrite it (dns=none + rc-manager=unmanaged).
	// Detection = the config DIR (Alpine ships NO /etc/NetworkManager/
	// NetworkManager.conf; its config lives in conf.d/10-manage.conf — the
	// first harness run proved the file probe never matched).
	if _, err := shell.ExecSilent(chroot, "test -d /etc/NetworkManager"); err == nil {
		nmConf := "[main]\ndns=none\nrc-manager=unmanaged\n"
		if err := shell.WriteFile(chroot, "/etc/NetworkManager/conf.d/99-feralos-dns.conf", []byte(nmConf), 0644); err != nil {
			return fmt.Errorf("failed to write NetworkManager DNS drop-in: %w", err)
		}
		fmt.Println("[INFO] NetworkManager present: DNS management disabled (99-feralos-dns.conf)")
	}
	return nil
}
