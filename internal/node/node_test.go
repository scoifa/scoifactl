package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func fixtureFile(t *testing.T, root, name, content string, mode os.FileMode) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func fixtureLink(t *testing.T, root, target, name string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
}

func testKey(t *testing.T) (key, fingerprint string) {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPublic, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPublic))), ssh.FingerprintSHA256(sshPublic)
}

func TestInspectGuestRoot(t *testing.T) {
	directory := t.TempDir()
	key, fingerprint := testKey(t)
	fixtureFile(t, directory, "nix/store/example-etc/os-release", "ID=nixos\n", 0o644)
	fixtureLink(t, directory, "/nix/store/example-etc/os-release", "etc/os-release")
	fixtureLink(t, directory, "system-42-link", "nix/var/nix/profiles/system")
	fixtureLink(t, directory, "/nix/store/example-system", "nix/var/nix/profiles/system-42-link")
	fixtureFile(t, directory, "nix/store/example-system/init", "fixture\n", 0o644)
	fixtureFile(t, directory, "nix/store/example-ssh/config", "PasswordAuthentication no\nPermitRootLogin=no\nMatch User student\nPasswordAuthentication yes\n", 0o644)
	fixtureLink(t, directory, "/nix/store/example-ssh/config", "etc/ssh/sshd_config")
	fixtureFile(t, directory, "nix/store/example-ssh/keys", key+" fixture@example.invalid\n", 0o644)
	fixtureLink(t, directory, "/nix/store/example-ssh/keys", "etc/ssh/authorized_keys.d/student")
	fixtureLink(t, directory, "/etc/ssh/authorized_keys.d/student", "etc/ssh/ssh_host_ed25519_key.pub")
	fixtureFile(t, directory, "etc/NetworkManager/system-connections/private-name.nmconnection", "ignored-wireless-value", 0o600)
	fixtureFile(t, directory, "etc/NetworkManager/system-connections/weak.nmconnection", "ignored-profile-value", 0o644)
	fixtureFile(t, directory, "etc/systemd/system/sshd.service", "fixture\n", 0o644)
	fixtureLink(t, directory, "../sshd.service", "etc/systemd/system/multi-user.target.wants/sshd.service")
	fixtureFile(t, directory, "etc/systemd/system/firewall.service", "ExecStart=@/nix/store/example-firewall-start/bin/firewall-start firewall-start\n", 0o644)
	fixtureFile(t, directory, "nix/store/example-firewall-start/bin/firewall-start", `#!/bin/sh
ip46tables -A INPUT -j nixos-fw
ip46tables -A nixos-fw -p tcp --dport 22 -j nixos-fw-accept -i private-interface
ip46tables -A nixos-fw -p tcp --dport 20:25 -j nixos-fw-accept
ip46tables -A nixos-fw -p tcp --dport 80 -j nixos-fw-accept
ip46tables -A nixos-fw -j nixos-fw-log-refuse
ip46tables -A nixos-fw-refuse -j DROP
`, 0o755)
	fixtureFile(t, directory, "etc/systemd/system/sshd.service.d/temporary.conf", "fixture\n", 0o644)
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	report, err := inspectInstallation(context.Background(), root, mountInfo{device: "1:2", filesystem: "ext4", readOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Generation != "42" || !report.SystemResolved || !report.MountedReadOnly || report.Filesystem != "ext4" {
		t.Fatalf("incorrect root identification: %+v", report)
	}
	if report.SSHConfig["permitrootlogin"] != "no" || report.SSHConfig["passwordauthentication"] != "no" || !report.SSHConfigConditional || !report.SSHEnabledOnBoot || !report.SSHServicePresent {
		t.Fatalf("incorrect SSH configuration: %+v", report)
	}
	if report.WiFiProfiles != 2 || report.WiFiInsecureModes != 1 || len(report.FirewallArtifacts) != 1 || len(report.CommissioningOverrides) != 1 {
		t.Fatalf("incorrect configuration counts: %+v", report)
	}
	if (os.Geteuid() == 0 && report.WiFiNonRootOwners != 0) || (os.Geteuid() != 0 && report.WiFiNonRootOwners != 2) {
		t.Fatalf("incorrect Wi-Fi ownership result: %+v", report)
	}
	if report.FirewallRules != (FirewallRules{Backend: "nixos-iptables", InputChainHook: true, DefaultDenyChain: true,
		DefaultSSHPortAcceptRules: 2, DefaultSSHPortRulesWithoutInterface: 1}) {
		t.Fatalf("incorrect firewall rules: %+v", report.FirewallRules)
	}
	if len(report.AuthorizedKeys) != 1 || report.AuthorizedKeys[0] != fingerprint || len(report.HostKeys) != 1 || report.HostKeys[0] != fingerprint {
		t.Fatalf("incorrect public key fingerprints: %+v", report)
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"private-name", "ignored-wireless-value", "ignored-profile-value", "fixture@example.invalid", key, "temporary.conf", "private-interface"} {
		if bytes.Contains(data, []byte(private)) {
			t.Fatal("offline report exposed fixture content")
		}
	}
}

func TestResolveConfinesAbsoluteRelativeAndCyclicLinks(t *testing.T) {
	directory := t.TempDir()
	hostOnly := filepath.Join(t.TempDir(), "host-only")
	if err := os.WriteFile(hostOnly, []byte("workspace fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixtureLink(t, directory, hostOnly, "absolute")
	fixtureLink(t, directory, "../../outside", "etc/relative")
	fixtureLink(t, directory, "cycle", "cycle")
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"absolute", "etc/relative", "cycle"} {
		if data, err := readGuest(root, name); err == nil || data != "" {
			t.Errorf("unexpected contents through %s", name)
		}
	}
}

func TestPreparePreviewAndExclusivePrivateOutput(t *testing.T) {
	directory := t.TempDir()
	key, _ := testKey(t)
	fixtureFile(t, directory, "operator.pub", key+" private-label\n", 0o644)
	options := PrepareOptions{
		Arch: "arm64", Hostname: "test-node", Operator: "student", Interface: "wlan0", NetworkManager: true,
		KeyFile: filepath.Join(directory, "operator.pub"), StateVersion: "26.11",
	}
	var preview bytes.Buffer
	if err := Prepare(&preview, options); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"aarch64-linux"`, `"test-node"`, `"wlan0"`, `system.stateVersion = "26.11";`, "networkManager = true;", "useDHCP = false;", key} {
		if !strings.Contains(preview.String(), expected) {
			t.Fatalf("expected %s in preview", expected)
		}
	}
	if strings.Contains(preview.String(), "private-label") {
		t.Fatal("SSH key comment was retained")
	}
	options.Output = filepath.Join(directory, "configuration.local.nix")
	if err := Prepare(io.Discard, options); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(io.Discard, options); err == nil {
		t.Fatal("prepare replaced an existing destination")
	}
	info, err := os.Stat(options.Output)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected a private result: %v %v", info, err)
	}
	if data, err := os.ReadFile(options.Output); err != nil || !bytes.Equal(data, preview.Bytes()) {
		t.Fatal("file differs from preview")
	}
	options.Operator = "root"
	if err := Prepare(io.Discard, options); err == nil {
		t.Fatal("prepare accepted the root operator")
	}
	fixtureFile(t, directory, "operator.pub", "bad key\n", 0o600)
	if _, err := readPublicKey(options.KeyFile); err == nil {
		t.Fatal("accepted invalid public key data")
	}
}

func TestMountSelection(t *testing.T) {
	const mounts = "31 26 8:2 / /mnt/node\\040root ro,nosuid shared:1 - ext4 /dev/test rw\n"
	info, found := findMount(mounts, "/mnt/node root")
	if !found || info.device != "8:2" || !info.readOnly || info.filesystem != "ext4" {
		t.Fatalf("wrong mount: %+v", info)
	}
	if _, found := findMount(mounts, "/mnt/node root/etc"); found {
		t.Fatal("a subdirectory is not the selected mount root")
	}
	if _, err := InspectMount(context.Background(), "/"); err == nil {
		t.Fatal("accepted the operator live root")
	}
}

func TestValidateRejectsModuleInFlakeThroughSymlink(t *testing.T) {
	checkout := t.TempDir()
	fixtureFile(t, checkout, "flake.lock", "{}", 0o644)
	fixtureFile(t, checkout, ".git", "fixture", 0o644)
	fixtureFile(t, checkout, "private.nix", "{}", 0o600)
	outside := t.TempDir()
	fixtureLink(t, outside, filepath.Join(checkout, "private.nix"), "linked.nix")
	_, err := Validate(context.Background(), "amd64", filepath.Join(outside, "linked.nix"), checkout)
	if err == nil || !strings.Contains(err.Error(), "outside the flake checkout") {
		t.Fatalf("expected a checkout path error, got %v", err)
	}
}

func TestJournalSampleFiltersUnitsAndMessages(t *testing.T) {
	data := []byte(`{"_BOOT_ID":"00000000000000000000000000000001","_SYSTEMD_UNIT":"sshd.service","PRIORITY":"6"}
{"_BOOT_ID":"00000000000000000000000000000001","UNIT":"sshd.service","_SYSTEMD_UNIT":"init.scope","PRIORITY":"3","MESSAGE":"synthetic private values"}
{"_BOOT_ID":"00000000000000000000000000000002","_SYSTEMD_UNIT":"example-private.service","PRIORITY":"2"}
`)
	boots, errors := map[string]bool{}, map[string]int{}
	countJournal(data, boots, errors)
	if len(boots) != 2 || len(errors) != 1 || errors["sshd.service"] != 1 {
		t.Fatalf("unexpected journal counts: %v, %v", boots, errors)
	}
}
