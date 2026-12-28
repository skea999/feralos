package features

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"feralos/src/utils/config"
)

func TestFirewallGatePackages(t *testing.T) {
	off := &config.Config{}
	if got := FirewallPackages(off); got != nil {
		t.Fatalf("Firewall off = %v, want nil", got)
	}

	on := &config.Config{}
	on.User.Firewall.Enable = true
	got := FirewallPackages(on)
	if len(got) != 1 || got[0] != "nftables" {
		t.Fatalf("Firewall on = %v, want [nftables]", got)
	}
}

func TestSetupFirewallSSHRule(t *testing.T) {
	cases := []struct {
		name     string
		enable   bool
		allowSSH bool
		wantFile bool
		wantSnip string
	}{
		{name: "disabled writes nothing", enable: false, allowSSH: true},
		{name: "enabled without ssh writes nothing", enable: true, allowSSH: false},
		{name: "enabled with ssh writes drop-in", enable: true, allowSSH: true, wantFile: true, wantSnip: "tcp dport 22 accept"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chroot := t.TempDir()
			conf := &config.Config{}
			conf.Internal.ChrootDir = chroot
			conf.User.Firewall.Enable = tc.enable
			conf.User.Firewall.AllowSsh = tc.allowSSH

			if err := SetupFirewall(conf); err != nil {
				t.Fatalf("SetupFirewall: %v", err)
			}
			path := filepath.Join(chroot, firewallSSHRuleFile)
			data, err := os.ReadFile(path)
			if tc.wantFile {
				if err != nil {
					t.Fatalf("read SSH drop-in: %v", err)
				}
				if !strings.Contains(string(data), tc.wantSnip) {
					t.Fatalf("SSH drop-in = %q, want substring %q", string(data), tc.wantSnip)
				}
				return
			}
			if err == nil {
				t.Fatalf("SSH drop-in exists, want absent: %q", string(data))
			}
		})
	}
}
