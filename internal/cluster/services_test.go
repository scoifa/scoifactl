package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListServicesUsesNamespaceAndLabelSelector(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture" ||
			r.URL.Query().Get("labelSelector") != "app.kubernetes.io/part-of=scoifa" || r.URL.Query().Get("limit") != "100" {
			t.Errorf("unexpected API request: %s %s", r.Method, r.URL.RequestURI())
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/scoifa-system/services":
			if r.URL.Query().Get("continue") == "second" {
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"ServiceList","items":[{"metadata":{"name":"ignored","namespace":"scoifa-system"}},{"metadata":{"name":"zeta","namespace":"scoifa-system","labels":{"app.kubernetes.io/part-of":"scoifa"}}}]}`)
				return
			}
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ServiceList","metadata":{"continue":"second"},"items":[{"metadata":{"name":"status","namespace":"scoifa-system","labels":{"app.kubernetes.io/part-of":"scoifa"}},"spec":{"type":"ClusterIP","ports":[{"name":"http","protocol":"TCP","port":8080}]}}]}`)
		case "/api/v1/namespaces/scoifa-hosting/services":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ServiceList","items":[{"metadata":{"name":"project-site","namespace":"scoifa-hosting","labels":{"app.kubernetes.io/part-of":"scoifa"}},"spec":{"type":"ClusterIP"}}]}`)
		case "/api/v1/namespaces/local-example/services":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ServiceList","items":[]}`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config := fixtureKubeconfig(t, server, "test-local")
	list, err := ListServices(context.Background(), config, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if list.Context != "test-local" || len(list.Services) != 3 || list.Services[0].Name != "project-site" ||
		list.Services[1].Name != "status" || len(list.Services[1].Ports) != 1 || list.Services[1].Ports[0].Port != 8080 ||
		list.Services[2].Name != "zeta" {
		t.Fatalf("unexpected Service list: %+v", list)
	}
	list, err = ListServices(context.Background(), config, "", "local-example")
	if err != nil || list.Services == nil || len(list.Services) != 0 {
		t.Fatalf("unexpected result for selected empty namespace: %+v %v", list, err)
	}
}

func TestInspectServiceCountsEndpointConditions(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Errorf("unexpected API request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/scoifa-hosting/services/project-site":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Service","metadata":{"name":"project-site","namespace":"scoifa-hosting","labels":{"app.kubernetes.io/part-of":"scoifa"}},"spec":{"clusterIP":"10.11.12.13","type":"ClusterIP","ports":[{"port":8080,"protocol":"TCP"}]}}`)
		case "/api/v1/namespaces/scoifa-hosting/services/unlabelled":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Service","metadata":{"name":"unlabelled","namespace":"scoifa-hosting"}}`)
		case "/apis/discovery.k8s.io/v1/namespaces/scoifa-hosting/endpointslices":
			if r.URL.Query().Get("labelSelector") != "kubernetes.io/service-name=project-site" {
				t.Errorf("unexpected endpoint selection: %s", r.URL.RawQuery)
				http.Error(w, "unexpected selection", http.StatusBadRequest)
				return
			}
			if r.URL.Query().Get("continue") == "next" {
				fmt.Fprint(w, `{"apiVersion":"discovery.k8s.io/v1","kind":"EndpointSliceList","items":[{"endpoints":[{"conditions":{"ready":false}},{"conditions":{"ready":true,"terminating":true}}]}]}`)
				return
			}
			fmt.Fprint(w, `{"apiVersion":"discovery.k8s.io/v1","kind":"EndpointSliceList","metadata":{"continue":"next"},"items":[{"endpoints":[{"addresses":["10.11.12.15"],"conditions":{"ready":true}},{"conditions":{}}]}]}`)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config := fixtureKubeconfig(t, server, "test-local")
	result, err := InspectService(context.Background(), config, "", "scoifa-hosting", "project-site")
	if err != nil {
		t.Fatal(err)
	}
	if result.Service.Name != "project-site" || result.Context != "test-local" ||
		result.Endpoints != (EndpointCounts{Ready: 1, NotReady: 1, Unknown: 1, Terminating: 1}) {
		t.Fatalf("unexpected Service details: %+v", result)
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "10.11.12.") {
		t.Fatalf("network details leaked or serialization failed: %s %v", data, err)
	}
	if _, err := InspectService(context.Background(), config, "", "scoifa-hosting", "unlabelled"); err == nil || !strings.Contains(err.Error(), "lacks the SCOIFA label") {
		t.Fatalf("expected an unlabelled Service rejection, got %v", err)
	}
}

func TestServiceCommandsValidateNamesBeforeOpeningConfig(t *testing.T) {
	if _, err := ListServices(context.Background(), "", "", "bad/namespace"); err == nil || !strings.Contains(err.Error(), "--namespace") {
		t.Fatalf("expected invalid namespace, got %v", err)
	}
	if _, err := InspectService(context.Background(), "", "", "", "project-site"); err == nil || !strings.Contains(err.Error(), "--namespace") {
		t.Fatalf("expected required namespace, got %v", err)
	}
	if _, err := InspectService(context.Background(), "", "", "scoifa-hosting", "bad/name"); err == nil || !strings.Contains(err.Error(), "Service name") {
		t.Fatalf("expected invalid Service name, got %v", err)
	}
}
