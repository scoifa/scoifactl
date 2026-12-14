package node

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"
)

type OfflineReport struct {
	Filesystem             string            `json:"filesystem"`
	Device                 string            `json:"device"`
	MountedReadOnly        bool              `json:"mountedReadOnly"`
	Generation             string            `json:"generation"`
	SystemResolved         bool              `json:"systemResolved"`
	WiFiProfiles           int               `json:"wifiProfiles"`
	WiFiInsecureModes      int               `json:"wifiInsecureModes"`
	WiFiNonRootOwners      int               `json:"wifiNonRootOwners"`
	SSHServicePresent      bool              `json:"sshServicePresent"`
	SSHEnabledOnBoot       bool              `json:"sshEnabledOnBoot"`
	SSHConfig              map[string]string `json:"sshConfig"`
	SSHConfigConditional   bool              `json:"sshConfigConditional"`
	AuthorizedKeys         []string          `json:"authorizedKeyFingerprints"`
	HostKeys               []string          `json:"hostKeyFingerprints"`
	FirewallArtifacts      []string          `json:"firewallArtifacts"`
	FirewallRules          FirewallRules     `json:"firewallRules"`
	CommissioningOverrides []string          `json:"commissioningOverrides"`
	Journal                JournalReport     `json:"journal"`
}

type mountInfo struct {
	device     string
	filesystem string
	readOnly   bool
}

func InspectMount(ctx context.Context, selected string) (OfflineReport, error) {
	absolute, err := filepath.Abs(selected)
	if err != nil {
		return OfflineReport{}, err
	}
	location, err := filepath.EvalSymlinks(absolute)
	if err != nil || location == "/" {
		return OfflineReport{}, errors.New("select a mounted installation other than the live root")
	}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return OfflineReport{}, errors.New("cannot read Linux mount information")
	}
	mount, ok := findMount(string(mounts), location)
	if !ok {
		return OfflineReport{}, errors.New("--root must identify the root of a mounted filesystem")
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		return OfflineReport{}, errors.New("cannot open the selected mounted root")
	}
	defer root.Close()
	guest, guestErr := root.Stat(".")
	workstation, workErr := os.Stat("/")
	if guestErr != nil || workErr != nil || os.SameFile(guest, workstation) {
		return OfflineReport{}, errors.New("select a mounted installation other than the live root")
	}
	return inspectInstallation(ctx, root, mount)
}

func findMount(mounts, location string) (mountInfo, bool) {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var found mountInfo
	for line := range strings.Lines(mounts) {
		left, right, ok := strings.Cut(line, " - ")
		fields, source := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 6 || len(source) < 3 || unescape.Replace(fields[4]) != location {
			continue
		}
		found = mountInfo{
			device: fields[2], filesystem: source[0],
			readOnly: strings.HasPrefix(fields[5]+",", "ro,") || strings.HasPrefix(source[2]+",", "ro,"),
		}
	}
	return found, found.filesystem != ""
}

// resolve interprets absolute guest symlinks from root. os.Root confines the
// final open even if the tree changes after resolution.
func resolve(root *os.Root, logical string) (string, error) {
	remaining := strings.Split(logical, "/")
	var resolved []string
	links := 0
	for len(remaining) > 0 {
		part := remaining[0]
		remaining = remaining[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if len(resolved) == 0 {
				return "", errors.New("guest path escapes root")
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		candidate := strings.Join(append(resolved, part), "/")
		info, err := root.Lstat(candidate)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			resolved = append(resolved, part)
			continue
		}
		links++
		if links > 40 {
			return "", errors.New("too many guest symlinks")
		}
		target, err := root.Readlink(candidate)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(target, "/") {
			resolved = nil
		}
		remaining = append(strings.Split(target, "/"), remaining...)
	}
	if len(resolved) == 0 {
		return ".", nil
	}
	return strings.Join(resolved, "/"), nil
}

func openRegular(root *os.Root, logical string) (*os.File, error) {
	name, err := resolve(root, logical)
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("guest path is not a regular file")
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("guest path is not a regular file")
	}
	return file, nil
}

func readGuest(root *os.Root, logical string) (string, error) {
	file, err := openRegular(root, logical)
	if err != nil {
		return "", err
	}
	defer file.Close()
	const maxBytes = 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if len(data) > maxBytes {
		return "", errors.New("guest file exceeds diagnostic limit")
	}
	return string(data), err
}

func listGuest(root *os.Root, logical string) []fs.DirEntry {
	name, err := resolve(root, logical)
	if err != nil {
		return nil
	}
	entries, _ := fs.ReadDir(root.FS(), name)
	return entries
}

func guestExists(root *os.Root, logical string) bool {
	_, err := resolve(root, logical)
	return err == nil
}

var generationPattern = regexp.MustCompile(`^system-([0-9]+)-link$`)

func inspectInstallation(ctx context.Context, root *os.Root, mount mountInfo) (OfflineReport, error) {
	release, err := readGuest(root, "/etc/os-release")
	if err != nil || (!strings.Contains("\n"+release+"\n", "\nID=nixos\n") && !strings.Contains("\n"+release+"\n", "\nID=\"nixos\"\n")) {
		return OfflineReport{}, errors.New("the selected root does not have a readable NixOS os-release")
	}
	report := OfflineReport{
		Filesystem: mount.filesystem, Device: mount.device, MountedReadOnly: mount.readOnly,
		Generation: "unknown", SSHConfig: map[string]string{},
		AuthorizedKeys: []string{}, HostKeys: []string{}, FirewallArtifacts: []string{}, CommissioningOverrides: []string{},
	}
	const profile = "nix/var/nix/profiles/system"
	if target, err := root.Readlink(profile); err == nil {
		if parts := generationPattern.FindStringSubmatch(path.Base(target)); len(parts) == 2 {
			report.Generation = parts[1]
		}
	}
	if resolved, err := resolve(root, profile); err == nil {
		report.SystemResolved = strings.HasPrefix(resolved, "nix/store/") && guestExists(root, path.Join(resolved, "init"))
	}
	report.WiFiProfiles, report.WiFiInsecureModes, report.WiFiNonRootOwners = checkWiFi(root)
	sshConfig, err := readGuest(root, "/etc/ssh/sshd_config")
	if err == nil {
		report.SSHConfig, report.SSHConfigConditional = parseSSHConfig(sshConfig)
	}
	report.SSHServicePresent = guestExists(root, "/etc/systemd/system/sshd.service")
	report.SSHEnabledOnBoot = guestExists(root, "/etc/systemd/system/multi-user.target.wants/sshd.service") ||
		guestExists(root, "/etc/systemd/system/sockets.target.wants/sshd.socket")
	report.AuthorizedKeys, report.HostKeys = keyFingerprints(root)
	for artifact, logical := range map[string]string{
		"firewall unit": "/etc/systemd/system/firewall.service", "nftables unit": "/etc/systemd/system/nftables.service",
		"nftables configuration": "/etc/nftables.conf",
	} {
		if guestExists(root, logical) {
			report.FirewallArtifacts = append(report.FirewallArtifacts, artifact)
		}
	}
	sort.Strings(report.FirewallArtifacts)
	report.FirewallRules = readFirewallRules(root)
	for name, directory := range map[string]string{
		"SSH configuration fragments": "/etc/ssh/sshd_config.d", "SSH unit overrides": "/etc/systemd/system/sshd.service.d",
		"firewall unit overrides": "/etc/systemd/system/firewall.service.d", "runtime unit overrides": "/run/systemd/system",
	} {
		if len(listGuest(root, directory)) > 0 {
			report.CommissioningOverrides = append(report.CommissioningOverrides, name)
		}
	}
	sort.Strings(report.CommissioningOverrides)
	report.Journal = checkJournal(ctx, root)
	return report, nil
}

func checkWiFi(root *os.Root) (profiles, insecureModes, nonRootOwners int) {
	for directory, extensions := range map[string][]string{
		"/etc/NetworkManager/system-connections": {".nmconnection"}, "/var/lib/NetworkManager/system-connections": {".nmconnection"},
		"/var/lib/iwd": {".psk", ".8021x", ".open"},
	} {
		for _, entry := range listGuest(root, directory) {
			for _, extension := range extensions {
				if !strings.HasSuffix(entry.Name(), extension) {
					continue
				}
				profiles++
				resolved, err := resolve(root, path.Join(directory, entry.Name()))
				if err != nil {
					insecureModes++
					continue
				}
				info, err := root.Lstat(resolved)
				if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
					insecureModes++
				}
				if err == nil {
					if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != 0 {
						nonRootOwners++
					}
				}
			}
		}
	}
	return profiles, insecureModes, nonRootOwners
}

func parseSSHConfig(config string) (map[string]string, bool) {
	policy := map[string]string{}
	conditional := false
	for line := range strings.Lines(config) {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(strings.Replace(line, "=", " ", 1))
		if len(fields) < 2 {
			continue
		}
		key, value := strings.ToLower(fields[0]), strings.ToLower(fields[1])
		if key == "match" {
			return policy, true
		}
		if key == "include" {
			conditional = true
		}
		if _, found := policy[key]; found {
			continue
		}
		switch key {
		case "permitrootlogin":
			switch value {
			case "forced-commands-only", "prohibit-password", "without-password", "yes", "no":
				policy[key] = value
			default:
				policy[key] = "unrecognized"
			}
		case "passwordauthentication", "kbdinteractiveauthentication", "pubkeyauthentication":
			if value != "yes" && value != "no" {
				value = "unrecognized"
			}
			policy[key] = value
		}
	}
	return policy, conditional
}

func keyFingerprints(root *os.Root) (authorized, hosts []string) {
	users := []string{"/root/.ssh/authorized_keys"}
	for _, entry := range listGuest(root, "/home") {
		users = append(users, path.Join("/home", entry.Name(), ".ssh", "authorized_keys"))
	}
	for _, entry := range listGuest(root, "/etc/ssh/authorized_keys.d") {
		users = append(users, path.Join("/etc/ssh/authorized_keys.d", entry.Name()))
	}
	var public []string
	for _, entry := range listGuest(root, "/etc/ssh") {
		if strings.HasPrefix(entry.Name(), "ssh_host_") && strings.HasSuffix(entry.Name(), "_key.pub") {
			public = append(public, path.Join("/etc/ssh", entry.Name()))
		}
	}
	return fingerprints(root, users), fingerprints(root, public)
}

func fingerprints(root *os.Root, files []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, file := range files {
		content, err := readGuest(root, file)
		if err != nil {
			continue
		}
		for line := range strings.Lines(content) {
			key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
			if err != nil {
				continue
			}
			fingerprint := ssh.FingerprintSHA256(key)
			if !seen[fingerprint] {
				seen[fingerprint] = true
				result = append(result, fingerprint)
			}
		}
	}
	sort.Strings(result)
	return result
}
