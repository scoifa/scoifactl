package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type PrepareOptions struct {
	Arch           string
	Hostname       string
	Operator       string
	KeyFile        string
	Interface      string
	StateVersion   string
	NetworkManager bool
	Output         string
}

var (
	hostnamePattern     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	operatorPattern     = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,30}$`)
	interfacePattern    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,14}$`)
	stateVersionPattern = regexp.MustCompile(`^[0-9]{2}\.(05|11)$`)
)

func Prepare(out io.Writer, options PrepareOptions) error {
	system, _, err := targetPlatform(options.Arch)
	if err != nil {
		return err
	}
	if !hostnamePattern.MatchString(options.Hostname) {
		return errors.New("--hostname must be a single lower-case hostname label")
	}
	if !operatorPattern.MatchString(options.Operator) || options.Operator == "root" {
		return errors.New("--operator must be a named non-root Linux account")
	}
	if !interfacePattern.MatchString(options.Interface) || options.Interface == "lo" {
		return errors.New("--interface must identify an authorized private network interface")
	}
	if !stateVersionPattern.MatchString(options.StateVersion) {
		return errors.New("--state-version must be a NixOS release such as 26.11")
	}
	publicKey, err := readPublicKey(options.KeyFile)
	if err != nil {
		return err
	}
	module := fmt.Sprintf(`{
  nixpkgs.hostPlatform = %q;
  system.stateVersion = %q;
  networking.hostName = %q;
  scoifa.operator = {
    enable = true;
    user = %q;
    publicKey = %q;
  };
  scoifa.management = {
    interface = %q;
    useDHCP = %t;
    networkManager = %t;
  };
}
`, system, options.StateVersion, options.Hostname, options.Operator, publicKey, options.Interface, !options.NetworkManager, options.NetworkManager)
	if options.Output == "" {
		_, err := io.WriteString(out, module)
		return err
	}
	if err := publishPrivateFile(options.Output, module); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Wrote a private NixOS module for %s (%s).\n", options.Hostname, system)
	return err
}

func readPublicKey(path string) (string, error) {
	if path == "" {
		return "", errors.New("--public-key is required")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16*1024 {
		return "", errors.New("--public-key must be a regular file no larger than 16 KiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("cannot read the public key file")
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey(data)
	if err != nil || len(options) > 0 || len(strings.TrimSpace(string(rest))) > 0 || strings.Count(strings.TrimSpace(string(data)), "\n") != 0 {
		return "", errors.New("use exactly one unmodified OpenSSH public key")
	}
	switch key.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoRSA, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256:
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
	default:
		return "", errors.New("use an Ed25519, ECDSA, or RSA OpenSSH public key")
	}
}

func publishPrivateFile(destination, text string) error {
	file, err := os.CreateTemp(filepath.Dir(destination), ".scoifactl-*.nix")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(text)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Link(file.Name(), destination)
}

type Validation struct {
	System          string `json:"system"`
	SSHEnabled      bool   `json:"sshEnabled"`
	FirewallEnabled bool   `json:"firewallEnabled"`
	K3sEnabled      bool   `json:"k3sEnabled"`
}

func Validate(ctx context.Context, arch, configPath, flakePath string) (Validation, error) {
	system, hardware, err := targetPlatform(arch)
	if err != nil {
		return Validation{}, err
	}
	if err := requireRegular(configPath); err != nil {
		return Validation{}, errors.New("--config must name a readable private NixOS module")
	}
	if err := requireRegular(filepath.Join(flakePath, "flake.lock")); err != nil {
		return Validation{}, errors.New("--flake must name an infrastructure checkout with a flake.lock")
	}
	config, err := canonicalPath(configPath)
	if err != nil {
		return Validation{}, err
	}
	flake, err := canonicalPath(flakePath)
	if err != nil {
		return Validation{}, err
	}
	if _, err := os.Stat(filepath.Join(flake, ".git")); err != nil {
		return Validation{}, errors.New("--flake must be a Git checkout so Nix excludes untracked private files")
	}
	relative, err := filepath.Rel(flake, config)
	if err != nil || (relative != ".." && !strings.HasPrefix(relative, "../")) {
		return Validation{}, errors.New("store the private --config outside the flake checkout")
	}
	flakeRef := (&url.URL{Scheme: "git+file", Path: flake}).String()
	// Nix only evaluates the expression and the imported module. The private
	// module may contain site settings, so avoid echoing its evaluation trace.
	expression := fmt.Sprintf(`
let
  kit = builtins.getFlake %s;
  cfg = (kit.inputs.nixpkgs.lib.nixosSystem {
    modules = [
      kit.nixosModules.node
      kit.nixosModules.%s
      (builtins.toPath %s)
      { boot.isContainer = true; }
    ];
  }).config;
in assert cfg.nixpkgs.hostPlatform.system == %q;
   assert cfg.networking.firewall.enable;
   assert !cfg.services.openssh.openFirewall;
   assert cfg.services.openssh.settings.PermitRootLogin == "no";
   assert !cfg.services.openssh.settings.PasswordAuthentication;
   assert !cfg.services.openssh.settings.KbdInteractiveAuthentication;
   builtins.seq cfg.system.build.toplevel.drvPath {
     system = cfg.nixpkgs.hostPlatform.system;
     sshEnabled = cfg.services.openssh.enable;
     firewallEnabled = cfg.networking.firewall.enable;
     k3sEnabled = cfg.services.k3s.enable;
   }
`, nixString(flakeRef), hardware, nixString(config), system)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "nix", "eval", "--extra-experimental-features", "nix-command flakes", "--no-update-lock-file", "--option", "allow-import-from-derivation", "false", "--json", "--impure", "--expr", expression)
	result, err := command.Output()
	if err != nil {
		return Validation{}, errors.New("Nix evaluation failed; run scoifactl doctor and check the module locally")
	}
	var validation Validation
	if err := json.Unmarshal(result, &validation); err != nil {
		return Validation{}, errors.New("Nix returned an invalid validation result")
	}
	return validation, nil
}

func requireRegular(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("file must be regular")
	}
	return nil
}

func canonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func nixString(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", `\r`, "\n", `\n`, "\t", `\t`, `${`, `\${`).Replace(value) + `"`
}
