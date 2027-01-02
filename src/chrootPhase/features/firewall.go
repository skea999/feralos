package features

import (
	"feralos/src/utils/config"
	"feralos/src/utils/shell"
	"fmt"
)

// Firewall — the Firewall nested variables block (ADR-021): the nftables
// host firewall uses Alpine's own `nftables` package and shipped
// /etc/nftables.nft unchanged. No firewalld daemon, no iptables service.
//
// The package is rules-driven like every other package: packageLogic
// `nftables` enables the `nftables` service in both inits.
//
// `firewall.allowSsh` is variable-dependent, so the SSH exception is the one
// piece written by the installer: Alpine's default ruleset drops inbound
// traffic and has no SSH rule. The file lands in the directory Alpine's
// /etc/nftables.nft already includes (/etc/nftables.d/*.nft).
const firewallSSHRuleFile = "/etc/nftables.d/10-allow-ssh.nft"

const firewallSSHRule = `add rule inet filter input tcp dport 22 accept comment "FeralOS: allow SSH"
`

// FirewallPackages returns the APK packages needed for the nftables firewall.
func FirewallPackages(conf *config.Config) []string {
	if !conf.User.Firewall.Enable {
		return nil
	}
	// Alpine's nftables package ships /etc/nftables.nft and creates
	// /etc/nftables.d/; the dinit conversion adds nftables-dinit from
	// nftables-openrc. netfilter-config adds the rate-limited blocked-packet
	// logging drop-in. netfilter-dns-config is the static drop-in blocking
	// plaintext DNS egress (UDP/TCP 53): installed ONLY when encrypted DNS
	// is active — plain mode keeps direct port-53 egress to configured
	// nameservers (ADR-013 package selection, ADR-023). No firewalld, no
	// iptables, no custom ruleset package.
	pkgs := []string{"nftables", "netfilter-config"}
	if conf.User.DNS.Encrypted {
		pkgs = append(pkgs, "netfilter-dns-config")
	}
	return pkgs
}

// SetupFirewall applies the Firewall variables inside the chroot.
// The base ruleset and the static DNS-egress drop-in are package-shipped
// (netfilter-dns-config selected by FirewallPackages); only the optional
// SSH exception is installer-written (because it is variables-dependent).
func SetupFirewall(conf *config.Config) error {
	if !conf.User.Firewall.Enable {
		fmt.Println("[INFO] Firewall disabled, skipping...")
		return nil
	}

	if conf.User.Firewall.AllowSsh {
		chroot := conf.Internal.ChrootDir
		if err := shell.WriteFile(chroot, firewallSSHRuleFile, []byte(firewallSSHRule), 0644); err != nil {
			return fmt.Errorf("failed to write firewall SSH rule: %w", err)
		}
		fmt.Println("[INFO] firewall: SSH port allowed (firewall.allowSsh=true).")
	} else {
		fmt.Println("[INFO] firewall: SSH port NOT allowed (firewall.allowSsh=false).")
	}
	if conf.User.DNS.Encrypted {
		fmt.Println("[INFO] firewall: plaintext DNS egress blocked (netfilter-dns-config, UDP/TCP 53 except loopback + dnscrypt-proxy bootstrap).")
	}
	return nil
}
