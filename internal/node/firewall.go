package node

import (
	"os"
	"strconv"
	"strings"
)

type FirewallRules struct {
	Backend                             string `json:"backend"`
	InputChainHook                      bool   `json:"inputChainHook"`
	DefaultDenyChain                    bool   `json:"defaultDenyChain"`
	DefaultSSHPortAcceptRules           int    `json:"defaultSSHPortAcceptRules"`
	DefaultSSHPortRulesWithoutInterface int    `json:"defaultSSHPortRulesWithoutInterface"`
}

func readFirewallRules(root *os.Root) FirewallRules {
	rules := FirewallRules{Backend: "unrecognized"}
	if script, ok := readFirewallSource(root, "/etc/systemd/system/firewall.service", func(path string) bool {
		return strings.HasSuffix(path, "/bin/firewall-start")
	}); ok {
		rules = parseFirewallScript(script)
		if rules.Backend != "unrecognized" {
			return rules
		}
	}
	if script, ok := readFirewallSource(root, "/etc/systemd/system/nftables.service", isNftablesRulesPath); ok {
		if nftRules := parseNftablesRules(script); nftRules.Backend != "unrecognized" {
			return nftRules
		}
	}
	return rules
}

func readFirewallSource(root *os.Root, unitPath string, matches func(string) bool) (string, bool) {
	unit, err := readGuest(root, unitPath)
	if err != nil {
		return "", false
	}
	for line := range strings.Lines(unit) {
		if command, found := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); found {
			fields := strings.Fields(command)
			if len(fields) == 0 {
				continue
			}
			scriptPath := strings.TrimLeft(fields[0], "@-:+!")
			if !strings.HasPrefix(scriptPath, "/nix/store/") || !matches(scriptPath) {
				continue
			}
			script, err := readGuest(root, scriptPath)
			if err == nil {
				return script, true
			}
		}
	}
	return "", false
}

func parseFirewallScript(script string) FirewallRules {
	rules := FirewallRules{Backend: "unrecognized"}
	var fallthroughChain, refuseChain bool
	for line := range strings.Lines(script) {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "ip46tables" || fields[1] != "-A" {
			continue
		}
		chain, jump := fields[2], argument(fields, "-j")
		switch {
		case chain == "INPUT" && jump == "nixos-fw":
			rules.InputChainHook = true
		case chain == "nixos-fw" && jump == "nixos-fw-log-refuse":
			fallthroughChain = true
		case chain == "nixos-fw-refuse" && (jump == "DROP" || jump == "REJECT"):
			refuseChain = true
		case chain == "nixos-fw" && jump == "nixos-fw-accept" && argument(fields, "-p") == "tcp":
			if includesPort(argument(fields, "--dport"), 22) || includesPort(argument(fields, "--dports"), 22) {
				rules.DefaultSSHPortAcceptRules++
				if argument(fields, "-i") == "" {
					rules.DefaultSSHPortRulesWithoutInterface++
				}
			}
		}
	}
	if rules.InputChainHook {
		rules.Backend = "nixos-iptables"
	}
	rules.DefaultDenyChain = fallthroughChain && refuseChain
	return rules
}

func argument(fields []string, flag string) string {
	for i, field := range fields[:len(fields)-1] {
		if field == flag {
			return fields[i+1]
		}
	}
	return ""
}

func includesPort(value string, port int) bool {
	for part := range strings.SplitSeq(value, ",") {
		start, end, isRange := strings.Cut(strings.Trim(part, `"'`), ":")
		first, err := strconv.Atoi(start)
		if err != nil {
			continue
		}
		if !isRange && first == port {
			return true
		}
		if last, err := strconv.Atoi(end); isRange && err == nil && first <= port && port <= last {
			return true
		}
	}
	return false
}
