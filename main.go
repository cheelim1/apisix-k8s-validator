package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path"
	"strings"

	apisix "github.com/apache/apisix-ingress-controller/pkg/kube/apisix/apis/config/v2"
	v1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/certwatcher"
)

const (
	Port        = "8443"
	TlsCertFile = "/etc/webhook/certs/tls.crt"
	TlsKeyFile  = "/etc/webhook/certs/tls.key"
)

var (
	apisixRouteGVR = schema.GroupVersionResource{
		Group:    apisix.GroupVersion.Group,
		Version:  apisix.GroupVersion.Version,
		Resource: "apisixroutes",
	}
)

func main() {
	// Set up client for dynamic interface
	config, err := rest.InClusterConfig()
	if err != nil {
		log.Fatalf("Error getting in-cluster config: %v", err)
	}

	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		log.Fatalf("Error creating dynamic client: %v", err)
	}

	// Define HTTP server and handler
	http.HandleFunc("/validate", func(w http.ResponseWriter, r *http.Request) {
		handleAdmissionReview(w, r, dynamicClient)
	})

	server := &http.Server{
		Addr:      fmt.Sprintf(":%s", Port),
		TLSConfig: getTlsConfig(),
	}

	// Start HTTPS server
	log.Printf("Starting apisix-k8s-validator webhook server...")
	if err := server.ListenAndServeTLS("", ""); err != nil {
		log.Fatalf("Failed to listen and serve webhook server: %v", err)
	}
}

func handleAdmissionReview(w http.ResponseWriter, r *http.Request, dynamicClient dynamic.Interface) {
	var review v1.AdmissionReview
	if err := json.NewDecoder(r.Body).Decode(&review); err != nil {
		log.Printf("Could not decode request: %v", err)
		http.Error(w, fmt.Sprintf("could not decode request: %v", err), http.StatusBadRequest)
		return
	}

	// Log the operation type and UID at the start
	log.Printf("Received admission review request: Operation=%s, UID=%s", review.Request.Operation, review.Request.UID)

	response := v1.AdmissionReview{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "admission.k8s.io/v1",
			Kind:       "AdmissionReview",
		},
		Response: &v1.AdmissionResponse{
			UID:     review.Request.UID,
			Allowed: true,
		},
	}

	if err := processAdmissionReview(review, dynamicClient); err != nil {
		log.Printf(err.Error())
		response.Response.Allowed = false
		response.Response.Result = &metav1.Status{
			Message: err.Error(),
		}
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("Could not encode response: %v", err)
		http.Error(w, fmt.Sprintf("could not encode response: %v", err), http.StatusInternalServerError)
	}
}

func processAdmissionReview(review v1.AdmissionReview, dynamicClient dynamic.Interface) error {
	if review.Request == nil {
		return fmt.Errorf("Received nil request")
	}

	// To unblock deletion in ArgoCD
	// Skip duplicate path check for DELETE operations or updates that are part of the deletion process
	if review.Request.Operation == v1.Delete {
		return nil
	}

	var route apisix.ApisixRoute
	if err := json.Unmarshal(review.Request.Object.Raw, &route); err != nil {
		return fmt.Errorf("Unable to unmarshal ApisixRoute object: %v", err)
	}

	// Skip duplicate path check if resource is being deleted
	if route.ObjectMeta.DeletionTimestamp != nil {
		log.Printf("Skipping duplicate path check for DELETE operation on resource %s/%s with UID=%s", review.Request.Namespace, review.Request.Name, review.Request.UID)
		return nil
	}

	if route.Spec.IngressClassName == "" {
		return fmt.Errorf("Missing required field 'ingressClassName'")
	}

	if review.Request.Operation == v1.Update {
		var oldRoute apisix.ApisixRoute
		if err := json.Unmarshal(review.Request.OldObject.Raw, &oldRoute); err != nil {
			return fmt.Errorf("Unable to unmarshal ApisixRoute oldObject: %v", err)
		}

		if oldRoute.Spec.IngressClassName != route.Spec.IngressClassName {
			return fmt.Errorf("Not allowed to change 'ingressClassName'")
		}
	}

	duplicatePath, err := checkForDuplicatePaths(dynamicClient, route)
	if err != nil {
		return fmt.Errorf("Error checking for conflicting paths: %v", err)
	}

	if duplicatePath != "" {
		return fmt.Errorf("Conflicting path detected for ingress class '%s' and path '%s'. Please use a unique path or check with the existing service owner. Thank you.", route.Spec.IngressClassName, duplicatePath)
	}

	return nil
}

func checkForDuplicatePaths(dynamicClient dynamic.Interface, route apisix.ApisixRoute) (string, error) {
	routes, err := dynamicClient.Resource(apisixRouteGVR).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		log.Printf("Error listing existing ApisixRoutes for duplicate path check: %v", err)
		return "", fmt.Errorf("error listing existing ApisixRoutes: %v", err)
	}

	hostPaths := getHostPathsMapping(route)

	for _, item := range routes.Items {
		var other apisix.ApisixRoute
		runtime.DefaultUnstructuredConverter.FromUnstructured(item.UnstructuredContent(), &other)

		// Skip the route if it's the one being updated
		if route.GetName() == other.GetName() && route.GetNamespace() == other.GetNamespace() {
			continue
		}

		// Only consider routes with the same ingress class for conflict
		if route.Spec.IngressClassName != other.Spec.IngressClassName {
			continue
		}

		existingHostPaths := getHostPathsMapping(other)
		for host, paths := range hostPaths {
			existingPaths, ok := existingHostPaths[host]
			if !ok {
				continue
			}

			for p1 := range paths {
				for p2 := range existingPaths {
					if pathMatches(p1, p2) {
						return p1, nil
					}
				}
			}
		}
	}

	return "", nil // No conflicting paths found
}

func getHostPathsMapping(route apisix.ApisixRoute) map[string]map[string]struct{} {
	mapping := make(map[string]map[string]struct{})

	for _, r := range route.Spec.HTTP {
		// use empty string as key when no hosts are defined
		if len(r.Match.Hosts) == 0 {
			mapping[""] = make(map[string]struct{})
			for _, path := range r.Match.Paths {
				mapping[""][path] = struct{}{}
			}
			continue
		}

		for _, host := range r.Match.Hosts {
			if _, ok := mapping[host]; !ok {
				mapping[host] = make(map[string]struct{})
			}
			for _, path := range r.Match.Paths {
				mapping[host][path] = struct{}{}
			}
		}
	}

	return mapping
}

func pathMatches(path1, path2 string) bool {
	p1 := path.Clean(path1)
	p2 := path.Clean(path2)

	if !strings.Contains(p1, "*") && !strings.Contains(p2, "*") {
		return p1 == p2
	}

	if strings.Contains(p1, "*") {
		p1 = p1[:strings.Index(p1, "*")]
	}

	if strings.Contains(p2, "*") {
		p2 = p2[:strings.Index(p2, "*")]
	}

	return strings.HasPrefix(p1, p2) || strings.HasPrefix(p2, p1)
}

func areSlicesEqual(slice1, slice2 []string) bool {
	if len(slice1) != len(slice2) {
		return false
	}
	for i, v := range slice1 {
		if v != slice2[i] {
			return false
		}
	}
	return true
}

func getTlsConfig() *tls.Config {
	watcher, err := certwatcher.New(TlsCertFile, TlsKeyFile)
	if err != nil {
		log.Fatalf("Error watching cert: %v", err)
	}

	go func() {
		if err := watcher.Start(context.Background()); err != nil {
			log.Fatalf("Error watching cert: %v", err)
		}
	}()

	config := tls.Config{
		GetCertificate: watcher.GetCertificate,
	}

	return &config
}
