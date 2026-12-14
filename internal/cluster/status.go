package cluster

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/discovery"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

type Status struct {
	Context string `json:"context"`
	Version string `json:"version"`
	Nodes   []Node `json:"nodes"`
}

type Node struct {
	Name         string                 `json:"name"`
	Architecture string                 `json:"architecture"`
	Ready        corev1.ConditionStatus `json:"ready"`
}

func loadConfig(kubeconfig, contextName string) (*rest.Config, string, error) {
	if kubeconfig == "" {
		return nil, "", errors.New("--kubeconfig is required")
	}
	loader := &clientcmd.ClientConfigLoadingRules{ExplicitPath: kubeconfig}
	config, err := loader.Load()
	if err != nil {
		return nil, "", errors.New("cannot load the selected kubeconfig")
	}
	if contextName == "" {
		contextName = config.CurrentContext
	}
	selected := config.Contexts[contextName]
	if selected == nil {
		return nil, "", errors.New("the selected context is absent from the kubeconfig")
	}
	if identity := config.AuthInfos[selected.AuthInfo]; identity != nil && (identity.Exec != nil || identity.AuthProvider != nil) {
		return nil, "", errors.New("use a kubeconfig with static credentials or a client certificate")
	}
	clientConfig, err := clientcmd.NewNonInteractiveClientConfig(*config, contextName, &clientcmd.ConfigOverrides{}, loader).ClientConfig()
	if err != nil {
		return nil, "", errors.New("cannot configure the selected Kubernetes client")
	}
	endpoint, err := url.Parse(clientConfig.Host)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || clientConfig.TLSClientConfig.Insecure {
		return nil, "", errors.New("the Kubernetes API requires HTTPS with certificate verification")
	}
	clientConfig.Timeout = 5 * time.Second
	return clientConfig, contextName, nil
}

func ReadStatus(ctx context.Context, kubeconfig, contextName string) (Status, error) {
	clientConfig, contextName, err := loadConfig(kubeconfig, contextName)
	if err != nil {
		return Status{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	api, err := discovery.NewDiscoveryClientForConfig(clientConfig)
	if err != nil {
		return Status{}, errors.New("cannot initialize Kubernetes API discovery")
	}
	client, err := core.NewForConfig(clientConfig)
	if err != nil {
		return Status{}, errors.New("cannot initialize the Kubernetes node client")
	}
	version, err := api.ServerVersion()
	if err != nil {
		return Status{}, errors.New("cannot read the Kubernetes server version; check API connectivity and credentials")
	}
	result := Status{Context: contextName, Version: version.GitVersion, Nodes: []Node{}}
	options := metav1.ListOptions{Limit: 100}
	for {
		page, err := client.Nodes().List(ctx, options)
		if err != nil {
			return Status{}, errors.New("cannot list Kubernetes nodes; check whether this context can list nodes")
		}
		for _, item := range page.Items {
			status := Node{Name: item.Name, Architecture: item.Status.NodeInfo.Architecture, Ready: corev1.ConditionUnknown}
			for _, condition := range item.Status.Conditions {
				if condition.Type == corev1.NodeReady {
					status.Ready = condition.Status
					break
				}
			}
			result.Nodes = append(result.Nodes, status)
		}
		if page.Continue == "" {
			break
		}
		options.Continue = page.Continue
	}
	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].Name < result.Nodes[j].Name })
	return result, nil
}
