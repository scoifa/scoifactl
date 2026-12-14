package cluster

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	core "k8s.io/client-go/kubernetes/typed/core/v1"
	discovery "k8s.io/client-go/kubernetes/typed/discovery/v1"
)

const (
	partOfLabel = "app.kubernetes.io/part-of"
	partOfValue = "scoifa"
)

type ServiceList struct {
	Context  string    `json:"context"`
	Services []Service `json:"services"`
}

type Service struct {
	Namespace string             `json:"namespace"`
	Name      string             `json:"name"`
	Type      corev1.ServiceType `json:"type"`
	Ports     []ServicePort      `json:"ports"`
}

type ServicePort struct {
	Name     string          `json:"name,omitempty"`
	Port     int32           `json:"port"`
	Protocol corev1.Protocol `json:"protocol"`
}

type ServiceDetails struct {
	Context   string         `json:"context"`
	Service   Service        `json:"service"`
	Endpoints EndpointCounts `json:"endpoints"`
}

type EndpointCounts struct {
	Ready       int `json:"ready"`
	NotReady    int `json:"notReady"`
	Unknown     int `json:"unknown"`
	Terminating int `json:"terminating"`
}

func ListServices(ctx context.Context, kubeconfig, contextName, namespace string) (ServiceList, error) {
	namespaces := []string{"scoifa-system", "scoifa-hosting"}
	if namespace != "" {
		if len(validation.IsDNS1123Label(namespace)) != 0 {
			return ServiceList{}, errors.New("--namespace must be a valid Kubernetes namespace name")
		}
		namespaces = []string{namespace}
	}
	config, contextName, err := loadConfig(kubeconfig, contextName)
	if err != nil {
		return ServiceList{}, err
	}
	client, err := core.NewForConfig(config)
	if err != nil {
		return ServiceList{}, errors.New("cannot initialize the Kubernetes Service client")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	result := ServiceList{Context: contextName, Services: []Service{}}
	selector := labels.Set{partOfLabel: partOfValue}.String()
	for _, ns := range namespaces {
		options := metav1.ListOptions{LabelSelector: selector, Limit: 100}
		for {
			page, err := client.Services(ns).List(ctx, options)
			if err != nil {
				return ServiceList{}, fmt.Errorf("cannot list Services in namespace %q. Check context permissions", ns)
			}
			for _, item := range page.Items {
				if item.Labels[partOfLabel] == partOfValue {
					result.Services = append(result.Services, serviceSummary(item))
				}
			}
			if page.Continue == "" {
				break
			}
			options.Continue = page.Continue
		}
	}
	sort.Slice(result.Services, func(i, j int) bool {
		left, right := result.Services[i], result.Services[j]
		if left.Namespace != right.Namespace {
			return left.Namespace < right.Namespace
		}
		return left.Name < right.Name
	})
	return result, nil
}

func InspectService(ctx context.Context, kubeconfig, contextName, namespace, name string) (ServiceDetails, error) {
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		return ServiceDetails{}, errors.New("supply a valid Kubernetes namespace with --namespace")
	}
	if len(validation.IsDNS1123Label(name)) != 0 {
		return ServiceDetails{}, errors.New("supply a valid Service name")
	}
	config, contextName, err := loadConfig(kubeconfig, contextName)
	if err != nil {
		return ServiceDetails{}, err
	}
	client, err := core.NewForConfig(config)
	if err != nil {
		return ServiceDetails{}, errors.New("cannot initialize the Kubernetes Service client")
	}
	endpoints, err := discovery.NewForConfig(config)
	if err != nil {
		return ServiceDetails{}, errors.New("cannot initialize the Kubernetes EndpointSlice client")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	service, err := client.Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return ServiceDetails{}, fmt.Errorf("Service %q not found in namespace %q", name, namespace)
	}
	if err != nil {
		return ServiceDetails{}, fmt.Errorf("cannot read Service %q in namespace %q. Check context permissions", name, namespace)
	}
	if service.Labels[partOfLabel] != partOfValue {
		return ServiceDetails{}, fmt.Errorf("Service %q in namespace %q lacks the SCOIFA label", name, namespace)
	}
	result := ServiceDetails{Context: contextName, Service: serviceSummary(*service)}
	options := metav1.ListOptions{
		LabelSelector: labels.Set{discoveryv1.LabelServiceName: name}.String(),
		Limit:         100,
	}
	for {
		page, err := endpoints.EndpointSlices(namespace).List(ctx, options)
		if err != nil {
			return ServiceDetails{}, fmt.Errorf("cannot list EndpointSlices in namespace %q. Check context permissions", namespace)
		}
		for _, slice := range page.Items {
			for _, endpoint := range slice.Endpoints {
				result.Endpoints.count(endpoint.Conditions)
			}
		}
		if page.Continue == "" {
			break
		}
		options.Continue = page.Continue
	}
	return result, nil
}

func serviceSummary(item corev1.Service) Service {
	result := Service{Namespace: item.Namespace, Name: item.Name, Type: item.Spec.Type, Ports: []ServicePort{}}
	for _, port := range item.Spec.Ports {
		result.Ports = append(result.Ports, ServicePort{Name: port.Name, Port: port.Port, Protocol: port.Protocol})
	}
	return result
}

func (count *EndpointCounts) count(conditions discoveryv1.EndpointConditions) {
	switch {
	case conditions.Terminating != nil && *conditions.Terminating:
		count.Terminating++
	case conditions.Ready == nil:
		count.Unknown++
	case *conditions.Ready:
		count.Ready++
	default:
		count.NotReady++
	}
}
