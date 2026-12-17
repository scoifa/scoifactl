package node

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestInspectGuestNftablesRules(t *testing.T) {
	contents, err := os.ReadFile("testdata/nixos-firewall.nft")
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	fixtureFile(t, directory, "etc/os-release", "ID=nixos\n", 0o644)
	fixtureFile(t, directory, "nix/store/example-unit/nftables.service", `[Service]
ExecStart=/nix/store/example-nftables-ensure-deletions
ExecStart=@/nix/store/example-nftables-rules nftables-rules
`, 0o644)
	fixtureLink(t, directory, "/nix/store/example-unit/nftables.service", "etc/systemd/system/nftables.service")
	fixtureFile(t, directory, "nix/store/example-pinned-nftables-rules", string(contents), 0o644)
	fixtureLink(t, directory, "/nix/store/example-pinned-nftables-rules", "nix/store/example-nftables-rules")
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	report, err := inspectInstallation(context.Background(), root, mountInfo{filesystem: "ext4"})
	if err != nil {
		t.Fatal(err)
	}
	want := FirewallRules{Backend: "nixos-nftables", InputChainHook: true, DefaultDenyChain: true,
		DefaultSSHPortAcceptRules: 2, DefaultSSHPortRulesWithoutInterface: 1}
	if report.FirewallRules != want {
		t.Fatalf("firewall indicators = %+v, want %+v", report.FirewallRules, want)
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"private-fixture", "192.0.2.44", "tcp dport", "synthetic rule", "example-pinned-nftables-rules"} {
		if strings.Contains(string(data), private) {
			t.Errorf("report exposed fixture data %q", private)
		}
	}
	if err := root.Remove("nix/store/example-nftables-rules"); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	fixtureFile(t, outside, "outside.nft", string(contents), 0o644)
	fixtureLink(t, directory, outside+"/outside.nft", "nix/store/example-nftables-rules")
	if got := readFirewallRules(root); got != (FirewallRules{Backend: "unrecognized"}) {
		t.Fatalf("recognized rules outside the guest root: %+v", got)
	}
}

func TestNftablesLimitedIndicators(t *testing.T) {
	contents, err := os.ReadFile("testdata/nixos-firewall.nft")
	if err != nil {
		t.Fatal(err)
	}
	withoutPolicy := strings.Replace(string(contents), " policy drop;", "", 1)
	rules := parseNftablesRules(withoutPolicy)
	if rules.Backend != "nixos-nftables" || !rules.InputChainHook || rules.DefaultDenyChain {
		t.Errorf("incorrect results without policy: %+v", rules)
	}
	unknown := strings.Replace(string(contents), "table inet nixos-fw", "table inet custom", 1)
	if got := parseNftablesRules(unknown); got != (FirewallRules{Backend: "unrecognized"}) {
		t.Errorf("unknown layout reported unexpected indicators: %+v", got)
	}
}
