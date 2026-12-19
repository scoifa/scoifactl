package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"

	"github.com/scoifa/scoifactl/internal/cluster"
	"github.com/scoifa/scoifactl/internal/node"
)

const usage = `Usage:
  scoifactl doctor [--arch amd64|arm64]
  scoifactl node inspect [--root MOUNT]
  scoifactl node validate --arch amd64|arm64 --config PATH [--flake PATH]
  scoifactl node prepare --arch amd64|arm64 --hostname NAME --operator USER --public-key FILE --interface NAME [--state-version VERSION] [--network-manager] [--output PATH]
  scoifactl cluster status --kubeconfig FILE [--context NAME]
  scoifactl services list --kubeconfig FILE [--context NAME] [--namespace NAME]
  scoifactl services inspect NAME --namespace NAME --kubeconfig FILE [--context NAME]
  scoifactl version

Commands emit JSON, except node prepare which emits a Nix module.
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "scoifactl:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, diagnostics io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprint(out, usage)
		return err
	}
	command := args[0]
	args = args[1:]
	if command == "node" || command == "cluster" || command == "services" {
		if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
			_, err := fmt.Fprint(out, usage)
			return err
		}
		command += " " + args[0]
		args = args[1:]
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	parse := func() error {
		if err := flags.Parse(args); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("unexpected positional argument")
		}
		return nil
	}
	encode := func(value any, err error) error {
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	}
	switch command {
	case "doctor":
		arch := flags.String("arch", runtime.GOARCH, "target architecture")
		if err := parse(); err != nil {
			return err
		}
		report, err := node.Doctor(ctx, *arch)
		if err := encode(report, err); err != nil {
			return err
		}
		if !report.CanEvaluate {
			return errors.New("Nix with the nix-command and flakes features is required to evaluate a deployment")
		}
		return nil
	case "node inspect":
		root := flags.String("root", "", "inspect this mounted NixOS root instead of the live host")
		if err := parse(); err != nil {
			return err
		}
		if *root == "" {
			return encode(node.InspectLive(ctx))
		}
		return encode(node.InspectMount(ctx, *root))
	case "node prepare":
		var options node.PrepareOptions
		flags.StringVar(&options.Arch, "arch", "", "target architecture")
		flags.StringVar(&options.Hostname, "hostname", "", "NixOS hostname")
		flags.StringVar(&options.Operator, "operator", "", "named, non-root operator")
		flags.StringVar(&options.KeyFile, "public-key", "", "file containing one SSH public key")
		flags.StringVar(&options.Interface, "interface", "", "authorized private interface")
		flags.StringVar(&options.StateVersion, "state-version", "26.11", "NixOS release used for the first installation")
		flags.BoolVar(&options.NetworkManager, "network-manager", false, "manage the private link with NetworkManager")
		flags.StringVar(&options.Output, "output", "", "write a new private file instead of printing the module")
		if err := parse(); err != nil {
			return err
		}
		return node.Prepare(out, options)
	case "node validate":
		arch := flags.String("arch", "", "target architecture")
		config := flags.String("config", "", "private NixOS module to evaluate")
		flake := flags.String("flake", ".", "path to the infrastructure flake checkout")
		if err := parse(); err != nil {
			return err
		}
		return encode(node.Validate(ctx, *arch, *config, *flake))
	case "cluster status", "services list", "services inspect":
		kubeconfig := flags.String("kubeconfig", "", "trusted kubeconfig for the intended cluster")
		contextName := flags.String("context", "", "override the selected context in the kubeconfig")
		namespace, name := "", ""
		if command != "cluster status" {
			flags.StringVar(&namespace, "namespace", "", "Kubernetes namespace to inspect")
		}
		if command == "services inspect" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			name, args = args[0], args[1:]
		}
		if err := parse(); err != nil {
			return err
		}
		hint := "Usage: scoifactl " + command + " --kubeconfig FILE"
		if command == "services inspect" {
			hint = "Usage: scoifactl services inspect NAME --namespace NAME --kubeconfig FILE"
			if name == "" {
				return errors.New("the Service NAME is required. " + hint)
			}
			if namespace == "" {
				return errors.New("--namespace is required. " + hint)
			}
		}
		if *kubeconfig == "" {
			return errors.New("--kubeconfig is required. " + hint)
		}
		switch command {
		case "services list":
			return encode(cluster.ListServices(ctx, *kubeconfig, *contextName, namespace))
		case "services inspect":
			return encode(cluster.InspectService(ctx, *kubeconfig, *contextName, namespace, name))
		default:
			return encode(cluster.ReadStatus(ctx, *kubeconfig, *contextName))
		}
	case "version":
		if err := parse(); err != nil {
			return err
		}
		return encode(currentVersion(), nil)
	default:
		return errors.New("unknown command, see scoifactl --help")
	}
}
