package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"

	"runtime"
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
	clientapi "k8s.io/client-go/tools/clientcmd/api"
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

func TestServiceListEmitsNothingWhenSecondPageFails(t *testing.T) {
	requests := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/scoifa-system/services" ||
			r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if requests == 1 && r.URL.Query().Get("continue") == "" {
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ServiceList","metadata":{"continue":"second"},"items":[{"metadata":{"name":"partial-result","namespace":"scoifa-system","labels":{"app.kubernetes.io/part-of":"scoifa"}}}]}`)
			return
		}
		if requests != 2 || r.URL.Query().Get("continue") != "second" {
			t.Errorf("unexpected continuation: %s", r.URL.RawQuery)
		}
		http.Error(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"InternalError","code":500}`, http.StatusInternalServerError)
	}))
	defer server.Close()
	config := clientapi.NewConfig()
	config.CurrentContext = "fixture"
	config.Contexts["fixture"] = &clientapi.Context{Cluster: "fixture", AuthInfo: "fixture"}
	config.Clusters["fixture"] = &clientapi.Cluster{Server: server.URL,
		CertificateAuthorityData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})}
	config.AuthInfos["fixture"] = &clientapi.AuthInfo{Token: "fixture"}
	file := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*config, file); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	err := run(t.Context(), []string{"services", "list", "--kubeconfig", file}, &output, &diagnostics)
	if err == nil || !strings.Contains(err.Error(), "cannot list Services") || requests != 2 {
		t.Fatalf("expected second-page failure, requests=%d, err=%v", requests, err)
	}
	if output.Len() != 0 {
		t.Fatalf("failed command emitted partial JSON: %q", output.String())
	}
}
