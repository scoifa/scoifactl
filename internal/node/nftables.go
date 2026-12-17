package node

import (
	"path"
	"regexp"
	"strings"
)

var (
	nftQuotedTextOrComment = regexp.MustCompile(`"(?:\\.|[^"\\\n])*"|#[^\n]*`)
	nftGeneratedTCPRule    = regexp.MustCompile(`^(iifname \S+ )?tcp dport \{ (\d+(?:-\d+)?(?:, \d+(?:-\d+)?)*) \} accept(?: comment "")?$`)
)

func isNftablesRulesPath(rulesPath string) bool {
	return path.Dir(rulesPath) == "/nix/store" && strings.HasSuffix(rulesPath, "-nftables-rules")
}

// parseNftablesRules recognizes the table and chains emitted by the pinned
// NixOS firewall module. It reports only indicators from this saved ruleset.
func parseNftablesRules(script string) FirewallRules {
	clean := nftQuotedTextOrComment.ReplaceAllStringFunc(script, func(token string) string {
		if strings.HasPrefix(token, `"`) {
			return `""`
		}
		return ""
	})
	table := nftBlock(strings.Split(clean, "\n"), "table inet nixos-fw {")
	input := nftBlock(table, "chain input {")
	allow := nftBlock(table, "chain input-allow {")
	if input == nil || allow == nil {
		return FirewallRules{Backend: "unrecognized"}
	}

	rules := FirewallRules{Backend: "nixos-nftables"}
	for _, line := range input {
		for statement := range strings.SplitSeq(line, ";") {
			statement = strings.TrimSpace(statement)
			rules.InputChainHook = rules.InputChainHook || strings.HasPrefix(statement, "type filter hook input priority ")
			rules.DefaultDenyChain = rules.DefaultDenyChain || statement == "policy drop"
		}
	}
	for _, line := range allow {
		if match := nftGeneratedTCPRule.FindStringSubmatch(line); match != nil {
			ports := strings.ReplaceAll(strings.ReplaceAll(match[2], " ", ""), "-", ":")
			if includesPort(ports, 22) {
				rules.DefaultSSHPortAcceptRules++
				if match[1] == "" {
					rules.DefaultSSHPortRulesWithoutInterface++
				}
			}
		}
	}
	return rules
}

// nftBlock selects a single named top-level block from already redacted
// lines. Set literals and other nested blocks still contribute to depth.
func nftBlock(lines []string, header string) []string {
	var body []string
	depth := 0
	collect := false
	for _, raw := range lines {
		line := strings.Join(strings.Fields(raw), " ")
		if depth == 0 && line == header {
			if body != nil {
				return nil
			}
			body = []string{}
			collect = true
			depth++
			continue
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if depth < 0 {
			return nil
		}
		if collect && depth == 0 {
			collect = false
		} else if collect {
			body = append(body, line)
		}
	}
	if depth != 0 {
		return nil
	}
	return body
}
