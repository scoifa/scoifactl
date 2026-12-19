package main

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestVersionCommand(t *testing.T) {
	var output bytes.Buffer
	if err := run(context.Background(), []string{"version"}, &output, &output); err != nil {
		t.Fatal(err)
	}
	var report version
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Version != releaseVersion || report.GoVersion != runtime.Version() ||
		report.OS != runtime.GOOS || report.Architecture != runtime.GOARCH {
		t.Fatalf("unexpected version report: %+v", report)
	}
}

func TestServiceCommandsRequireExplicitKubeconfig(t *testing.T) {
	for _, args := range [][]string{
		{"services", "list"},
		{"services", "inspect", "status", "--namespace", "scoifa-system"},
	} {
		var output bytes.Buffer
		err := run(context.Background(), args, &output, &output)
		if err == nil || !strings.Contains(err.Error(), "--kubeconfig is required") || output.Len() != 0 {
			t.Errorf("%v: got %v and output %q", args, err, output.String())
		}
	}
}

func TestServiceCommandsHintAtMissingArguments(t *testing.T) {
	inspect := "Usage: scoifactl services inspect NAME --namespace NAME --kubeconfig FILE"
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"cluster", "status"}, "--kubeconfig is required. Usage: scoifactl cluster status --kubeconfig FILE"},
		{[]string{"services", "list"}, "--kubeconfig is required. Usage: scoifactl services list --kubeconfig FILE"},
		{[]string{"services", "inspect", "--namespace", "scoifa-system", "--kubeconfig", "missing.yaml"}, "the Service NAME is required. " + inspect},
		{[]string{"services", "inspect", "status", "--kubeconfig", "missing.yaml"}, "--namespace is required. " + inspect},
		{[]string{"services", "inspect", "status", "--namespace", "scoifa-system"}, "--kubeconfig is required. " + inspect},
	} {
		var output bytes.Buffer
		err := run(context.Background(), test.args, &output, &output)
		if err == nil || err.Error() != test.want || output.Len() != 0 {
			t.Errorf("%v: got %v and output %q, want %q", test.args, err, output.String(), test.want)
		}
	}
}
