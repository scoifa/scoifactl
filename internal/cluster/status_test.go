package cluster

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
	clientapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestReadStatusUsesSelectedTLSContextAndPages(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected API request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"gitVersion":"v1.37.3+k3s1"}`)
		case "/api/v1/nodes":
			switch r.URL.Query().Get("continue") {
			case "":
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"NodeList","metadata":{"continue":"second"},"items":[{"metadata":{"name":"zeta"},"status":{"nodeInfo":{"architecture":"arm64"}}}]}`)
			case "second":
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"NodeList","items":[{"metadata":{"name":"alpha"},"status":{"nodeInfo":{"architecture":"amd64"},"conditions":[{"type":"Ready","status":"True"}]}}]}`)
			default:
				t.Error("unexpected continuation token")
				http.Error(w, "bad continuation token", http.StatusBadRequest)
			}
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	kubeconfig := fixtureKubeconfig(t, server, "intentionally-not-used")
	status, err := ReadStatus(context.Background(), kubeconfig, "test-local")
	if err != nil {
		t.Fatal(err)
	}
	if status.Context != "test-local" || status.Version != "v1.37.3+k3s1" || len(status.Nodes) != 2 ||
		status.Nodes[0] != (Node{Name: "alpha", Architecture: "amd64", Ready: "True"}) ||
		status.Nodes[1] != (Node{Name: "zeta", Architecture: "arm64", Ready: "Unknown"}) {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func fixtureKubeconfig(t *testing.T, server *httptest.Server, currentContext string) string {
	t.Helper()
	config := clientapi.NewConfig()
	config.CurrentContext = currentContext
	config.Contexts["test-local"] = &clientapi.Context{Cluster: "test-local", AuthInfo: "test-operator"}
	config.Clusters["test-local"] = &clientapi.Cluster{
		Server:                   server.URL,
		CertificateAuthorityData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}),
	}
	config.AuthInfos["test-operator"] = &clientapi.AuthInfo{Token: "fixture"}
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*config, kubeconfig); err != nil {
		t.Fatal(err)
	}
	return kubeconfig
}

func TestReadStatusRejectsUntrustedTransportAndExecutableAuth(t *testing.T) {
	for _, test := range []struct {
		name    string
		cluster clientapi.Cluster
		auth    clientapi.AuthInfo
		message string
	}{
		{"HTTP", clientapi.Cluster{Server: "http://127.0.0.1:1"}, clientapi.AuthInfo{}, "requires HTTPS"},
		{"insecure", clientapi.Cluster{Server: "https://127.0.0.1:1", InsecureSkipTLSVerify: true}, clientapi.AuthInfo{}, "requires HTTPS"},
		{"executable", clientapi.Cluster{Server: "https://127.0.0.1:1"}, clientapi.AuthInfo{Exec: &clientapi.ExecConfig{Command: "never-run"}}, "use a kubeconfig with static credentials"},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := clientapi.NewConfig()
			config.CurrentContext = "test"
			config.Contexts["test"] = &clientapi.Context{Cluster: "test", AuthInfo: "test"}
			config.Clusters["test"] = &test.cluster
			config.AuthInfos["test"] = &test.auth
			file := filepath.Join(t.TempDir(), "kubeconfig")
			if err := clientcmd.WriteToFile(*config, file); err != nil {
				t.Fatal(err)
			}
			_, err := ReadStatus(context.Background(), file, "")
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("expected %q, got %v", test.message, err)
			}
		})
	}
}
